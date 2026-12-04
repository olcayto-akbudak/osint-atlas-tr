package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, body []byte, ctype string, status int) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ctype != "" {
			w.Header().Set("Content-Type", ctype)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

func getRec(h http.HandlerFunc, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

// Kandilli sayfasının gerçek biçimi (14.11.2026) Windows-1254 baytlarıyla
func kandilliFixture() []byte {
	now := time.Now().In(tsi)
	t1, t2 := now.Add(-1*time.Hour).Format("2006.01.02 15:04:05"), now.Add(-200*time.Hour).Format("2006.01.02 15:04:05")
	txt := "<pre>\nTarih      Saat      Enlem(N)  Boylam(E) Derinlik(km)  MD   ML   Mw    Yer                                             Çözüm Niteliği\n" +
		"---------- --------  --------  -------   ----------    ------------    --------------                                  --------------\n" +
		t1 + "  37.6472   35.3647        2.6      -.-  2.3  -.-   YETIMLI-ALADAG (ADANA)                            İlksel\n" +
		t1 + "  41.6518   24.7513        2.5      -.-  3.2  3.1   YUNANISTAN                                        İlksel\n" +
		t2 + "  39.4163   39.1250        9.3      -.-  4.1  -.-   KOSELER-OVACIK (TUNCELI)                          İlksel\n</pre>"
	var b []byte
	enc := map[rune]byte{'Ç': 0xC7, 'ö': 0xF6, 'ü': 0xFC, 'İ': 0xDD, 'ğ': 0xF0, 'ı': 0xFD, 'ş': 0xFE, 'Ş': 0xDE, 'Ğ': 0xD0}
	for _, r := range txt {
		if r < 0x80 {
			b = append(b, byte(r))
		} else {
			b = append(b, enc[r])
		}
	}
	return b
}

func TestKandilliParseTimezoneEncodingAndMagnitude(t *testing.T) {
	qs := parseKandilli(kandilliFixture())
	if len(qs) != 3 {
		t.Fatalf("3 deprem beklenir, %d", len(qs))
	}
	if qs[0].Mag != 2.3 || qs[0].MagType != "ML" || qs[1].Mag != 3.1 || qs[1].MagType != "Mw" {
		t.Fatalf("büyüklük önceliği Mw>ML: %+v %+v", qs[0], qs[1])
	}
	if qs[0].Quality != "İlksel" {
		t.Fatalf("Windows-1254 çözümü: %q", qs[0].Quality)
	}
	tt, _ := time.Parse(time.RFC3339, qs[0].Time)
	if d := time.Since(tt); d < 55*time.Minute || d > 65*time.Minute {
		t.Fatalf("TSİ→UTC dönüşümü hatalı: %v önce", d)
	}
}

func TestEarthquakesTRHandlers(t *testing.T) {
	resetCache()
	k := serve(t, kandilliFixture(), "text/html", 200)
	oldK := kandilliURL
	kandilliURL = k.URL
	defer func() { kandilliURL = oldK }()
	rec := getRec(earthquakesTR, "/api/eq-tr?source=kandilli&hours=24&minmag=3")
	var out struct {
		Quakes []quake `json:"quakes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || len(out.Quakes) != 1 || out.Quakes[0].Place != "YUNANISTAN" {
		t.Fatalf("filtre (24 saat, M3+): %d %s", rec.Code, rec.Body.String())
	}
	afad := serve(t, []byte(`[{"eventID":"734198","location":"Aladağ (Adana)","latitude":"37.6395","longitude":"35.37633","depth":"9.74","type":"ML","magnitude":"2.2","date":"2026-11-14T15:15:32"}]`), "application/json", 200)
	oldA := afadBase
	afadBase = afad.URL
	defer func() { afadBase = oldA }()
	rec = getRec(earthquakesTR, "/api/eq-tr?source=afad")
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	// Aynı deprem Kandilli'de 18:15:32 TSİ → AFAD saati UTC olmalı
	if rec.Code != 200 || len(out.Quakes) != 1 || out.Quakes[0].Time != "2026-11-14T15:15:32Z" {
		t.Fatalf("AFAD UTC: %s", rec.Body.String())
	}
	if getRec(earthquakesTR, "/api/eq-tr?source=x").Code != 400 {
		t.Fatal("geçersiz kaynak 400")
	}
}

func TestFIRMSKeyAndParse(t *testing.T) {
	freshDataDir(t)
	resetCache()
	rec := getRec(firms, "/api/firms?south=36&west=36&north=38&east=38")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "anahtarı kayıtlı değil") {
		t.Fatalf("anahtarsız açık hata: %d %s", rec.Code, rec.Body.String())
	}
	if getRec(firms, "/api/firms?south=30&west=20&north=45&east=45").Code != 400 {
		t.Fatal("çok geniş alan reddedilmeli")
	}
	csvBody := "latitude,longitude,bright_ti4,scan,track,acq_date,acq_time,satellite,instrument,confidence,version,bright_ti5,frp,daynight\n37.1,36.2,330.5,0.4,0.4,2026-11-14,1042,N,VIIRS,h,2.0NRT,290,12.5,D\n37.2,36.3,310,0.4,0.4,2026-11-14,58,N,VIIRS,n,2.0NRT,285,3.1,N\n"
	pts, err := parseFIRMS([]byte(csvBody), "VIIRS_SNPP_NRT")
	if err != nil || len(pts) != 2 || pts[0].Confidence != "yüksek" || pts[1].Time != "2026-11-14T00:58:00Z" || pts[0].FRP != 12.5 {
		t.Fatalf("FIRMS CSV: %+v %v", pts, err)
	}
	if _, err := parseFIRMS([]byte("Invalid MAP_KEY."), "x"); err == nil {
		t.Fatal("geçersiz yanıt hata vermeli")
	}
	// Anahtar deposu: kaydet → var; istemciye düz metin dönmez
	if rec := postJSON(keysHandler, "/api/keys?name=firms", map[string]string{"key": "abc def"}); rec.Code != 400 {
		t.Fatal("boşluklu anahtar reddedilmeli")
	}
	if rec := getRec(keysHandler, "/api/keys?name=tomtom"); rec.Code != 400 {
		t.Fatal("TomTom bu uçtan yönetilmemeli")
	}
}

func TestWaybackReleasesAndMeta(t *testing.T) {
	resetCache()
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/5/query") {
			_, _ = w.Write([]byte(`{"features":[{"attributes":{"SRC_DATE2":1745020800000,"SRC_RES":0.34,"SRC_ACC":5,"SRC_DESC":"LG01","NICE_DESC":"Vantor","NICE_NAME":"Vivid"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"features":[]}`))
	}))
	defer meta.Close()
	cfg := `{"64001":{"itemTitle":"World Imagery (Wayback 2026-02-26)","itemURL":"https://wayback.maptiles.arcgis.com/arcgis/rest/services/World_Imagery/WMTS/1.0.0/default028mm/MapServer/tile/64001/{level}/{row}/{col}","metadataLayerUrl":"` + meta.URL + `"},
	 "64776":{"itemTitle":"World Imagery (Wayback 2023-08-31)","itemURL":"https://wayback.maptiles.arcgis.com/x/tile/64776/{level}/{row}/{col}","metadataLayerUrl":"https://metadata.maptiles.arcgis.com/y"},
	 "1":{"itemTitle":"bad","itemURL":"https://evil.example/{level}","metadataLayerUrl":""}}`
	c := serve(t, []byte(cfg), "application/json", 200)
	old := waybackConfig
	waybackConfig = c.URL
	defer func() { waybackConfig = old }()
	rel, _, err := waybackReleases(t.Context())
	if err != nil || len(rel) != 2 || rel[0].Date != "2026-02-26" || !strings.HasSuffix(rel[0].TileURL, "/64001/{z}/{y}/{x}") {
		t.Fatalf("sürümler: %+v %v", rel, err)
	}
	// Metadata adresi yalnız metadata.maptiles.arcgis.com olabilir (SSRF) → test sunucusu reddedilir
	if rec := getRec(waybackMeta, "/api/wayback/meta?release=64001&lat=36.7166&lon=37.1146"); rec.Code != 400 {
		t.Fatalf("yabancı metadata adresi reddedilmeli: %d", rec.Code)
	}
}

func makeGDELTZip(t *testing.T, rows [][]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("20261114170000.export.CSV")
	for _, r := range rows {
		_, _ = f.Write([]byte(strings.Join(r, "\t") + "\n"))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func gdeltRow(id, root string, lat, lon string, url string) []string {
	c := make([]string, 61)
	c[0], c[6], c[16], c[28], c[29], c[30], c[31], c[32], c[34] = id, "TURKEY", "SYRIA", root, "4", "-10", "12", "3", "-5.2"
	c[51], c[52], c[53], c[56], c[57], c[59], c[60] = "4", "Kilis, Kilis, Turkey", "TU", lat, lon, "20261114170000", url
	return c
}

func TestGDELTEventsParseAndBBox(t *testing.T) {
	resetCache()
	z := makeGDELTZip(t, [][]string{gdeltRow("1", "19", "36.7184", "37.1212", "https://haber.example/a"), gdeltRow("2", "05", "52.5", "13.4", "https://x.example/b"), {"kısa", "satır"}})
	evs, err := parseGDELTExport(z)
	if err != nil || len(evs) != 2 || evs[0].RootLabel != "Silahlı çatışma" || evs[0].Added != "2026-11-14T17:00:00Z" || evs[0].Mentions != 12 {
		t.Fatalf("GDELT çözümleme: %+v %v", evs, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "lastupdate.txt") {
			_, _ = w.Write([]byte("61955 x http://data.gdeltproject.org/gdeltv2/20261114170000.export.CSV.zip\n"))
			return
		}
		if strings.HasSuffix(r.URL.Path, "20261114170000.export.CSV.zip") {
			_, _ = w.Write(z)
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	old := gdeltBase
	gdeltBase = srv.URL
	defer func() { gdeltBase = old }()
	rec := getRec(gdeltEvents, "/api/gdelt-events?south=35&west=35&north=38&east=39&files=2")
	var out struct {
		Events []gdeltEvent `json:"events"`
		Failed int          `json:"failedFiles"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || len(out.Events) != 1 || out.Events[0].ID != "1" || out.Failed != 1 {
		t.Fatalf("alan filtresi ve eksik dosya sayımı: %s", rec.Body.String())
	}
}

func TestGDACSAndMilitaryFilter(t *testing.T) {
	resetCache()
	g := serve(t, []byte(`{"features":[{"geometry":{"type":"Point","coordinates":[37.1,36.7]},"properties":{"eventtype":"EQ","eventid":1,"name":"Earthquake in Turkey","alertlevel":"Orange","country":"Turkey","fromdate":"2026-11-13","todate":"2026-11-13","url":{"report":"https://www.gdacs.org/report.aspx?eventid=1"},"severitydata":{"severitytext":"Magnitude 5.9M"}}},{"geometry":{"type":"Polygon","coordinates":[]},"properties":{}}]}`), "application/json", 200)
	old := gdacsURL
	gdacsURL = g.URL
	defer func() { gdacsURL = old }()
	rec := getRec(gdacs, "/api/gdacs?days=7")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"alertTR":"Turuncu"`) || strings.Count(rec.Body.String(), `"type":"EQ"`) != 1 {
		t.Fatalf("GDACS: %s", rec.Body.String())
	}
	m := serve(t, []byte(`{"ac":[{"hex":"ae1471","flight":"RCH101","lat":37.0,"lon":35.4,"dbFlags":1,"t":"C17"},{"hex":"far","lat":52,"lon":13}]}`), "application/json", 200)
	oldM := adsbMilURL
	adsbMilURL = m.URL
	defer func() { adsbMilURL = oldM }()
	rec = getRec(militaryAircraft, "/api/mil-aircraft?lat=37&lon=35.3&dist=100")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "ae1471") || strings.Contains(rec.Body.String(), `"far"`) {
		t.Fatalf("mesafe filtresi: %s", rec.Body.String())
	}
}

func TestPopulationCircle(t *testing.T) {
	resetCache()
	var got map[string]interface{}
	wp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"total_population":105516.95,"area_km2":28.33,"population_density":3724.56,"data_year":2025,"data_source":"WorldPop Global2 R2025A, 100 m"}`))
	}))
	defer wp.Close()
	old := worldpopURL
	worldpopURL = wp.URL
	defer func() { worldpopURL = old }()
	rec := postJSON(populationCircle, "/api/population-circle", map[string]float64{"lat": 36.7166, "lon": 37.1146, "radiusKm": 3})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "DEĞİLDİR") || !strings.Contains(rec.Body.String(), "105516.95") {
		t.Fatalf("nüfus: %d %s", rec.Code, rec.Body.String())
	}
	ring := got["geojson"].(map[string]interface{})["coordinates"].([]interface{})[0].([]interface{})
	if len(ring) != 65 {
		t.Fatalf("64 köşeli kapalı daire beklenir: %d", len(ring))
	}
	// Daire alanı ≈ π r² (28,3 km²): köşe noktaları merkeze 3 km
	p := ring[0].([]interface{})
	if d := haversineM(36.7166, 37.1146, p[1].(float64), p[0].(float64)); d < 2950 || d > 3050 {
		t.Fatalf("yarıçap: %.0f m", d)
	}
	if rec := postJSON(populationCircle, "/api/population-circle", map[string]float64{"lat": 36.7, "lon": 37.1, "radiusKm": 50}); rec.Code != 400 {
		t.Fatal("15 km üstü reddedilmeli")
	}
}

func TestCasesEvidenceAndArchiveValidation(t *testing.T) {
	freshDataDir(t)
	rec := postJSON(casesHandler, "/api/cases", map[string]string{"op": "create", "name": "Kilis sınır incelemesi"})
	var cs []caseFile
	_ = json.Unmarshal(rec.Body.Bytes(), &cs)
	if rec.Code != 200 || len(cs) != 1 {
		t.Fatalf("vaka oluşturma: %s", rec.Body.String())
	}
	id := cs[0].ID
	lat, lon := 36.7166, 37.1146
	rec = postJSON(casesHandler, "/api/cases", map[string]interface{}{"op": "add", "caseId": id, "item": map[string]interface{}{"type": "place", "title": "Kilis Merkez", "lat": lat, "lon": lon, "source": "OSM"}})
	_ = json.Unmarshal(rec.Body.Bytes(), &cs)
	if len(cs[0].Items) != 1 || len(cs[0].Items[0].SHA256) != 64 {
		t.Fatalf("kayıt + içerik özeti: %s", rec.Body.String())
	}
	for _, bad := range []map[string]interface{}{
		{"type": "link", "title": "x", "url": "javascript:alert(1)"},
		{"type": "place", "title": "x", "lat": 95.0, "lon": 1.0},
		{"type": "file", "title": "x"},
		{"type": "note", "title": ""},
	} {
		if rec := postJSON(casesHandler, "/api/cases", map[string]interface{}{"op": "add", "caseId": id, "item": bad}); rec.Code != 400 {
			t.Fatalf("reddedilmeli: %v → %d", bad, rec.Code)
		}
	}
	// Kanıt: gerçek PNG imzası; uzantı/mime içerikten belirlenir, HTML reddedilir
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 64)...)
	rec = postJSON(evidenceHandler, "/api/evidence", map[string]interface{}{"caseId": id, "name": "ekran.png", "dataBase64": base64.StdEncoding.EncodeToString(png), "lat": lat, "lon": lon})
	var ev struct {
		Item caseItem `json:"item"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ev)
	if rec.Code != 200 || ev.Item.Mime != "image/png" || len(ev.Item.SHA256) != 64 {
		t.Fatalf("kanıt: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(evidenceDir(), ev.Item.SHA256+".png")); err != nil {
		t.Fatal("kanıt dosyası diske yazılmalı")
	}
	got := getRec(evidenceHandler, "/api/evidence?sha="+ev.Item.SHA256)
	if got.Code != 200 || !bytes.Equal(got.Body.Bytes(), png) || got.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatal("kanıt aynen ve sandbox ile sunulmalı")
	}
	if rec := postJSON(evidenceHandler, "/api/evidence", map[string]interface{}{"caseId": id, "name": "x.html", "dataBase64": base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script></html>"))}); rec.Code != 400 {
		t.Fatal("HTML kanıt reddedilmeli")
	}
	if getRec(evidenceHandler, "/api/evidence?sha=../../etc").Code != 400 {
		t.Fatal("yol geçişi reddedilmeli")
	}
	for _, bad := range []string{"http://localhost/x", "http://192.168.1.1/", "file:///c:/x", "javascript:x", "http://intranet/"} {
		if _, err := publicURL(bad); err == nil {
			t.Errorf("arşive gönderilmemeli: %s", bad)
		}
	}
	if u, err := publicURL("https://www.aa.com.tr/tr/gundem"); err != nil || u == "" {
		t.Fatal("herkese açık bağlantı kabul edilmeli")
	}
	rec = postJSON(casesHandler, "/api/cases", map[string]string{"op": "delete", "caseId": id})
	if rec.Body.String() != "[]\n" {
		t.Fatalf("silme: %s", rec.Body.String())
	}
}

func TestDecode1254(t *testing.T) {
	if s := decode1254([]byte{0xDD, 'l', 'k', 's', 'e', 'l', ' ', 0xDE, 0xF0, 0xFD}); s != "İlksel Şğı" {
		t.Fatalf("%q", s)
	}
}
