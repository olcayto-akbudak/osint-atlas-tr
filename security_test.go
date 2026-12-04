package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalGuard(t *testing.T) {
	h := localGuard(newMux(), "5555")
	do := func(method, host, path, origin, site, ct string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := do("GET", "127.0.0.1:5555", "/api/health", "", "", ""); c != 200 {
		t.Fatalf("yerel istek: %d", c)
	}
	if c := do("GET", "evil.example:5555", "/api/health", "", "", ""); c != http.StatusMisdirectedRequest {
		t.Fatalf("DNS rebinding Host reddedilmeli: %d", c)
	}
	if c := do("POST", "127.0.0.1:5555", "/api/saved", "https://evil.example", "", "application/json"); c != 403 {
		t.Fatalf("yabancı Origin: %d", c)
	}
	if c := do("POST", "127.0.0.1:5555", "/api/traffic", "", "cross-site", "application/json"); c != 403 {
		t.Fatalf("cross-site: %d", c)
	}
	if c := do("POST", "127.0.0.1:5555", "/api/saved", "", "", "application/x-www-form-urlencoded"); c != 415 {
		t.Fatalf("form CSRF: %d", c)
	}
	if c := do("POST", "localhost:5555", "/api/traffic", "http://localhost:5555", "same-origin", "application/json"); c == 403 || c == 415 || c == 421 {
		t.Fatalf("aynı köken engellenmemeli: %d", c)
	}
}

func TestReferrerPolicyKeepsOSMTilesWorking(t *testing.T) {
	// Regresyon: "no-referrer" OSM karolarını 403 "Access blocked" yaptı.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "127.0.0.1:5555"
	localGuard(newMux(), "5555").ServeHTTP(rec, req)
	if p := rec.Header().Get("Referrer-Policy"); p == "no-referrer" || p == "" {
		t.Fatalf("OSM karo politikası Referer ister; bulunan: %q", p)
	}
}

func TestRemovedModulesNotRegistered(t *testing.T) {
	h := newMux()
	for _, p := range []string{"/api/ais", "/api/radar", "/api/ooni", "/api/cables", "/api/rainviewer"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 404 {
			t.Fatalf("%s kaldırılmış olmalı: %d", p, rec.Code)
		}
	}
}

func TestTrafficDoesNotAcceptClientKey(t *testing.T) {
	// v6: istemci anahtarı gönderse bile yok sayılır; yalnız DPAPI kaydı kullanılır.
	// Kullanıcının gerçek anahtar dosyasına dokunmamak için yapılandırma klasörü geçici dizine yönlendirilir.
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	var gotKey string
	tt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { gotKey = r.URL.Query().Get("key") }))
	defer tt.Close()
	old := tomtomBase
	tomtomBase = tt.URL
	defer func() { tomtomBase = old }()
	if gotKey != "" {
		t.Fatal("sunucu çağrılmamalıydı")
	}
	rec := postJSON(traffic, "/api/traffic", map[string]interface{}{"lat": 37, "lon": 37, "key": "SHOULD-NOT-BE-USED-123"})
	if rec.Code == 200 || strings.Contains(rec.Body.String(), "SHOULD-NOT") {
		t.Fatalf("istemci anahtarı kullanılmamalı: %d %s", rec.Code, rec.Body.String())
	}
}
