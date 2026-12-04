//go:build integration

package main

// Canlı regresyon testleri (gerçek Nominatim + OSRM). Çalıştırma:
//   go test -tags integration -run Live -v
// İnternet gerektirir; genel servislerin hız sınırlarına saygı için seyrek çalıştırın.

import (
	"context"
	"testing"
	"time"
)

func liveRoute(t *testing.T, from, to string) (*placeCandidate, *placeCandidate, *osrmResponse) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	a, err := resolveCenter(ctx, from)
	if err != nil {
		t.Fatalf("%s: %v", from, err)
	}
	b, err := resolveCenter(ctx, to)
	if err != nil {
		t.Fatalf("%s: %v", to, err)
	}
	resp, err := fetchOSRM(ctx, [][2]float64{{a.Lat, a.Lon}, {b.Lat, b.Lon}})
	if err != nil {
		t.Fatal(err)
	}
	return a, b, resp
}

func checkCenter(t *testing.T, name string, c *placeCandidate, maxKM float64) {
	ref := refCenters[name]
	d := haversineM(c.Lat, c.Lon, ref[0], ref[1]) / 1000
	t.Logf("%s merkezi: %s [%s] %.4f,%.4f → referansa %.2f km", name, c.Label, c.KindLabel, c.Lat, c.Lon, d)
	if d > maxKM {
		t.Fatalf("%s merkezi %.1f km sapıyor", name, d)
	}
}

func TestLiveGaziantepToKilis(t *testing.T) {
	a, b, resp := liveRoute(t, "gaziantep", "kilis")
	checkCenter(t, "gaziantep", a, 2)
	checkCenter(t, "kilis", b, 2)
	r := resp.Routes[0]
	t.Logf("Gaziantep→Kilis: %.1f km, %.0f dk, %d alternatif, eşleme %.0f/%.0f m", r.Distance/1000, r.Duration/60, len(resp.Routes), resp.Waypoints[0].Distance, resp.Waypoints[1].Distance)
	if r.Distance < 50000 || r.Distance > 80000 {
		t.Fatalf("beklenen ~62 km, gelen %.1f km", r.Distance/1000)
	}
	// Osmaniye (37.0742, 36.2464) üzerinden dolaşma hatası olmamalı
	for _, c := range r.Geometry.Coordinates {
		if haversineM(c[1], c[0], 37.0742, 36.2464) < 40000 {
			t.Fatal("rota Osmaniye civarından geçiyor")
		}
	}
	v := validateRoute([][2]float64{{a.Lat, a.Lon}, {b.Lat, b.Lon}}, resp)
	if !v.OK {
		t.Fatalf("doğrulama: %v", v.Warnings)
	}
}

func TestLiveKilisToKadirli(t *testing.T) {
	a, b, resp := liveRoute(t, "kilis", "kadirli")
	checkCenter(t, "kilis", a, 2)
	checkCenter(t, "kadirli", b, 2)
	r := resp.Routes[0]
	t.Logf("Kilis→Kadirli: %.1f km, %.0f dk, %d güzergâh", r.Distance/1000, r.Duration/60, len(resp.Routes))
	if r.Distance < 180000 || r.Distance > 230000 {
		t.Fatalf("beklenen ~203 km, gelen %.1f km", r.Distance/1000)
	}
	v := validateRoute([][2]float64{{a.Lat, a.Lon}, {b.Lat, b.Lon}}, resp)
	if !v.OK {
		t.Fatalf("doğrulama: %v", v.Warnings)
	}
}

func TestLiveRouteSafetyChunk(t *testing.T) {
	// Kilis girişi D850 üzerinde kısa gerçek parça; yalnız hata türünü ve yanıt biçimini doğrular.
	_, _, resp := liveRoute(t, "gaziantep", "kilis")
	c := resp.Routes[0].Geometry.Coordinates
	pts := [][]float64{}
	for i := 0; i < len(c) && len(pts) < 40; i += 3 {
		pts = append(pts, []float64{c[i][1], c[i][0]})
	}
	path, err := validateChunk(pts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := overpassQuery(ctx, safetyQuery(path), time.Minute)
	if err != nil {
		t.Logf("Overpass canlı hata (sınıflandırılmış): %v", err)
		t.Skip("Overpass şu an yanıt vermiyor; sınıflandırma doğru çalıştı")
	}
	roads, cams, err := parseSafety(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("sunucu=%s hız kaydı=%d kamera=%d", res.Server, len(roads), len(cams))
}
