package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestJsonv2CategoryField(t *testing.T) {
	// v5.9 hatası: arayüz p.class arıyordu; jsonv2 "category" döndürür.
	var p nominatimPlace
	_ = json.Unmarshal([]byte(`{"lat":"37.06","lon":"37.38","category":"place","type":"city","osm_type":"node","name":"Gaziantep"}`), &p)
	c, ok := classifyPlace(p, 0)
	if !ok || c.Kind != "settlement" || c.CenterQuality != "verified" {
		t.Fatalf("place/city node merkez sayılmalı: %+v", c)
	}
}

func TestCenterSelectionRegression(t *testing.T) {
	resetCache()
	freshDataDir(t)
	fakeNominatim(t)
	for _, tc := range []struct {
		q        string
		maxErrKM float64
	}{{"kilis", 1.5}, {"kadirli", 1.0}, {"gaziantep", 1.0}} {
		res, err := locateCandidates(context.Background(), tc.q, true, true)
		if err != nil {
			t.Fatal(err)
		}
		best, ok := bestCenter(res)
		if !ok {
			t.Fatalf("%s: merkez bulunamadı", tc.q)
		}
		ref := refCenters[tc.q]
		if d := haversineM(best.Lat, best.Lon, ref[0], ref[1]) / 1000; d > tc.maxErrKM {
			t.Fatalf("%s: seçilen merkez %.1f km uzakta (%s)", tc.q, d, best.DisplayName)
		}
		// İdari alanlar listeden ATILMAMALI ama "merkez değil" olarak işaretlenmeli.
		foundAdmin := false
		for _, c := range res.Candidates {
			if c.Kind == "admin_area" {
				foundAdmin = true
				if c.CenterQuality != "not_center" || c.Note == "" {
					t.Fatalf("%s: idari alan açıkça merkez değil olarak işaretlenmeli: %+v", tc.q, c)
				}
			}
		}
		if !foundAdmin {
			t.Fatalf("%s: idari kayıt listeden kaybolmamalı", tc.q)
		}
		if res.Candidates[0].CenterQuality == "not_center" {
			t.Fatalf("%s: ilk aday idari alan olmamalı", tc.q)
		}
	}
}

func TestKadirliCountyCentroidIsFarFromTown(t *testing.T) {
	// İlçe sınırının geometrik merkezi ilçe merkezine ~11 km uzak: bu yüzden merkez olarak kullanılmamalı.
	d := haversineM(37.4618, 36.1694, refCenters["kadirli"][0], refCenters["kadirli"][1]) / 1000
	if d < 8 {
		t.Fatalf("beklenen sapma ~11 km, ölçülen %.1f", d)
	}
}

func TestNonCenterModeKeepsNominatimOrderAndNeighbourhood(t *testing.T) {
	resetCache()
	fakeNominatim(t)
	res, err := locateCandidates(context.Background(), "Yeni Mahalle, Kadirli", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Kind != "neighbourhood" {
		t.Fatalf("mahalle sonucu listede görünmeli: %+v", res.Candidates)
	}
}

func TestAdminCentreResolution(t *testing.T) {
	resetCache()
	freshDataDir(t)
	fakeNominatim(t)
	ov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":42,"lat":38.42,"lon":35.48,"tags":{"name":"Örnekşehir","place":"city"}}]}`))
	}))
	defer ov.Close()
	old := overpassServers
	overpassServers = []string{ov.URL}
	defer func() { overpassServers = old }()
	res, err := locateCandidates(context.Background(), "ornekil", true, true)
	if err != nil {
		t.Fatal(err)
	}
	best, ok := bestCenter(res)
	if !ok || best.Kind != "admin_centre" || best.Lat != 38.42 {
		t.Fatalf("admin_centre çözülmeli: %+v", res.Candidates)
	}
	if len(res.Candidates) != 2 {
		t.Fatalf("idari alan da listede kalmalı: %d", len(res.Candidates))
	}
}

func TestNoCenterNotice(t *testing.T) {
	resetCache()
	freshDataDir(t)
	fakeNominatim(t)
	old, oldT := overpassServers, overpassAttemptTimeout
	ov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer ov.Close()
	overpassServers, overpassAttemptTimeout = []string{ov.URL}, 2*time.Second
	defer func() { overpassServers, overpassAttemptTimeout = old, oldT }()
	res, err := locateCandidates(context.Background(), "ornekil", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Notice == "" {
		t.Fatal("merkez bulunamazsa açık uyarı verilmeli")
	}
	if _, ok := bestCenter(res); ok {
		t.Fatal("idari alan merkez olarak döndürülmemeli")
	}
}
