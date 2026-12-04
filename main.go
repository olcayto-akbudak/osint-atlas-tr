package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed index.html web/navcore.js web/nav.js web/osintcore.js web/osint.js
var assets embed.FS

var httpClient = &http.Client{Timeout: 23 * time.Second}

type entry struct {
	at     time.Time
	data   []byte
	status int
}

var cache = struct {
	sync.Mutex
	m map[string]entry
}{m: make(map[string]entry)}

func cachedFetch(w http.ResponseWriter, r *http.Request, key, url string, ttl time.Duration) {
	cache.Lock()
	old, ok := cache.m[key]
	if ok && time.Since(old.at) < ttl {
		cache.Unlock()
		reply(w, old)
		return
	}
	cache.Unlock()
	req, _ := http.NewRequestWithContext(r.Context(), "GET", url, nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/5.0 (personal educational research; contact via GitHub)")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		if ok {
			reply(w, old)
			return
		}
		http.Error(w, "Kaynağa bağlanılamadı: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, 9<<20))
	if e != nil {
		http.Error(w, "Veri okunamadı", 502)
		return
	}
	if resp.StatusCode != 200 {
		if ok {
			reply(w, old)
			return
		}
		http.Error(w, fmt.Sprintf("Kaynak HTTP %d: %s", resp.StatusCode, string(data[:min(len(data), 220)])), http.StatusBadGateway)
		return
	}
	record := entry{at: time.Now(), data: data, status: resp.StatusCode}
	cache.Lock()
	cache.m[key] = record
	cache.Unlock()
	reply(w, record)
}
func reply(w http.ResponseWriter, e entry) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Data-Fetched", e.at.UTC().Format(time.RFC3339))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write(e.data)
}
func flight(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lat, e1 := strconv.ParseFloat(q.Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(q.Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		http.Error(w, "Geçersiz koordinat", 400)
		return
	}
	dist := 220
	if v, e := strconv.Atoi(q.Get("dist")); e == nil && v >= 20 && v <= 250 {
		dist = v
	}
	key := fmt.Sprintf("flight_%.1f_%.1f_%d", lat, lon, dist)
	uri := fmt.Sprintf("https://opendata.adsb.fi/api/v3/lat/%.4f/lon/%.4f/dist/%d", lat, lon, dist)
	rec := httptest.NewRecorder()
	cachedFetch(rec, r, key, uri, 35*time.Second)
	for k, vs := range rec.Header() {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
	if rec.Code == 200 {
		go archiveFlightData(rec.Body.Bytes())
	}
}
func earthquakes(w http.ResponseWriter, r *http.Request) {
	cachedFetch(w, r, "usgs_day", "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/2.5_day.geojson", 5*time.Minute)
}
func naturalEvents(w http.ResponseWriter, r *http.Request) {
	cachedFetch(w, r, "nasa_events", "https://eonet.gsfc.nasa.gov/api/v3/events?status=open&limit=250", 15*time.Minute)
}
func route(w http.ResponseWriter, r *http.Request) {
	cs := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("callsign")))
	if len(cs) < 3 || len(cs) > 12 {
		http.Error(w, "Geçersiz uçuş kodu", 400)
		return
	}
	for _, ch := range cs {
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			http.Error(w, "Geçersiz uçuş kodu", 400)
			return
		}
	}
	cachedFetch(w, r, "route_"+cs, "https://api.adsbdb.com/v0/callsign/"+cs, 24*time.Hour)
}
func news(w http.ResponseWriter, r *http.Request) {
	topic := r.URL.Query().Get("topic")
	var query string
	switch topic {
	case "politics":
		query = "(diplomacy OR election OR government OR sanctions) sourcelang:turkish"
	case "conflict":
		query = "(conflict OR ceasefire OR military OR war) sourcelang:turkish"
	case "world":
		query = "(geopolitics OR international relations OR security) sourcelang:turkish"
	default:
		http.Error(w, "Geçersiz kategori", 400)
		return
	}
	uri := "https://api.gdeltproject.org/api/v2/doc/doc?query=" + url.QueryEscape(query) + "&mode=artlist&maxrecords=30&format=json&timespan=24h&sort=datedesc"
	cachedFetch(w, r, "news_"+topic, uri, 15*time.Minute)
}

var airportState = struct {
	sync.Mutex
	csvData []byte
	at      time.Time
}{}

type Airport struct {
	Name string  `json:"name"`
	ICAO string  `json:"icao"`
	IATA string  `json:"iata"`
	Type string  `json:"type"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	City string  `json:"city"`
}

func airports(w http.ResponseWriter, r *http.Request) {
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		http.Error(w, "Koordinat hatası", 400)
		return
	}
	// v6.3: ~12 MB OurAirports dosyası diske yazılır (7 gün); her açılışta yeniden indirilmez, ağ yoksa eski kopya kullanılır.
	airportState.Lock()
	raw := airportState.csvData
	diskPath := filepath.Join(dataDir(), "ourairports.csv")
	if len(raw) == 0 {
		if fi, err := os.Stat(diskPath); err == nil {
			if b, err := os.ReadFile(diskPath); err == nil && len(b) > 1024 {
				raw, airportState.csvData, airportState.at = b, b, fi.ModTime()
			}
		}
	}
	if len(raw) == 0 || time.Since(airportState.at) > 7*24*time.Hour {
		req, _ := http.NewRequestWithContext(r.Context(), "GET", "https://davidmegginson.github.io/ourairports-data/airports.csv", nil)
		resp, err := httpClient.Do(req)
		if err == nil {
			if resp.StatusCode == 200 {
				b, rerr := io.ReadAll(io.LimitReader(resp.Body, 40<<20))
				if rerr == nil && len(b) > 1024 {
					raw = b
					airportState.csvData = b
					airportState.at = time.Now()
					if os.WriteFile(diskPath+".tmp", b, 0600) == nil {
						_ = os.Rename(diskPath+".tmp", diskPath)
					}
				}
			}
			resp.Body.Close()
		} else {
			log.Printf("OurAirports indirilemedi; disk kopyası kullanılıyor (varsa)")
		}
	}
	airportState.Unlock()
	if len(raw) == 0 {
		http.Error(w, "OurAirports kaynağına erişilemedi", 502)
		return
	}
	cr := csv.NewReader(bytes.NewReader(raw))
	head, err := cr.Read()
	if err != nil {
		http.Error(w, "CSV hatası", 502)
		return
	}
	idx := map[string]int{}
	for i, v := range head {
		idx[v] = i
	}
	get := func(row []string, key string) string {
		i, ok := idx[key]
		if !ok || i >= len(row) {
			return ""
		}
		return row[i]
	}
	out := make([]Airport, 0, 350)
	for {
		row, e := cr.Read()
		if e != nil {
			break
		}
		t := get(row, "type")
		if t != "large_airport" && t != "medium_airport" && t != "small_airport" {
			continue
		}
		a, er1 := strconv.ParseFloat(get(row, "latitude_deg"), 64)
		b, er2 := strconv.ParseFloat(get(row, "longitude_deg"), 64)
		if er1 != nil || er2 != nil {
			continue
		}
		if math.Abs(a-lat) > 3 || math.Abs(b-lon) > 4 {
			continue
		}
		out = append(out, Airport{Name: get(row, "name"), ICAO: get(row, "ident"), IATA: get(row, "iata_code"), Type: t, Lat: a, Lon: b, City: get(row, "municipality")})
		if len(out) >= 700 {
			break
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
func population(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "GET gerekli", 405)
		return
	}
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 89 || math.Abs(lon) > 179 {
		http.Error(w, "Koordinat hatası", 400)
		return
	}
	// WorldPop: sampled 0.1-degree region. Historical/modelled, never real-time device counts.
	d := 0.05
	poly := [][][]float64{{{lon - d, lat - d}, {lon + d, lat - d}, {lon + d, lat + d}, {lon - d, lat + d}, {lon - d, lat - d}}}
	body, _ := json.Marshal(map[string]interface{}{"geojson": map[string]interface{}{"type": "Polygon", "coordinates": poly}, "year": 2025})
	req, _ := http.NewRequestWithContext(r.Context(), "POST", "https://api.worldpop.org/v3/population", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, e := httpClient.Do(req)
	if e != nil {
		http.Error(w, "WorldPop bağlantısı: "+e.Error(), 502)
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		http.Error(w, "WorldPop HTTP "+strconv.Itoa(resp.StatusCode), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// v5.8: Harita görünüm sınırlarıyla WorldPop tahmini. Bütün gezegen yerine yalnız seçili bölge.
func populationArea(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var b struct {
		South float64 `json:"south"`
		West  float64 `json:"west"`
		North float64 `json:"north"`
		East  float64 `json:"east"`
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.South < -80 || b.North > 80 || b.West < -179 || b.East > 179 || b.North <= b.South || b.East <= b.West || b.North-b.South > 3 || b.East-b.West > 3 {
		http.Error(w, "Görünen harita sınırları geçersiz veya çok geniş", 400)
		return
	}
	polygon := [][][]float64{{{b.West, b.South}, {b.East, b.South}, {b.East, b.North}, {b.West, b.North}, {b.West, b.South}}}
	payload, _ := json.Marshal(map[string]interface{}{"geojson": map[string]interface{}{"type": "Polygon", "coordinates": polygon}, "year": 2025})
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.worldpop.org/v3/population", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		http.Error(w, "WorldPop bağlantı/zaman aşımı: "+err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		http.Error(w, "WorldPop servis hatası "+strconv.Itoa(resp.StatusCode), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
}

// Open-Meteo halka açık tahmini meteoroloji verisi; canlı istasyon gözlemi değildir.
func weather(w http.ResponseWriter, r *http.Request) {
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		http.Error(w, "Koordinat geçersiz", 400)
		return
	}
	u := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%.3f&longitude=%.3f&current=temperature_2m,relative_humidity_2m,wind_speed_10m,precipitation,weather_code&timezone=auto", lat, lon)
	cachedFetch(w, r, fmt.Sprintf("weather_%.2f_%.2f", lat, lon), u, 15*time.Minute)
}
func browser(url string) {
	time.Sleep(850 * time.Millisecond)
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		c = exec.Command("open", url)
	default:
		c = exec.Command("xdg-open", url)
	}
	_ = c.Start()
}

// v5: Harita noktası sorgusu. Genel Nominatim hizmeti için oran sınırı ve önbellek.
var placeGate = struct {
	sync.Mutex
	last time.Time
}{}

func placeInfo(w http.ResponseWriter, r *http.Request) {
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		http.Error(w, "Geçersiz koordinatlar", 400)
		return
	}
	key := fmt.Sprintf("place_%.4f_%.4f", lat, lon)
	cache.Lock()
	old, ok := cache.m[key]
	if ok && time.Since(old.at) < 7*24*time.Hour {
		cache.Unlock()
		reply(w, old)
		return
	}
	cache.Unlock()
	placeGate.Lock()
	defer placeGate.Unlock()
	if delay := time.Until(placeGate.last.Add(1100 * time.Millisecond)); delay > 0 {
		time.Sleep(delay)
	}
	placeGate.last = time.Now()
	target := fmt.Sprintf("https://nominatim.openstreetmap.org/reverse?lat=%.6f&lon=%.6f&format=jsonv2&addressdetails=1&namedetails=1&extratags=1&zoom=18&accept-language=tr", lat, lon)
	req, _ := http.NewRequestWithContext(r.Context(), "GET", target, nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR-v5/5.0 (local educational mapping project; github.com/olcayto-akbudak)")
	req.Header.Set("Accept-Language", "tr-TR,tr;q=0.9")
	resp, err := httpClient.Do(req)
	if err != nil {
		http.Error(w, "Konum hizmetine bağlanılamadı", 502)
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 250000))
	if err != nil || resp.StatusCode != 200 {
		http.Error(w, "Konum servisinden yanıt alınamadı", 502)
		return
	}
	record := entry{at: time.Now(), data: data, status: 200}
	cache.Lock()
	cache.m[key] = record
	cache.Unlock()
	reply(w, record)
}

// v5: Kullanıcının kendi makinesinde kaydedilen yerler. Servise dışarı gönderilmez.
type savedPlace struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	At   string  `json:"at"`
	Note string  `json:"note"`
}

var savedMu sync.Mutex

// dataDirOverride: testlerde kullanıcının gerçek %AppData% klasörüne dokunmamak için.
var dataDirOverride string

// dataDir: tüm yerel kullanıcı verilerinin klasörü (%AppData%\OSINT-Atlas-TR). v5 yolu korunur.
func dataDir() string {
	dir := dataDirOverride
	if dir == "" {
		d, err := os.UserConfigDir()
		if err != nil {
			d = os.TempDir()
		}
		dir = filepath.Join(d, "OSINT-Atlas-TR")
	}
	_ = os.MkdirAll(dir, 0700)
	return dir
}

func savedPath() string { return filepath.Join(dataDir(), "places-v5.json") }
func loadSaved() []savedPlace {
	b, err := os.ReadFile(savedPath())
	if err != nil {
		return []savedPlace{}
	}
	var x []savedPlace
	if json.Unmarshal(b, &x) != nil {
		return []savedPlace{}
	}
	return x
}
func savedHandler(w http.ResponseWriter, r *http.Request) {
	savedMu.Lock()
	defer savedMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	places := loadSaved()
	if r.Method == "GET" {
		_ = json.NewEncoder(w).Encode(places)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Yöntem desteklenmiyor", 405)
		return
	}
	var in struct {
		Op   string  `json:"op"`
		ID   string  `json:"id"`
		Name string  `json:"name"`
		Lat  float64 `json:"lat"`
		Lon  float64 `json:"lon"`
		Note string  `json:"note"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "Geçersiz kayıt", 400)
		return
	}
	switch in.Op {
	case "add":
		if math.Abs(in.Lat) > 90 || math.Abs(in.Lon) > 180 || len(in.Name) > 180 || len(in.Note) > 1500 || len(in.Name) == 0 {
			http.Error(w, "Geçersiz yer", 400)
			return
		}
		places = append(places, savedPlace{ID: fmt.Sprintf("%d", time.Now().UnixNano()), Name: in.Name, Lat: in.Lat, Lon: in.Lon, Note: in.Note, At: time.Now().UTC().Format(time.RFC3339)})
		if len(places) > 300 {
			places = places[len(places)-300:]
		}
	case "delete":
		updated := make([]savedPlace, 0, len(places))
		for _, v := range places {
			if v.ID != in.ID {
				updated = append(updated, v)
			}
		}
		places = updated
	default:
		http.Error(w, "Geçersiz işlem", 400)
		return
	}
	b, _ := json.MarshalIndent(places, "", "  ")
	tmp := savedPath() + ".tmp"
	if os.WriteFile(tmp, b, 0600) != nil || os.Rename(tmp, savedPath()) != nil {
		http.Error(w, "Kaydetme hatası", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(places)
}

// v5: Nitelikli haber akışından geçmiş tutma yerine yerel kullanıcı gözlem günlüğü.
type observation struct {
	At       string  `json:"at"`
	Category string  `json:"category"`
	Label    string  `json:"label"`
	Details  string  `json:"details"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

var logMu sync.Mutex

func logsPath() string { return filepath.Join(filepath.Dir(savedPath()), "observations-v5.json") }
func observationHandler(w http.ResponseWriter, r *http.Request) {
	logMu.Lock()
	defer logMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	items := []observation{}
	b, _ := os.ReadFile(logsPath())
	_ = json.Unmarshal(b, &items)
	if r.Method == "GET" {
		_ = json.NewEncoder(w).Encode(items)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Yöntem desteklenmiyor", 405)
		return
	}
	var x observation
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if json.NewDecoder(r.Body).Decode(&x) != nil || len(x.Label) > 180 || len(x.Details) > 1200 || len(x.Category) > 45 || math.Abs(x.Lat) > 90 || math.Abs(x.Lon) > 180 {
		http.Error(w, "Geçersiz gözlem", 400)
		return
	}
	x.At = time.Now().UTC().Format(time.RFC3339)
	items = append(items, x)
	if len(items) > 800 {
		items = items[len(items)-800:]
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At < items[j].At })
	blob, _ := json.MarshalIndent(items, "", "  ")
	tmp := logsPath() + ".tmp"
	if os.WriteFile(tmp, blob, 0600) != nil || os.Rename(tmp, logsPath()) != nil {
		http.Error(w, "Gözlem kaydedilemedi", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(items)
}

// Geçmiş, sadece Atlas açıkken alınan kamuya açık uçuş gözlemleridir.
// Dosya boyutu ve saklama penceresi sınırlıdır; geçmiş API hizmeti değildir.
type flightPoint struct {
	At    string  `json:"at"`
	Hex   string  `json:"hex"`
	Call  string  `json:"call"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Alt   float64 `json:"alt"`
	Speed float64 `json:"speed"`
}

var flightMu sync.Mutex
var lastFlightSample time.Time

func flightFile() string { return filepath.Join(filepath.Dir(savedPath()), "flight-samples-v51.json") }
func readFlightHistory() []flightPoint {
	b, err := os.ReadFile(flightFile())
	if err != nil {
		return []flightPoint{}
	}
	var a []flightPoint
	_ = json.Unmarshal(b, &a)
	return a
}
func archiveFlightData(b []byte) {
	flightMu.Lock()
	defer flightMu.Unlock()
	if time.Since(lastFlightSample) < 30*time.Second {
		return
	}
	var data struct {
		AC []struct {
			Hex    string      `json:"hex"`
			Flight string      `json:"flight"`
			Lat    *float64    `json:"lat"`
			Lon    *float64    `json:"lon"`
			Alt    json.Number `json:"alt_baro"`
			Speed  float64     `json:"gs"`
		} `json:"ac"`
	}
	if json.Unmarshal(b, &data) != nil || len(data.AC) == 0 {
		return
	}
	lastFlightSample = time.Now()
	existing := readFlightHistory()
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	filtered := make([]flightPoint, 0, len(existing)+200)
	for _, a := range existing {
		t, e := time.Parse(time.RFC3339, a.At)
		if e == nil && t.After(cutoff) {
			filtered = append(filtered, a)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, a := range data.AC {
		if a.Lat == nil || a.Lon == nil || a.Hex == "" || math.Abs(*a.Lat) > 90 || math.Abs(*a.Lon) > 180 {
			continue
		}
		alt, _ := a.Alt.Float64()
		filtered = append(filtered, flightPoint{At: now, Hex: a.Hex, Call: strings.TrimSpace(a.Flight), Lat: *a.Lat, Lon: *a.Lon, Alt: alt, Speed: a.Speed})
		if len(filtered) > 12000 {
			filtered = filtered[len(filtered)-12000:]
		}
	}
	raw, _ := json.Marshal(filtered)
	tmp := flightFile() + ".tmp"
	if os.WriteFile(tmp, raw, 0600) == nil {
		_ = os.Rename(tmp, flightFile())
	}
}
func flightHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Yalnızca GET", 405)
		return
	}
	hex := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("hex")))
	if len(hex) < 3 || len(hex) > 10 {
		http.Error(w, "Geçerli uçak ICAO kodu gerekli", 400)
		return
	}
	flightMu.Lock()
	a := readFlightHistory()
	flightMu.Unlock()
	out := make([]flightPoint, 0, 200)
	for _, v := range a {
		if strings.ToLower(v.Hex) == hex {
			out = append(out, v)
		}
	}
	if len(out) > 800 {
		out = out[len(out)-800:]
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(out)
}

// Yerel Ollama; metinler uzak buluta gönderilmez.
// Kullanıcının kurduğu yerel modelin adı /api/tags listesinden alınır.
func ollamaModels(w http.ResponseWriter, r *http.Request) {
	client := &http.Client{Timeout: 4 * time.Second}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", ollamaBase+"/api/tags", nil)
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "Ollama çalışmıyor. Önce Ollama uygulamasını açın.", 503)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 300000))
}
func ollamaAnalyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 15000)
	var in struct {
		Model string `json:"model"`
		Mode  string `json:"mode"`
		Text  string `json:"text"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Text) > 10000 || len(in.Text) < 2 || len(in.Model) > 100 || len(in.Model) < 1 {
		http.Error(w, "Geçersiz analiz isteği", 400)
		return
	}
	for _, c := range in.Model {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("._:-/", c)) {
			http.Error(w, "Model adı geçersiz", 400)
			return
		}
	}
	instruction := "Sen Türkçe coğrafi istihbarat analiz asistanısın. Yalnızca kullanıcının verdiği kaynak verilerini açıkla. Kaynaklardan doğrulanmamış coğrafi yer, rota, mesafe, hız, haber ve nüfus sayısı üretme. Bilgi yoksa bulunamadığını söyle. Gözlem, model tahmini ve yorumu ayır; yalnızca Türkçe yanıt ver ve kaynakları koru."
	if in.Mode == "translate" {
		instruction = "Aşağıdaki metni eksiksiz ve doğal Türkçeye çevir. Özel isimleri ve kaynak URL'lerini koru. Açıklama ekleme."
	} else if in.Mode != "analysis" {
		http.Error(w, "İşlem geçersiz", 400)
		return
	}
	body, _ := json.Marshal(map[string]interface{}{"model": in.Model, "system": instruction, "prompt": in.Text, "stream": false, "options": map[string]interface{}{"temperature": 0.1}})
	client := &http.Client{Timeout: 120 * time.Second}
	req, _ := http.NewRequestWithContext(r.Context(), "POST", ollamaBase+"/api/generate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "Yerel model çalıştırılamadı: "+err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		buf, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		http.Error(w, "Ollama: "+string(buf), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 150000))
}

// TomTom anahtarı Windows DPAPI ile yalnız mevcut Windows kullanıcısı için şifrelenir.
var trafficKeyMu sync.Mutex

func secretFile() (string, error) {
	return filepath.Join(dataDir(), "tomtom.dpapi"), nil
}
func saveTrafficKey(key string) error {
	path, e := secretFile()
	if e != nil {
		return e
	}
	cipher, e := encryptSecret([]byte(key))
	if e != nil {
		return e
	}
	trafficKeyMu.Lock()
	defer trafficKeyMu.Unlock()
	tmp := path + ".tmp"
	if e = os.WriteFile(tmp, cipher, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, path)
}
func loadTrafficKey() (string, error) {
	path, e := secretFile()
	if e != nil {
		return "", e
	}
	trafficKeyMu.Lock()
	defer trafficKeyMu.Unlock()
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	plain, e := decryptSecret(b)
	if e != nil {
		return "", e
	}
	return string(plain), nil
}
func settingsTraffic(w http.ResponseWriter, r *http.Request) {
	// Başka sitelerin localhost üzerinden kullanıcı anahtarını değiştirmesini engelle.
	if origin := r.Header.Get("Origin"); origin != "" {
		u, e := url.Parse(origin)
		if e != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "Yalnız yerel uygulama bu ayarı değiştirebilir", 403)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case "GET":
		k, e := loadTrafficKey()
		_ = json.NewEncoder(w).Encode(map[string]bool{"saved": e == nil && k != ""})
	case "POST":
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		var req struct {
			Key string `json:"key"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(strings.TrimSpace(req.Key)) < 8 || len(req.Key) > 256 {
			http.Error(w, "Geçersiz API anahtarı", 400)
			return
		}
		if e := saveTrafficKey(strings.TrimSpace(req.Key)); e != nil {
			http.Error(w, "Anahtar kaydedilemedi: "+e.Error(), 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"saved": true})
	case "DELETE":
		path, e := secretFile()
		if e != nil {
			http.Error(w, "Silinemedi", 500)
			return
		}
		trafficKeyMu.Lock()
		e = os.Remove(path)
		trafficKeyMu.Unlock()
		if e != nil && !os.IsNotExist(e) {
			http.Error(w, "Silinemedi", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"saved": false})
	default:
		http.Error(w, "Desteklenmeyen yöntem", 405)
	}
}
func traffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	// v6: Anahtar artık istemciden kabul edilmez; yalnız DPAPI ile saklanan anahtar kullanılır.
	var in struct {
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || !validLatLon(in.Lat, in.Lon) {
		http.Error(w, "Koordinat geçersiz", 400)
		return
	}
	key, e := loadTrafficKey()
	if e != nil || len(key) < 8 || len(key) > 256 {
		http.Error(w, "Önce TomTom anahtarını Ayarlar bölümünde güvenli kaydet", 400)
		return
	}
	u := fmt.Sprintf("%s/traffic/services/4/flowSegmentData/absolute/10/json?point=%.5f,%.5f&unit=KMPH&key=%s", tomtomBase, in.Lat, in.Lon, url.QueryEscape(key))
	req, _ := http.NewRequestWithContext(r.Context(), "GET", u, nil)
	resp, err := httpClient.Do(req)
	if err != nil {
		// Hata metni URL (dolayısıyla anahtar) içerebileceği için kullanıcıya/loga aktarılmaz.
		http.Error(w, "Trafik servisine erişilemedi (bağlantı veya zaman aşımı)", 502)
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 300000))
	if resp.StatusCode != 200 {
		msg := "Trafik API yanıtı: " + strconv.Itoa(resp.StatusCode)
		switch resp.StatusCode {
		case 403:
			msg += " (anahtar geçersiz veya yetkisiz)"
		case 429:
			msg += " (TomTom kota/hız sınırı)"
		}
		http.Error(w, msg, 502)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Data-Fetched", time.Now().UTC().Format(time.RFC3339))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

var tomtomBase = "https://api.tomtom.com"

func validLatLon(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) && !math.IsInf(lat, 0) && !math.IsInf(lon, 0) && math.Abs(lat) <= 90 && math.Abs(lon) <= 180
}

const appVersion = "6.5-dev"

func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		b, _ := assets.ReadFile("index.html")
		_, _ = w.Write(b)
	})
	for _, name := range []string{"navcore.js", "nav.js", "osintcore.js", "osint.js"} {
		file := "web/" + name
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			b, err := assets.ReadFile(file)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(b)
		})
	}
	mux.HandleFunc("/api/aircraft", flight)
	mux.HandleFunc("/api/satellites", sats)
	mux.HandleFunc("/api/earthquakes", earthquakes)
	mux.HandleFunc("/api/events", naturalEvents)
	mux.HandleFunc("/api/towers", towers)
	mux.HandleFunc("/api/route", route)
	mux.HandleFunc("/api/news", news)
	mux.HandleFunc("/api/airports", airports)
	mux.HandleFunc("/api/population", population)
	mux.HandleFunc("/api/population-area", populationArea)
	// Kasten kaldırılan modüller: AIS/denizcilik, yağış radarı, internet altyapısı/OONI, denizaltı kabloları.
	mux.HandleFunc("/api/weather", weather)
	mux.HandleFunc("/api/place", placeInfo)
	mux.HandleFunc("/api/saved", savedHandler)
	mux.HandleFunc("/api/observations", observationHandler)
	mux.HandleFunc("/api/flight-history", flightHistory)
	mux.HandleFunc("/api/ollama-models", ollamaModels)
	mux.HandleFunc("/api/ollama-analyze", ollamaAnalyze)
	mux.HandleFunc("/api/ai-ask", aiAsk)
	mux.HandleFunc("/api/traffic", traffic)
	mux.HandleFunc("/api/road-safety", roadSafety)
	mux.HandleFunc("/api/route-safety", routeSafety)
	mux.HandleFunc("/api/traffic-settings", settingsTraffic)
	mux.HandleFunc("/api/overpass-settings", overpassSettingsHandler)
	// v6.1 OSINT
	mux.HandleFunc("/api/eq-tr", earthquakesTR)
	mux.HandleFunc("/api/firms", firms)
	mux.HandleFunc("/api/wayback/releases", waybackList)
	mux.HandleFunc("/api/wayback/meta", waybackMeta)
	mux.HandleFunc("/api/gdelt-events", gdeltEvents)
	mux.HandleFunc("/api/gdacs", gdacs)
	mux.HandleFunc("/api/mil-aircraft", militaryAircraft)
	mux.HandleFunc("/api/population-circle", populationCircle)
	mux.HandleFunc("/api/tower-population", towerPopulation)
	mux.HandleFunc("/api/osm-changes", osmChanges)
	mux.HandleFunc("/api/keys", keysHandler)
	mux.HandleFunc("/api/cases", casesHandler)
	mux.HandleFunc("/api/evidence", evidenceHandler)
	mux.HandleFunc("/api/archive", archiveHandler)
	mux.HandleFunc("/api/traffic-tile/", trafficTile)
	mux.HandleFunc("/api/opencellid/status", ocidStatus)
	mux.HandleFunc("/api/boundary", boundary)
	mux.HandleFunc("/api/diag", diagHandler)
	mux.HandleFunc("/api/opencellid/download", ocidDownload)
	mux.HandleFunc("/api/opencellid/import-file", ocidImportFile)
	mux.HandleFunc("/api/opencellid/cells", ocidCells)
	mux.HandleFunc("/api/traffic-incidents", trafficIncidents)
	mux.HandleFunc("/api/traffic-eta", trafficETA)
	mux.HandleFunc("/api/ai-summarize", aiSummarize)
	mux.HandleFunc("/api/location-search", searchLocation)
	mux.HandleFunc("/api/road-routes", roadRoutes)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "app": "osint-atlas-tr", "version": appVersion, "time": time.Now().UTC().Format(time.RFC3339)})
	})
	return mux
}

func main() {
	port := flag.String("port", "", "İsteğe bağlı localhost portu")
	flag.Parse()
	// İsteğe bağlı taşınabilir/test veri klasörü (varsayılan: %AppData%\OSINT-Atlas-TR).
	if d := strings.TrimSpace(os.Getenv("ATLAS_DATA_DIR")); d != "" {
		dataDirOverride = d
	}
	setupLogging()
	// Tek örnek: aynı veri klasörünü kullanan bir Atlas zaten çalışıyorsa onu aç, ikinci sunucu başlatma.
	if u, ok := runningInstance(); ok && *port == "" {
		fmt.Println("OSINT Atlas TR zaten çalışıyor: " + u + " — mevcut pencere açılıyor.")
		log.Printf("İkinci açılış: mevcut örneğe yönlendirildi (%s)", u)
		if os.Getenv("ATLAS_NO_BROWSER") == "" {
			browser(u)
		}
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if *port != "" {
		listener, err = net.Listen("tcp", "127.0.0.1:"+*port)
	}
	if err != nil {
		log.Printf("Port hatası: %v", err)
		fmt.Println("Port hatası:", err, " — Enter ile kapat.")
		fmt.Scanln()
		os.Exit(1)
	}
	addr := listener.Addr().String()
	_, portStr, _ := net.SplitHostPort(addr)
	writeInstance(portStr)
	defer removeInstance()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		removeInstance()
		log.Printf("Kapatılıyor")
		os.Exit(0)
	}()
	startJanitor()
	handler := recoverMW(localGuard(newMux(), portStr))
	url := "http://" + addr
	log.Printf("OSINT Atlas TR v%s başladı: %s · veri klasörü %s", appVersion, url, dataDir())
	fmt.Println("Kapatmak için Ctrl+C tuşlarına basın veya bu pencereyi kapatın. Veriler gerçek kaynaklardan alınır ve gecikmeli olabilir.")
	if os.Getenv("ATLAS_NO_BROWSER") == "" {
		go browser(url)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
	if err := srv.Serve(listener); err != nil && !strings.Contains(err.Error(), "closed") {
		log.Fatal(err)
	}
}
