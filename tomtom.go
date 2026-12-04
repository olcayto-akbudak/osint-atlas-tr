package main

// v6.1: TomTom canlı trafik — anahtar yalnız bu sunucuda (DPAPI), tarayıcıya hiç gitmez.
//  /api/traffic-tile/{z}/{x}/{y}.png : Traffic Flow raster karosu (vekil + 2 dk önbellek)
//  /api/traffic-incidents?bbox       : Traffic Incident Details v5 (kaza, kapanış, yol çalışması, sıkışıklık)
//  /api/traffic-eta (POST)           : Routing API, traffic=true — canlı trafikli varış süresi ve gecikme
// Her karo / istek TomTom kotanızdan düşer; kota sayısı burada iddia edilmez.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var tileMu sync.Mutex
var tileCache = map[string]entry{}

func tomtomKey() (string, error) {
	k, err := loadTrafficKey()
	if err != nil || len(k) < 8 {
		return "", fmt.Errorf("TomTom anahtarı kayıtlı değil (“Yol trafiği” kartından güvenli kaydedin)")
	}
	return k, nil
}

func tomtomErr(status int) string {
	switch status {
	case 401, 403:
		return fmt.Sprintf("TomTom yetki hatası (HTTP %d): anahtar geçersiz veya bu API ürünü anahtarınızda etkin değil", status)
	case 429:
		return "TomTom kota/hız sınırı (HTTP 429)"
	case 400:
		return "TomTom isteği reddetti (HTTP 400)"
	}
	return fmt.Sprintf("TomTom HTTP %d", status)
}

func tomtomGet(ctx context.Context, u string, limit int64) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("TomTom'a bağlanılamadı veya zaman aşımı") // URL (anahtar) hata metnine konmaz
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	return b, resp.StatusCode, nil
}

var tileStyles = map[string]bool{"relative0": true, "relative0-dark": true, "absolute": true, "relative": true, "reduced-sensitivity": true}

func trafficTile(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/traffic-tile/"), ".png"), "/")
	if len(parts) != 3 {
		http.Error(w, "Karo adresi geçersiz", 400)
		return
	}
	z, e1 := strconv.Atoi(parts[0])
	x, e2 := strconv.Atoi(parts[1])
	y, e3 := strconv.Atoi(parts[2])
	if e1 != nil || e2 != nil || e3 != nil || z < 6 || z > 18 || x < 0 || y < 0 || x >= 1<<uint(z) || y >= 1<<uint(z) {
		http.Error(w, "Karo adresi geçersiz (yakınlaştırma 6–18)", 400)
		return
	}
	style := r.URL.Query().Get("style")
	if !tileStyles[style] {
		style = "relative0"
	}
	key := fmt.Sprintf("%s/%d/%d/%d", style, z, x, y)
	tileMu.Lock()
	if c, ok := tileCache[key]; ok && time.Since(c.at) < 2*time.Minute {
		tileMu.Unlock()
		writeTile(w, c)
		return
	}
	tileMu.Unlock()
	k, err := tomtomKey()
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	u := fmt.Sprintf("%s/traffic/map/4/tile/flow/%s/%d/%d/%d.png?tileSize=256&key=%s", tomtomBase, style, z, x, y, url.QueryEscape(k))
	b, st, err := tomtomGet(r.Context(), u, 2<<20)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	if st != 200 {
		http.Error(w, tomtomErr(st), 502)
		return
	}
	c := entry{at: time.Now(), data: b, status: 200}
	tileMu.Lock()
	if len(tileCache) > 1500 { // bellek sınırı: eskileri at
		for kk, v := range tileCache {
			if time.Since(v.at) > 2*time.Minute {
				delete(tileCache, kk)
			}
		}
		if len(tileCache) > 1500 {
			tileCache = map[string]entry{}
		}
	}
	tileCache[key] = c
	tileMu.Unlock()
	writeTile(w, c)
}

func writeTile(w http.ResponseWriter, c entry) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Header().Set("X-Data-Fetched", c.at.UTC().Format(time.RFC3339))
	_, _ = w.Write(c.data)
}

var incidentCategory = map[int]string{0: "Bilinmeyen", 1: "Kaza", 2: "Sis", 3: "Tehlikeli koşul", 4: "Yağmur", 5: "Buzlanma", 6: "Sıkışıklık", 7: "Şerit kapalı", 8: "Yol kapalı", 9: "Yol çalışması", 10: "Rüzgâr", 11: "Su baskını", 14: "Arızalı araç"}
var delayMagnitude = map[int]string{0: "bilinmiyor", 1: "hafif", 2: "orta", 3: "büyük", 4: "belirsiz (kapanış vb.)"}

type trafficIncident struct {
	ID        string      `json:"id"`
	Category  int         `json:"category"`
	Label     string      `json:"label"`
	Magnitude string      `json:"magnitude"`
	Desc      string      `json:"description"`
	From      string      `json:"from"`
	To        string      `json:"to"`
	Roads     []string    `json:"roads"`
	DelayS    int         `json:"delaySec"`
	LengthM   float64     `json:"lengthM"`
	Start     string      `json:"start"`
	End       string      `json:"end"`
	Line      [][]float64 `json:"line"` // [lat,lon]
	Lat       float64     `json:"lat"`
	Lon       float64     `json:"lon"`
}

func parseIncidents(b []byte) ([]trafficIncident, error) {
	var d struct {
		Incidents []struct {
			Type     string `json:"type"`
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
			Properties struct {
				ID           string   `json:"id"`
				IconCategory int      `json:"iconCategory"`
				Magnitude    int      `json:"magnitudeOfDelay"`
				StartTime    string   `json:"startTime"`
				EndTime      string   `json:"endTime"`
				From         string   `json:"from"`
				To           string   `json:"to"`
				Length       float64  `json:"length"`
				Delay        int      `json:"delay"`
				RoadNumbers  []string `json:"roadNumbers"`
				Events       []struct {
					Description string `json:"description"`
				} `json:"events"`
			} `json:"properties"`
		} `json:"incidents"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	out := []trafficIncident{}
	for _, in := range d.Incidents {
		p := in.Properties
		ti := trafficIncident{ID: p.ID, Category: p.IconCategory, Label: incidentCategory[p.IconCategory], Magnitude: delayMagnitude[p.Magnitude], From: p.From, To: p.To,
			Roads: p.RoadNumbers, DelayS: p.Delay, LengthM: p.Length, Start: p.StartTime, End: p.EndTime, Line: [][]float64{}}
		if ti.Label == "" {
			ti.Label = "Trafik olayı"
		}
		if ti.Roads == nil {
			ti.Roads = []string{}
		}
		descs := []string{}
		for _, e := range p.Events {
			if e.Description != "" {
				descs = append(descs, e.Description)
			}
		}
		ti.Desc = strings.Join(descs, "; ")
		switch in.Geometry.Type {
		case "Point":
			var c []float64
			if json.Unmarshal(in.Geometry.Coordinates, &c) == nil && len(c) >= 2 {
				ti.Line = append(ti.Line, []float64{c[1], c[0]})
			}
		case "LineString":
			var cs [][]float64
			if json.Unmarshal(in.Geometry.Coordinates, &cs) == nil {
				for _, c := range cs {
					if len(c) >= 2 && validLatLon(c[1], c[0]) {
						ti.Line = append(ti.Line, []float64{c[1], c[0]})
					}
				}
			}
		}
		if len(ti.Line) == 0 {
			continue
		}
		mid := ti.Line[len(ti.Line)/2]
		ti.Lat, ti.Lon = mid[0], mid[1]
		out = append(out, ti)
	}
	return out, nil
}

func trafficIncidents(w http.ResponseWriter, r *http.Request) {
	s, wst, n, e, err := bboxParam(r, 2.0)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	// TomTom sınırı: bbox alanı ≤ 10.000 km²
	area := (n - s) * 111.32 * (e - wst) * 111.32 * math.Cos((s+n)/2*math.Pi/180)
	if area > 10000 {
		http.Error(w, fmt.Sprintf("Alan %.0f km²; TomTom olay sorgusu en fazla 10.000 km² kabul eder (istemci rotayı parçalara böler)", area), 400)
		return
	}
	k, err := tomtomKey()
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	bb := fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", wst, s, e, n)
	cacheKey := "tt_inc_" + bb
	cache.Lock()
	old, ok := cache.m[cacheKey]
	cache.Unlock()
	var body []byte
	at := time.Now()
	if ok && time.Since(old.at) < 2*time.Minute {
		body, at = old.data, old.at
	} else {
		fields := "{incidents{type,geometry{type,coordinates},properties{id,iconCategory,magnitudeOfDelay,events{description},startTime,endTime,from,to,length,delay,roadNumbers}}}"
		u := fmt.Sprintf("%s/traffic/services/5/incidentDetails?bbox=%s&fields=%s&language=tr-TR&timeValidityFilter=present&key=%s", tomtomBase, bb, url.QueryEscape(fields), url.QueryEscape(k))
		b, st, err := tomtomGet(r.Context(), u, 8<<20)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		if st != 200 {
			http.Error(w, tomtomErr(st), 502)
			return
		}
		body = b
		cache.Lock()
		cache.m[cacheKey] = entry{at: at, data: b, status: 200}
		cache.Unlock()
	}
	inc, err := parseIncidents(body)
	if err != nil {
		http.Error(w, "TomTom olay yanıtı çözümlenemedi", 502)
		return
	}
	writeJSON(w, map[string]interface{}{"incidents": inc, "fetched": at.UTC().Format(time.RFC3339), "source": "TomTom Traffic Incident Details v5",
		"notice": "TomTom'un o anki olay kaydıdır; resmî kapanış duyurusu veya polis bilgisi değildir. Bazı olaylar gecikmeli eklenir/kaldırılır."})
}

// trafficETA: TomTom'un canlı trafikli rotası (OSRM'den farklı olabilir) için süre ve gecikme.
func trafficETA(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in struct {
		Points [][]float64 `json:"points"` // [[lat,lon], ...] başlangıç, (ara duraklar), varış
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Points) < 2 || len(in.Points) > 5 {
		http.Error(w, "2–5 nokta gerekli", 400)
		return
	}
	locs := []string{}
	for _, p := range in.Points {
		if len(p) != 2 || !validLatLon(p[0], p[1]) {
			http.Error(w, "Koordinat geçersiz", 400)
			return
		}
		locs = append(locs, fmt.Sprintf("%.6f,%.6f", p[0], p[1]))
	}
	k, err := tomtomKey()
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	u := fmt.Sprintf("%s/routing/1/calculateRoute/%s/json?traffic=true&travelMode=car&routeType=fastest&computeTravelTimeFor=all&routeRepresentation=summaryOnly&key=%s", tomtomBase, url.PathEscape(strings.Join(locs, ":")), url.QueryEscape(k))
	b, st, err := tomtomGet(r.Context(), u, 2<<20)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	if st != 200 {
		http.Error(w, tomtomErr(st), 502)
		return
	}
	var d struct {
		Routes []struct {
			Summary struct {
				LengthInMeters             float64 `json:"lengthInMeters"`
				TravelTimeInSeconds        float64 `json:"travelTimeInSeconds"`
				TrafficDelayInSeconds      float64 `json:"trafficDelayInSeconds"`
				NoTrafficTravelTimeInSec   float64 `json:"noTrafficTravelTimeInSeconds"`
				HistoricTrafficTravelTime  float64 `json:"historicTrafficTravelTimeInSeconds"`
				LiveTrafficIncidentsTravel float64 `json:"liveTrafficIncidentsTravelTimeInSeconds"`
				ArrivalTime                string  `json:"arrivalTime"`
			} `json:"summary"`
		} `json:"routes"`
	}
	if json.Unmarshal(b, &d) != nil || len(d.Routes) == 0 {
		http.Error(w, "TomTom rota yanıtı çözümlenemedi", 502)
		return
	}
	s := d.Routes[0].Summary
	writeJSON(w, map[string]interface{}{"lengthKm": math.Round(s.LengthInMeters/100) / 10, "liveMin": math.Round(s.TravelTimeInSeconds / 60), "delayMin": math.Round(s.TrafficDelayInSeconds / 60),
		"noTrafficMin": math.Round(s.NoTrafficTravelTimeInSec / 60), "historicMin": math.Round(s.HistoricTrafficTravelTime / 60), "arrival": s.ArrivalTime,
		"fetched": time.Now().UTC().Format(time.RFC3339), "source": "TomTom Routing API (traffic=true)",
		"notice": "TomTom bu noktalar arasında kendi en hızlı rotasını hesaplar; OSRM'in çizdiği rotayla birebir aynı olmayabilir. Mesafe farkı büyükse rotalar farklıdır."})
}
