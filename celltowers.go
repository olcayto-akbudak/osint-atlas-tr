package main

// v6.2: Baz istasyonları.
//  A) OSM haberleşme yapıları: görünen alanın tamamı, nokta + alan (nwr), doğrulanmış etiket seti;
//     gözetleme kulesi, minare, aydınlatma direği vb. dışarıda (Kilis ölçümü: 57 gözetleme kulesi, 28 minare OSM'de "tower").
//  B) OpenCellID: ülke dosyası (MCC 286) bir kez indirilir veya elle içe aktarılır; yerel ikili dizinden alan sorgusu.
//     getInBox API'si artık yok (canlı ölçüm: 404). Konumlar ölçümlerden tahmin edilen hücre konumudur, anten yeri değildir.
//     Lisans: CC BY-SA 4.0 — haritada görünür “© OpenCelliD” kaynak gösterimi zorunlu.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------- A) OSM haberleşme yapıları ----------------

var nonTelecomTowerTypes = map[string]bool{"defensive": true, "minaret": true, "bell_tower": true, "observation": true, "lighting": true, "cooling": true, "watchtower": true, "lookout": true, "clock": true, "siren": true, "chimney": true, "water": true, "monument": true, "climbing": true, "bridge": true, "flare": true, "pagoda": true, "cross": true, "power": true}

type osmTower struct {
	ID        string   `json:"id"`
	Lat       float64  `json:"lat"`
	Lon       float64  `json:"lon"`
	Kind      string   `json:"kind"`
	Certain   bool     `json:"certain"`
	Operator  string   `json:"operator,omitempty"`
	Height    string   `json:"height,omitempty"`
	Name      string   `json:"name,omitempty"`
	Services  []string `json:"services"`
	LastEdit  string   `json:"lastEdit,omitempty"`
	SourceURL string   `json:"url"`
}

// classifyTower: haberleşme yapısı mı? (kind, kesinlik, dahil mi)
func classifyTower(t map[string]string) (string, bool, bool) {
	mm, tt := t["man_made"], t["tower:type"]
	services := commServices(t)
	comm := tt == "communication" || len(services) > 0 || t["telecom"] != "" || mm == "antenna" || mm == "communications_tower"
	if nonTelecomTowerTypes[tt] && len(services) == 0 && t["telecom"] == "" {
		return "", false, false
	}
	switch {
	case t["telecom"] != "" && mm == "":
		return "Telekom tesisi (" + t["telecom"] + ")", true, true
	case mm == "communications_tower":
		return "Haberleşme kulesi (büyük)", true, true
	case mm == "antenna":
		return "Anten", true, true
	case mm == "mast" && comm:
		return "Haberleşme direği", true, true
	case mm == "tower" && comm:
		return "Haberleşme kulesi", true, true
	case mm == "mast" && tt == "":
		return "Direk (türü OSM'de belirtilmemiş)", false, true
	case comm:
		return "Haberleşme yapısı", true, true
	}
	return "", false, false
}

func commServices(t map[string]string) []string {
	names := map[string]string{"communication:mobile_phone": "mobil", "communication:television": "TV", "communication:radio": "radyo", "communication:microwave": "mikrodalga", "communication:amateur_radio": "amatör telsiz"}
	out := []string{}
	for k, v := range names {
		if x := t[k]; x != "" && x != "no" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func towers(w http.ResponseWriter, r *http.Request) {
	// v6.3: ?rel=<OSM ilişki kimliği> → şehir/ilçe idari sınırının İÇİ (Overpass area), kutu değil.
	if relStr := r.URL.Query().Get("rel"); relStr != "" {
		rel, err := strconv.ParseInt(relStr, 10, 64)
		if err != nil || rel <= 0 || rel > 99999999999 {
			http.Error(w, "Geçersiz OSM ilişki kimliği", 400)
			return
		}
		q := fmt.Sprintf(`[out:json][timeout:55];area(id:%[1]d)->.a;(nwr["man_made"="mast"](area.a);nwr["tower:type"="communication"](area.a);nwr["man_made"="communications_tower"](area.a);nwr["man_made"="antenna"](area.a);nwr["communication:mobile_phone"](area.a);nwr["telecom"](area.a););out tags center meta 8000;`, 3600000000+rel)
		res, err := overpassQueryT(r.Context(), q, 6*time.Hour, 60*time.Second)
		if err != nil {
			writeUpstreamError(w, err)
			return
		}
		writeTowers(w, res, fmt.Sprintf("relation/%d", rel))
		return
	}
	s, wst, n, e, err := bboxParam(r, 1.5)
	if err != nil {
		// geriye uyumluluk: ?lat&lon → ~10 km kutu
		lat, ok1 := qFloat(r, "lat")
		lon, ok2 := qFloat(r, "lon")
		if !ok1 || !ok2 || !validLatLon(lat, lon) {
			http.Error(w, err.Error()+" (en fazla 1,5°×1,5°; yakınlaştırın)", 400)
			return
		}
		s, wst, n, e = lat-0.09, lon-0.11, lat+0.09, lon+0.11
	}
	bb := fmt.Sprintf("%.3f,%.3f,%.3f,%.3f", s, wst, n, e)
	// Dizinlenmiş tam etiket eşleşmeleri (düzenli ifadeden hızlı); türsüz/haberleşme dışı "tower" sorguda dışarıda kalır.
	q := fmt.Sprintf(`[out:json][timeout:55];(nwr["man_made"="mast"](%[1]s);nwr["tower:type"="communication"](%[1]s);nwr["man_made"="communications_tower"](%[1]s);nwr["man_made"="antenna"](%[1]s);nwr["communication:mobile_phone"](%[1]s);nwr["telecom"](%[1]s););out tags center meta 4000;`, bb)
	// 3 deneme × 60 sn + bekleme ≈ 190 sn < istemci sınırı 200 sn (kullanıcı sunucunun gerçek hata türünü görür)
	res, err := overpassQueryT(r.Context(), q, 6*time.Hour, 60*time.Second)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeTowers(w, res, "bbox:"+bb)

}

func writeTowers(w http.ResponseWriter, res *overpassResult, scope string) {
	var d struct {
		Elements []osmElement `json:"elements"`
	}
	if json.Unmarshal(res.Body, &d) != nil {
		writeUpstreamError(w, &upstreamError{Kind: "invalid", Message: upstreamMessages["invalid"]})
		return
	}
	out, excluded := []osmTower{}, 0
	seen := map[string]bool{}
	for _, el := range d.Elements {
		id := fmt.Sprintf("%s/%d", el.Type, el.ID)
		if seen[id] {
			continue
		}
		seen[id] = true
		kind, certain, ok := classifyTower(el.Tags)
		if !ok {
			excluded++
			continue
		}
		lat, lon := el.Lat, el.Lon
		if el.Center != nil {
			lat, lon = el.Center.Lat, el.Center.Lon
		}
		if !validLatLon(lat, lon) || (lat == 0 && lon == 0) {
			continue
		}
		out = append(out, osmTower{ID: id, Lat: lat, Lon: lon, Kind: kind, Certain: certain, Operator: firstTag(el.Tags, "operator", "owner"), Height: el.Tags["height"],
			Name: firstTag(el.Tags, "name:tr", "name"), Services: commServices(el.Tags), LastEdit: el.Timestamp, SourceURL: "https://www.openstreetmap.org/" + id})
	}
	writeJSON(w, map[string]interface{}{"towers": out, "excluded": excluded, "fetched": res.At.UTC().Format(time.RFC3339), "server": res.Server, "cached": res.Cached, "stale": res.Stale,
		"source": "OpenStreetMap / Overpass", "scope": scope,
		"notice": "OSM gönüllü haritalamasıdır; baz istasyonlarının yalnız küçük bir kısmı kayıtlıdır. Gözetleme kulesi, minare, aydınlatma direği gibi haberleşme dışı yapılar çıkarıldı. Canlı sinyal veya cihaz bilgisi değildir."})
}

// ---------------- B) OpenCellID ----------------

var opencellidBase = "https://opencellid.org"

type cellRec struct {
	Lat, Lon float32
	Radio    uint8 // 1 GSM, 2 UMTS, 3 LTE, 4 NR, 5 CDMA
	MNC      uint16
	Area     uint32
	Cell     uint64
	Range    uint32
	Samples  uint32
	Updated  uint32
}

var radioCodes = map[string]uint8{"GSM": 1, "UMTS": 2, "LTE": 3, "NR": 4, "CDMA": 5}
var radioNames = map[uint8]string{1: "GSM (2G)", 2: "UMTS (3G)", 3: "LTE (4G)", 4: "NR (5G)", 5: "CDMA"}
var trOperators = map[uint16]string{1: "Turkcell", 2: "Vodafone", 3: "Türk Telekom", 4: "Aycell (eski)"}

const cellRecSize = 4 + 4 + 1 + 2 + 4 + 8 + 4 + 4 + 4

type ocidMeta struct {
	ImportedAt string `json:"importedAt"`
	Rows       int    `json:"rows"`
	Skipped    int    `json:"skipped"`
	Source     string `json:"source"`
	MCC        int    `json:"mcc"`
	NewestSeen string `json:"newestSeen,omitempty"`
	OldestSeen string `json:"oldestSeen,omitempty"`
}

var ocid = struct {
	sync.RWMutex
	cells  []cellRec // enleme göre sıralı
	loaded bool
	meta   *ocidMeta
}{}

func ocidPath() string     { return filepath.Join(dataDir(), "opencellid-cells.bin") }
func ocidMetaPath() string { return filepath.Join(dataDir(), "opencellid-meta.json") }

// importCellsCSV: OpenCellID CSV (gzip veya düz) → kayıtlar. Başlık satırı varsa atlanır.
func importCellsCSV(rd io.Reader, onlyMCC int) ([]cellRec, int, error) {
	br := bufio.NewReaderSize(rd, 1<<20)
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, 0, fmt.Errorf("gzip açılamadı")
		}
		defer gz.Close()
		br = bufio.NewReaderSize(gz, 1<<20)
	}
	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true
	out := make([]cellRec, 0, 1<<16)
	skipped := 0
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			skipped++
			if skipped > 1000 && len(out) == 0 {
				return nil, skipped, fmt.Errorf("dosya OpenCellID CSV biçiminde değil")
			}
			continue
		}
		if len(row) < 13 || strings.EqualFold(row[0], "radio") {
			skipped++
			continue
		}
		radio, ok := radioCodes[strings.ToUpper(strings.TrimSpace(row[0]))]
		mcc, e1 := strconv.Atoi(row[1])
		mnc, e2 := strconv.Atoi(row[2])
		area, e3 := strconv.ParseUint(row[3], 10, 32)
		cell, e4 := strconv.ParseUint(row[4], 10, 64)
		lon, e5 := strconv.ParseFloat(row[6], 64)
		lat, e6 := strconv.ParseFloat(row[7], 64)
		rng, _ := strconv.ParseUint(row[8], 10, 32)
		smp, _ := strconv.ParseUint(row[9], 10, 32)
		upd, _ := strconv.ParseUint(row[12], 10, 32)
		if !ok || e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || !validLatLon(lat, lon) || (onlyMCC > 0 && mcc != onlyMCC) || mnc < 0 || mnc > 65535 {
			skipped++
			continue
		}
		out = append(out, cellRec{Lat: float32(lat), Lon: float32(lon), Radio: radio, MNC: uint16(mnc), Area: uint32(area), Cell: cell, Range: uint32(rng), Samples: uint32(smp), Updated: uint32(upd)})
		if len(out) > 8_000_000 {
			return nil, skipped, fmt.Errorf("dosya çok büyük (8 milyon hücre sınırı); ülke dosyası (MCC) kullanın")
		}
	}
	if len(out) == 0 {
		return nil, skipped, fmt.Errorf("geçerli hücre kaydı bulunamadı (MCC %d)", onlyMCC)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Lat < out[j].Lat })
	return out, skipped, nil
}

func writeCells(path string, cells []cellRec) error {
	f, err := os.Create(path + ".tmp")
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	buf := make([]byte, cellRecSize)
	for _, c := range cells {
		le := binary.LittleEndian
		le.PutUint32(buf[0:], math.Float32bits(c.Lat))
		le.PutUint32(buf[4:], math.Float32bits(c.Lon))
		buf[8] = c.Radio
		le.PutUint16(buf[9:], c.MNC)
		le.PutUint32(buf[11:], c.Area)
		le.PutUint64(buf[15:], c.Cell)
		le.PutUint32(buf[23:], c.Range)
		le.PutUint32(buf[27:], c.Samples)
		le.PutUint32(buf[31:], c.Updated)
		if _, err := bw.Write(buf); err != nil {
			f.Close()
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(path+".tmp", path)
}

func readCells(path string) ([]cellRec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b)%cellRecSize != 0 {
		return nil, fmt.Errorf("hücre dizini bozuk")
	}
	le := binary.LittleEndian
	out := make([]cellRec, len(b)/cellRecSize)
	for i := range out {
		p := b[i*cellRecSize:]
		out[i] = cellRec{Lat: math.Float32frombits(le.Uint32(p[0:])), Lon: math.Float32frombits(le.Uint32(p[4:])), Radio: p[8], MNC: le.Uint16(p[9:]), Area: le.Uint32(p[11:]),
			Cell: le.Uint64(p[15:]), Range: le.Uint32(p[23:]), Samples: le.Uint32(p[27:]), Updated: le.Uint32(p[31:])}
	}
	return out, nil
}

func ocidLoad() ([]cellRec, *ocidMeta) {
	ocid.RLock()
	if ocid.loaded {
		defer ocid.RUnlock()
		return ocid.cells, ocid.meta
	}
	ocid.RUnlock()
	ocid.Lock()
	defer ocid.Unlock()
	if !ocid.loaded {
		ocid.cells, _ = readCells(ocidPath())
		var m ocidMeta
		if b, err := os.ReadFile(ocidMetaPath()); err == nil && json.Unmarshal(b, &m) == nil {
			ocid.meta = &m
		}
		ocid.loaded = true
	}
	return ocid.cells, ocid.meta
}

func ocidStore(cells []cellRec, skipped int, source string) (*ocidMeta, error) {
	if err := writeCells(ocidPath(), cells); err != nil {
		return nil, err
	}
	m := &ocidMeta{ImportedAt: time.Now().UTC().Format(time.RFC3339), Rows: len(cells), Skipped: skipped, Source: source, MCC: 286}
	var newest, oldest uint32 = 0, math.MaxUint32
	for _, c := range cells {
		if c.Updated > newest {
			newest = c.Updated
		}
		if c.Updated > 0 && c.Updated < oldest {
			oldest = c.Updated
		}
	}
	if newest > 0 {
		m.NewestSeen = time.Unix(int64(newest), 0).UTC().Format("2006-01-02")
		m.OldestSeen = time.Unix(int64(oldest), 0).UTC().Format("2006-01-02")
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(ocidMetaPath(), b, 0600); err != nil {
		return nil, err
	}
	ocid.Lock()
	ocid.cells, ocid.meta, ocid.loaded = cells, m, true
	ocid.Unlock()
	return m, nil
}

var ocidImportMu sync.Mutex

func ocidStatus(w http.ResponseWriter, r *http.Request) {
	cells, m := ocidLoad()
	k, kerr := loadSecret("opencellid")
	writeJSON(w, map[string]interface{}{"keySaved": kerr == nil && k != "", "imported": m != nil && len(cells) > 0, "meta": m, "cells": len(cells),
		"license": "© OpenCelliD (Unwired Labs), CC BY-SA 4.0", "notice": "Ülke dosyaları son 18 ayda gözlenen hücreleri içerir. Konumlar ölçümlerden tahmin edilir; anten/direk konumu değildir."})
}

// ocidDownload: kayıtlı anahtarla Türkiye (MCC 286) dosyasını indirir ve içe aktarır.
func ocidDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	k, err := loadSecret("opencellid")
	if err != nil || len(k) < 8 {
		http.Error(w, "OpenCellID anahtarı kayıtlı değil", 400)
		return
	}
	if !ocidImportMu.TryLock() {
		http.Error(w, "Bir içe aktarma zaten sürüyor", 409)
		return
	}
	defer ocidImportMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	u := opencellidBase + "/ocid/downloads?token=" + url.QueryEscape(k) + "&type=mcc&file=286.csv.gz"
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research; country export)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "OpenCellID'ye bağlanılamadı veya zaman aşımı", 502) // URL (anahtar) hata metnine konmaz
		return
	}
	defer resp.Body.Close()
	br := bufio.NewReaderSize(resp.Body, 1<<16)
	head, _ := br.Peek(512)
	if resp.StatusCode != 200 || bytes.HasPrefix(bytes.TrimSpace(head), []byte("{")) || bytes.HasPrefix(bytes.TrimSpace(head), []byte("<")) {
		var e struct {
			Status, Message string
		}
		_ = json.Unmarshal(head, &e)
		msg := e.Message
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		tr := map[string]string{"INVALID_TOKEN": "anahtar geçersiz", "RATE_LIMITED": "indirme sınırı aşıldı; daha sonra deneyin veya dosyayı siteden indirip “Dosyadan içe aktar” kullanın"}
		if t, ok := tr[msg]; ok {
			msg = msg + " — " + t
		}
		http.Error(w, "OpenCellID indirme reddedildi: "+msg, 502)
		return
	}
	cells, skipped, err := importCellsCSV(io.LimitReader(br, 900<<20), 286)
	if err != nil {
		http.Error(w, "OpenCellID dosyası işlenemedi: "+err.Error(), 502)
		return
	}
	m, err := ocidStore(cells, skipped, "OpenCellID indirme (MCC 286)")
	if err != nil {
		http.Error(w, "Hücre dizini kaydedilemedi: "+err.Error(), 500)
		return
	}
	writeJSON(w, map[string]interface{}{"meta": m})
}

// ocidImportFile: kullanıcının siteden indirdiği 286.csv.gz / .csv dosyası (ham gövde).
func ocidImportFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	if !ocidImportMu.TryLock() {
		http.Error(w, "Bir içe aktarma zaten sürüyor", 409)
		return
	}
	defer ocidImportMu.Unlock()
	r.Body = http.MaxBytesReader(w, r.Body, 900<<20)
	cells, skipped, err := importCellsCSV(r.Body, 286)
	if err != nil {
		http.Error(w, "Dosya içe aktarılamadı: "+err.Error(), 400)
		return
	}
	name := cleanText(r.URL.Query().Get("name"), 120)
	m, err := ocidStore(cells, skipped, "Dosyadan içe aktarma: "+name)
	if err != nil {
		http.Error(w, "Hücre dizini kaydedilemedi: "+err.Error(), 500)
		return
	}
	writeJSON(w, map[string]interface{}{"meta": m})
}

type cellOut struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Radio    string  `json:"radio"`
	MNC      int     `json:"mnc"`
	Operator string  `json:"operator"`
	Area     uint32  `json:"area"`
	Cell     uint64  `json:"cell"`
	ENB      uint64  `json:"enb,omitempty"`
	RangeM   uint32  `json:"rangeM"`
	Samples  uint32  `json:"samples"`
	Updated  string  `json:"updated"`
	Count    int     `json:"count,omitempty"` // eNB modunda hücre sayısı
}

func opName(mnc uint16) string {
	if n, ok := trOperators[mnc]; ok {
		return n
	}
	return "MNC " + strconv.Itoa(int(mnc))
}

// cellsInBox: enleme göre sıralı dizide ikili arama + boylam/filtre süzgeci.
func cellsInBox(cells []cellRec, s, w, n, e float64, radio uint8, mnc int) []cellRec {
	i := sort.Search(len(cells), func(i int) bool { return float64(cells[i].Lat) >= s })
	out := []cellRec{}
	for ; i < len(cells) && float64(cells[i].Lat) <= n; i++ {
		c := cells[i]
		if float64(c.Lon) < w || float64(c.Lon) > e || (radio != 0 && c.Radio != radio) || (mnc >= 0 && int(c.MNC) != mnc) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// enbSites: LTE hücrelerini eNodeB kimliğine (Cell ID >> 8) göre gruplar → tahmini site.
func enbSites(cells []cellRec) []cellOut {
	type acc struct {
		lat, lon         float64
		n                int
		mnc              uint16
		enb              uint64
		maxRange, newest uint32
		samples          uint32
	}
	g := map[[2]uint64]*acc{}
	for _, c := range cells {
		if c.Radio != 3 {
			continue
		}
		k := [2]uint64{uint64(c.MNC), c.Cell >> 8}
		a := g[k]
		if a == nil {
			a = &acc{mnc: c.MNC, enb: c.Cell >> 8}
			g[k] = a
		}
		a.lat += float64(c.Lat)
		a.lon += float64(c.Lon)
		a.n++
		a.samples += c.Samples
		if c.Range > a.maxRange {
			a.maxRange = c.Range
		}
		if c.Updated > a.newest {
			a.newest = c.Updated
		}
	}
	out := make([]cellOut, 0, len(g))
	for _, a := range g {
		out = append(out, cellOut{Lat: a.lat / float64(a.n), Lon: a.lon / float64(a.n), Radio: "LTE eNB (tahmini site)", MNC: int(a.mnc), Operator: opName(a.mnc), ENB: a.enb, RangeM: a.maxRange, Samples: a.samples,
			Updated: time.Unix(int64(a.newest), 0).UTC().Format("2006-01-02"), Count: a.n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Lat < out[j].Lat })
	return out
}

func ocidCells(w http.ResponseWriter, r *http.Request) {
	s, wst, n, e, err := bboxParam(r, 3)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	cells, m := ocidLoad()
	if len(cells) == 0 {
		http.Error(w, "OpenCellID verisi yok: önce anahtarı kaydedip Türkiye dosyasını indirin veya dosyadan içe aktarın", 404)
		return
	}
	radio := radioCodes[strings.ToUpper(r.URL.Query().Get("radio"))]
	mnc := -1
	if v, err := strconv.Atoi(r.URL.Query().Get("mnc")); err == nil && v >= 0 {
		mnc = v
	}
	mode := r.URL.Query().Get("mode")
	in := cellsInBox(cells, s, wst, n, e, radio, mnc)
	counts := map[string]int{}
	ops := map[string]int{}
	for _, c := range in {
		counts[radioNames[c.Radio]]++
		ops[opName(c.MNC)]++
	}
	resp := map[string]interface{}{"total": len(in), "byRadio": counts, "byOperator": ops, "meta": m, "license": "© OpenCelliD (Unwired Labs), CC BY-SA 4.0",
		"notice": "Konum, ölçümlerden tahmin edilen hücre merkezidir (anten yeri değil, yüzlerce metre sapabilir). “Menzil” ölçümlerin yayılımıdır, kapsama alanı değildir. Bağlı cihaz/abone bilgisi içermez."}
	var list []cellOut
	if mode == "enb" {
		list = enbSites(in)
		resp["sites"] = len(list)
	} else {
		list = make([]cellOut, 0, len(in))
		for _, c := range in {
			o := cellOut{Lat: float64(c.Lat), Lon: float64(c.Lon), Radio: radioNames[c.Radio], MNC: int(c.MNC), Operator: opName(c.MNC), Area: c.Area, Cell: c.Cell, RangeM: c.Range, Samples: c.Samples,
				Updated: time.Unix(int64(c.Updated), 0).UTC().Format("2006-01-02")}
			if c.Radio == 3 {
				o.ENB = c.Cell >> 8
			}
			list = append(list, o)
		}
	}
	// Çok kayıt varsa ızgara kümeleri (tarayıcıyı yormamak için)
	if len(list) > 3000 {
		const G = 48
		type cl struct {
			lat, lon float64
			n        int
		}
		grid := map[int]*cl{}
		for _, c := range list {
			gx := int((c.Lon - wst) / (e - wst) * G)
			gy := int((c.Lat - s) / (n - s) * G)
			k := gy*1000 + gx
			a := grid[k]
			if a == nil {
				a = &cl{}
				grid[k] = a
			}
			a.lat += c.Lat
			a.lon += c.Lon
			a.n++
		}
		clusters := make([]map[string]interface{}, 0, len(grid))
		for _, a := range grid {
			clusters = append(clusters, map[string]interface{}{"lat": a.lat / float64(a.n), "lon": a.lon / float64(a.n), "count": a.n})
		}
		resp["clusters"] = clusters
		resp["items"] = []cellOut{}
	} else {
		resp["items"] = list
	}
	writeJSON(w, resp)
}

// boundary: şehir/ilçe idari sınırının çizgisi (Nominatim lookup, sadeleştirilmiş GeoJSON).
func boundary(w http.ResponseWriter, r *http.Request) {
	rel, err := strconv.ParseInt(r.URL.Query().Get("rel"), 10, 64)
	if err != nil || rel <= 0 || rel > 99999999999 {
		http.Error(w, "Geçersiz OSM ilişki kimliği", 400)
		return
	}
	key := fmt.Sprintf("boundary_%d", rel)
	cache.Lock()
	old, ok := cache.m[key]
	cache.Unlock()
	var body []byte
	if ok && time.Since(old.at) < 30*24*time.Hour {
		body = old.data
	} else {
		placeGate.Lock()
		if d := time.Until(placeGate.last.Add(nominatimInterval)); d > 0 {
			time.Sleep(d)
		}
		placeGate.last = time.Now()
		placeGate.Unlock()
		u := fmt.Sprintf("%s/lookup?osm_ids=R%d&format=jsonv2&polygon_geojson=1&polygon_threshold=0.002&accept-language=tr", nominatimBase, rel)
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research mapping)")
		resp, err := httpClient.Do(req)
		if err != nil {
			http.Error(w, "Sınır bilgisi alınamadı (Nominatim)", 502)
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
		if resp.StatusCode != 200 {
			http.Error(w, "Nominatim HTTP "+strconv.Itoa(resp.StatusCode), 502)
			return
		}
		body = b
		cache.Lock()
		cache.m[key] = entry{at: time.Now(), data: b, status: 200}
		cache.Unlock()
	}
	var arr []struct {
		Name        string          `json:"name"`
		DisplayName string          `json:"display_name"`
		AddressType string          `json:"addresstype"`
		BoundingBox []string        `json:"boundingbox"`
		GeoJSON     json.RawMessage `json:"geojson"`
	}
	if json.Unmarshal(body, &arr) != nil || len(arr) == 0 || len(arr[0].GeoJSON) == 0 {
		http.Error(w, "Bu kayıt için sınır çizgisi yok", 404)
		return
	}
	a := arr[0]
	writeJSON(w, map[string]interface{}{"rel": rel, "name": a.Name, "displayName": a.DisplayName, "type": a.AddressType, "bbox": a.BoundingBox, "geojson": a.GeoJSON, "source": "OpenStreetMap / Nominatim"})
}
