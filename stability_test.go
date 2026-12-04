package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const tleText = `ISS (ZARYA)
1 25544U 98067A   26318.30312735  .00009396  00000-0  17615-3 0  9994
2 25544  51.6324 277.2306 0007380  24.2289 335.9045 15.49368089595028
CSS (TIANHE)
1 48274U 21035A   26318.50000000  .00020000  00000-0  23000-3 0  9991
2 48274  41.4700 100.0000 0005000  90.0000 270.0000 15.60000000300000
`

const turksatTLE = `TURKSAT 5A
1 47306U 21001A   26318.50000000  .00000100  00000-0  00000-0 0  9990
2 47306   0.0300 100.0000 0002000 200.0000 160.0000  1.00270000 20000
`

// celestrakBody: testte CelesTrak yanıt gövdesi (nil → tleText / NAME sorgusuna göre).
var celestrakBody func(q string) string

func fakeTLEServers(t *testing.T, celestrakStatus *int32) (*int32, *int32) {
	t.Helper()
	cn, sn, _ := fakeTLEServers3(t, celestrakStatus)
	return cn, sn
}

func fakeTLEServers3(t *testing.T, celestrakStatus *int32) (*int32, *int32, *int32) {
	t.Helper()
	freshDataDir(t)
	var cn, sn, an int32
	ct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&cn, 1)
		st := int(atomic.LoadInt32(celestrakStatus))
		if st != 200 {
			w.WriteHeader(st)
			return
		}
		q := r.URL.RawQuery
		if celestrakBody != nil {
			_, _ = w.Write([]byte(celestrakBody(q)))
			return
		}
		switch {
		case strings.Contains(q, "NAME=TURKSAT"):
			_, _ = w.Write([]byte(turksatTLE))
		case strings.Contains(q, "NAME=RASAT"):
			// CelesTrak NAME alt dize eşleşmesi: Türk olmayan ELARASAT da döner → süzülmeli
			_, _ = w.Write([]byte(strings.Replace(turksatTLE, "TURKSAT 5A", "ELARASAT MMS-1", 1)))
		case strings.Contains(q, "NAME="):
			_, _ = w.Write([]byte("No GP data found"))
		default:
			_, _ = w.Write([]byte(tleText))
		}
	}))
	sg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sn, 1)
		_, _ = w.Write([]byte(`[{"tle0":"0 ISS (ZARYA)","tle1":"1 25544U 98067A   26318.30312735  .00009396  00000-0  17615-3 0  9994","tle2":"2 25544  51.6324 277.2306 0007380  24.2289 335.9045 15.49368089595028"},{"tle0":"ISS (ZARYA)","tle1":"1 25544U 98067A   26317.30312735  .00009396  00000-0  17615-3 0  9994","tle2":"2 25544  51.6324 277.2306 0007380  24.2289 335.9045 15.49368089595028"},{"tle0":"0 NOAA 19","tle1":"1 33591U 09005A   26318.50000000  .00000100  00000-0  80000-4 0  9990","tle2":"2 33591  99.1000 300.0000 0013000 100.0000 260.0000 14.12500000900000"}]`))
	}))
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&an, 1)
		q := r.URL.Query().Get("search")
		switch {
		case strings.HasPrefix(q, "ISS"):
			// SatNOGS'takinden daha yeni epoch → bu kalmalı
			_, _ = w.Write([]byte(`{"totalItems":1,"member":[{"satelliteId":25544,"name":"ISS (ZARYA)","line1":"1 25544U 98067A   26319.20611933  .00010382  00000+0  19362-3 0  9993","line2":"2 25544  51.6322 272.7605 0007377  27.6155 332.5225 15.49388394595162"}]}`))
		case q == "DRAGON":
			// 2023 epoch'lu, çoktan dönmüş araç → yedekte atılmalı
			_, _ = w.Write([]byte(`{"totalItems":1,"member":[{"satelliteId":57697,"name":"CREW DRAGON 6","line1":"1 57697U 23128A   23263.50000000  .00010000  00000+0  19000-3 0  9990","line2":"2 57697  51.6400 100.0000 0005000  90.0000 270.0000 15.50000000 10000"}]}`))
		case q == "SENTINEL":
			_, _ = w.Write([]byte(`{"totalItems":2,"member":[{"satelliteId":40697,"name":"SENTINEL-2A","line1":"1 40697U 15028A   26319.19358993  .00000011  00000+0  20732-4 0  9999","line2":"2 40697  98.5666  31.8275 0001142  95.0364 265.0950 14.30816464595327"},{"satelliteId":99999,"name":"SENTINEL-2A DEB","line1":"1 99999U 15028C   26319.19358993  .00000011  00000+0  20732-4 0  9999","line2":"2 99999  98.5666  31.8275 0001142  95.0364 265.0950 14.30816464595327"}]}`))
		default:
			_, _ = w.Write([]byte(`{"totalItems":0,"member":[]}`))
		}
	}))
	oc, os_, oa, og, oe := celestrakBase, satnogsTLEURL, tleAPIBase, tleQueryGap, tleFallbackMaxEpochAge
	celestrakBase, satnogsTLEURL, tleAPIBase, tleQueryGap = ct.URL, sg.URL, api.URL+"/", 0
	// Sahte veriler Kasım 2026 epoch'lu: testler ileride de geçsin diye sınır 01.01.2026'ya sabitlenir (2023 kaydı yine atılır).
	tleFallbackMaxEpochAge = time.Since(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	tleMu.Lock()
	tleMem = map[string]*tleFile{}
	tleMu.Unlock()
	t.Cleanup(func() {
		celestrakBase, satnogsTLEURL, tleAPIBase, tleQueryGap, tleFallbackMaxEpochAge = oc, os_, oa, og, oe
		celestrakBody = nil
		ct.Close()
		sg.Close()
		api.Close()
	})
	return &cn, &sn, &an
}

func TestTLEPersistsAcrossRestartAndRespects2h(t *testing.T) {
	st := int32(200)
	cn, _ := fakeTLEServers(t, &st)
	r, err := getTLE(context.Background(), "stations")
	if err != nil || len(r.Sats) != 2 || r.Source != "CelesTrak" || r.Stale {
		t.Fatalf("ilk indirme: %+v %v", r, err)
	}
	tleMu.Lock()
	tleMem = map[string]*tleFile{} // "uygulama yeniden başladı"
	tleMu.Unlock()
	r, err = getTLE(context.Background(), "stations")
	if err != nil || len(r.Sats) != 2 || atomic.LoadInt32(cn) != 1 {
		t.Fatalf("2 saat içinde CelesTrak'a tekrar gidilmemeli (yeniden başlatmada da): çağrı=%d %v", *cn, err)
	}
}

func TestTLE403PausesAndFallsBack(t *testing.T) {
	st := int32(403)
	cn, sn := fakeTLEServers(t, &st)
	// Disk önbelleği yok → 403 → 12 saat duraklatma → SatNOGS + TLE API birleşik yedek
	r, err := getTLE(context.Background(), "stations")
	if err != nil || !r.Partial || len(r.Sats) != 1 || !strings.Contains(r.Note, "403") || r.Blocked == "" {
		t.Fatalf("403 → birleşik yedek (ISS tekilleştirilmiş): %+v %v", r, err)
	}
	if !strings.Contains(r.Sats[0].L1, "26319.2") || !strings.Contains(r.Source, "TLE API") || !strings.Contains(r.Source, "SatNOGS") {
		t.Fatalf("aynı uydu için en yeni epoch tutulmalı, iki kaynak da yazılmalı: %+v", r)
	}
	if !strings.Contains(r.Note, "1 kayıt (atmosfere girmiş") {
		t.Fatalf("2023 epoch'lu CREW DRAGON 6 atılmalı ve notta yazmalı: %s", r.Note)
	}
	// Duraklatma süresince başka grup için de CelesTrak'a gidilmez
	r, err = getTLE(context.Background(), "weather")
	if err != nil || atomic.LoadInt32(cn) != 1 || !strings.Contains(r.Note, "duraklatıldı") || r.Sats[0].Name != "NOAA 19" {
		t.Fatalf("duraklatma tüm gruplara uygulanmalı: çağrı=%d %+v %v", *cn, r, err)
	}
	if atomic.LoadInt32(sn) != 1 {
		t.Fatalf("SatNOGS listesi önbellekten kullanılmalı: %d", *sn)
	}
	// SatNOGS'ta olmayan yer gözlem uyduları TLE API'den gelir; enkaz atılır
	r, err = getTLE(context.Background(), "resource")
	if err != nil || len(r.Sats) != 1 || r.Sats[0].Name != "SENTINEL-2A" {
		t.Fatalf("resource yedeği (Sentinel, DEB hariç): %+v %v", r, err)
	}
	if _, err := getTLE(context.Background(), "gps-ops"); err == nil {
		t.Fatal("hiçbir yedekte olmayan grup açık hata vermeli")
	}
}

func TestTLEFallbackCachedOnDisk(t *testing.T) {
	st := int32(403)
	_, _, an := fakeTLEServers3(t, &st)
	if _, err := getTLE(context.Background(), "resource"); err != nil {
		t.Fatal(err)
	}
	first := atomic.LoadInt32(an)
	tleMu.Lock()
	tleMem = map[string]*tleFile{} // yeniden başlatma
	tleMu.Unlock()
	if _, err := getTLE(context.Background(), "resource"); err != nil || atomic.LoadInt32(an) != first {
		t.Fatalf("TLE API yedeği 6 saat diskten kullanılmalı: %d → %d %v", first, *an, err)
	}
}

func TestTLENotUpdatedKeepsDiskFresh(t *testing.T) {
	st := int32(200)
	cn, sn := fakeTLEServers(t, &st)
	writeTLEFile("stations", &tleFile{Fetched: time.Now().Add(-3 * time.Hour), Source: "CelesTrak", Sats: parseTLEText(tleText)})
	celestrakBody = func(string) string {
		return "GP data has not updated since your last successful download of GROUP=stations at 2026-11-15 10:00:00 UTC."
	}
	r, err := getTLE(context.Background(), "stations")
	if err != nil || r.Stale || r.Partial || len(r.Sats) != 2 || atomic.LoadInt32(sn) != 0 || !strings.Contains(r.Note, "güncel") {
		t.Fatalf("'güncellenmedi' yanıtı disk verisini güncel saymalı: %+v %v", r, err)
	}
	tleMu.Lock()
	tleMem = map[string]*tleFile{}
	tleMu.Unlock()
	if _, err := getTLE(context.Background(), "stations"); err != nil || atomic.LoadInt32(cn) != 1 {
		t.Fatalf("kontrol zamanı diske yazılmalı; 2 saat tekrar sorulmamalı: çağrı=%d %v", *cn, err)
	}
}

func TestTLETurkeyGroupNameQueries(t *testing.T) {
	st := int32(200)
	cn, _ := fakeTLEServers(t, &st)
	r, err := getTLE(context.Background(), "turkey")
	if err != nil || len(r.Sats) != 1 || r.Sats[0].Name != "TURKSAT 5A" || r.Label != "Türk uyduları" {
		t.Fatalf("Türk uyduları: %+v %v", r, err)
	}
	if n := atomic.LoadInt32(cn); n != int32(len(satGroups["turkey"].CTQueries)) {
		t.Fatalf("her ad için bir CelesTrak sorgusu beklenir: %d", n)
	}
}

func TestMergeSatsDedupDebris(t *testing.T) {
	a := parseTLEText(tleText)
	b := parseTLEText("ISS (ZARYA)\n1 25544U 98067A   26320.00000000  .00009396  00000-0  17615-3 0  9994\n2 25544  51.6324 277.2306 0007380  24.2289 335.9045 15.49368089595028\nCZ-2F R/B\n1 48275U 21035B   26318.50000000  .00020000  00000-0  23000-3 0  9991\n2 48275  41.4700 100.0000 0005000  90.0000 270.0000 15.60000000300000\n")
	m := mergeSats(a, b)
	if len(m) != 2 || !strings.Contains(m[0].L1, "26320") {
		t.Fatalf("tekilleştirme/en yeni epoch/R/B: %+v", m)
	}
	if e := tleEpoch(m[0].L1); e < 2026320 || e > 2026321 {
		t.Fatalf("epoch: %v", e)
	}
	// 2026 günü 320,0 = 16 Kasım 00:00 UTC
	if et := tleEpochTime(m[0].L1); !et.Equal(time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("epoch zamanı: %v", et)
	}
}

func TestTLEStaleDiskPreferredOverFallback(t *testing.T) {
	st := int32(200)
	_, sn := fakeTLEServers(t, &st)
	writeTLEFile("gps-ops", &tleFile{Fetched: time.Now().Add(-30 * time.Hour), Source: "CelesTrak", Sats: parseTLEText(tleText)})
	atomic.StoreInt32(&st, 503)
	r, err := getTLE(context.Background(), "gps-ops")
	if err != nil || !r.Stale || r.Partial || r.AgeH < 29 || atomic.LoadInt32(sn) != 0 || !strings.Contains(r.Note, "saat önceki") {
		t.Fatalf("eski disk TLE yedekten önce gelmeli ve yaşı belirtilmeli: %+v %v", r, err)
	}
}

func TestSatsHandlerShapeAndValidation(t *testing.T) {
	st := int32(200)
	fakeTLEServers(t, &st)
	rec := getRec(sats, "/api/satellites?group=stations")
	var out tleResult
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || len(out.Sats) != 2 || out.Sats[0].ID != "25544" || out.Group != "stations" {
		t.Fatalf("yanıt: %s", rec.Body.String())
	}
	if getRec(sats, "/api/satellites?group=../../x").Code != 400 {
		t.Fatal("geçersiz grup")
	}
}

func TestTowersByRelationArea(t *testing.T) {
	var q string
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q = r.Form.Get("data")
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":9,"lat":36.7,"lon":37.1,"tags":{"man_made":"mast","tower:type":"communication"}},{"type":"node","id":10,"lat":36.71,"lon":37.11,"tags":{"man_made":"tower","tower:type":"minaret"}}]}`))
	})
	rec := getRec(towers, "/api/towers?rel=223140")
	if rec.Code != 200 || !strings.Contains(q, "area(id:3600223140)") || !strings.Contains(rec.Body.String(), `"scope":"relation/223140"`) || !strings.Contains(rec.Body.String(), `"excluded":1`) {
		t.Fatalf("şehir sınırı sorgusu: %d %s · %s", rec.Code, q, rec.Body.String())
	}
	for _, bad := range []string{"0", "-5", "abc", "1;out"} {
		if getRec(towers, "/api/towers?rel="+bad).Code != 400 {
			t.Errorf("reddedilmeli: %s", bad)
		}
	}
}

func TestBoundaryEndpoint(t *testing.T) {
	resetCache()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("osm_ids") != "R223140" || r.URL.Query().Get("polygon_geojson") != "1" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`[{"name":"Kilis","display_name":"Kilis, Türkiye","addresstype":"province","boundingbox":["36.5","37.0","36.7","37.5"],"geojson":{"type":"Polygon","coordinates":[[[36.7,36.5],[37.5,36.5],[37.5,37.0],[36.7,37.0],[36.7,36.5]]]}}]`))
	}))
	defer srv.Close()
	old, oi := nominatimBase, nominatimInterval
	nominatimBase, nominatimInterval = srv.URL, time.Millisecond
	defer func() { nominatimBase, nominatimInterval = old, oi }()
	rec := getRec(boundary, "/api/boundary?rel=223140")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"type":"Polygon"`) || !strings.Contains(rec.Body.String(), "Kilis") {
		t.Fatalf("sınır: %d %s", rec.Code, rec.Body.String())
	}
	if getRec(boundary, "/api/boundary?rel=x").Code != 400 {
		t.Fatal("geçersiz kimlik")
	}
}

func TestSingleInstanceDetection(t *testing.T) {
	freshDataDir(t)
	if _, ok := runningInstance(); ok {
		t.Fatal("kayıt yokken örnek bulunmamalı")
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	srv := &http.Server{Handler: localGuard(newMux(), port)}
	go srv.Serve(ln)
	defer srv.Close()
	writeInstance(port)
	if u, ok := runningInstance(); !ok || !strings.HasSuffix(u, ":"+port) {
		t.Fatalf("çalışan örnek bulunmalı: %v %s", ok, u)
	}
	// Başka bir uygulama aynı portta olsa (app imzası yok) yönlendirilmemeli
	srv.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"status":"ok"}`)) }))
	defer other.Close()
	_, p2, _ := net.SplitHostPort(strings.TrimPrefix(other.URL, "http://"))
	writeInstance(p2)
	if _, ok := runningInstance(); ok {
		t.Fatal("başka uygulama Atlas sanılmamalı")
	}
	removeInstance()
	if _, err := os.Stat(instancePath()); !os.IsNotExist(err) {
		t.Fatal("kendi kaydı silinmeli")
	}
}

func TestCacheJanitorLimitsMemory(t *testing.T) {
	resetCache()
	old := cacheMaxBytes
	cacheMaxBytes = 1000
	defer func() { cacheMaxBytes = old }()
	cache.Lock()
	cache.m["eski"] = entry{at: time.Now().Add(-50 * time.Hour), data: []byte("x")}
	for i := 0; i < 10; i++ {
		cache.m[string(rune('a'+i))] = entry{at: time.Now().Add(time.Duration(i) * time.Second), data: make([]byte, 200)}
	}
	cache.Unlock()
	n := cacheJanitorOnce()
	cache.Lock()
	total := 0
	_, hasOld := cache.m["eski"]
	_, hasNewest := cache.m["j"]
	for _, v := range cache.m {
		total += len(v.data)
	}
	cache.Unlock()
	if hasOld || !hasNewest || total > 800 || n < 2 {
		t.Fatalf("temizlik: silinen %d, toplam %d, eski=%v, en yeni=%v", n, total, hasOld, hasNewest)
	}
}

func TestRecoverMiddlewareKeepsServing(t *testing.T) {
	h := recoverMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			panic("deneme")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/boom", nil))
	if rec.Code != 500 {
		t.Fatalf("panik 500'e dönüşmeli: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/ok", nil))
	if rec.Body.String() != "ok" {
		t.Fatal("sunucu çalışmaya devam etmeli")
	}
}

func TestDiagEndpoint(t *testing.T) {
	freshDataDir(t)
	rec := getRec(diagHandler, "/api/diag")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"version":"`+appVersion+`"`) || !strings.Contains(rec.Body.String(), "memCache") {
		t.Fatalf("diag: %s", rec.Body.String())
	}
}
