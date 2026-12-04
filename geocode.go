package main

// v6: Yer arama. Nominatim sonuçları sunucuda sınıflandırılır; hiçbir geçerli sonuç
// "idari nesne" olduğu için listeden atılmaz. Şehir merkezi kipinde merkez olma güveni
// açıkça etiketlenir; il/ilçe sınırının geometrik merkezi "merkez" diye sunulmaz.
//
// Not (canlı ölçüm, 14.11.2026): Nominatim jsonv2 alanı "category"dir ("class" değil).
// v5.9 arayüzü p.class aradığı için merkez filtresi hiç çalışmıyordu.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var nominatimBase = "https://nominatim.openstreetmap.org"

// Nominatim kullanım politikası: en fazla 1 istek/sn.
var nominatimInterval = 1150 * time.Millisecond

type nominatimPlace struct {
	PlaceID     int64             `json:"place_id"`
	OsmType     string            `json:"osm_type"`
	OsmID       int64             `json:"osm_id"`
	Lat         string            `json:"lat"`
	Lon         string            `json:"lon"`
	Category    string            `json:"category"`
	Class       string            `json:"class"`
	Type        string            `json:"type"`
	AddressType string            `json:"addresstype"`
	PlaceRank   int               `json:"place_rank"`
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Address     map[string]string `json:"address"`
}

func (p nominatimPlace) cat() string {
	if p.Category != "" {
		return p.Category
	}
	return p.Class
}

type placeCandidate struct {
	Label         string  `json:"label"`
	DisplayName   string  `json:"displayName"`
	Lat           float64 `json:"lat"`
	Lon           float64 `json:"lon"`
	Kind          string  `json:"kind"`
	KindLabel     string  `json:"kindLabel"`
	CenterQuality string  `json:"centerQuality"` // verified | likely | not_center | n/a
	Note          string  `json:"note"`
	OsmType       string  `json:"osmType"`
	OsmID         int64   `json:"osmId"`
	OsmURL        string  `json:"osmUrl"`
	score         int
	order         int
}

var settlementTypes = map[string]bool{"city": true, "town": true, "village": true, "municipality": true, "hamlet": true, "suburb": false}

// classifyPlace: tek bir Nominatim kaydını tür ve merkez güveniyle etiketler.
func classifyPlace(p nominatimPlace, order int) (placeCandidate, bool) {
	lat, e1 := strconv.ParseFloat(p.Lat, 64)
	lon, e2 := strconv.ParseFloat(p.Lon, 64)
	if e1 != nil || e2 != nil || !validLatLon(lat, lon) {
		return placeCandidate{}, false
	}
	c := placeCandidate{DisplayName: p.DisplayName, Lat: lat, Lon: lon, OsmType: p.OsmType, OsmID: p.OsmID, order: order,
		OsmURL: fmt.Sprintf("https://www.openstreetmap.org/%s/%d", p.OsmType, p.OsmID)}
	name := p.Name
	if name == "" {
		name = strings.Split(p.DisplayName, ",")[0]
	}
	c.Label = name
	cat, typ, at := p.cat(), p.Type, p.AddressType
	switch {
	case cat == "place" && settlementTypes[typ]:
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "settlement", "Yerleşim merkezi (OSM yer noktası)", "verified", 100
		if p.OsmType != "node" {
			c.CenterQuality, c.score = "likely", 88
			c.KindLabel = "Yerleşim kaydı (alan)"
		}
		if typ == "village" || typ == "hamlet" {
			c.score -= 15
		}
	case cat == "boundary" && (at == "city" || at == "town" || at == "village" || at == "municipality"):
		// Türkiye'de "Kilis Merkez", "Kadirli İlçe Merkezi" gibi yerleşim sınırları.
		// Nominatim bu sınırlar için çoğunlukla bağlı yerleşim noktasının koordinatını verir.
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "settlement_boundary", "Yerleşim/belediye sınırı (merkez olası)", "likely", 90
		c.Note = "Koordinat sınırın bağlı yerleşim noktası veya merkezidir; haritada doğrulayın."
	case cat == "boundary" && (at == "province" || at == "state" || at == "county" || at == "district" || at == "region" || at == "country"):
		lbl := map[string]string{"province": "İl sınırı", "state": "İl/eyalet sınırı", "county": "İlçe sınırı", "district": "İlçe sınırı", "region": "Bölge sınırı", "country": "Ülke"}[at]
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "admin_area", lbl+" (idari alan)", "not_center", 20
		c.Note = "Bu nokta idari alanın geometrik merkezidir; şehir/ilçe merkezi DEĞİLDİR."
	case cat == "place" && (typ == "neighbourhood" || typ == "suburb" || typ == "quarter" || typ == "city_block"):
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "neighbourhood", "Mahalle / semt", "n/a", 40
	case cat == "highway":
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "road", "Yol / sokak", "n/a", 30
	case cat == "building" || cat == "place" && typ == "house" || p.Address["house_number"] != "":
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "address", "Adres / bina", "n/a", 35
	default:
		c.Kind, c.KindLabel, c.CenterQuality, c.score = "poi", "Yer / tesis ("+cat+"/"+typ+")", "n/a", 25
	}
	return c, true
}

// rankCandidates: merkez kipinde merkez güvenine göre, değilse Nominatim sırasına göre dizer.
// Hiçbir kayıt atılmaz; yalnızca aynı OSM nesnesi tekrarı birleştirilir.
func rankCandidates(in []placeCandidate, centerMode bool) []placeCandidate {
	seen := map[string]bool{}
	out := make([]placeCandidate, 0, len(in))
	for _, c := range in {
		k := fmt.Sprintf("%s/%d/%.5f/%.5f", c.OsmType, c.OsmID, c.Lat, c.Lon)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	if centerMode {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].score != out[j].score {
				return out[i].score > out[j].score
			}
			return out[i].order < out[j].order
		})
	}
	return out
}

func nominatimSearch(ctx context.Context, q string, trOnly bool) ([]nominatimPlace, time.Time, error) {
	key := "geocode_v6_" + strings.ToLower(q) + "_" + strconv.FormatBool(trOnly)
	cache.Lock()
	old, ok := cache.m[key]
	cache.Unlock()
	var body []byte
	at := time.Now()
	if ok && time.Since(old.at) < 7*24*time.Hour {
		body, at = old.data, old.at
	} else {
		placeGate.Lock()
		if delay := time.Until(placeGate.last.Add(nominatimInterval)); delay > 0 {
			time.Sleep(delay)
		}
		placeGate.last = time.Now()
		placeGate.Unlock()
		endpoint := nominatimBase + "/search?format=jsonv2&addressdetails=1&limit=20&dedupe=0&namedetails=0&accept-language=tr&q=" + url.QueryEscape(q)
		if trOnly {
			endpoint += "&countrycodes=tr"
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
		req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research mapping; github.com/olcayto-akbudak)")
		req.Header.Set("Accept-Language", "tr-TR,tr;q=0.9")
		res, err := httpClient.Do(req)
		if err != nil {
			return nil, at, fmt.Errorf("Yer arama hizmetine erişilemiyor (Nominatim)")
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500000))
		if res.StatusCode != 200 {
			return nil, at, fmt.Errorf("Yer arama hizmeti yanıtı: HTTP %d", res.StatusCode)
		}
		body = b
		cache.Lock()
		cache.m[key] = entry{at: at, data: b, status: 200}
		cache.Unlock()
	}
	var places []nominatimPlace
	if err := json.Unmarshal(body, &places); err != nil {
		return nil, at, fmt.Errorf("Yer arama yanıtı çözümlenemedi")
	}
	return places, at, nil
}

// resolveAdminCentre: il/ilçe sınırı için OSM "admin_centre" (yoksa "label") üyesini bulur.
func resolveAdminCentre(ctx context.Context, relID int64) (*placeCandidate, error) {
	q := fmt.Sprintf(`[out:json][timeout:10];rel(%d);node(r:"admin_centre");out tags;rel(%d);node(r:"label");out tags;`, relID, relID)
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	res, err := overpassQuery(ctx, q, 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	var d struct {
		Elements []struct {
			ID   int64             `json:"id"`
			Lat  float64           `json:"lat"`
			Lon  float64           `json:"lon"`
			Tags map[string]string `json:"tags"`
		} `json:"elements"`
	}
	if json.Unmarshal(res.Body, &d) != nil || len(d.Elements) == 0 {
		return nil, fmt.Errorf("admin_centre yok")
	}
	e := d.Elements[0]
	name := e.Tags["name:tr"]
	if name == "" {
		name = e.Tags["name"]
	}
	return &placeCandidate{Label: name, DisplayName: name + " (idari merkez, OSM admin_centre)", Lat: e.Lat, Lon: e.Lon,
		Kind: "admin_centre", KindLabel: "İdari merkez (OSM admin_centre üyesi)", CenterQuality: "verified", score: 95,
		OsmType: "node", OsmID: e.ID, OsmURL: fmt.Sprintf("https://www.openstreetmap.org/node/%d", e.ID)}, nil
}

type locationSearchResult struct {
	Query      string           `json:"query"`
	Mode       string           `json:"mode"`
	Fetched    string           `json:"fetched"`
	Source     string           `json:"source"`
	Candidates []placeCandidate `json:"candidates"`
	Notice     string           `json:"notice"`
}

func locateCandidates(ctx context.Context, q string, centerMode, trOnly bool) (*locationSearchResult, error) {
	places, at, err := nominatimSearch(ctx, q, trOnly)
	if err != nil {
		return nil, err
	}
	cands := make([]placeCandidate, 0, len(places)+2)
	hasCenter := false
	for i, p := range places {
		if c, ok := classifyPlace(p, i); ok {
			cands = append(cands, c)
			if c.CenterQuality == "verified" || c.CenterQuality == "likely" {
				hasCenter = true
			}
		}
	}
	notice := ""
	if centerMode && !hasCenter {
		// Yalnız idari alanlar döndüyse en fazla 2 sınır için gerçek idari merkezi sorgula.
		resolved := 0
		for _, c := range cands {
			if c.Kind != "admin_area" || c.OsmType != "relation" || resolved >= 2 {
				continue
			}
			resolved++
			if ac, err := resolveAdminCentre(ctx, c.OsmID); err == nil {
				ac.order = c.order
				ac.Note = c.KindLabel + " " + c.Label + " için OSM'de kayıtlı idari merkez."
				cands = append(cands, *ac)
				hasCenter = true
			}
		}
		if !hasCenter {
			notice = "Bu aramada doğrulanmış şehir/ilçe merkezi bulunamadı. Listelenen idari alan noktaları merkez değildir; daha ayrıntılı ad (ör. \"Kadirli İlçe Merkezi\") deneyin veya haritadan seçin."
		}
	}
	mode := "all"
	if centerMode {
		mode = "center"
	}
	return &locationSearchResult{Query: q, Mode: mode, Fetched: at.UTC().Format(time.RFC3339), Source: "OpenStreetMap / Nominatim",
		Candidates: rankCandidates(cands, centerMode), Notice: notice}, nil
}

func searchLocation(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) < 2 || len(q) > 180 {
		http.Error(w, "Yer adı 2–180 karakter olmalıdır", 400)
		return
	}
	centerMode := r.URL.Query().Get("center") == "1"
	trOnly := r.URL.Query().Get("tr") != "0"
	res, err := locateCandidates(r.Context(), q, centerMode, trOnly)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(res)
}

// bestCenter: AI yönlendiricisi ve testler için tek en iyi merkez adayı.
func bestCenter(res *locationSearchResult) (*placeCandidate, bool) {
	for i := range res.Candidates {
		c := res.Candidates[i]
		if c.CenterQuality == "verified" || c.CenterQuality == "likely" {
			return &c, true
		}
	}
	return nil, false
}
