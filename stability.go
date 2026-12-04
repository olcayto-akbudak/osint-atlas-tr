package main

// v6.3: Kararlılık.
//  - Tek örnek: EXE ikinci kez açılırsa çalışan örneğin adresi tarayıcıda açılır, yeni sunucu başlatılmaz
//    (iki süreç aynı JSON/önbellek dosyalarına yazmasın).
//  - Günlük dosyası: %AppData%\OSINT-Atlas-TR\atlas.log (2 MB'ta döner; anahtar/URL yazılmaz).
//  - Bellek önbelleği temizliği: 48 saatten eski kayıtlar ve 250 MB üstü en eskiler atılır.
//  - Panik koruması: bir istekte hata olursa yalnız o istek 500 döner, sunucu çalışmaya devam eder.
//  - /api/diag: sürüm, çalışma süresi, bellek, önbellek, TLE kaynakları, son hatalar.

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

var startedAt = time.Now()

// ---- günlük: dosya + son satırlar halkası ----
type ringLog struct {
	sync.Mutex
	lines []string
	file  *os.File
	path  string
	size  int64
}

var logRing = &ringLog{}

func (r *ringLog) Write(p []byte) (int, error) {
	r.Lock()
	defer r.Unlock()
	line := strings.TrimRight(string(p), "\n")
	r.lines = append(r.lines, line)
	if len(r.lines) > 80 {
		r.lines = r.lines[len(r.lines)-80:]
	}
	if r.file != nil {
		if r.size > 2<<20 { // döndür
			r.file.Close()
			_ = os.Rename(r.path, r.path+".1")
			r.file, _ = os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
			r.size = 0
		}
		if r.file != nil {
			n, _ := r.file.Write(p)
			r.size += int64(n)
		}
	}
	return len(p), nil
}

func (r *ringLog) recent() []string {
	r.Lock()
	defer r.Unlock()
	return append([]string(nil), r.lines...)
}

func setupLogging() {
	p := filepath.Join(dataDir(), "atlas.log")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err == nil {
		fi, _ := f.Stat()
		logRing.file, logRing.path = f, p
		if fi != nil {
			logRing.size = fi.Size()
		}
	}
	log.SetOutput(io.MultiWriter(os.Stdout, logRing))
	log.SetFlags(log.LstdFlags)
}

// ---- tek örnek ----
type instanceInfo struct {
	PID     int    `json:"pid"`
	Port    string `json:"port"`
	Started string `json:"started"`
	Version string `json:"version"`
}

func instancePath() string { return filepath.Join(dataDir(), "instance.json") }

// runningInstance: aynı veri klasörünü kullanan çalışan bir örnek varsa adresini döndürür.
func runningInstance() (string, bool) {
	b, err := os.ReadFile(instancePath())
	if err != nil {
		return "", false
	}
	var in instanceInfo
	if json.Unmarshal(b, &in) != nil || in.Port == "" {
		return "", false
	}
	u := "http://127.0.0.1:" + in.Port
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := c.Get(u + "/api/health")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var h struct {
		Status string `json:"status"`
		App    string `json:"app"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&h) != nil || h.Status != "ok" || h.App != "osint-atlas-tr" {
		return "", false
	}
	return u, true
}

func writeInstance(port string) {
	b, _ := json.Marshal(instanceInfo{PID: os.Getpid(), Port: port, Started: time.Now().UTC().Format(time.RFC3339), Version: appVersion})
	_ = os.WriteFile(instancePath(), b, 0600)
}

func removeInstance() {
	b, err := os.ReadFile(instancePath())
	if err != nil {
		return
	}
	var in instanceInfo
	if json.Unmarshal(b, &in) == nil && in.PID == os.Getpid() {
		_ = os.Remove(instancePath())
	}
}

// ---- önbellek temizliği ----
var cacheMaxBytes = 250 << 20

func cacheJanitorOnce() (removed int) {
	cache.Lock()
	defer cache.Unlock()
	type kv struct {
		k  string
		at time.Time
		n  int
	}
	all := make([]kv, 0, len(cache.m))
	total := 0
	for k, v := range cache.m {
		if time.Since(v.at) > 48*time.Hour {
			delete(cache.m, k)
			removed++
			continue
		}
		all = append(all, kv{k, v.at, len(v.data)})
		total += len(v.data)
	}
	if total > cacheMaxBytes {
		sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
		for _, x := range all {
			if total <= cacheMaxBytes*4/5 {
				break
			}
			delete(cache.m, x.k)
			total -= x.n
			removed++
		}
	}
	return removed
}

func startJanitor() {
	go func() {
		t := time.NewTicker(10 * time.Minute)
		for range t.C {
			if n := cacheJanitorOnce(); n > 0 {
				log.Printf("Önbellek temizliği: %d kayıt atıldı", n)
			}
			debug.FreeOSMemory()
		}
	}()
}

// ---- panik koruması ----
func recoverMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Printf("HATA (yakalandı) %s %s: %v", r.Method, r.URL.Path, v)
				http.Error(w, "Beklenmeyen iç hata; ayrıntı atlas.log dosyasında. Uygulama çalışmaya devam ediyor.", 500)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---- tanılama ----
func diagHandler(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	cache.Lock()
	entries, bytesN := len(cache.m), 0
	for _, v := range cache.m {
		bytesN += len(v.data)
	}
	cache.Unlock()
	tileMu.Lock()
	tiles := len(tileCache)
	tileMu.Unlock()
	cells, meta := ocidLoad()
	errs := []string{}
	for _, l := range logRing.recent() {
		low := strings.ToLower(l)
		if strings.Contains(low, "hata") || strings.Contains(low, "alınamadı") || strings.Contains(low, "duraklatıldı") || strings.Contains(low, "zaman aşımı") {
			errs = append(errs, l)
		}
	}
	if len(errs) > 20 {
		errs = errs[len(errs)-20:]
	}
	writeJSON(w, map[string]interface{}{
		"version": appVersion, "uptime": time.Since(startedAt).Round(time.Second).String(), "started": startedAt.UTC().Format(time.RFC3339),
		"goroutines": runtime.NumGoroutine(), "memAllocMB": fmt.Sprintf("%.1f", float64(ms.Alloc)/1048576), "memSysMB": fmt.Sprintf("%.1f", float64(ms.Sys)/1048576),
		"memCache": map[string]interface{}{"entries": entries, "mb": fmt.Sprintf("%.1f", float64(bytesN)/1048576), "limitMB": cacheMaxBytes >> 20}, "trafficTiles": tiles,
		"overpassDiskCache": diskCacheStats(), "overpassServers": activeOverpassServers(), "tle": tleStatus(),
		"opencellid": map[string]interface{}{"cells": len(cells), "meta": meta}, "dataDir": dataDir(), "logFile": filepath.Join(dataDir(), "atlas.log"), "recentErrors": errs,
	})
}
