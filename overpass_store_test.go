package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMain: hiçbir test kullanıcının gerçek %AppData%\OSINT-Atlas-TR klasörüne (kayıtlar, TomTom anahtarı, önbellek) dokunmaz.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "atlas-test-*")
	if err != nil {
		panic(err)
	}
	dataDirOverride = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func freshDataDir(t *testing.T) {
	t.Helper()
	old := dataDirOverride
	dataDirOverride = t.TempDir()
	t.Cleanup(func() { dataDirOverride = old })
}

func TestDiskCacheSurvivesRestart(t *testing.T) {
	freshDataDir(t)
	var calls int32
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1}]}`))
	})
	if _, err := overpassQuery(context.Background(), "persist-q", time.Hour); err != nil {
		t.Fatal(err)
	}
	resetCache() // "uygulama yeniden başladı": bellek önbelleği boş
	res, err := overpassQuery(context.Background(), "persist-q", time.Hour)
	if err != nil || !res.Cached || !strings.Contains(res.Server, "disk") || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("diskten dönmeli; çağrı=%d, sunucu=%v, err=%v", calls, res, err)
	}
	if st := diskCacheStats(); st.Files != 1 || st.Bytes == 0 {
		t.Fatalf("istatistik: %+v", st)
	}
}

func TestStaleCacheOnlyWhenAllServersFail(t *testing.T) {
	freshDataDir(t)
	fail := int32(0)
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.LoadInt32(&fail) == 1 {
			w.WriteHeader(504)
			return
		}
		_, _ = w.Write([]byte(okBody))
	})
	if _, err := overpassQuery(context.Background(), "stale-q", time.Hour); err != nil {
		t.Fatal(err)
	}
	resetCache()
	atomic.StoreInt32(&fail, 1)
	// TTL = 1 ns → kayıt süresi dolmuş; sunucu 504 → eski veri "stale" etiketiyle gelmeli
	res, err := overpassQuery(context.Background(), "stale-q", time.Nanosecond)
	if err != nil || !res.Stale || res.FailKind != "timeout" || res.At.IsZero() {
		t.Fatalf("eski önbellek etiketli dönmeli: %+v %v", res, err)
	}
	// Hiç önbelleği olmayan sorgu: hata
	_, err = overpassQuery(context.Background(), "never-cached", time.Hour)
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.Kind != "timeout" {
		t.Fatalf("önbelleksiz sorgu hata vermeli: %v", err)
	}
}

func TestCorruptCacheFileIgnored(t *testing.T) {
	freshDataDir(t)
	key := overpassCacheKey("corrupt")
	_ = os.WriteFile(diskCachePath(key), []byte("{bozuk"), 0600)
	if _, ok := diskCacheGet(key); ok {
		t.Fatal("bozuk kayıt kullanılmamalı")
	}
	if _, err := os.Stat(diskCachePath(key)); !os.IsNotExist(err) {
		t.Fatal("bozuk kayıt silinmeli")
	}
}

func TestDiskCachePrune(t *testing.T) {
	freshDataDir(t)
	oldMax := diskCacheMaxFiles
	diskCacheMaxFiles = 3
	defer func() { diskCacheMaxFiles = oldMax }()
	for i := 0; i < 6; i++ {
		k := overpassCacheKey("p" + string(rune('a'+i)))
		diskCachePut(k, "s", []byte(okBody), time.Now())
		_ = os.Chtimes(diskCachePath(k), time.Now().Add(time.Duration(i-10)*time.Minute), time.Now().Add(time.Duration(i-10)*time.Minute))
	}
	diskMu.Lock()
	pruneDiskCacheLocked()
	diskMu.Unlock()
	files, _ := filepath.Glob(filepath.Join(cacheDir(), "*.json"))
	if len(files) != 3 {
		t.Fatalf("en yeni 3 kayıt kalmalı, %d", len(files))
	}
	if _, ok := diskCacheGet(overpassCacheKey("pf")); !ok {
		t.Fatal("en yeni kayıt silinmemeli")
	}
}

func TestValidateOverpassURL(t *testing.T) {
	ok := map[string]string{
		"https://overpass.example.org/api/interpreter": "https://overpass.example.org/api/interpreter",
		"https://overpass.example.org":                 "https://overpass.example.org/api/interpreter",
		"http://127.0.0.1:12345/api/interpreter":       "http://127.0.0.1:12345/api/interpreter",
		"http://localhost:8080":                        "http://localhost:8080/api/interpreter",
	}
	for in, want := range ok {
		got, err := validateOverpassURL(in)
		if err != nil || got != want {
			t.Errorf("%s → %s %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://overpass.example.org", "ftp://x", "file:///c:/x", "https://user:pw@x.org", "https://x.org/?data=1", "https://192.168.1.5/api/interpreter", "https://10.0.0.1", "javascript:alert(1)", ""} {
		if _, err := validateOverpassURL(bad); err == nil {
			t.Errorf("reddedilmeli: %q", bad)
		}
	}
}

func TestOverpassSettingsHandlerAndOrder(t *testing.T) {
	freshDataDir(t)
	f := false
	rec := postJSON(overpassSettingsHandler, "/api/overpass-settings", map[string]interface{}{"op": "save", "servers": []string{"https://my.overpass.example/api/interpreter"}, "useDefaults": &f, "cacheDays": 14})
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	act := activeOverpassServers()
	if len(act) != 1 || act[0] != "https://my.overpass.example/api/interpreter" {
		t.Fatalf("yalnız kullanıcı sunucusu etkin olmalı: %v", act)
	}
	if routeSafetyTTL() != 14*24*time.Hour {
		t.Fatal("önbellek süresi ayardan gelmeli")
	}
	// Varsayılanlar açıkken kullanıcı sunucusu önce gelir
	tr := true
	postJSON(overpassSettingsHandler, "/api/overpass-settings", map[string]interface{}{"op": "save", "servers": []string{"https://my.overpass.example"}, "useDefaults": &tr, "cacheDays": 7})
	act = activeOverpassServers()
	if act[0] != "https://my.overpass.example/api/interpreter" || len(act) != 1+len(overpassServers) {
		t.Fatalf("sıra: %v", act)
	}
	// Geçersiz istekler
	for _, body := range []map[string]interface{}{
		{"op": "save", "servers": []string{"http://evil.example"}, "useDefaults": &tr, "cacheDays": 7},
		{"op": "save", "servers": []string{}, "useDefaults": &f, "cacheDays": 7},
		{"op": "save", "servers": []string{}, "useDefaults": &tr, "cacheDays": 0},
		{"op": "nope"},
	} {
		if rec := postJSON(overpassSettingsHandler, "/api/overpass-settings", body); rec.Code != 400 {
			t.Fatalf("400 beklenir: %v → %d", body, rec.Code)
		}
	}
}

func TestOverpassSettingsTestAndClear(t *testing.T) {
	freshDataDir(t)
	withOverpass(t,
		func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(okBody)) },
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) })
	rec := postJSON(overpassSettingsHandler, "/api/overpass-settings", map[string]string{"op": "test"})
	var out struct {
		Results []map[string]interface{} `json:"results"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Results) != 2 || out.Results[0]["ok"] != true || out.Results[1]["kind"] != "rate_limit" {
		t.Fatalf("sunucu testi: %s", rec.Body.String())
	}
	if _, err := overpassQuery(context.Background(), "to-clear", time.Hour); err != nil {
		t.Fatal(err)
	}
	rec = postJSON(overpassSettingsHandler, "/api/overpass-settings", map[string]string{"op": "clear-cache"})
	if !strings.Contains(rec.Body.String(), `"removed":1`) || diskCacheStats().Files != 0 {
		t.Fatalf("temizleme: %s", rec.Body.String())
	}
}
