package main

// v6 rota ve güzergâh güvenliği.
// - OSRM: ara durak, başlangıç/varış yol ağına eşleme mesafesi doğrulaması, geometri uç kontrolü
// - Güzergâh güvenliği: yalnız istemcinin gönderdiği GERÇEK rota geometrisi parçası boyunca
//   Overpass "around" sorgusu (ardışık noktalar arası en fazla 3 km; düz çizgiyle tüm harita taranmaz)
// - Hız sınırı yoksa uydurulmaz; sabit kamera kayıtları canlı polis konumu değildir.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

var osrmBase = "https://router.project-osrm.org"

func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371008.8
	p := math.Pi / 180
	dlat, dlon := (lat2-lat1)*p, (lon2-lon1)*p
	a := math.Sin(dlat/2)*math.Sin(dlat/2) + math.Cos(lat1*p)*math.Cos(lat2*p)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * R * math.Asin(math.Min(1, math.Sqrt(a)))
}

type osrmStep struct {
	Distance     float64 `json:"distance"`
	Duration     float64 `json:"duration"`
	Name         string  `json:"name"`
	Ref          string  `json:"ref,omitempty"`
	Destinations string  `json:"destinations,omitempty"`
	RotaryName   string  `json:"rotary_name,omitempty"`
	Maneuver     struct {
		Type          string    `json:"type"`
		Modifier      string    `json:"modifier,omitempty"`
		Location      []float64 `json:"location"`
		Exit          int       `json:"exit,omitempty"`
		BearingBefore float64   `json:"bearing_before"`
		BearingAfter  float64   `json:"bearing_after"`
	} `json:"maneuver"`
}

type osrmRoute struct {
	Distance float64 `json:"distance"`
	Duration float64 `json:"duration"`
	Geometry struct {
		Type        string      `json:"type"`
		Coordinates [][]float64 `json:"coordinates"`
	} `json:"geometry"`
	Legs []struct {
		Distance float64    `json:"distance"`
		Duration float64    `json:"duration"`
		Summary  string     `json:"summary"`
		Steps    []osrmStep `json:"steps"`
	} `json:"legs"`
}

type osrmResponse struct {
	Code      string      `json:"code"`
	Message   string      `json:"message"`
	Routes    []osrmRoute `json:"routes"`
	Waypoints []struct {
		Name     string    `json:"name"`
		Location []float64 `json:"location"`
		Distance float64   `json:"distance"`
	} `json:"waypoints"`
}

type routeRequest struct {
	StartLat float64     `json:"startLat"`
	StartLon float64     `json:"startLon"`
	EndLat   float64     `json:"endLat"`
	EndLon   float64     `json:"endLon"`
	Via      [][]float64 `json:"via"` // [[lat,lon],...] en fazla 3
}

type routeValidation struct {
	Waypoints []map[string]interface{} `json:"waypoints"`
	Warnings  []string                 `json:"warnings"`
	OK        bool                     `json:"ok"`
}

func (in *routeRequest) points() ([][2]float64, error) {
	pts := [][2]float64{{in.StartLat, in.StartLon}}
	if len(in.Via) > 3 {
		return nil, fmt.Errorf("En fazla 3 ara durak eklenebilir")
	}
	for _, v := range in.Via {
		if len(v) != 2 {
			return nil, fmt.Errorf("Ara durak koordinatı hatalı")
		}
		pts = append(pts, [2]float64{v[0], v[1]})
	}
	pts = append(pts, [2]float64{in.EndLat, in.EndLon})
	for _, p := range pts {
		if !validLatLon(p[0], p[1]) {
			return nil, fmt.Errorf("Geçersiz koordinat")
		}
	}
	for i := 1; i < len(pts); i++ {
		if haversineM(pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1]) < 1 {
			return nil, fmt.Errorf("Ardışık noktalar (başlangıç/ara durak/varış) farklı olmalı")
		}
	}
	return pts, nil
}

// validateRoute: OSRM'in yol ağına eşleme mesafeleri ve geometrinin uçları istenen noktalarla tutarlı mı?
func validateRoute(pts [][2]float64, resp *osrmResponse) routeValidation {
	v := routeValidation{OK: true, Warnings: []string{}, Waypoints: []map[string]interface{}{}}
	labels := func(i int) string {
		switch {
		case i == 0:
			return "Başlangıç"
		case i == len(pts)-1:
			return "Varış"
		default:
			return fmt.Sprintf("%d. ara durak", i)
		}
	}
	for i, w := range resp.Waypoints {
		if i >= len(pts) {
			break
		}
		v.Waypoints = append(v.Waypoints, map[string]interface{}{"label": labels(i), "road": w.Name, "snapM": math.Round(w.Distance)})
		if w.Distance > 2000 {
			v.OK = false
			v.Warnings = append(v.Warnings, fmt.Sprintf("%s seçilen noktadan %.1f km uzaktaki yola eşlendi; nokta yol ağından uzak (yanlış merkez/idari alan olabilir).", labels(i), w.Distance/1000))
		} else if w.Distance > 300 {
			v.Warnings = append(v.Warnings, fmt.Sprintf("%s en yakın yola %d m uzakta; rota o yoldan başlar/biter.", labels(i), int(w.Distance)))
		}
	}
	for ri, r := range resp.Routes {
		c := r.Geometry.Coordinates
		if len(c) < 2 {
			v.OK = false
			v.Warnings = append(v.Warnings, fmt.Sprintf("%d. güzergâhın geometrisi eksik.", ri+1))
			continue
		}
		s, e := c[0], c[len(c)-1]
		ds := haversineM(pts[0][0], pts[0][1], s[1], s[0])
		de := haversineM(pts[len(pts)-1][0], pts[len(pts)-1][1], e[1], e[0])
		if ds > 2500 || de > 2500 {
			v.OK = false
			v.Warnings = append(v.Warnings, fmt.Sprintf("%d. güzergâhın uçları seçilen başlangıç/varıştan uzak (%.1f / %.1f km).", ri+1, ds/1000, de/1000))
		}
	}
	return v
}

func osrmURL(pts [][2]float64) string {
	coords := make([]string, len(pts))
	for i, p := range pts {
		coords[i] = fmt.Sprintf("%.6f,%.6f", p[1], p[0])
	}
	alt := "true"
	if len(pts) > 2 {
		alt = "false" // OSRM ara duraklı sorguda alternatif üretmez
	}
	return osrmBase + "/route/v1/driving/" + strings.Join(coords, ";") + "?alternatives=" + alt + "&overview=full&geometries=geojson&steps=true"
}

var osrmCodes = map[string]string{
	"NoRoute":   "Bu noktalar arasında araç yolu bulunamadı",
	"NoSegment": "Seçilen noktalardan biri yol ağına eşlenemedi",
	"TooBig":    "İstek çok büyük",
}

func fetchOSRM(ctx context.Context, pts [][2]float64) (*osrmResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", osrmURL(pts), nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (single user local routing)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, &upstreamError{Kind: "timeout", Message: "OSRM rota motoru zaman aşımına uğradı"}
		}
		return nil, &upstreamError{Kind: "network", Message: "Rota motoruna erişilemiyor (internet bağlantısını kontrol edin)"}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	var parsed osrmResponse
	_ = json.Unmarshal(b, &parsed)
	if resp.StatusCode == 429 {
		return nil, &upstreamError{Kind: "rate_limit", Message: "Genel OSRM sunucusu hız sınırı uyguladı; biraz sonra yeniden deneyin"}
	}
	if parsed.Code != "Ok" || len(parsed.Routes) == 0 {
		msg := osrmCodes[parsed.Code]
		if msg == "" {
			msg = "OSRM rota motoru hata verdi (HTTP " + strconv.Itoa(resp.StatusCode) + ")"
		}
		return nil, &upstreamError{Kind: "no_route", Message: msg}
	}
	return &parsed, nil
}

func roadRoutes(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5000)
	var in routeRequest
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "Koordinatlar okunamadı", 400)
		return
	}
	pts, err := in.points()
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	parsed, err := fetchOSRM(r.Context(), pts)
	if err != nil {
		if ue, ok := err.(*upstreamError); ok && ue.Kind == "no_route" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(422)
			_ = json.NewEncoder(w).Encode(ue)
			return
		}
		writeUpstreamError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"source": "OSRM (router.project-osrm.org) / OpenStreetMap", "fetched": time.Now().UTC().Format(time.RFC3339),
		"trafficIncluded": false, "routes": parsed.Routes, "validation": validateRoute(pts, parsed),
		"notice": "Süreler OSRM'in trafiksiz yol hızı tahminidir; canlı trafik ETA'sı değildir. Genel OSRM sunucusu otoyol/ücretli yol hariç tutmayı desteklemez.",
	})
}

// ---- Güzergâh güvenliği (OSM hız sınırı, sabit kamera, ortalama hız koridoru) ----

type osmElement struct {
	Type      string  `json:"type"`
	ID        int64   `json:"id"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Timestamp string  `json:"timestamp"`
	Version   int     `json:"version"`
	Center    *struct {
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	} `json:"center"`
	Members []struct {
		Type string `json:"type"`
		Ref  int64  `json:"ref"`
		Role string `json:"role"`
	} `json:"members"`
	Tags map[string]string `json:"tags"`
}

type safetyRecord struct {
	Kind        string  `json:"kind"` // speed_limit | fixed_camera
	Name        string  `json:"name"`
	Ref         string  `json:"ref,omitempty"`
	Highway     string  `json:"highway,omitempty"`
	Maxspeed    string  `json:"maxspeed,omitempty"`
	MaxForward  string  `json:"maxspeedForward,omitempty"`
	MaxBackward string  `json:"maxspeedBackward,omitempty"`
	MaxType     string  `json:"maxspeedType,omitempty"`
	Direction   string  `json:"direction,omitempty"`
	Enforcement string  `json:"enforcement,omitempty"` // maxspeed | average_speed | ...
	Corridor    string  `json:"corridor,omitempty"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	LastEdit    string  `json:"lastEdit,omitempty"`
	CheckDate   string  `json:"checkDate,omitempty"`
	SourceURL   string  `json:"sourceUrl"`
	DistanceM   int     `json:"distanceM,omitempty"`
}

func firstTag(t map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(t[k]); v != "" {
			return v
		}
	}
	return ""
}

// parseSafety: Overpass yanıtını hız sınırı / kamera / denetim koridoru kayıtlarına dönüştürür.
func parseSafety(raw []byte) (roads, cams []safetyRecord, err error) {
	var d struct {
		Elements []osmElement `json:"elements"`
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		return nil, nil, err
	}
	roads, cams = []safetyRecord{}, []safetyRecord{} // JSON'da null değil [] dönsün
	// Denetim ilişkileri (type=enforcement): üye cihaz düğümlerini koridor türüyle işaretle.
	enfByNode := map[int64][2]string{}
	for _, el := range d.Elements {
		if el.Type != "relation" || el.Tags["type"] != "enforcement" {
			continue
		}
		kind := firstTag(el.Tags, "enforcement")
		name := firstTag(el.Tags, "name:tr", "name", "description")
		for _, m := range el.Members {
			if m.Type == "node" && (m.Role == "device" || m.Role == "from" || m.Role == "to" || m.Role == "") {
				enfByNode[m.Ref] = [2]string{kind, name}
			}
		}
	}
	seen := map[string]bool{}
	for _, el := range d.Elements {
		id := fmt.Sprintf("%s/%d", el.Type, el.ID)
		if seen[id] || el.Type == "relation" {
			continue
		}
		seen[id] = true
		lat, lon := el.Lat, el.Lon
		if el.Center != nil {
			lat, lon = el.Center.Lat, el.Center.Lon
		}
		t := el.Tags
		rec := safetyRecord{Name: firstTag(t, "name:tr", "name"), Ref: t["ref"], Highway: t["highway"], Lat: lat, Lon: lon,
			LastEdit: el.Timestamp, CheckDate: firstTag(t, "check_date:maxspeed", "check_date", "survey:date"),
			SourceURL: "https://www.openstreetmap.org/" + id}
		switch {
		case el.Type == "way":
			rec.Kind = "speed_limit"
			rec.Maxspeed, rec.MaxForward, rec.MaxBackward = t["maxspeed"], t["maxspeed:forward"], t["maxspeed:backward"]
			rec.MaxType = firstTag(t, "maxspeed:type", "source:maxspeed", "zone:maxspeed")
			if rec.Maxspeed == "" && rec.MaxForward == "" && rec.MaxBackward == "" {
				continue // kayıt yoksa sınır uydurulmaz
			}
			roads = append(roads, rec)
		case el.Type == "node" && (t["highway"] == "speed_camera" || t["enforcement"] != "" || enfByNode[el.ID][0] != ""):
			rec.Kind = "fixed_camera"
			rec.Maxspeed = t["maxspeed"]
			rec.Direction = firstTag(t, "direction", "camera:direction", "traffic_sign:direction")
			if e, ok := enfByNode[el.ID]; ok {
				rec.Enforcement, rec.Corridor = e[0], e[1]
			}
			if rec.Enforcement == "" {
				rec.Enforcement = t["enforcement"]
			}
			cams = append(cams, rec)
		}
	}
	return roads, cams, nil
}

// validateChunk: parça noktaları gerçek bir yol geometrisi gibi sık olmalı (en fazla 3 km aralık).
func validateChunk(points [][]float64) (string, error) {
	if len(points) < 2 || len(points) > 160 {
		return "", fmt.Errorf("Parça başına 2–160 güzergâh noktası gerekli")
	}
	parts := make([]string, 0, len(points))
	for i, p := range points {
		if len(p) != 2 || !validLatLon(p[0], p[1]) {
			return "", fmt.Errorf("Koordinat hatası")
		}
		if i > 0 && haversineM(points[i-1][0], points[i-1][1], p[0], p[1]) > 3000 {
			return "", fmt.Errorf("Güzergâh noktaları arası 3 km'yi aşıyor; rota geometrisi yerine düz çizgi sorgulanmaz")
		}
		parts = append(parts, fmt.Sprintf("%.5f,%.5f", p[0], p[1]))
	}
	return strings.Join(parts, ","), nil
}

func safetyQuery(path string) string {
	// Canlı ölçüm (14.11.2026): düzenli ifade anahtarı + [enforcement] düğüm taraması 60 noktalık parçada
	// 40 sn'yi aştı; sade sorgu 28 sn. Bu yüzden sade filtre + kısa parça (istemci ≤40 nokta / ≤12 km) kullanılır.
	// Ortalama hız koridorları kamera düğümlerinin üye olduğu enforcement ilişkilerinden (ucuz bn araması) bulunur.
	return fmt.Sprintf(`[out:json][timeout:30];(way(around:25,%s)[highway][maxspeed];node(around:45,%s)[highway=speed_camera];)->.a;.a out tags center meta;node.a->.n;rel(bn.n)[type=enforcement];out body meta;`, path, path)
}

func routeSafety(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST gerekli", 405)
		return
	}
	var in struct {
		Points [][]float64 `json:"points"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 40000)).Decode(&in); err != nil {
		http.Error(w, "Güzergâh parçası okunamadı", 400)
		return
	}
	path, err := validateChunk(in.Points)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	res, err := overpassQuery(r.Context(), safetyQuery(path), routeSafetyTTL())
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	roads, cams, err := parseSafety(res.Body)
	if err != nil {
		writeUpstreamError(w, &upstreamError{Kind: "invalid", Message: upstreamMessages["invalid"]})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"roads": roads, "fixedCameras": cams, "queriedAt": res.At.UTC().Format(time.RFC3339),
		"server": res.Server, "cached": res.Cached, "stale": res.Stale, "failKind": res.FailKind, "source": "OpenStreetMap / Overpass",
		"notice": "Kayıtlar rota geometrisine 25–45 m yakınlık eşleşmesidir; doğrulanmış canlı polis devriyesi veya geçerli levha garantisi değildir."})
}

// roadSafety: tek nokta çevresi (eski uyumluluk).
func roadSafety(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "GET gerekli", 405)
		return
	}
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil || !validLatLon(lat, lon) {
		http.Error(w, "Koordinatlar geçersiz", 400)
		return
	}
	q := fmt.Sprintf(`[out:json][timeout:15];(way(around:200,%.5f,%.5f)[highway][maxspeed];node(around:1800,%.5f,%.5f)[highway=speed_camera];)->.a;.a out tags center meta;node.a->.n;rel(bn.n)[type=enforcement];out body meta;`, lat, lon, lat, lon)
	res, err := overpassQuery(r.Context(), q, 15*time.Minute)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	roads, cams, err := parseSafety(res.Body)
	if err != nil {
		writeUpstreamError(w, &upstreamError{Kind: "invalid", Message: upstreamMessages["invalid"]})
		return
	}
	for _, list := range [][]safetyRecord{roads, cams} {
		for i := range list {
			list[i].DistanceM = int(haversineM(lat, lon, list[i].Lat, list[i].Lon) + .5)
		}
	}
	sort.Slice(roads, func(i, j int) bool { return roads[i].DistanceM < roads[j].DistanceM })
	sort.Slice(cams, func(i, j int) bool { return cams[i].DistanceM < cams[j].DistanceM })
	if len(roads) > 8 {
		roads = roads[:8]
	}
	if len(cams) > 40 {
		cams = cams[:40]
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"roads": roads, "fixedCameras": cams, "queriedAt": res.At.UTC().Format(time.RFC3339), "source": "OpenStreetMap / Overpass",
		"notice": "OSM kayıtları eksik veya eski olabilir. Hız sınırında yol üzerindeki güncel levhalar ve mevzuat esastır. Kamera kayıtları canlı polis konumu değildir."})
}
