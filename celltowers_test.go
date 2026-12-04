package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClassifyTowerKilisTagMix(t *testing.T) {
	// Kilis ilinde canlı ölçülen etiket dağılımından örnekler
	cases := []struct {
		tags    map[string]string
		include bool
		certain bool
	}{
		{map[string]string{"man_made": "tower", "tower:type": "defensive"}, false, false},
		{map[string]string{"man_made": "tower", "tower:type": "minaret"}, false, false},
		{map[string]string{"man_made": "tower", "tower:type": "observation"}, false, false},
		{map[string]string{"man_made": "mast", "tower:type": "lighting"}, false, false},
		{map[string]string{"man_made": "tower"}, false, false}, // türsüz kule: haberleşme olduğu bilinmiyor
		{map[string]string{"man_made": "mast", "tower:type": "communication"}, true, true},
		{map[string]string{"man_made": "mast", "tower:type": "communication", "operator": "TRT"}, true, true},
		{map[string]string{"man_made": "tower", "tower:type": "communication"}, true, true},
		{map[string]string{"man_made": "antenna"}, true, true},
		{map[string]string{"man_made": "mast"}, true, false}, // türsüz direk: belirsiz olarak gösterilir
		{map[string]string{"telecom": "exchange", "building": "yes"}, true, true},
		{map[string]string{"man_made": "tower", "tower:type": "observation", "communication:mobile_phone": "yes"}, true, true},
	}
	for _, c := range cases {
		_, certain, inc := classifyTower(c.tags)
		if inc != c.include || (inc && certain != c.certain) {
			t.Errorf("%v → dahil=%v kesin=%v", c.tags, inc, certain)
		}
	}
}

func TestTowersHandlerBBoxAndFiltering(t *testing.T) {
	var gotQuery string
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotQuery = r.Form.Get("data")
		_, _ = w.Write([]byte(`{"elements":[
		 {"type":"node","id":1,"lat":36.70,"lon":37.10,"timestamp":"2024-01-01T00:00:00Z","tags":{"man_made":"mast","tower:type":"communication","operator":"Turkcell","communication:mobile_phone":"yes"}},
		 {"type":"way","id":2,"center":{"lat":36.71,"lon":37.11},"tags":{"man_made":"tower","tower:type":"defensive"}},
		 {"type":"node","id":3,"lat":36.72,"lon":37.12,"tags":{"man_made":"tower","tower:type":"minaret"}},
		 {"type":"way","id":4,"center":{"lat":36.73,"lon":37.13},"tags":{"man_made":"communications_tower","height":"60"}}]}`))
	})
	rec := getRec(towers, "/api/towers?south=36.55&west=36.75&north=36.95&east=37.45")
	var out struct {
		Towers   []osmTower `json:"towers"`
		Excluded int        `json:"excluded"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || len(out.Towers) != 2 || out.Excluded != 2 {
		t.Fatalf("2 haberleşme yapısı, 2 hariç beklenir: %s", rec.Body.String())
	}
	if !strings.Contains(gotQuery, "nwr[") || !strings.Contains(gotQuery, "36.550,36.750,36.950,37.450") {
		t.Fatalf("görünen alan + nwr sorgusu beklenir: %s", gotQuery)
	}
	if out.Towers[1].ID != "way/4" || out.Towers[0].Services[0] != "mobil" {
		t.Fatalf("alan (way) merkezleri ve hizmetler: %+v", out.Towers)
	}
	if getRec(towers, "/api/towers?south=30&west=30&north=40&east=40").Code != 400 {
		t.Fatal("1,5°'den geniş alan reddedilmeli")
	}
}

const ocidCSV = `radio,mcc,net,area,cell,unit,lon,lat,range,samples,changeable,created,updated,averageSignal
LTE,286,1,21001,25600001,120,37.1146,36.7166,850,40,1,1600000000,1760000000,0
LTE,286,1,21001,25600002,121,37.1150,36.7170,900,35,1,1600000000,1761000000,0
LTE,286,1,21001,25600003,122,37.1140,36.7160,700,22,1,1600000000,1762000000,0
LTE,286,2,31002,51200001,10,37.1200,36.7200,1200,12,1,1600000000,1750000000,0
GSM,286,3,4001,12345,,37.1300,36.7300,3000,5,1,1500000000,1740000000,0
UMTS,286,1,5001,1234567,300,37.4000,37.0600,500,8,1,1500000000,1745000000,0
LTE,999,1,1,1,1,10,10,1,1,1,1,1,0
bozuk,satır
`

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

func TestImportCellsCSVGzipAndPlain(t *testing.T) {
	for name, data := range map[string][]byte{"düz": []byte(ocidCSV), "gzip": gz([]byte(ocidCSV))} {
		cells, skipped, err := importCellsCSV(bytes.NewReader(data), 286)
		if err != nil || len(cells) != 6 || skipped != 3 {
			t.Fatalf("%s: %d hücre, %d atlandı, %v", name, len(cells), skipped, err)
		}
		for i := 1; i < len(cells); i++ {
			if cells[i].Lat < cells[i-1].Lat {
				t.Fatal("enleme göre sıralı olmalı")
			}
		}
	}
	if _, _, err := importCellsCSV(strings.NewReader("<html>hata</html>\n"), 286); err == nil {
		t.Fatal("geçersiz dosya hata vermeli")
	}
}

func TestCellStoreRoundTripQueryAndENB(t *testing.T) {
	freshDataDir(t)
	cells, sk, _ := importCellsCSV(strings.NewReader(ocidCSV), 286)
	if _, err := ocidStore(cells, sk, "test"); err != nil {
		t.Fatal(err)
	}
	ocid.Lock()
	ocid.loaded = false // diskten yeniden okumayı zorla
	ocid.Unlock()
	back, meta := ocidLoad()
	if len(back) != 6 || back[0] != cells[0] || meta.Rows != 6 || meta.NewestSeen == "" {
		t.Fatalf("ikili dizin gidiş-dönüş: %d %+v", len(back), meta)
	}
	in := cellsInBox(back, 36.70, 37.10, 36.75, 37.20, 0, -1)
	if len(in) != 5 {
		t.Fatalf("Kilis kutusu 5 hücre: %d", len(in))
	}
	if n := len(cellsInBox(back, 36.70, 37.10, 36.75, 37.20, 3, 1)); n != 3 {
		t.Fatalf("Turkcell LTE filtresi 3: %d", n)
	}
	sites := enbSites(in)
	if len(sites) != 2 { // Turkcell eNB 100000 (3 hücre) + Vodafone eNB 200000 (1 hücre)
		t.Fatalf("eNB grupları: %+v", sites)
	}
	for _, s := range sites {
		if s.Operator == "Turkcell" && (s.Count != 3 || s.ENB != 25600001>>8) {
			t.Fatalf("Turkcell eNB: %+v", s)
		}
	}
	rec := getRec(ocidCells, "/api/opencellid/cells?south=36.70&west=37.10&north=36.75&east=37.20&mode=enb")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sites":2`) || !strings.Contains(rec.Body.String(), "CC BY-SA") {
		t.Fatalf("eNB modu: %s", rec.Body.String())
	}
}

func TestOcidCellsClusterWhenMany(t *testing.T) {
	freshDataDir(t)
	var sb strings.Builder
	for i := 0; i < 3500; i++ {
		fmt.Fprintf(&sb, "LTE,286,1,1,%d,1,%.5f,%.5f,500,3,1,1,1760000000,0\n", 1000+i, 37.0+float64(i%70)*0.01, 36.5+float64(i/70)*0.01)
	}
	cells, sk, err := importCellsCSV(strings.NewReader(sb.String()), 286)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = ocidStore(cells, sk, "test")
	rec := getRec(ocidCells, "/api/opencellid/cells?south=36&west=36.5&north=38&east=38")
	var out struct {
		Total    int                      `json:"total"`
		Clusters []map[string]interface{} `json:"clusters"`
		Items    []cellOut                `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Total != 3500 || len(out.Clusters) == 0 || len(out.Items) != 0 {
		t.Fatalf("3000+ kayıtta kümeleme: toplam %d, küme %d, öğe %d", out.Total, len(out.Clusters), len(out.Items))
	}
}

func TestOcidDownloadErrorsAndSuccess(t *testing.T) {
	freshDataDir(t)
	if rec := postJSON(ocidDownload, "/api/opencellid/download", map[string]string{}); rec.Code != 400 {
		t.Fatal("anahtarsız 400")
	}
	if err := saveSecret("opencellid", "pk.TESTKEY12345"); err != nil {
		t.Skip("DPAPI yok: " + err.Error())
	}
	mode := "invalid"
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.URL.Query().Get("token")
		if r.URL.Query().Get("file") != "286.csv.gz" || r.URL.Query().Get("type") != "mcc" {
			w.WriteHeader(400)
			return
		}
		if mode == "invalid" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"error","message":"INVALID_TOKEN"}`))
			return
		}
		_, _ = w.Write(gz([]byte(ocidCSV)))
	}))
	defer srv.Close()
	old := opencellidBase
	opencellidBase = srv.URL
	defer func() { opencellidBase = old }()
	rec := postJSON(ocidDownload, "/api/opencellid/download", map[string]string{})
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "anahtar geçersiz") || strings.Contains(rec.Body.String(), "TESTKEY") {
		t.Fatalf("geçersiz anahtar mesajı (anahtar sızmadan): %d %s", rec.Code, rec.Body.String())
	}
	mode = "ok"
	rec = postJSON(ocidDownload, "/api/opencellid/download", map[string]string{})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"rows":6`) || gotToken != "pk.TESTKEY12345" {
		t.Fatalf("indirme: %d %s", rec.Code, rec.Body.String())
	}
	if rec := getRec(ocidStatus, "/api/opencellid/status"); !strings.Contains(rec.Body.String(), `"imported":true`) || strings.Contains(rec.Body.String(), "TESTKEY") {
		t.Fatalf("durum: %s", rec.Body.String())
	}
}

func TestGuardAllowsRawImportOnlyThere(t *testing.T) {
	freshDataDir(t)
	h := localGuard(newMux(), "5555")
	send := func(path, ct, origin string) int {
		req := httptest.NewRequest("POST", path+"?name=286.csv.gz", bytes.NewReader(gz([]byte(ocidCSV))))
		req.Host = "127.0.0.1:5555"
		req.Header.Set("Content-Type", ct)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := send("/api/opencellid/import-file", "application/gzip", "http://127.0.0.1:5555"); c != 200 {
		t.Fatalf("yerel ham içe aktarma: %d", c)
	}
	if c := send("/api/opencellid/import-file", "application/gzip", "https://evil.example"); c != 403 {
		t.Fatalf("yabancı köken: %d", c)
	}
	if c := send("/api/saved", "application/gzip", ""); c != 415 {
		t.Fatalf("istisna başka uca uygulanmamalı: %d", c)
	}
}
