package main

// v6.5: Haberleşme yapısı çevresi nüfus — iki ölçü, tek istek:
//  1) Halkalar: WorldPop /catchment ile yer yüzeyinde (jeodezik) ölçülen 0,5/1/2/3/5/10 km halkaları.
//  2) En yakın kule bölgesi: seçilen kulenin, haritada yüklü komşu kulelere göre Voronoi hücresi
//     (seçili yarıçapla kırpılır) → WorldPop /population. Aynı kişiyi iki kuleye birden saymaz.
// Her ikisi de modellenmiş yerleşik (gece) nüfustur; bağlı abone/telefon sayısı DEĞİLDİR.

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

var worldpopCatchmentURL = "https://api.worldpop.org/v3/catchment"

const (
	towerPopMaxNeighbors = 300
	towerPopColocatedKm  = 0.05 // 50 m içindeki kayıt aynı site sayılır (aynı direkteki ayrı antenler)
	towerPopCircleSides  = 128
)

var towerPopRings = []float64{0.5, 1, 2, 3, 5, 10}

// worldpopYear: içinde bulunulan yıl (WorldPop 2015–2030 projeksiyonu sunar).
func worldpopYear() int {
	y := time.Now().Year()
	if y < 2015 {
		y = 2015
	}
	if y > 2030 {
		y = 2030
	}
	return y
}

// Yerel düzlem (km): kulenin çevresindeki ≤30 km için eşdikdörtgen izdüşüm yeterli (hata ‰ düzeyinde).
type localPlane struct{ lat0, lon0, kx, ky float64 }

func newPlane(lat, lon float64) localPlane {
	return localPlane{lat, lon, 111.320 * math.Cos(lat*math.Pi/180), 110.574}
}
func (p localPlane) to(lat, lon float64) (float64, float64) {
	return (lon - p.lon0) * p.kx, (lat - p.lat0) * p.ky
}
func (p localPlane) from(x, y float64) (float64, float64) {
	return p.lat0 + y/p.ky, p.lon0 + x/p.kx
}

// clipHalfPlane: Sutherland–Hodgman; a·x + b·y ≤ c tarafı kalır.
func clipHalfPlane(poly [][2]float64, a, b, c float64) [][2]float64 {
	if len(poly) == 0 {
		return nil
	}
	in := func(p [2]float64) bool { return a*p[0]+b*p[1] <= c+1e-12 }
	cross := func(p, q [2]float64) [2]float64 {
		dp, dq := a*p[0]+b*p[1]-c, a*q[0]+b*q[1]-c
		t := dp / (dp - dq)
		return [2]float64{p[0] + t*(q[0]-p[0]), p[1] + t*(q[1]-p[1])}
	}
	out := make([][2]float64, 0, len(poly)+2)
	for i := range poly {
		cur, prev := poly[i], poly[(i+len(poly)-1)%len(poly)]
		switch {
		case in(cur) && in(prev):
			out = append(out, cur)
		case in(cur):
			out = append(out, cross(prev, cur), cur)
		case in(prev):
			out = append(out, cross(prev, cur))
		}
	}
	return out
}

func polyAreaKm2(poly [][2]float64) float64 {
	s := 0.0
	for i := range poly {
		p, q := poly[i], poly[(i+1)%len(poly)]
		s += p[0]*q[1] - q[0]*p[1]
	}
	return math.Abs(s) / 2
}

// serviceCell: kulenin (orijin) komşulara göre Voronoi hücresi ∩ R km daire. Çokgenin alanı daireninkine
// eşit olsun diye köşe yarıçapı büyütülür. Dönen: halka [lon,lat] (kapalı), kullanılan komşu sayısı.
func serviceCell(lat, lon, radiusKm float64, neighbors [][2]float64) ([][]float64, int, float64) {
	pl := newPlane(lat, lon)
	n := towerPopCircleSides
	rr := radiusKm * math.Sqrt(2*math.Pi/(float64(n)*math.Sin(2*math.Pi/float64(n))))
	poly := make([][2]float64, n)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		poly[i] = [2]float64{rr * math.Cos(a), rr * math.Sin(a)}
	}
	used := 0
	for _, nb := range neighbors {
		x, y := pl.to(nb[0], nb[1])
		d := math.Hypot(x, y)
		if d < towerPopColocatedKm || d > 2*radiusKm {
			continue
		}
		// p·n ≤ |n|²/2 : kuleye komşudan daha yakın (veya eşit uzak) noktalar
		poly = clipHalfPlane(poly, x, y, d*d/2)
		used++
	}
	ring := make([][]float64, 0, len(poly)+1)
	for _, p := range poly {
		la, lo := pl.from(p[0], p[1])
		ring = append(ring, []float64{lo, la})
	}
	if len(ring) > 0 {
		ring = append(ring, ring[0])
	}
	return ring, used, polyAreaKm2(poly)
}

type towerPopIn struct {
	Lat       float64      `json:"lat"`
	Lon       float64      `json:"lon"`
	RadiusKm  float64      `json:"radiusKm"`
	Neighbors [][2]float64 `json:"neighbors"` // [lat, lon]
}

type popRing struct {
	FromKm     float64 `json:"fromKm"`
	ToKm       float64 `json:"toKm"`
	Population float64 `json:"population"`
	Cumulative float64 `json:"cumulative"`
}

func worldpopPost(ctx context.Context, url string, payload interface{}, out interface{}) error {
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("WorldPop zaman aşımı")
		}
		return errors.New("WorldPop bağlantı hatası")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return fmt.Errorf("WorldPop HTTP %d", resp.StatusCode)
	}
	if json.Unmarshal(body, out) != nil {
		return errors.New("WorldPop yanıtı çözümlenemedi")
	}
	return nil
}

func towerPopulation(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var in towerPopIn
	if json.NewDecoder(r.Body).Decode(&in) != nil || !validLatLon(in.Lat, in.Lon) || math.Abs(in.Lat) > 80 || in.RadiusKm < 0.2 || in.RadiusKm > 15 || len(in.Neighbors) > towerPopMaxNeighbors {
		http.Error(w, "Koordinat, yarıçap (0,2–15 km) veya komşu listesi (en çok 300) geçersiz", 400)
		return
	}
	nbs := make([][2]float64, 0, len(in.Neighbors))
	for _, nb := range in.Neighbors {
		if validLatLon(nb[0], nb[1]) {
			nbs = append(nbs, nb)
		}
	}
	sort.Slice(nbs, func(i, j int) bool {
		if nbs[i][0] != nbs[j][0] {
			return nbs[i][0] < nbs[j][0]
		}
		return nbs[i][1] < nbs[j][1]
	})
	year := worldpopYear()
	radii := append([]float64{}, towerPopRings...)
	found := false
	for _, v := range radii {
		found = found || v == in.RadiusKm
	}
	if !found {
		radii = append(radii, in.RadiusKm)
		sort.Float64s(radii)
	}
	ring, used, cellKm2 := serviceCell(in.Lat, in.Lon, in.RadiusKm, nbs)

	h := sha1.New()
	fmt.Fprintf(h, "%.5f,%.5f,%.2f,%d", in.Lat, in.Lon, in.RadiusKm, year)
	for _, nb := range nbs {
		fmt.Fprintf(h, ";%.5f,%.5f", nb[0], nb[1])
	}
	key := "towerpop_" + hex.EncodeToString(h.Sum(nil))
	cache.Lock()
	old, ok := cache.m[key]
	cache.Unlock()
	if ok && time.Since(old.at) < 30*24*time.Hour {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(old.data)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var (
		wg    sync.WaitGroup
		rings []popRing
		cell  struct {
			TotalPopulation, AreaKm2, PopulationDensity float64
			DataSource                                  string
		}
		errC, errP   error
		catchPayload = map[string]interface{}{"points": []map[string]float64{{"lat": in.Lat, "lon": in.Lon}}, "radii_km": radii, "year": year}
		cellPayload  = map[string]interface{}{"geojson": map[string]interface{}{"type": "Polygon", "coordinates": [][][]float64{ring}}, "year": year}
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		var raw struct {
			Points []struct {
				Rings []struct {
					FromKm     float64 `json:"from_km"`
					ToKm       float64 `json:"to_km"`
					Population float64 `json:"population"`
					Cumulative float64 `json:"cumulative"`
				} `json:"rings"`
			} `json:"points"`
		}
		if errC = worldpopPost(ctx, worldpopCatchmentURL, catchPayload, &raw); errC == nil {
			if len(raw.Points) != 1 || len(raw.Points[0].Rings) == 0 {
				errC = errors.New("WorldPop halka yanıtı boş")
				return
			}
			for _, rg := range raw.Points[0].Rings {
				rings = append(rings, popRing{rg.FromKm, rg.ToKm, rg.Population, rg.Cumulative})
			}
		}
	}()
	go func() {
		defer wg.Done()
		var raw struct {
			TotalPopulation   *float64 `json:"total_population"`
			AreaKm2           float64  `json:"area_km2"`
			PopulationDensity float64  `json:"population_density"`
			DataSource        string   `json:"data_source"`
		}
		if errP = worldpopPost(ctx, worldpopURL, cellPayload, &raw); errP == nil {
			if raw.TotalPopulation == nil {
				errP = errors.New("WorldPop bu alan için veri döndürmedi")
				return
			}
			cell.TotalPopulation, cell.AreaKm2, cell.PopulationDensity, cell.DataSource = *raw.TotalPopulation, raw.AreaKm2, raw.PopulationDensity, raw.DataSource
		}
	}()
	wg.Wait()
	if errC != nil && errP != nil {
		http.Error(w, "Nüfus alınamadı: "+errC.Error(), 502)
		return
	}
	at := time.Now()
	out := map[string]interface{}{"lat": in.Lat, "lon": in.Lon, "radiusKm": in.RadiusKm, "dataYear": year, "fetched": at.UTC().Format(time.RFC3339),
		"dataSource": "WorldPop Global2 R2025A, 100 m (" + strconv.Itoa(year) + " projeksiyonu)",
		"notice": "WorldPop 100 m modellenmiş yerleşik (gece) nüfus tahminidir; bağlı telefon/abone sayısı, anlık kalabalık veya kapsama alanı DEĞİLDİR. " +
			"“En yakın kule bölgesi” yalnız haritada yüklü kulelere göre hesaplanır; kaydı olmayan kuleler, işletmeci ayrımı, anten yönü, yükseklik ve arazi hesaba katılmaz."}
	if cell.DataSource != "" {
		out["dataSource"] = cell.DataSource + " (" + strconv.Itoa(year) + ")"
	}
	warn := []string{}
	if errC == nil {
		total := 0.0
		for _, rg := range rings {
			if rg.ToKm <= in.RadiusKm+1e-9 {
				total = rg.Cumulative
			}
		}
		out["rings"], out["circlePopulation"] = rings, total
		if last := rings[len(rings)-1]; last.Cumulative == 0 {
			warn = append(warn, "10 km içinde yerleşik nüfus yok: nokta denizde, yerleşimsiz alanda veya veri dışında olabilir.")
		}
	} else {
		warn = append(warn, "Halka nüfusu alınamadı: "+errC.Error())
	}
	if errP == nil {
		out["service"] = map[string]interface{}{"population": cell.TotalPopulation, "areaKm2": cell.AreaKm2, "density": cell.PopulationDensity,
			"planeAreaKm2": math.Round(cellKm2*1000) / 1000, "neighborsUsed": used, "neighborsSent": len(nbs), "ring": ring}
	} else {
		warn = append(warn, "En yakın kule bölgesi nüfusu alınamadı: "+errP.Error())
	}
	out["warnings"] = warn
	body, _ := json.Marshal(out)
	if errC == nil && errP == nil {
		cache.Lock()
		cache.m[key] = entry{at: at, data: body, status: 200}
		cache.Unlock()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}
