package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectPlaceIntents(t *testing.T) {
	cases := []struct {
		q, kind, place string
		km             float64
	}{
		{"Kilis'te hava durumu nasıl?", "weather", "kilis", 0},
		{"Gaziantep nüfusu 5 km", "population", "gaziantep", 5},
		{"Kilis uydu görüntüsü tarihi", "imagery", "kilis", 0},
		{"Gaziantep trafik durumu", "traffic", "gaziantep", 0},
		{"Hatay çevresinde yangın var mı", "fire", "hatay", 0},
		{"Kilis çevresinde son depremler", "quake_near", "kilis", 0},
		{"Son afet uyarıları", "disaster", "uyarıları", 0},
	}
	for _, c := range cases {
		in := detectPlaceIntent(c.q)
		if in.Kind != c.kind || (c.kind != "disaster" && in.From != c.place) || in.RadiusKm != c.km {
			t.Errorf("%q → %+v", c.q, in)
		}
	}
	if detectPlaceIntent("Bu metni özetle").Kind != "general" {
		t.Error("genel")
	}
	// Rota soruları önce rota olarak algılanmaya devam etmeli
	if detectIntent("Gaziantep ile Kilis arası trafik ve yollar").Kind != "route" {
		t.Error("rota önceliği")
	}
}

const incidentFixture = `{"incidents":[
 {"type":"Feature","geometry":{"type":"LineString","coordinates":[[37.38,37.06],[37.381,37.061],[37.382,37.062]]},"properties":{"id":"a1","iconCategory":8,"magnitudeOfDelay":4,"events":[{"description":"Kapalı"}],"startTime":"2026-11-14T08:00:00Z","from":"İnönü Cd.","to":"Atatürk Blv.","length":420.5,"delay":0,"roadNumbers":["D850"]}},
 {"type":"Feature","geometry":{"type":"Point","coordinates":[37.12,36.72]},"properties":{"id":"a2","iconCategory":1,"magnitudeOfDelay":2,"events":[{"description":"Kaza"}],"delay":300}},
 {"type":"Feature","geometry":{"type":"LineString","coordinates":[]},"properties":{"id":"bos","iconCategory":6}}]}`

func TestParseIncidents(t *testing.T) {
	in, err := parseIncidents([]byte(incidentFixture))
	if err != nil || len(in) != 2 {
		t.Fatalf("%v %d", err, len(in))
	}
	if in[0].Label != "Yol kapalı" || in[0].Line[0][0] != 37.06 || in[0].Line[0][1] != 37.38 || in[0].Roads[0] != "D850" {
		t.Fatalf("kapanış ve [lat,lon] sırası: %+v", in[0])
	}
	if in[1].Label != "Kaza" || in[1].DelayS != 300 || in[1].Magnitude != "orta" {
		t.Fatalf("kaza: %+v", in[1])
	}
}

// Sahte TomTom: anahtar yalnız sunucudan TomTom'a gider; istemciye/hata metnine çıkmaz.
func fakeTomTom(t *testing.T, saveKey string) (*httptest.Server, *[]string) {
	t.Helper()
	freshDataDir(t)
	if err := saveTrafficKey(saveKey); err != nil {
		t.Skip("DPAPI kullanılamıyor: " + err.Error())
	}
	seen := []string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Query().Get("key"))
		switch {
		case strings.HasPrefix(r.URL.Path, "/traffic/map/4/tile/flow/"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNGfake"))
		case strings.HasPrefix(r.URL.Path, "/traffic/services/5/incidentDetails"):
			if !strings.Contains(r.URL.RawQuery, "language=tr-TR") {
				w.WriteHeader(400)
				return
			}
			_, _ = w.Write([]byte(incidentFixture))
		case strings.HasPrefix(r.URL.Path, "/routing/1/calculateRoute/"):
			if r.URL.Query().Get("traffic") != "true" {
				w.WriteHeader(400)
				return
			}
			_, _ = w.Write([]byte(`{"routes":[{"summary":{"lengthInMeters":57900,"travelTimeInSeconds":3420,"trafficDelayInSeconds":180,"noTrafficTravelTimeInSeconds":3240,"arrivalTime":"2026-11-14T21:42:51+03:00"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	old := tomtomBase
	tomtomBase = s.URL
	t.Cleanup(func() { tomtomBase = old; s.Close() })
	tileMu.Lock()
	tileCache = map[string]entry{}
	tileMu.Unlock()
	resetCache()
	return s, &seen
}

func TestTrafficTileIncidentsETAKeepKeySecret(t *testing.T) {
	const key = "SECRET-TT-KEY-123456"
	_, seen := fakeTomTom(t, key)
	rec := getRec(trafficTile, "/api/traffic-tile/12/2470/1598.png")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || strings.Contains(rec.Body.String(), key) {
		t.Fatalf("karo: %d", rec.Code)
	}
	// ikinci istek önbellekten (TomTom'a gitmez)
	getRec(trafficTile, "/api/traffic-tile/12/2470/1598.png")
	if len(*seen) != 1 || (*seen)[0] != key {
		t.Fatalf("anahtar sunucudan gitmeli ve önbellek çalışmalı: %v", len(*seen))
	}
	for _, bad := range []string{"/api/traffic-tile/3/1/1.png", "/api/traffic-tile/12/99999/1.png", "/api/traffic-tile/12/a/b.png"} {
		if getRec(trafficTile, bad).Code != 400 {
			t.Errorf("reddedilmeli: %s", bad)
		}
	}
	rec = getRec(trafficIncidents, "/api/traffic-incidents?south=37&west=37.3&north=37.1&east=37.5")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Yol kapalı") || strings.Contains(rec.Body.String(), key) {
		t.Fatalf("olaylar: %d %s", rec.Code, rec.Body.String())
	}
	if getRec(trafficIncidents, "/api/traffic-incidents?south=36&west=36&north=37.9&east=37.9").Code != 400 {
		t.Fatal("10.000 km² üstü reddedilmeli")
	}
	rec = postJSON(trafficETA, "/api/traffic-eta", map[string]interface{}{"points": [][]float64{{37.0628, 37.3793}, {36.7166, 37.1146}}})
	var eta map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &eta)
	if rec.Code != 200 || eta["liveMin"].(float64) != 57 || eta["delayMin"].(float64) != 3 || strings.Contains(rec.Body.String(), key) {
		t.Fatalf("ETA: %s", rec.Body.String())
	}
}

func TestTrafficNoKeyClearError(t *testing.T) {
	freshDataDir(t)
	rec := getRec(trafficTile, "/api/traffic-tile/12/1/1.png")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "anahtarı kayıtlı değil") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func fakeOllamaReply(t *testing.T, ozet string) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"response": `{"ozet":"` + ozet + `"}`})
	}))
	old := ollamaBase
	ollamaBase = s.URL
	t.Cleanup(func() { ollamaBase = old; s.Close() })
}

func TestAISummarizeVerifiesAgainstLayerFacts(t *testing.T) {
	facts := []string{"M4.1 ML · KOSELER-OVACIK (TUNCELI) · 2026-11-14T12:03:38Z UTC · derinlik 9.3 km", "M2.3 ML · YETIMLI-ALADAG (ADANA) · 2026-11-14T15:15:32Z UTC · derinlik 2.6 km"}
	fakeOllamaReply(t, "En büyük deprem Tunceli Ovacık'ta M4.1 büyüklüğünde, 9.3 km derinlikte oldu; Adana Aladağ'da M2.3 kaydedildi.")
	rec := postJSON(aiSummarize, "/api/ai-summarize", map[string]interface{}{"model": "qwen2.5:3b", "kind": "earthquakes", "title": "AFAD", "facts": facts})
	var a map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if rec.Code != 200 || a["verified"] != true {
		t.Fatalf("doğru özet kabul edilmeli: %s", rec.Body.String())
	}
	fakeOllamaReply(t, "Kocaeli'de M6.2 deprem oldu.")
	rec = postJSON(aiSummarize, "/api/ai-summarize", map[string]interface{}{"model": "qwen2.5:3b", "kind": "earthquakes", "title": "AFAD", "facts": facts})
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a["verified"] != false || a["summary"] != "" || !strings.Contains(a["rejected"].(string), "doğrulamadan geçemedi") {
		t.Fatalf("uydurma özet reddedilmeli: %s", rec.Body.String())
	}
	for _, bad := range []map[string]interface{}{{"model": "", "kind": "earthquakes", "facts": facts}, {"model": "x", "kind": "zzz", "facts": facts}, {"model": "x", "kind": "case", "facts": []string{}}} {
		if rec := postJSON(aiSummarize, "/api/ai-summarize", bad); rec.Code != 400 {
			t.Errorf("400 beklenir: %v → %d", bad, rec.Code)
		}
	}
}

func TestAIAskPopulationIntentEndToEnd(t *testing.T) {
	resetCache()
	freshDataDir(t)
	fakeNominatim(t)
	wp := serve(t, []byte(`{"total_population":105516.95,"area_km2":28.33,"population_density":3724.56,"data_year":2025,"data_source":"WorldPop Global2 R2025A, 100 m"}`), "application/json", 200)
	old := worldpopURL
	worldpopURL = wp.URL
	defer func() { worldpopURL = old }()
	fakeOllamaReply(t, "Kilis Merkez çevresinde yaklaşık 105517 kişi yaşıyor; bu Ankara ile karşılaştırılamaz.")
	rec := postJSON(aiAsk, "/api/ai-ask", map[string]string{"model": "qwen2.5:3b", "question": "Kilis nüfusu 3 km"})
	var a aiAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.Intent.Kind != "population" || !a.Verified || !strings.Contains(a.Answer, "105517") || !strings.Contains(a.Answer, "telefon sayısı değildir") {
		t.Fatalf("nüfus yanıtı: %+v", a)
	}
	if a.Summary != "" || !strings.Contains(a.Rejected, "ankara") {
		t.Fatalf("kanıtta olmayan il adı içeren özet reddedilmeli: %+v", a)
	}
	rec = postJSON(aiAsk, "/api/ai-ask", map[string]string{"question": "Zzqx nüfusu"})
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.Verified || !strings.Contains(a.Answer, "doğrulanmış konum bulunamadı") {
		t.Fatalf("bilinmeyen yer: %+v", a)
	}
}
