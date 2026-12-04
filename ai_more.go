package main

// v6.1: Yerel AI'nin yaygınlaştırılması.
// 1) Yer adlı yeni niyetler: hava, nüfus, uydu görüntüsü tarihi, trafik, yangın, afet, yakındaki depremler.
//    Her biri ilgili Go uç noktasını çağırır, yanıt API kanıtından deterministik üretilir.
// 2) /api/ai-summarize: herhangi bir katmanın ekrandaki kayıtları (deprem, olay, güvenlik, trafik, vaka…)
//    yerel modele kanıt olarak verilir; özet, kanıtta olmayan sayı/il adı içerirse reddedilir.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var (
	kwWeather    = regexp.MustCompile(`(hava durumu|hava nasıl|havası|hava ne|sıcaklık|kaç derece|yağmur|rüzgâr|rüzgar)`)
	kwPopulation = regexp.MustCompile(`(nüfus|kaç kişi yaşı|nüfusu)`)
	kwImagery    = regexp.MustCompile(`(uydu görüntü|görüntü tarihi|çekim tarihi|görüntü ne zaman|uydu fotoğraf)`)
	kwTraffic    = regexp.MustCompile(`(trafik|sıkışıklık|kaza var|yol kapalı|yol çalışması)`)
	kwFire       = regexp.MustCompile(`(yangın|alev|ısıl anomali)`)
	kwDisaster   = regexp.MustCompile(`(afet|gdacs|sel |sel\b|kasırga|siklon|volkan|kuraklık)`)
	kmRe         = regexp.MustCompile(`(\d+(?:[.,]\d+)?)\s*(?:km|kilometre)`)
	placeSuffix  = regexp.MustCompile(`['’](?:da|de|ta|te|nın|nin|nun|nün|ın|in|un|ün|a|e|ya|ye|u|ü|ı|i|dan|den|tan|ten)$`)
)

// extractPlace: soru sözcüklere ayrılır; niyet kökleri (hava, nüfus, deprem…), dolgu sözcükleri ve sayılar atılır,
// kalan ilk ≤3 sözcük yer adıdır. (Go regexp \b Türkçe harfleri tanımadığı için sözcük bazında çalışılır.)
var intentStems = []string{"hava", "sıcaklık", "derece", "yağmur", "rüzgar", "rüzgâr", "nüfus", "uydu", "görüntü", "çekim", "fotoğraf", "trafik", "sıkışıklık", "kaza", "kapalı", "yol", "çalışma", "yangın", "alev", "ısıl", "anomali", "deprem", "sarsıntı", "zelzele", "afet", "gdacs", "sel", "kasırga", "siklon", "volkan", "kuraklık", "uyarı", "km", "kilometre", "yaşı"}
var placeFillers = map[string]bool{"nasıl": true, "nedir": true, "ne": true, "kaç": true, "var": true, "mı": true, "mi": true, "mu": true, "mü": true, "son": true, "bugün": true, "şu": true, "an": true, "şimdi": true, "çevresinde": true, "çevresi": true, "çevresindeki": true, "civarında": true, "civarı": true, "yakınında": true, "yakını": true, "yakınındaki": true, "bölgesinde": true, "bölgesi": true, "ilinde": true, "ilçesinde": true, "göster": true, "durumu": true, "durum": true, "bilgi": true, "ver": true, "olan": true, "olmuş": true, "oldu": true, "yarıçap": true, "içinde": true, "daire": true, "en": true, "güncel": true, "tarihi": true, "zaman": true, "alınmış": true, "çekilmiş": true, "yaşıyor": true, "kişi": true, "haber": true, "lütfen": true, "bana": true, "için": true, "ile": true, "kadar": true, "merkez": true, "merkezi": true, "listele": true, "neler": true, "hangi": true, "nerede": true}

func extractPlace(t string, _ *regexp.Regexp) string {
	words := strings.FieldsFunc(t, func(r rune) bool { return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '’') })
	out := []string{}
	for _, w := range words {
		if i := strings.IndexAny(w, "'’"); i > 0 {
			w = w[:i] // Kilis'te → kilis
		}
		w = placeSuffix.ReplaceAllString(w, "")
		if w == "" || placeFillers[w] || unicode.IsDigit([]rune(w)[0]) || len([]rune(w)) < 2 {
			continue
		}
		stem := false
		for _, st := range intentStems {
			if strings.HasPrefix(w, st) {
				stem = true
				break
			}
		}
		if !stem {
			out = append(out, w)
		}
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return strings.Join(out, " ")
}

// detectPlaceIntent: rota/genel deprem dışındaki yer adlı niyetler.
func detectPlaceIntent(q string) aiIntent {
	t := trLower(strings.TrimSpace(q))
	for _, c := range []struct {
		kind string
		kw   *regexp.Regexp
	}{{"weather", kwWeather}, {"population", kwPopulation}, {"imagery", kwImagery}, {"traffic", kwTraffic}, {"fire", kwFire}, {"disaster", kwDisaster}, {"quake_near", quakeWord}} {
		if c.kw.MatchString(t) {
			in := aiIntent{Kind: c.kind, From: extractPlace(t, c.kw)}
			if m := kmRe.FindStringSubmatch(t); m != nil {
				if v, err := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64); err == nil {
					in.RadiusKm = v
				}
			}
			return in
		}
	}
	return aiIntent{Kind: "general"}
}

// callLocal: mevcut uç noktayı süreç içinde çağırır (aynı doğrulama ve önbellek).
func callLocal(ctx context.Context, h http.HandlerFunc, method, path string, body interface{}) (int, []byte) {
	var req *http.Request
	if body != nil {
		b, _ := json.Marshal(body)
		req = httptest.NewRequest(method, path, strings.NewReader(string(b))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil).WithContext(ctx)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func srcRow(name, url, fetched string) map[string]string {
	return map[string]string{"name": name, "url": url, "fetched": fetched}
}

func placeAnswer(ctx context.Context, in aiIntent) *aiAnswer {
	fail := func(msg string) *aiAnswer {
		return &aiAnswer{Intent: in, Verified: false, Method: "kaynak bulunamadı", Answer: msg + " Model tahmini üretilmez.", Sources: []map[string]string{}}
	}
	needPlace := in.Kind != "disaster" && in.Kind != "quake_near"
	var pc *placeCandidate
	if in.From != "" {
		c, err := resolveCenter(ctx, in.From)
		if err != nil {
			if needPlace {
				return fail("Soru algılandı ancak “" + in.From + "” için doğrulanmış konum bulunamadı (" + err.Error() + ").")
			}
		} else {
			pc = c
		}
	}
	if pc == nil && needPlace {
		return fail("Soru algılandı ancak yer adı anlaşılamadı. Örnek: “Kilis'te hava durumu”, “Gaziantep nüfusu 5 km”.")
	}
	where := ""
	if pc != nil {
		where = fmt.Sprintf("%s (%s, %s; %s)", pc.Label, trNum(pc.Lat, 4), trNum(pc.Lon, 4), pc.KindLabel)
	}
	geoSrc := func() map[string]string { return srcRow("Nominatim (konum)", pc.OsmURL, "") }
	switch in.Kind {
	case "weather":
		code, b := callLocal(ctx, weather, "GET", fmt.Sprintf("/api/weather?lat=%.4f&lon=%.4f", pc.Lat, pc.Lon), nil)
		var d struct {
			Current map[string]interface{} `json:"current"`
		}
		if code != 200 || json.Unmarshal(b, &d) != nil || d.Current == nil {
			return fail("Hava verisi (Open-Meteo) alınamadı.")
		}
		c := d.Current
		ans := fmt.Sprintf("%s · Open-Meteo model verisi (anlık istasyon ölçümü olmayabilir)\nZaman: %v\nSıcaklık: %v °C · Nem: %%%v · Rüzgâr: %v km/sa · Yağış: %v mm", where, c["time"], c["temperature_2m"], c["relative_humidity_2m"], c["wind_speed_10m"], c["precipitation"])
		return &aiAnswer{Intent: in, Answer: ans, Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("Open-Meteo", "https://open-meteo.com", ""), geoSrc()}}
	case "population":
		r := in.RadiusKm
		if r <= 0 {
			r = 3
		}
		r = math.Max(0.2, math.Min(15, r))
		code, b := callLocal(ctx, populationCircle, "POST", "/api/population-circle", map[string]float64{"lat": pc.Lat, "lon": pc.Lon, "radiusKm": r})
		var d struct {
			Population, AreaKm2, Density float64
			DataSource                   string `json:"dataSource"`
			Fetched                      string `json:"fetched"`
		}
		if code != 200 || json.Unmarshal(b, &d) != nil {
			return fail("WorldPop nüfus tahmini alınamadı.")
		}
		ans := fmt.Sprintf("%s merkezli %s km yarıçap (%s km²)\nTahmini yerleşik nüfus ≈ %s kişi · yoğunluk ≈ %s kişi/km²\nKaynak: %s. Modellenmiş tahmindir; resmî ADNKS sayısı, anlık kalabalık veya telefon sayısı değildir.",
			where, trNum(r, 1), trNum(d.AreaKm2, 1), strconv.FormatFloat(math.Round(d.Population), 'f', 0, 64), strconv.FormatFloat(math.Round(d.Density), 'f', 0, 64), d.DataSource)
		return &aiAnswer{Intent: in, Answer: ans, Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("WorldPop", "https://www.worldpop.org", d.Fetched), geoSrc()}}
	case "imagery":
		code, b := callLocal(ctx, waybackMeta, "GET", fmt.Sprintf("/api/wayback/meta?lat=%.5f&lon=%.5f", pc.Lat, pc.Lon), nil)
		var d map[string]interface{}
		if code != 200 || json.Unmarshal(b, &d) != nil {
			return fail("Esri görüntü meta verisi alınamadı.")
		}
		if d["captureDate"] == nil {
			return fail(where + " için Esri çekim tarihi kaydı bulunamadı.")
		}
		ans := fmt.Sprintf("%s · Esri World Imagery (Wayback %v sürümü)\nÇekim tarihi: %v · sağlayıcı: %v · çözünürlük: %v m · konum doğruluğu ±%v m\nNot: NASA günlük görüntüsü daha yeni ama düşük çözünürlüklüdür; Esri mozaiği bölgeye göre farklı tarihlidir.",
			where, d["releaseDate"], d["captureDate"], d["provider"], d["resolutionM"], d["accuracyM"])
		return &aiAnswer{Intent: in, Answer: ans, Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("Esri World Imagery Metadata", "https://livingatlas.arcgis.com/wayback/", ""), geoSrc()}}
	case "traffic":
		d := 0.08
		code, b := callLocal(ctx, trafficIncidents, "GET", fmt.Sprintf("/api/traffic-incidents?south=%.4f&west=%.4f&north=%.4f&east=%.4f", pc.Lat-d, pc.Lon-d, pc.Lat+d, pc.Lon+d), nil)
		if code != 200 {
			return fail("TomTom trafik olayları alınamadı: " + strings.TrimSpace(string(b)))
		}
		var res struct {
			Incidents []trafficIncident `json:"incidents"`
			Fetched   string            `json:"fetched"`
		}
		_ = json.Unmarshal(b, &res)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s çevresi (~9 km) · TomTom canlı olay kaydı\n", where)
		if len(res.Incidents) == 0 {
			sb.WriteString("Şu an kayıtlı kaza, kapanış, yol çalışması veya sıkışıklık yok.")
		}
		for i, x := range res.Incidents {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&sb, "• %s (%s gecikme)%s%s%s\n", x.Label, x.Magnitude, strIf(x.Desc != "", " · "+x.Desc), strIf(x.From != "", " · "+x.From+" → "+x.To), strIf(x.DelayS > 0, fmt.Sprintf(" · +%d dk", x.DelayS/60)))
		}
		code2, b2 := callLocal(ctx, traffic, "POST", "/api/traffic", map[string]float64{"lat": pc.Lat, "lon": pc.Lon})
		if code2 == 200 {
			var f struct {
				Flow struct{ CurrentSpeed, FreeFlowSpeed float64 } `json:"flowSegmentData"`
			}
			if json.Unmarshal(b2, &f) == nil && f.Flow.FreeFlowSpeed > 0 {
				fmt.Fprintf(&sb, "Merkezdeki yol kesiti: ölçülen %s km/sa, serbest akış %s km/sa.", trNum(f.Flow.CurrentSpeed, 0), trNum(f.Flow.FreeFlowSpeed, 0))
			}
		}
		return &aiAnswer{Intent: in, Answer: sb.String(), Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("TomTom Traffic", "https://developer.tomtom.com", res.Fetched), geoSrc()}}
	case "fire":
		d := 0.5
		code, b := callLocal(ctx, firms, "GET", fmt.Sprintf("/api/firms?south=%.3f&west=%.3f&north=%.3f&east=%.3f&days=2", pc.Lat-d, pc.Lon-d, pc.Lat+d, pc.Lon+d), nil)
		if code != 200 {
			return fail("NASA FIRMS verisi alınamadı: " + strings.TrimSpace(string(b)))
		}
		var res struct {
			Fires   []firePoint `json:"fires"`
			Fetched string      `json:"fetched"`
		}
		_ = json.Unmarshal(b, &res)
		ans := fmt.Sprintf("%s çevresi (±0,5°, son 2 gün) · NASA FIRMS VIIRS: %d ısıl anomali tespiti.", where, len(res.Fires))
		for i, f := range res.Fires {
			if i >= 8 {
				break
			}
			ans += fmt.Sprintf("\n• %s, %s · %s · güven %s · FRP %s MW", trNum(f.Lat, 3), trNum(f.Lon, 3), f.Time, f.Confidence, trNum(f.FRP, 1))
		}
		ans += "\nIsıl anomali her zaman yangın değildir (sanayi, gaz yakma)."
		return &aiAnswer{Intent: in, Answer: ans, Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("NASA FIRMS", "https://firms.modaps.eosdis.nasa.gov", res.Fetched), geoSrc()}}
	case "disaster":
		code, b := callLocal(ctx, gdacs, "GET", "/api/gdacs?days=7", nil)
		if code != 200 {
			return fail("GDACS verisi alınamadı.")
		}
		var res struct {
			Events  []map[string]interface{} `json:"events"`
			Fetched string                   `json:"fetched"`
		}
		_ = json.Unmarshal(b, &res)
		type ev struct {
			m    map[string]interface{}
			dist float64
		}
		list := []ev{}
		for _, e := range res.Events {
			la, _ := e["lat"].(float64)
			lo, _ := e["lon"].(float64)
			dd := -1.0
			if pc != nil {
				dd = haversineM(pc.Lat, pc.Lon, la, lo) / 1000
				if dd > 1500 {
					continue
				}
			}
			list = append(list, ev{e, dd})
		}
		rank := map[string]int{"Red": 0, "Orange": 1, "Green": 2}
		sort.SliceStable(list, func(i, j int) bool {
			return rank[fmt.Sprint(list[i].m["alert"])] < rank[fmt.Sprint(list[j].m["alert"])]
		})
		var sb strings.Builder
		if pc != nil {
			fmt.Fprintf(&sb, "%s çevresi (1500 km) · GDACS son 7 gün: %d olay\n", where, len(list))
		} else {
			fmt.Fprintf(&sb, "Dünya geneli · GDACS son 7 gün: %d olay\n", len(list))
		}
		for i, e := range list {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&sb, "• %v · %v uyarı · %v%s\n", e.m["typeTR"], e.m["alertTR"], e.m["name"], strIf(e.dist >= 0, fmt.Sprintf(" · %s km", trNum(e.dist, 0))))
		}
		return &aiAnswer{Intent: in, Answer: sb.String(), Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("GDACS", "https://www.gdacs.org", res.Fetched)}}
	case "quake_near":
		if pc == nil {
			a, err := earthquakeAnswer(ctx)
			if err != nil {
				return fail("Deprem verisi alınamadı.")
			}
			a.Intent = in
			return a
		}
		r := in.RadiusKm
		if r <= 0 {
			r = 100
		}
		code, b := callLocal(ctx, earthquakesTR, "GET", "/api/eq-tr?source=afad&hours=168&minmag=1", nil)
		if code != 200 {
			return fail("AFAD verisi alınamadı.")
		}
		var res struct {
			Quakes  []quake `json:"quakes"`
			Fetched string  `json:"fetched"`
		}
		_ = json.Unmarshal(b, &res)
		near := []quake{}
		for _, q := range res.Quakes {
			if haversineM(pc.Lat, pc.Lon, q.Lat, q.Lon)/1000 <= r {
				near = append(near, q)
			}
		}
		sort.Slice(near, func(i, j int) bool { return near[i].Mag > near[j].Mag })
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s · %s km çevresi · AFAD son 7 gün, M1+: %d deprem\n", where, trNum(r, 0), len(near))
		for i, q := range near {
			if i >= 10 {
				break
			}
			t, _ := time.Parse(time.RFC3339, q.Time)
			fmt.Fprintf(&sb, "• M%s · %s · %s TSİ · %s km uzaklık\n", trNum(q.Mag, 1), q.Place, t.In(tsi).Format("02.01.2006 15:04"), trNum(haversineM(pc.Lat, pc.Lon, q.Lat, q.Lon)/1000, 0))
		}
		return &aiAnswer{Intent: in, Answer: sb.String(), Verified: true, Method: "deterministik", Sources: []map[string]string{srcRow("AFAD", "https://deprem.afad.gov.tr", res.Fetched), geoSrc()}}
	}
	return fail("Soru türü desteklenmiyor.")
}

func strIf(c bool, s string) string {
	if c {
		return s
	}
	return ""
}

// modelSummary: kanıt metniyle sınırlı, JSON şemalı model özeti + sayı/il adı doğrulaması.
func modelSummary(ctx context.Context, model, question, evidence string, maxSentences int) (summary, rejected string) {
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"ozet": map[string]string{"type": "string"}}, "required": []string{"ozet"}}
	sys := fmt.Sprintf("Türkçe yanıt ver; tek bir İngilizce sözcük bile kullanma. YALNIZCA verilen KAYITLAR'daki bilgileri kullan. Kayıtlarda olmayan hiçbir yer, sayı, tarih, kişi veya olay yazma; tahmin etme. Sayıları kayıttaki gibi yaz. Belirsizlik varsa açıkça söyle. En fazla %d cümle. JSON döndür: {\"ozet\": \"...\"}", maxSentences)
	why := ""
	// En fazla 2 deneme: ilk özet reddedilirse gerekçe modele bildirilir.
	for attempt := 0; attempt < 2; attempt++ {
		s := sys
		if why != "" {
			s += " ÖNCEKİ YANITIN REDDEDİLDİ: " + why + ". Bu hatayı yapma."
		}
		out, err := ollamaGenerate(ctx, model, s, "KAYITLAR:\n"+evidence+"\n\nİSTEK: "+question, schema)
		if err != nil {
			return "", "Model özeti alınamadı: " + err.Error()
		}
		var p struct {
			Ozet string `json:"ozet"`
		}
		if json.Unmarshal([]byte(out), &p) != nil || strings.TrimSpace(p.Ozet) == "" {
			why = "yapılandırılmış JSON döndürmedin"
			continue
		}
		ok, w := verifyAgainstEvidence(p.Ozet, evidence)
		if ok {
			return strings.TrimSpace(p.Ozet), ""
		}
		why = w
	}
	return "", "Model özeti iki denemede de doğrulamadan geçemedi (" + why + "); gösterilmedi."
}

var summarizeKinds = map[string]string{"earthquakes": "deprem listesi", "gdelt": "otomatik haber olayları", "gdacs": "afet uyarıları", "safety": "rota hız/kamera kayıtları", "traffic": "rota trafik ölçümleri", "incidents": "trafik olayları", "case": "vaka dosyası kayıtları", "gps": "GPS doğruluk göstergesi", "fires": "ısıl anomali tespitleri", "osm": "OSM değişiklikleri", "news": "haber başlıkları", "generic": "uygulama verisi", "towers": "baz istasyonu / hücre istatistikleri"}

// aiSummarize: ekrandaki bir katmanın kayıtlarını yerel modelle doğrulanmış biçimde özetler.
func aiSummarize(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in struct {
		Model    string   `json:"model"`
		Kind     string   `json:"kind"`
		Title    string   `json:"title"`
		Facts    []string `json:"facts"`
		Question string   `json:"question"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "Geçersiz istek", 400)
		return
	}
	if !modelNameRe.MatchString(in.Model) {
		http.Error(w, "Önce “Yerel modelleri bul” ile bir model seç", 400)
		return
	}
	label, ok := summarizeKinds[in.Kind]
	if !ok {
		http.Error(w, "Katman türü geçersiz", 400)
		return
	}
	facts := []string{}
	for _, f := range in.Facts {
		f = cleanText(f, 400)
		if f != "" {
			facts = append(facts, f)
		}
		if len(facts) >= 150 {
			break
		}
	}
	if len(facts) == 0 {
		http.Error(w, "Özetlenecek kayıt yok; önce katmanı yükle", 400)
		return
	}
	q := cleanText(in.Question, 500)
	if q == "" {
		q = "Bu " + label + " kayıtlarını Türkçe özetle: en önemli 3–5 noktayı, sayıları ve konumları kayıtlardan aynen kullanarak ver; kayıtların sınırlamalarını belirt."
	}
	evidence := cleanText(in.Title, 200) + "\n" + strings.Join(facts, "\n")
	sum, rej := modelSummary(r.Context(), in.Model, q, evidence, 6)
	writeJSON(w, map[string]interface{}{"kind": in.Kind, "label": label, "facts": len(facts), "summary": sum, "rejected": rej, "verified": sum != "", "model": in.Model,
		"notice": "Özet yalnız ekrandaki " + strconv.Itoa(len(facts)) + " kayda dayanır; sayılar ve il adları kayıtlarla karşılaştırıldı. Yorum içeren ifadeleri kaynaktan doğrula."})
}
