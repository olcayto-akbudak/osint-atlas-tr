package main

// v6.1: OSINT veri kaynakları. Her uç nokta kaynak, alınma zamanı ve sınırlama notu döndürür.
// Kaynak biçimleri 14.11.2026'da canlı ölçüldü (bkz. DURUM_RAPORU.md):
//   AFAD apiv2 (saatler UTC), Kandilli lst0.asp (Windows-1254, saatler TSİ), NASA FIRMS (MAP_KEY),
//   Esri Wayback config + metadata, GDELT 2.0 olay dosyaları (15 dk), GDACS, adsb.lol /v2/mil, WorldPop.
// Kapalı/erişilemez bulunanlar: GDELT GEO API (404), ReliefWeb (kayıtsız uygulamaya 406).

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	afadBase      = "https://deprem.afad.gov.tr"
	kandilliURL   = "http://www.koeri.boun.edu.tr/scripts/lst0.asp"
	firmsBase     = "https://firms.modaps.eosdis.nasa.gov"
	waybackConfig = "https://s3-us-west-2.amazonaws.com/config.maptiles.arcgis.com/waybackconfig.json"
	gdeltBase     = "http://data.gdeltproject.org/gdeltv2"
	gdacsURL      = "https://www.gdacs.org/gdacsapi/api/events/geteventlist/SEARCH"
	adsbMilURL    = "https://api.adsb.lol/v2/mil"
	worldpopURL   = "https://api.worldpop.org/v3/population"
	archiveBase   = "https://archive.org"
	spnBase       = "https://web.archive.org"
)

var tsi = time.FixedZone("TSİ", 3*3600)

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// fetchCached: basit GET + bellek önbelleği (anahtar içeren URL'ler hata metnine yazılmaz).
func fetchCached(ctx context.Context, key, u string, ttl time.Duration, limit int64, hdr map[string]string) ([]byte, time.Time, error) {
	cache.Lock()
	old, ok := cache.m[key]
	cache.Unlock()
	if ok && time.Since(old.at) < ttl {
		return old.data, old.at, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research)")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ok {
			return old.data, old.at, nil
		}
		if ctx.Err() == context.DeadlineExceeded {
			return nil, time.Time{}, fmt.Errorf("kaynak zaman aşımına uğradı")
		}
		return nil, time.Time{}, fmt.Errorf("kaynağa bağlanılamadı")
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	if resp.StatusCode != 200 {
		if ok {
			return old.data, old.at, nil
		}
		return b, time.Time{}, fmt.Errorf("kaynak HTTP %d", resp.StatusCode)
	}
	now := time.Now()
	cache.Lock()
	cache.m[key] = entry{at: now, data: b, status: 200}
	cache.Unlock()
	return b, now, nil
}

func qFloat(r *http.Request, k string) (float64, bool) {
	v, err := strconv.ParseFloat(r.URL.Query().Get(k), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func bboxParam(r *http.Request, maxDeg float64) (s, w, n, e float64, err error) {
	var ok [4]bool
	s, ok[0] = qFloat(r, "south")
	w, ok[1] = qFloat(r, "west")
	n, ok[2] = qFloat(r, "north")
	e, ok[3] = qFloat(r, "east")
	if !ok[0] || !ok[1] || !ok[2] || !ok[3] || !validLatLon(s, w) || !validLatLon(n, e) || n <= s || e <= w {
		return 0, 0, 0, 0, fmt.Errorf("Geçersiz harita sınırları")
	}
	if n-s > maxDeg || e-w > maxDeg {
		return 0, 0, 0, 0, fmt.Errorf("Alan çok geniş: en fazla %.2f° × %.2f° (haritayı yakınlaştırın)", maxDeg, maxDeg)
	}
	return
}

// ---------------- Depremler: AFAD + Kandilli ----------------

type quake struct {
	Time    string  `json:"time"` // UTC RFC3339
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	DepthKm float64 `json:"depthKm"`
	Mag     float64 `json:"mag"`
	MagType string  `json:"magType"`
	Place   string  `json:"place"`
	Source  string  `json:"source"`
	Quality string  `json:"quality,omitempty"`
	ID      string  `json:"id,omitempty"`
}

// decode1254: Kandilli sayfası Windows-1254 kodludur; Türkçe harfleri UTF-8'e çevirir.
func decode1254(b []byte) string {
	special := map[byte]rune{0xD0: 'Ğ', 0xDD: 'İ', 0xDE: 'Ş', 0xF0: 'ğ', 0xFD: 'ı', 0xFE: 'ş', 0x80: '€', 0x8A: 'Š', 0x9A: 'š', 0x8C: 'Œ', 0x9C: 'œ', 0x9F: 'Ÿ', 0x96: '–', 0x97: '—', 0x91: '‘', 0x92: '’', 0x93: '“', 0x94: '”'}
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c < 0x80 {
			sb.WriteByte(c)
		} else if r, ok := special[c]; ok {
			sb.WriteRune(r)
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

var kandilliLine = regexp.MustCompile(`^(\d{4}\.\d{2}\.\d{2}) (\d{2}:\d{2}:\d{2})\s+(-?[\d.]+)\s+(-?[\d.]+)\s+([\d.]+)\s+(\S+)\s+(\S+)\s+(\S+)\s+(.+?)\s{2,}(\S.*?)\s*$`)

func parseKandilli(raw []byte) []quake {
	out := []quake{}
	for _, line := range strings.Split(decode1254(raw), "\n") {
		m := kandilliLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		t, err := time.ParseInLocation("2006.01.02 15:04:05", m[1]+" "+m[2], tsi)
		lat, e1 := strconv.ParseFloat(m[3], 64)
		lon, e2 := strconv.ParseFloat(m[4], 64)
		dep, _ := strconv.ParseFloat(m[5], 64)
		if err != nil || e1 != nil || e2 != nil || !validLatLon(lat, lon) {
			continue
		}
		q := quake{Time: t.UTC().Format(time.RFC3339), Lat: lat, Lon: lon, DepthKm: dep, Place: strings.TrimSpace(m[9]), Source: "Kandilli (KRDAE)", Quality: strings.TrimSpace(m[10])}
		// Büyüklük önceliği: Mw > ML > MD (Kandilli "-.-" = yok)
		for _, c := range []struct{ v, t string }{{m[8], "Mw"}, {m[7], "ML"}, {m[6], "MD"}} {
			if f, err := strconv.ParseFloat(c.v, 64); err == nil && f > 0 {
				q.Mag, q.MagType = f, c.t
				break
			}
		}
		if q.MagType != "" {
			out = append(out, q)
		}
	}
	return out
}

func parseAFAD(raw []byte) ([]quake, error) {
	var in []struct {
		EventID   string `json:"eventID"`
		Location  string `json:"location"`
		Latitude  string `json:"latitude"`
		Longitude string `json:"longitude"`
		Depth     string `json:"depth"`
		Type      string `json:"type"`
		Magnitude string `json:"magnitude"`
		Date      string `json:"date"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	out := make([]quake, 0, len(in))
	for _, e := range in {
		lat, e1 := strconv.ParseFloat(e.Latitude, 64)
		lon, e2 := strconv.ParseFloat(e.Longitude, 64)
		mag, e3 := strconv.ParseFloat(e.Magnitude, 64)
		dep, _ := strconv.ParseFloat(e.Depth, 64)
		t, e4 := time.ParseInLocation("2006-01-02T15:04:05", e.Date, time.UTC) // AFAD saatleri UTC (Kandilli ile karşılaştırılarak doğrulandı)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !validLatLon(lat, lon) {
			continue
		}
		out = append(out, quake{Time: t.Format(time.RFC3339), Lat: lat, Lon: lon, DepthKm: dep, Mag: mag, MagType: e.Type, Place: e.Location, Source: "AFAD", ID: e.EventID})
	}
	return out, nil
}

func earthquakesTR(w http.ResponseWriter, r *http.Request) {
	src := r.URL.Query().Get("source")
	hours := 24
	if v, err := strconv.Atoi(r.URL.Query().Get("hours")); err == nil && v >= 1 && v <= 168 {
		hours = v
	}
	minMag := 1.0
	if v, ok := qFloat(r, "minmag"); ok && v >= 0 && v <= 9 {
		minMag = v
	}
	var list []quake
	var at time.Time
	var source, link, notice string
	switch src {
	case "afad":
		now := time.Now().UTC()
		u := fmt.Sprintf("%s/apiv2/event/filter?start=%s&end=%s&format=json&minmag=%.1f&orderby=timedesc&limit=1000", afadBase,
			now.Add(-time.Duration(hours)*time.Hour).Format("2006-01-02T15:04:05"), now.Format("2006-01-02T15:04:05"), minMag)
		b, t, err := fetchCached(r.Context(), fmt.Sprintf("afad_%d_%.1f_%d", hours, minMag, now.Unix()/180), u, 3*time.Minute, 8<<20, nil)
		if err != nil {
			http.Error(w, "AFAD verisi alınamadı: "+err.Error(), 502)
			return
		}
		if list, err = parseAFAD(b); err != nil {
			http.Error(w, "AFAD yanıtı çözümlenemedi", 502)
			return
		}
		at, source, link = t, "AFAD Deprem Dairesi", "https://deprem.afad.gov.tr/last-earthquakes"
		notice = "AFAD saatleri UTC olarak alınır, ekranda yerel saate çevrilir. Bazı kayıtlar sınır ötesi depremlerdir."
	case "kandilli":
		b, t, err := fetchCached(r.Context(), "kandilli_lst0", kandilliURL, 3*time.Minute, 2<<20, nil)
		if err != nil {
			http.Error(w, "Kandilli verisi alınamadı: "+err.Error(), 502)
			return
		}
		cut := time.Now().Add(-time.Duration(hours) * time.Hour)
		for _, q := range parseKandilli(b) {
			qt, _ := time.Parse(time.RFC3339, q.Time)
			if q.Mag >= minMag && qt.After(cut) {
				list = append(list, q)
			}
		}
		at, source, link = t, "Boğaziçi Üni. Kandilli Rasathanesi (KRDAE)", "http://www.koeri.boun.edu.tr/scripts/lst0.asp"
		notice = "Kandilli listesi son ~500 olayı içerir; “İlksel” çözümler sonradan revize edilebilir."
	default:
		http.Error(w, "Kaynak afad veya kandilli olmalı", 400)
		return
	}
	if list == nil {
		list = []quake{}
	}
	writeJSON(w, map[string]interface{}{"quakes": list, "source": source, "sourceUrl": link, "fetched": at.UTC().Format(time.RFC3339), "notice": notice})
}

// ---------------- NASA FIRMS aktif yangın ----------------

var firmsSensors = map[string]string{"VIIRS_SNPP_NRT": "VIIRS S-NPP", "VIIRS_NOAA20_NRT": "VIIRS NOAA-20", "VIIRS_NOAA21_NRT": "VIIRS NOAA-21", "MODIS_NRT": "MODIS"}

type firePoint struct {
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Time       string  `json:"time"`
	Confidence string  `json:"confidence"`
	FRP        float64 `json:"frp"`
	DayNight   string  `json:"daynight"`
	Sensor     string  `json:"sensor"`
}

func parseFIRMS(raw []byte, sensor string) ([]firePoint, error) {
	rd := csv.NewReader(bytes.NewReader(raw))
	rd.FieldsPerRecord = -1
	head, err := rd.Read()
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for i, h := range head {
		idx[strings.TrimSpace(strings.ToLower(h))] = i
	}
	if _, ok := idx["latitude"]; !ok {
		return nil, fmt.Errorf("FIRMS yanıtı beklenen CSV değil: %s", strings.TrimSpace(string(raw[:min(len(raw), 120)])))
	}
	get := func(row []string, k string) string {
		if i, ok := idx[k]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	out := []firePoint{}
	for {
		row, err := rd.Read()
		if err != nil {
			break
		}
		lat, e1 := strconv.ParseFloat(get(row, "latitude"), 64)
		lon, e2 := strconv.ParseFloat(get(row, "longitude"), 64)
		if e1 != nil || e2 != nil || !validLatLon(lat, lon) {
			continue
		}
		hhmm := fmt.Sprintf("%04s", get(row, "acq_time"))
		t, _ := time.Parse("2006-01-02 1504", get(row, "acq_date")+" "+hhmm)
		frp, _ := strconv.ParseFloat(get(row, "frp"), 64)
		conf := get(row, "confidence")
		conf = map[string]string{"l": "düşük", "n": "nominal", "h": "yüksek"}[strings.ToLower(conf)] + func() string {
			if _, err := strconv.Atoi(conf); err == nil {
				return "%" + conf
			}
			return ""
		}()
		out = append(out, firePoint{Lat: lat, Lon: lon, Time: t.UTC().Format(time.RFC3339), Confidence: conf, FRP: frp, DayNight: get(row, "daynight"), Sensor: firmsSensors[sensor]})
	}
	return out, nil
}

func firms(w http.ResponseWriter, r *http.Request) {
	s, wst, n, e, err := bboxParam(r, 10)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	sensor := r.URL.Query().Get("sensor")
	if _, ok := firmsSensors[sensor]; !ok {
		sensor = "VIIRS_SNPP_NRT"
	}
	days := 1
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v >= 1 && v <= 5 {
		days = v
	}
	key, err := loadSecret("firms")
	if err != nil || len(key) < 8 {
		http.Error(w, "NASA FIRMS anahtarı kayıtlı değil. “API anahtarları” kartından ücretsiz MAP_KEY'i kaydedin.", 400)
		return
	}
	area := fmt.Sprintf("%.3f,%.3f,%.3f,%.3f", wst, s, e, n)
	u := fmt.Sprintf("%s/api/area/csv/%s/%s/%s/%d", firmsBase, url.PathEscape(key), sensor, area, days)
	b, at, ferr := fetchCached(r.Context(), "firms_"+sensor+"_"+area+"_"+strconv.Itoa(days), u, 10*time.Minute, 8<<20, nil)
	if ferr != nil {
		msg := "NASA FIRMS verisi alınamadı: " + ferr.Error()
		if bytes.Contains(b, []byte("Invalid MAP_KEY")) {
			msg = "NASA FIRMS anahtarı geçersiz (Invalid MAP_KEY)"
		}
		http.Error(w, msg, 502)
		return
	}
	if bytes.Contains(b[:min(len(b), 200)], []byte("Invalid MAP_KEY")) {
		http.Error(w, "NASA FIRMS anahtarı geçersiz (Invalid MAP_KEY)", 400)
		return
	}
	pts, perr := parseFIRMS(b, sensor)
	if perr != nil {
		http.Error(w, perr.Error(), 502)
		return
	}
	writeJSON(w, map[string]interface{}{"fires": pts, "sensor": firmsSensors[sensor], "days": days, "fetched": at.UTC().Format(time.RFC3339), "source": "NASA FIRMS (LANCE NRT)",
		"notice": "Uydu ısıl anomali tespitidir; her nokta yangın olmayabilir (sanayi, gaz yakma vb.). Gecikme birkaç saattir."})
}

// ---------------- Esri Wayback (tarihli uydu görüntüsü) ----------------

type waybackRelease struct {
	ID       int    `json:"id"`
	Date     string `json:"date"`
	Title    string `json:"title"`
	TileURL  string `json:"tileUrl"`
	Metadata string `json:"metadataUrl"`
}

var waybackDateRe = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})`)

func waybackReleases(ctx context.Context) ([]waybackRelease, time.Time, error) {
	b, at, err := fetchCached(ctx, "wayback_config", waybackConfig, 12*time.Hour, 4<<20, nil)
	if err != nil {
		return nil, at, err
	}
	var cfg map[string]struct {
		ItemTitle        string `json:"itemTitle"`
		ItemURL          string `json:"itemURL"`
		MetadataLayerURL string `json:"metadataLayerUrl"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, at, fmt.Errorf("Wayback yapılandırması çözümlenemedi")
	}
	out := []waybackRelease{}
	for k, v := range cfg {
		id, err := strconv.Atoi(k)
		d := waybackDateRe.FindString(v.ItemTitle)
		if err != nil || d == "" || !strings.HasPrefix(v.ItemURL, "https://wayback.maptiles.arcgis.com/") {
			continue
		}
		t := strings.NewReplacer("{level}", "{z}", "{row}", "{y}", "{col}", "{x}").Replace(v.ItemURL)
		out = append(out, waybackRelease{ID: id, Date: d, Title: v.ItemTitle, TileURL: t, Metadata: v.MetadataLayerURL})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out, at, nil
}

func waybackList(w http.ResponseWriter, r *http.Request) {
	rel, at, err := waybackReleases(r.Context())
	if err != nil {
		http.Error(w, "Esri Wayback listesi alınamadı: "+err.Error(), 502)
		return
	}
	writeJSON(w, map[string]interface{}{"releases": rel, "fetched": at.UTC().Format(time.RFC3339), "source": "Esri World Imagery Wayback",
		"notice": "Sürüm tarihi = Esri'nin yayın tarihidir; görüntünün çekim tarihi bölgeye göre daha eskidir. Noktadaki çekim tarihini “Bu noktanın çekim tarihi” ile sorgulayın."})
}

// waybackMeta: seçilen sürümde, noktadaki görüntünün çekim tarihi/kaynağı/çözünürlüğü.
func waybackMeta(w http.ResponseWriter, r *http.Request) {
	lat, ok1 := qFloat(r, "lat")
	lon, ok2 := qFloat(r, "lon")
	id, _ := strconv.Atoi(r.URL.Query().Get("release"))
	if !ok1 || !ok2 || !validLatLon(lat, lon) {
		http.Error(w, "Koordinat geçersiz", 400)
		return
	}
	rels, _, err := waybackReleases(r.Context())
	if err != nil {
		http.Error(w, "Wayback listesi alınamadı", 502)
		return
	}
	var rel *waybackRelease
	for i := range rels {
		if rels[i].ID == id || (id == 0 && i == 0) {
			rel = &rels[i]
			break
		}
	}
	if rel == nil || !strings.HasPrefix(rel.Metadata, "https://metadata.maptiles.arcgis.com/") {
		http.Error(w, "Sürüm bulunamadı", 400)
		return
	}
	// Katmanlar yüksek çözünürlükten düşüğe: ilk kesişen kayıt o noktadaki görüntüdür.
	for layer := 2; layer <= 13; layer++ {
		u := fmt.Sprintf("%s/%d/query?geometry=%.6f,%.6f&geometryType=esriGeometryPoint&inSR=4326&spatialRel=esriSpatialRelIntersects&outFields=SRC_DATE2,SRC_RES,SRC_ACC,SRC_DESC,NICE_DESC,NICE_NAME&returnGeometry=false&f=json", rel.Metadata, layer, lon, lat)
		b, _, err := fetchCached(r.Context(), fmt.Sprintf("wbmeta_%d_%d_%.4f_%.4f", rel.ID, layer, lat, lon), u, 7*24*time.Hour, 1<<20, nil)
		if err != nil {
			http.Error(w, "Esri metadata servisine erişilemedi", 502)
			return
		}
		var q struct {
			Features []struct {
				Attributes map[string]interface{} `json:"attributes"`
			} `json:"features"`
		}
		if json.Unmarshal(b, &q) != nil || len(q.Features) == 0 {
			continue
		}
		a := q.Features[0].Attributes
		res := map[string]interface{}{"release": rel.ID, "releaseDate": rel.Date, "layer": layer, "provider": a["NICE_DESC"], "product": a["NICE_NAME"], "sensor": a["SRC_DESC"], "resolutionM": a["SRC_RES"], "accuracyM": a["SRC_ACC"], "source": "Esri World Imagery Metadata"}
		if ms, ok := a["SRC_DATE2"].(float64); ok && ms > 0 {
			res["captureDate"] = time.UnixMilli(int64(ms)).UTC().Format("2006-01-02")
		}
		writeJSON(w, res)
		return
	}
	writeJSON(w, map[string]interface{}{"release": rel.ID, "releaseDate": rel.Date, "captureDate": nil, "notice": "Bu noktada çekim tarihi kaydı bulunamadı."})
}

// ---------------- GDELT 2.0 olayları (15 dk) ----------------

var cameoRoot = map[string]string{"01": "Açıklama yapma", "02": "Çağrı/talep", "03": "İş birliği niyeti", "04": "Danışma/görüşme", "05": "Diplomatik iş birliği", "06": "Maddi iş birliği", "07": "Yardım sağlama", "08": "Taviz verme", "09": "Soruşturma", "10": "Talep etme", "11": "Kınama/eleştiri", "12": "Reddetme", "13": "Tehdit", "14": "Protesto", "15": "Güç gösterisi", "16": "İlişkileri azaltma", "17": "Zorlama", "18": "Saldırı", "19": "Silahlı çatışma", "20": "Kitlesel şiddet"}

type gdeltEvent struct {
	ID        string  `json:"id"`
	Root      string  `json:"rootCode"`
	RootLabel string  `json:"category"`
	Quad      int     `json:"quadClass"`
	Goldstein float64 `json:"goldstein"`
	Mentions  int     `json:"mentions"`
	Sources   int     `json:"sources"`
	Tone      float64 `json:"tone"`
	Place     string  `json:"place"`
	Country   string  `json:"country"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Actor1    string  `json:"actor1,omitempty"`
	Actor2    string  `json:"actor2,omitempty"`
	Added     string  `json:"added"`
	URL       string  `json:"url"`
	GeoType   int     `json:"geoType"`
}

func parseGDELTExport(zipBytes []byte) ([]gdeltEvent, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil || len(zr.File) == 0 {
		return nil, fmt.Errorf("GDELT arşivi açılamadı")
	}
	f, err := zr.File[0].Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 40<<20))
	if err != nil {
		return nil, err
	}
	out := []gdeltEvent{}
	for _, line := range strings.Split(string(raw), "\n") {
		c := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(c) != 61 {
			continue
		}
		lat, e1 := strconv.ParseFloat(c[56], 64)
		lon, e2 := strconv.ParseFloat(c[57], 64)
		if e1 != nil || e2 != nil || !validLatLon(lat, lon) || (lat == 0 && lon == 0) {
			continue
		}
		g, _ := strconv.ParseFloat(c[30], 64)
		q, _ := strconv.Atoi(c[29])
		mn, _ := strconv.Atoi(c[31])
		ns, _ := strconv.Atoi(c[32])
		tone, _ := strconv.ParseFloat(c[34], 64)
		gt, _ := strconv.Atoi(c[51])
		added := c[59]
		if t, err := time.Parse("20060102150405", added); err == nil {
			added = t.UTC().Format(time.RFC3339)
		}
		out = append(out, gdeltEvent{ID: c[0], Root: c[28], RootLabel: cameoRoot[c[28]], Quad: q, Goldstein: g, Mentions: mn, Sources: ns, Tone: math.Round(tone*10) / 10,
			Place: c[52], Country: c[53], Lat: lat, Lon: lon, Actor1: c[6], Actor2: c[16], Added: added, URL: c[60], GeoType: gt})
	}
	return out, nil
}

var gdeltStampRe = regexp.MustCompile(`/(\d{14})\.export\.CSV\.zip`)

func gdeltEvents(w http.ResponseWriter, r *http.Request) {
	s, wst, n, e, err := bboxParam(r, 25)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	files := 4 // son 1 saat
	if v, err := strconv.Atoi(r.URL.Query().Get("files")); err == nil && v >= 1 && v <= 8 {
		files = v
	}
	lu, _, err := fetchCached(r.Context(), "gdelt_lastupdate", gdeltBase+"/lastupdate.txt", 5*time.Minute, 4096, nil)
	if err != nil {
		http.Error(w, "GDELT güncelleme listesi alınamadı: "+err.Error(), 502)
		return
	}
	m := gdeltStampRe.FindStringSubmatch(string(lu))
	if m == nil {
		http.Error(w, "GDELT güncelleme listesi beklenen biçimde değil", 502)
		return
	}
	last, _ := time.Parse("20060102150405", m[1])
	events, got, failed := []gdeltEvent{}, []string{}, 0
	for i := 0; i < files; i++ {
		stamp := last.Add(-time.Duration(i) * 15 * time.Minute).Format("20060102150405")
		zb, _, err := fetchCached(r.Context(), "gdelt_"+stamp, gdeltBase+"/"+stamp+".export.CSV.zip", 48*time.Hour, 20<<20, nil)
		if err != nil {
			failed++
			continue
		}
		evs, err := parseGDELTExport(zb)
		if err != nil {
			failed++
			continue
		}
		got = append(got, stamp)
		for _, ev := range evs {
			if ev.Lat >= s && ev.Lat <= n && ev.Lon >= wst && ev.Lon <= e {
				events = append(events, ev)
			}
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Mentions > events[j].Mentions })
	if len(events) > 600 {
		events = events[:600]
	}
	writeJSON(w, map[string]interface{}{"events": events, "files": got, "failedFiles": failed, "source": "GDELT 2.0 Event Database", "fetched": time.Now().UTC().Format(time.RFC3339),
		"notice": "Olaylar haber metinlerinden otomatik çıkarılır; konum çoğu zaman şehir/ülke merkezidir (geoType 1–2 ülke/eyalet düzeyi). Olayın kendisi doğrulanmış değildir; kaynak haberi açın."})
}

// ---------------- GDACS afet uyarıları ----------------

func gdacs(w http.ResponseWriter, r *http.Request) {
	days := 7
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v >= 1 && v <= 30 {
		days = v
	}
	now := time.Now().UTC()
	u := fmt.Sprintf("%s?eventlist=EQ;TC;FL;VO;WF;DR&alertlevel=green;orange;red&fromdate=%s&todate=%s", gdacsURL, now.AddDate(0, 0, -days).Format("2006-01-02"), now.Format("2006-01-02"))
	b, at, err := fetchCached(r.Context(), fmt.Sprintf("gdacs_%d_%s", days, now.Format("2006010215")), u, 15*time.Minute, 12<<20, nil)
	if err != nil {
		http.Error(w, "GDACS verisi alınamadı: "+err.Error(), 502)
		return
	}
	var fc struct {
		Features []struct {
			Geometry struct {
				Type        string    `json:"type"`
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties struct {
				EventType string `json:"eventtype"`
				EventID   int64  `json:"eventid"`
				Name      string `json:"name"`
				HTML      string `json:"htmldescription"`
				Alert     string `json:"alertlevel"`
				Country   string `json:"country"`
				FromDate  string `json:"fromdate"`
				ToDate    string `json:"todate"`
				IsCurrent string `json:"iscurrent"`
				URL       struct {
					Report string `json:"report"`
				} `json:"url"`
				Severity struct {
					Text string `json:"severitytext"`
				} `json:"severitydata"`
			} `json:"properties"`
		} `json:"features"`
	}
	if json.Unmarshal(b, &fc) != nil {
		http.Error(w, "GDACS yanıtı çözümlenemedi", 502)
		return
	}
	types := map[string]string{"EQ": "Deprem", "TC": "Tropikal siklon", "FL": "Sel", "VO": "Volkan", "WF": "Orman yangını", "DR": "Kuraklık"}
	alerts := map[string]string{"Green": "Yeşil", "Orange": "Turuncu", "Red": "Kırmızı"}
	out := []map[string]interface{}{}
	for _, f := range fc.Features {
		c := f.Geometry.Coordinates
		if f.Geometry.Type != "Point" || len(c) < 2 || !validLatLon(c[1], c[0]) {
			continue
		}
		p := f.Properties
		out = append(out, map[string]interface{}{"type": p.EventType, "typeTR": types[p.EventType], "alert": p.Alert, "alertTR": alerts[p.Alert], "name": p.Name, "country": p.Country,
			"severity": p.Severity.Text, "from": p.FromDate, "to": p.ToDate, "lat": c[1], "lon": c[0], "report": p.URL.Report, "id": p.EventID})
	}
	writeJSON(w, map[string]interface{}{"events": out, "days": days, "fetched": at.UTC().Format(time.RFC3339), "source": "GDACS (BM OCHA – AB JRC)",
		"notice": "GDACS uyarı seviyesi modellenmiş insani etki tahminidir; yerel resmi kurum (AFAD vb.) açıklamaları esastır."})
}

// ---------------- Askerî işaretli uçaklar (adsb.lol) ----------------

func militaryAircraft(w http.ResponseWriter, r *http.Request) {
	lat, ok1 := qFloat(r, "lat")
	lon, ok2 := qFloat(r, "lon")
	if !ok1 || !ok2 || !validLatLon(lat, lon) {
		http.Error(w, "Koordinat geçersiz", 400)
		return
	}
	distNM := 250.0
	if v, ok := qFloat(r, "dist"); ok && v >= 20 && v <= 600 {
		distNM = v
	}
	b, at, err := fetchCached(r.Context(), "adsblol_mil", adsbMilURL, 60*time.Second, 12<<20, nil)
	if err != nil {
		http.Error(w, "adsb.lol askeri liste alınamadı: "+err.Error(), 502)
		return
	}
	var d struct {
		AC []map[string]interface{} `json:"ac"`
	}
	if json.Unmarshal(b, &d) != nil {
		http.Error(w, "adsb.lol yanıtı çözümlenemedi", 502)
		return
	}
	out := []map[string]interface{}{}
	for _, a := range d.AC {
		la, ok1 := a["lat"].(float64)
		lo, ok2 := a["lon"].(float64)
		if !ok1 || !ok2 || haversineM(lat, lon, la, lo) > distNM*1852 {
			continue
		}
		keep := map[string]interface{}{}
		for _, k := range []string{"hex", "flight", "r", "t", "desc", "lat", "lon", "alt_baro", "gs", "track", "squawk", "emergency", "seen_pos"} {
			if v, ok := a[k]; ok {
				keep[k] = v
			}
		}
		out = append(out, keep)
	}
	writeJSON(w, map[string]interface{}{"ac": out, "fetched": at.UTC().Format(time.RFC3339), "source": "adsb.lol /v2/mil (dbFlags askeri işareti)",
		"notice": "Askerî sınıflandırma topluluk veritabanının işaretidir; kesin değildir. Transponderi kapalı askeri uçaklar hiçbir açık kaynakta görünmez."})
}

// ---------------- Nüfus: daire (kule/nokta çevresi) ----------------

func circlePolygon(lat, lon, radiusKm float64, n int) [][]float64 {
	ring := make([][]float64, 0, n+1)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		dlat := radiusKm / 110.574 * math.Sin(a)
		dlon := radiusKm / (111.320 * math.Cos(lat*math.Pi/180)) * math.Cos(a)
		ring = append(ring, []float64{lon + dlon, lat + dlat})
	}
	return append(ring, ring[0])
}

func populationCircle(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var in struct {
		Lat, Lon, RadiusKm float64
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || !validLatLon(in.Lat, in.Lon) || math.Abs(in.Lat) > 80 || in.RadiusKm < 0.2 || in.RadiusKm > 15 {
		http.Error(w, "Koordinat veya yarıçap (0,2–15 km) geçersiz", 400)
		return
	}
	key := fmt.Sprintf("popcircle_%.4f_%.4f_%.2f", in.Lat, in.Lon, in.RadiusKm)
	cache.Lock()
	old, ok := cache.m[key]
	cache.Unlock()
	var body []byte
	at := time.Now()
	if ok && time.Since(old.at) < 30*24*time.Hour {
		body, at = old.data, old.at
	} else {
		payload, _ := json.Marshal(map[string]interface{}{"geojson": map[string]interface{}{"type": "Polygon", "coordinates": [][][]float64{circlePolygon(in.Lat, in.Lon, in.RadiusKm, 64)}}, "year": 2025})
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", worldpopURL, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, "WorldPop bağlantı/zaman aşımı", 502)
			return
		}
		defer resp.Body.Close()
		body, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode != 200 {
			http.Error(w, "WorldPop HTTP "+strconv.Itoa(resp.StatusCode), 502)
			return
		}
		cache.Lock()
		cache.m[key] = entry{at: at, data: body, status: 200}
		cache.Unlock()
	}
	var wp map[string]interface{}
	if json.Unmarshal(body, &wp) != nil {
		http.Error(w, "WorldPop yanıtı çözümlenemedi", 502)
		return
	}
	writeJSON(w, map[string]interface{}{"lat": in.Lat, "lon": in.Lon, "radiusKm": in.RadiusKm, "population": wp["total_population"], "areaKm2": wp["area_km2"], "density": wp["population_density"],
		"dataSource": wp["data_source"], "dataYear": wp["data_year"], "fetched": at.UTC().Format(time.RFC3339),
		"notice": "WorldPop 100 m modellenmiş yerleşik nüfus tahminidir. Baz istasyonuna bağlı telefon/abone sayısı, anlık kalabalık veya kapsama alanı DEĞİLDİR; kule kapsamı yön, yükseklik ve araziye bağlıdır."})
}

// ---------------- OSM son değişiklikler (yeni yapı/yol) ----------------

func osmChanges(w http.ResponseWriter, r *http.Request) {
	s, wst, n, e, err := bboxParam(r, 0.06)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	days := 30
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v >= 1 && v <= 365 {
		days = v
	}
	since := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02") + "T00:00:00Z"
	bb := fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", s, wst, n, e)
	q := fmt.Sprintf(`[out:json][timeout:25];(way["building"](newer:"%s")(%s);way["highway"](newer:"%s")(%s);way["landuse"](newer:"%s")(%s);node["amenity"](newer:"%s")(%s););out tags center meta;`, since, bb, since, bb, since, bb, since, bb)
	res, err := overpassQuery(r.Context(), q, time.Hour)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	var d struct {
		Elements []osmElement `json:"elements"`
	}
	if json.Unmarshal(res.Body, &d) != nil {
		writeUpstreamError(w, &upstreamError{Kind: "invalid", Message: upstreamMessages["invalid"]})
		return
	}
	out := []map[string]interface{}{}
	for _, el := range d.Elements {
		lat, lon := el.Lat, el.Lon
		if el.Center != nil {
			lat, lon = el.Center.Lat, el.Center.Lon
		}
		kind := "Diğer"
		switch {
		case el.Tags["building"] != "":
			kind = "Bina"
		case el.Tags["highway"] != "":
			kind = "Yol"
		case el.Tags["landuse"] != "":
			kind = "Arazi kullanımı"
		case el.Tags["amenity"] != "":
			kind = "Tesis"
		}
		// Kişisel profil çıkarılmasın diye düzenleyen kullanıcı adı döndürülmez.
		out = append(out, map[string]interface{}{"kind": kind, "isNew": el.Version == 1, "version": el.Version, "timestamp": el.Timestamp, "lat": lat, "lon": lon,
			"name": firstTag(el.Tags, "name:tr", "name"), "detail": firstTag(el.Tags, "building", "highway", "landuse", "amenity"),
			"url": fmt.Sprintf("https://www.openstreetmap.org/%s/%d/history", el.Type, el.ID)})
	}
	writeJSON(w, map[string]interface{}{"changes": out, "since": since, "fetched": res.At.UTC().Format(time.RFC3339), "server": res.Server, "cached": res.Cached, "stale": res.Stale,
		"source": "OpenStreetMap / Overpass", "notice": "OSM'deki değişiklik haritalama tarihidir, inşaat tarihi değildir. Sürüm 1 = OSM'ye ilk kez eklenen nesne."})
}
