package main

// v6: Overpass kalıcı önbelleği ve kullanıcı sunucu ayarları.
//
// Önbellek: %AppData%\OSINT-Atlas-TR\overpass-cache\<sha1>.json — her kayıt alınma zamanı ve sunucuyla saklanır,
// uygulama yeniden açılınca da kullanılır. Süresi geçmiş kayıt yalnız TÜM sunucular başarısız olursa,
// "eski önbellek" etiketi ve gerçek alınma tarihiyle döndürülür (en fazla staleMaxAge).
// Boyut sınırı: en çok diskCacheMaxBytes / diskCacheMaxFiles; aşılınca en eski kayıtlar silinir.
// (SQLite'a geçiş planı DURUM_RAPORU.md'de; bu sürüm ek bağımlılık getirmez.)
//
// Ayarlar: overpass-settings.json — kullanıcı sunucuları (https; http yalnız 127.0.0.1/localhost yerel kurulum için),
// varsayılan genel sunucuların da kullanılıp kullanılmayacağı ve güzergâh önbellek süresi (gün).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	diskCacheMaxBytes int64 = 150 << 20
	diskCacheMaxFiles       = 4000
	staleMaxAge             = 90 * 24 * time.Hour
)

type diskCacheEntry struct {
	FetchedAt time.Time       `json:"fetchedAt"`
	Server    string          `json:"server"`
	Body      json.RawMessage `json:"body"`
}

var diskMu sync.Mutex
var diskWrites int

func cacheDir() string {
	d := filepath.Join(dataDir(), "overpass-cache")
	_ = os.MkdirAll(d, 0700)
	return d
}

func diskCachePath(key string) string { return filepath.Join(cacheDir(), key+".json") }

func diskCacheGet(key string) (*diskCacheEntry, bool) {
	diskMu.Lock()
	defer diskMu.Unlock()
	b, err := os.ReadFile(diskCachePath(key))
	if err != nil {
		return nil, false
	}
	var e diskCacheEntry
	if json.Unmarshal(b, &e) != nil || len(e.Body) == 0 || e.FetchedAt.IsZero() {
		_ = os.Remove(diskCachePath(key)) // bozuk kayıt
		return nil, false
	}
	return &e, true
}

func diskCachePut(key, server string, body []byte, at time.Time) {
	if !json.Valid(body) {
		return
	}
	b, err := json.Marshal(diskCacheEntry{FetchedAt: at.UTC(), Server: server, Body: body})
	if err != nil {
		return
	}
	diskMu.Lock()
	defer diskMu.Unlock()
	p := diskCachePath(key)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		_ = os.Rename(tmp, p)
	}
	diskWrites++
	if diskWrites%25 == 1 {
		pruneDiskCacheLocked()
	}
}

type cacheStats struct {
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Oldest   string `json:"oldest,omitempty"`
	Newest   string `json:"newest,omitempty"`
	Location string `json:"location"`
}

func listCacheFiles() ([]os.FileInfo, error) {
	ents, err := os.ReadDir(cacheDir())
	if err != nil {
		return nil, err
	}
	out := make([]os.FileInfo, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, fi)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime().Before(out[j].ModTime()) })
	return out, nil
}

// pruneDiskCacheLocked: çok eski (staleMaxAge) ve sınırı aşan en eski kayıtları siler. diskMu tutulmalı.
func pruneDiskCacheLocked() {
	files, err := listCacheFiles()
	if err != nil {
		return
	}
	var total int64
	for _, f := range files {
		total += f.Size()
	}
	dir := cacheDir()
	for i, f := range files {
		tooOld := time.Since(f.ModTime()) > staleMaxAge
		over := total > diskCacheMaxBytes || len(files)-i > diskCacheMaxFiles
		if !tooOld && !over {
			break
		}
		if os.Remove(filepath.Join(dir, f.Name())) == nil {
			total -= f.Size()
		}
	}
}

func diskCacheStats() cacheStats {
	diskMu.Lock()
	defer diskMu.Unlock()
	st := cacheStats{Location: cacheDir()}
	files, _ := listCacheFiles()
	for _, f := range files {
		st.Files++
		st.Bytes += f.Size()
	}
	if len(files) > 0 {
		st.Oldest = files[0].ModTime().UTC().Format(time.RFC3339)
		st.Newest = files[len(files)-1].ModTime().UTC().Format(time.RFC3339)
	}
	return st
}

func clearOverpassCache() int {
	diskMu.Lock()
	files, _ := listCacheFiles()
	n := 0
	for _, f := range files {
		if os.Remove(filepath.Join(cacheDir(), f.Name())) == nil {
			n++
		}
	}
	diskMu.Unlock()
	cache.Lock()
	for k := range cache.m {
		if strings.HasPrefix(k, "ovp_") {
			delete(cache.m, k)
		}
	}
	cache.Unlock()
	return n
}

// ---- Ayarlar ----

type overpassSettings struct {
	Servers     []string `json:"servers"`
	UseDefaults bool     `json:"useDefaults"`
	CacheDays   int      `json:"cacheDays"`
}

var settingsMu sync.Mutex

func overpassSettingsPath() string { return filepath.Join(dataDir(), "overpass-settings.json") }

func defaultOverpassSettings() overpassSettings {
	return overpassSettings{Servers: []string{}, UseDefaults: true, CacheDays: 7}
}

func loadOverpassSettings() overpassSettings {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	s := defaultOverpassSettings()
	b, err := os.ReadFile(overpassSettingsPath())
	if err != nil || json.Unmarshal(b, &s) != nil {
		return defaultOverpassSettings()
	}
	if s.CacheDays < 1 || s.CacheDays > 90 {
		s.CacheDays = 7
	}
	clean := []string{}
	for _, u := range s.Servers {
		if v, err := validateOverpassURL(u); err == nil {
			clean = append(clean, v)
		}
	}
	s.Servers = clean
	if len(s.Servers) == 0 {
		s.UseDefaults = true // hiç sunucusuz kalınmaz
	}
	return s
}

func saveOverpassSettings(s overpassSettings) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := overpassSettingsPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, overpassSettingsPath())
}

// validateOverpassURL: SSRF sınırı — yalnız https, ya da yerel Overpass kurulumu için http://127.0.0.1|localhost.
// Kimlik bilgisi içeren, sorgu/parça içeren veya özel ağ (LAN) IP'li adresler reddedilir.
func validateOverpassURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 300 {
		return "", fmt.Errorf("Adres boş veya çok uzun")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("Geçersiz adres: %s", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("Adres kullanıcı adı, sorgu veya # içeremez: %s", raw)
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	switch u.Scheme {
	case "https":
	case "http":
		if !loopback {
			return "", fmt.Errorf("http yalnız bu bilgisayardaki (127.0.0.1/localhost) Overpass kurulumu için kabul edilir: %s", raw)
		}
	default:
		return "", fmt.Errorf("Yalnız https adresleri kabul edilir: %s", raw)
	}
	if ip := net.ParseIP(host); ip != nil && !loopback && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()) {
		return "", fmt.Errorf("Özel ağ adresleri kabul edilmez: %s", raw)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/api/interpreter"
	}
	return u.String(), nil
}

// activeOverpassServers: önce kullanıcı sunucuları, sonra (izin verildiyse) varsayılan genel sunucular.
func activeOverpassServers() []string {
	s := loadOverpassSettings()
	out := append([]string{}, s.Servers...)
	if s.UseDefaults || len(out) == 0 {
		for _, d := range overpassServers {
			dup := false
			for _, x := range out {
				if x == d {
					dup = true
				}
			}
			if !dup {
				out = append(out, d)
			}
		}
	}
	return out
}

func routeSafetyTTL() time.Duration {
	return time.Duration(loadOverpassSettings().CacheDays) * 24 * time.Hour
}

// testOverpassServer: çok küçük bir sorguyla sunucunun yanıt süresini ölçer (önbellek kullanılmaz).
func testOverpassServer(ctx context.Context, server string) map[string]interface{} {
	res := map[string]interface{}{"server": server}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, "POST", server, strings.NewReader("data="+url.QueryEscape(`[out:json][timeout:10];node(1);out ids;`)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (server health check)")
	resp, err := http.DefaultClient.Do(req)
	res["ms"] = time.Since(start).Milliseconds()
	if err != nil {
		kind := classifyNetErr(ctx, err)
		if ctx.Err() == context.DeadlineExceeded {
			kind = "timeout"
		}
		res["ok"], res["kind"], res["message"] = false, kind, upstreamMessages[kind]
		return res
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	res["status"] = resp.StatusCode
	switch {
	case resp.StatusCode == 429:
		res["ok"], res["kind"] = false, "rate_limit"
	case resp.StatusCode == 504:
		res["ok"], res["kind"] = false, "timeout"
	case resp.StatusCode != 200:
		res["ok"], res["kind"] = false, "server"
	default:
		if k := classifyOverpassBody(body); k != "" {
			res["ok"], res["kind"] = false, k
		} else {
			res["ok"] = true
		}
	}
	if k, ok := res["kind"].(string); ok {
		res["message"] = upstreamMessages[k]
	}
	return res
}

func overpassSettingsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	view := func() map[string]interface{} {
		return map[string]interface{}{"settings": loadOverpassSettings(), "defaults": overpassServers, "active": activeOverpassServers(), "cache": diskCacheStats()}
	}
	switch r.Method {
	case "GET":
		_ = json.NewEncoder(w).Encode(view())
	case "POST":
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var in struct {
			Op          string   `json:"op"` // save | test | clear-cache
			Servers     []string `json:"servers"`
			UseDefaults *bool    `json:"useDefaults"`
			CacheDays   int      `json:"cacheDays"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			http.Error(w, "Geçersiz istek", 400)
			return
		}
		switch in.Op {
		case "save":
			if len(in.Servers) > 5 {
				http.Error(w, "En fazla 5 kullanıcı sunucusu eklenebilir", 400)
				return
			}
			s := defaultOverpassSettings()
			for _, raw := range in.Servers {
				if strings.TrimSpace(raw) == "" {
					continue
				}
				v, err := validateOverpassURL(raw)
				if err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				s.Servers = append(s.Servers, v)
			}
			if in.UseDefaults != nil {
				s.UseDefaults = *in.UseDefaults
			}
			if len(s.Servers) == 0 && !s.UseDefaults {
				http.Error(w, "Kullanıcı sunucusu yokken varsayılan sunucular kapatılamaz", 400)
				return
			}
			if in.CacheDays < 1 || in.CacheDays > 90 {
				http.Error(w, "Önbellek süresi 1–90 gün olmalı", 400)
				return
			}
			s.CacheDays = in.CacheDays
			if err := saveOverpassSettings(s); err != nil {
				http.Error(w, "Ayar kaydedilemedi: "+err.Error(), 500)
				return
			}
			_ = json.NewEncoder(w).Encode(view())
		case "test":
			servers := activeOverpassServers()
			results := make([]map[string]interface{}, len(servers))
			var wg sync.WaitGroup
			for i, s := range servers {
				wg.Add(1)
				go func(i int, s string) { defer wg.Done(); results[i] = testOverpassServer(r.Context(), s) }(i, s)
			}
			wg.Wait()
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": results, "testedAt": time.Now().UTC().Format(time.RFC3339)})
		case "clear-cache":
			n := clearOverpassCache()
			v := view()
			v["removed"] = n
			_ = json.NewEncoder(w).Encode(v)
		default:
			http.Error(w, "Geçersiz işlem", 400)
		}
	default:
		http.Error(w, "Desteklenmeyen yöntem", 405)
	}
}
