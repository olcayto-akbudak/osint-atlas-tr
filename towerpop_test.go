package main

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServiceCellGeometry(t *testing.T) {
	lat, lon := 36.7166, 37.1146
	pl := newPlane(lat, lon)
	// Komşu yok: alan tam daire alanı (köşe yarıçapı düzeltmesi sayesinde).
	_, used, a := serviceCell(lat, lon, 3, nil)
	if used != 0 || math.Abs(a-math.Pi*9)/(math.Pi*9) > 1e-9 {
		t.Fatalf("daire alanı %.4f (beklenen %.4f), komşu %d", a, math.Pi*9, used)
	}
	// 2 km doğuda komşu: hücre x ≤ 1 km doğrusuyla kesilir → daire − kesit.
	east := func(km float64) [2]float64 { la, lo := pl.from(km, 0); return [2]float64{la, lo} }
	ring, used, a := serviceCell(lat, lon, 3, [][2]float64{east(2), east(0.02), east(7)})
	want := math.Pi*9 - (9*math.Acos(1.0/3) - math.Sqrt(8))
	if used != 1 {
		t.Fatalf("kullanılan komşu %d, beklenen 1 (20 m aynı site, 7 km > 2R dışarıda)", used)
	}
	if math.Abs(a-want)/want > 0.003 {
		t.Fatalf("Voronoi alanı %.3f, beklenen %.3f", a, want)
	}
	if len(ring) < 4 || ring[0][0] != ring[len(ring)-1][0] || ring[0][1] != ring[len(ring)-1][1] {
		t.Fatalf("halka kapalı değil: %v", ring[:2])
	}
	for _, p := range ring {
		if x, _ := pl.to(p[1], p[0]); x > 1+1e-6 {
			t.Fatalf("hücre komşu tarafına taşmış: x=%.4f", x)
		}
	}
	// Dört yanda 2 km'de komşu: 2×2 km kare (alan 4 km²).
	nb := [][2]float64{east(2), east(-2)}
	for _, y := range []float64{2, -2} {
		la, lo := pl.from(0, y)
		nb = append(nb, [2]float64{la, lo})
	}
	if _, used, a := serviceCell(lat, lon, 3, nb); used != 4 || math.Abs(a-4) > 1e-6 {
		t.Fatalf("kare hücre: alan %.4f komşu %d", a, used)
	}
}

func fakeWorldPop(t *testing.T, catchStatus, popStatus int) (catchBody, popBody *map[string]interface{}) {
	t.Helper()
	cb, pb := map[string]interface{}{}, map[string]interface{}{}
	cs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &cb)
		w.WriteHeader(catchStatus)
		_, _ = w.Write([]byte(`{"data_year":2026,"points":[{"id":"0","lon":37.1146,"lat":36.7166,"rings":[` +
			`{"from_km":0,"to_km":0.5,"population":13029.07,"cumulative":13029.07},{"from_km":0.5,"to_km":1.0,"population":31820.58,"cumulative":44849.65},` +
			`{"from_km":1.0,"to_km":2.0,"population":40000,"cumulative":84849.65},{"from_km":2.0,"to_km":3.0,"population":20662.04,"cumulative":105511.69},` +
			`{"from_km":3.0,"to_km":5.0,"population":3906.52,"cumulative":109418.21},{"from_km":5.0,"to_km":10.0,"population":9000,"cumulative":118418.21}]}]}`))
	}))
	ps := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &pb)
		w.WriteHeader(popStatus)
		_, _ = w.Write([]byte(`{"total_population":61234.5,"area_km2":20.02,"population_density":3058.7,"data_year":2026,"data_source":"WorldPop Global2 R2025A, 100 m"}`))
	}))
	t.Cleanup(cs.Close)
	t.Cleanup(ps.Close)
	oc, op := worldpopCatchmentURL, worldpopURL
	worldpopCatchmentURL, worldpopURL = cs.URL, ps.URL
	t.Cleanup(func() { worldpopCatchmentURL, worldpopURL = oc, op })
	cache.Lock()
	for k := range cache.m {
		if strings.HasPrefix(k, "towerpop_") {
			delete(cache.m, k)
		}
	}
	cache.Unlock()
	return &cb, &pb
}

func TestTowerPopulationEndpoint(t *testing.T) {
	cb, pb := fakeWorldPop(t, 200, 200)
	pl := newPlane(36.7166, 37.1146)
	la, lo := pl.from(2, 0)
	rec := postJSON(towerPopulation, "/api/tower-population", map[string]interface{}{"lat": 36.7166, "lon": 37.1146, "radiusKm": 3, "neighbors": [][]float64{{la, lo}}})
	if rec.Code != 200 {
		t.Fatalf("kod %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Rings            []popRing
		CirclePopulation float64
		DataYear         int
		Warnings         []string
		Service          struct {
			Population    float64
			NeighborsUsed int
			Ring          [][]float64
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rings) != 6 || out.CirclePopulation != 105511.69 || out.Service.Population != 61234.5 || out.Service.NeighborsUsed != 1 || len(out.Warnings) != 0 {
		t.Fatalf("yanıt: %+v", out)
	}
	if out.DataYear != worldpopYear() || (*cb)["year"].(float64) != float64(worldpopYear()) {
		t.Fatalf("yıl: %d / istek %v", out.DataYear, (*cb)["year"])
	}
	radii := (*cb)["radii_km"].([]interface{})
	if len(radii) != 6 || radii[3].(float64) != 3 {
		t.Fatalf("halka yarıçapları: %v", radii)
	}
	geo := (*pb)["geojson"].(map[string]interface{})
	if geo["type"] != "Polygon" {
		t.Fatalf("çokgen: %v", geo["type"])
	}
	// Seçilen yarıçap standart halkalarda yoksa eklenir.
	cb2, _ := fakeWorldPop(t, 200, 200)
	if rec := postJSON(towerPopulation, "/api/tower-population", map[string]interface{}{"lat": 36.7166, "lon": 37.1146, "radiusKm": 4}); rec.Code != 200 {
		t.Fatalf("4 km: %d", rec.Code)
	}
	if r := (*cb2)["radii_km"].([]interface{}); len(r) != 7 || r[4].(float64) != 4 {
		t.Fatalf("4 km eklenmedi: %v", r)
	}
}

func TestTowerPopulationPartialAndErrors(t *testing.T) {
	fakeWorldPop(t, 200, 503)
	rec := postJSON(towerPopulation, "/api/tower-population", map[string]interface{}{"lat": 36.7166, "lon": 37.1146, "radiusKm": 3})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "En yakın kule bölgesi nüfusu alınamadı") || !strings.Contains(rec.Body.String(), `"circlePopulation":105511.69`) {
		t.Fatalf("kısmi yanıt: %d %s", rec.Code, rec.Body.String())
	}
	fakeWorldPop(t, 500, 500)
	if rec := postJSON(towerPopulation, "/api/tower-population", map[string]interface{}{"lat": 36.7166, "lon": 37.1146, "radiusKm": 3}); rec.Code != 502 {
		t.Fatalf("iki kaynak da hatalıyken %d", rec.Code)
	}
	many := make([][]float64, 301)
	for i := range many {
		many[i] = []float64{36.7, 37.1}
	}
	for _, body := range []map[string]interface{}{
		{"lat": 36.7, "lon": 37.1, "radiusKm": 50},
		{"lat": 95, "lon": 37.1, "radiusKm": 3},
		{"lat": 36.7, "lon": 37.1, "radiusKm": 3, "neighbors": many},
	} {
		if rec := postJSON(towerPopulation, "/api/tower-population", body); rec.Code != 400 {
			t.Fatalf("geçersiz girdi %v → %d", body["radiusKm"], rec.Code)
		}
	}
}
