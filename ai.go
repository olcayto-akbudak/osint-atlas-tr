package main

// v6: Yapay zekâ yönlendiricisi (intent router).
// Sorun: "Gaziantep–Kilis alternatif yolları" sorusunda yerel model Kocaeli üzerinden 300 km yol uydurdu.
// Çözüm: Soru önce kurallı bir yönlendiriciden geçer. Rota/mesafe soruları Nominatim + OSRM'e,
// deprem soruları USGS'ye gider. Yanıt bu kanıttan deterministik olarak üretilir. Model yalnızca
// kanıtı Türkçe özetleyebilir; özetindeki her sayı ve il adı kanıtta geçmiyorsa özet REDDEDİLİR.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var ollamaBase = "http://127.0.0.1:11434"
var usgsDayURL = "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/2.5_day.geojson"

func trLower(s string) string { return strings.ToLowerSpecial(unicode.TurkishCase, s) }

type aiIntent struct {
	Kind     string  `json:"kind"` // route | earthquake | general
	From     string  `json:"from,omitempty"`
	To       string  `json:"to,omitempty"`
	RadiusKm float64 `json:"radiusKm,omitempty"`
}

var (
	routeKeyword = regexp.MustCompile(`(yol|rota|güzerg|mesafe|\bkm\b|kilometre|nasıl gid|alternatif|arası|arasında|arasindaki|arasındaki|kaç saat|kaç dakika|ulaşım)`)
	reBetween    = regexp.MustCompile(`^(.+?)\s+(?:ile|ve)\s+(.+?)\s+aras`)
	reTwoWords   = regexp.MustCompile(`^(\S+)\s+(\S+)\s+aras`)
	reArrow      = regexp.MustCompile(`^(.+?)\s*(?:->|→|–|—|-)\s*(.+?)(?:\s+(?:aras|yol|rota|güzerg|mesafe|kaç|nasıl|alternatif).*)?$`)
	reFromTo     = regexp.MustCompile(`^(.+?)['’](?:dan|den|tan|ten)\s+(.+?)['’](?:a|e|ya|ye|na|ne)\b`)
	reFromToBare = regexp.MustCompile(`^(\S+?)(?:dan|den|tan|ten)\s+(\S+?)\s+(?:nasıl|kaç|yol|rota|gid|güzerg|mesafe|alternatif)`)
	quakeWord    = regexp.MustCompile(`(deprem|sarsıntı|zelzele)`)
	fillerWords  = regexp.MustCompile(`\b(merkezi?|şehir|il|ilçe|yer alan|olan|bana|lütfen|göster|söyle)\b`)
)

func cleanPlace(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, " ,.;:?!\"'’")
	s = fillerWords.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

func detectIntent(q string) aiIntent {
	t := trLower(strings.TrimSpace(q))
	if quakeWord.MatchString(t) && !routeKeyword.MatchString(t) {
		return aiIntent{Kind: "earthquake"}
	}
	if routeKeyword.MatchString(t) || strings.ContainsAny(t, "→") {
		for _, re := range []*regexp.Regexp{reBetween, reFromTo, reArrow, reTwoWords, reFromToBare} {
			if m := re.FindStringSubmatch(t); m != nil {
				a, b := cleanPlace(m[1]), cleanPlace(m[2])
				if a != "" && b != "" && a != b && len(a) <= 80 && len(b) <= 80 {
					return aiIntent{Kind: "route", From: a, To: b}
				}
			}
		}
	}
	return aiIntent{Kind: "general"}
}

// nameVariants: ekli yazımlarda ("kilise") kök denemeleri.
func nameVariants(s string) []string {
	out := []string{s}
	for _, suf := range []string{"dan", "den", "tan", "ten", "ya", "ye", "a", "e"} {
		if strings.HasSuffix(s, suf) && len([]rune(s))-len([]rune(suf)) >= 3 {
			out = append(out, strings.TrimSuffix(s, suf))
		}
	}
	return out
}

type routeEvidence struct {
	From     placeCandidate `json:"baslangic"`
	To       placeCandidate `json:"varis"`
	Routes   []routeSummary `json:"guzergahlar"`
	Fetched  string         `json:"sorguZamani"`
	Warnings []string       `json:"uyarilar"`
}

type routeSummary struct {
	Index    int      `json:"sira"`
	KM       float64  `json:"km"`
	Minutes  int      `json:"dakika"`
	MainWays []string `json:"anaYollar"`
}

func mainRoads(r osrmRoute, max int) []string {
	agg := map[string]float64{}
	order := []string{}
	for _, l := range r.Legs {
		for _, s := range l.Steps {
			n := strings.TrimSpace(s.Ref)
			if n == "" {
				n = strings.TrimSpace(s.Name)
			}
			if n == "" {
				continue
			}
			if _, ok := agg[n]; !ok {
				order = append(order, n)
			}
			agg[n] += s.Distance
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return agg[order[i]] > agg[order[j]] })
	out := []string{}
	for _, n := range order {
		if agg[n] < 2000 || len(out) >= max {
			continue
		}
		out = append(out, fmt.Sprintf("%s (%.0f km)", n, agg[n]/1000))
	}
	return out
}

func trNum(f float64, dec int) string {
	return strings.Replace(strconv.FormatFloat(f, 'f', dec, 64), ".", ",", 1)
}

func resolveCenter(ctx context.Context, name string) (*placeCandidate, error) {
	var lastErr error
	for _, v := range nameVariants(name) {
		res, err := locateCandidates(ctx, v, true, true)
		if err != nil {
			lastErr = err
			continue
		}
		if c, ok := bestCenter(res); ok {
			return c, nil
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("\"%s\" için doğrulanmış şehir/ilçe merkezi bulunamadı", name)
}

func buildRouteEvidence(ctx context.Context, in aiIntent) (*routeEvidence, error) {
	from, err := resolveCenter(ctx, in.From)
	if err != nil {
		return nil, err
	}
	to, err := resolveCenter(ctx, in.To)
	if err != nil {
		return nil, err
	}
	pts := [][2]float64{{from.Lat, from.Lon}, {to.Lat, to.Lon}}
	resp, err := fetchOSRM(ctx, pts)
	if err != nil {
		return nil, err
	}
	ev := &routeEvidence{From: *from, To: *to, Fetched: time.Now().UTC().Format(time.RFC3339)}
	v := validateRoute(pts, resp)
	ev.Warnings = v.Warnings
	for i, r := range resp.Routes {
		ev.Routes = append(ev.Routes, routeSummary{Index: i + 1, KM: math.Round(r.Distance/100) / 10, Minutes: int(math.Round(r.Duration / 60)), MainWays: mainRoads(r, 4)})
	}
	return ev, nil
}

func routeAnswer(ev *routeEvidence) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s → %s · doğrulanmış yol ağı sonucu (OSRM / OpenStreetMap, trafiksiz)\n", ev.From.Label, ev.To.Label)
	fmt.Fprintf(&b, "Başlangıç: %s — %s (%s, %s)\n", ev.From.Label, ev.From.KindLabel, trNum(ev.From.Lat, 4), trNum(ev.From.Lon, 4))
	fmt.Fprintf(&b, "Varış: %s — %s (%s, %s)\n\n", ev.To.Label, ev.To.KindLabel, trNum(ev.To.Lat, 4), trNum(ev.To.Lon, 4))
	for _, r := range ev.Routes {
		fmt.Fprintf(&b, "%d. güzergâh: %s km · yaklaşık %d dk", r.Index, trNum(r.KM, 1), r.Minutes)
		if len(r.MainWays) > 0 {
			fmt.Fprintf(&b, " · ana yollar: %s", strings.Join(r.MainWays, ", "))
		}
		b.WriteString("\n")
	}
	if len(ev.Routes) == 1 {
		b.WriteString("\nOSRM bu iki merkez arasında tek güzergâh döndürdü; başka alternatif yol doğrulanamadı. Varsayımsal alternatif üretilmez.\n")
	}
	for _, w := range ev.Warnings {
		b.WriteString("Uyarı: " + w + "\n")
	}
	b.WriteString("\nSüreler canlı trafik içermez. Kaynak: OSRM router.project-osrm.org, OpenStreetMap / Nominatim · Sorgu: " + ev.Fetched)
	return b.String()
}

var turkishProvinces = []string{"adana", "adıyaman", "afyonkarahisar", "ağrı", "amasya", "ankara", "antalya", "artvin", "aydın", "balıkesir", "bilecik", "bingöl", "bitlis", "bolu", "burdur", "bursa", "çanakkale", "çankırı", "çorum", "denizli", "diyarbakır", "edirne", "elazığ", "erzincan", "erzurum", "eskişehir", "gaziantep", "giresun", "gümüşhane", "hakkari", "hatay", "ısparta", "mersin", "istanbul", "izmir", "kars", "kastamonu", "kayseri", "kırklareli", "kırşehir", "kocaeli", "konya", "kütahya", "malatya", "manisa", "kahramanmaraş", "mardin", "muğla", "muş", "nevşehir", "niğde", "ordu", "rize", "sakarya", "samsun", "siirt", "sinop", "sivas", "tekirdağ", "tokat", "trabzon", "tunceli", "şanlıurfa", "uşak", "van", "yozgat", "zonguldak", "aksaray", "bayburt", "karaman", "kırıkkale", "batman", "şırnak", "bartın", "ardahan", "ığdır", "yalova", "karabük", "kilis", "osmaniye", "düzce"}

var numRe = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
var englishWords = map[string]bool{"the": true, "in": true, "of": true, "and": true, "is": true, "are": true, "was": true, "were": true, "with": true, "at": true, "to": true, "on": true, "for": true, "from": true, "there": true, "this": true, "that": true, "approximately": true, "about": true, "people": true, "population": true, "road": true, "roads": true, "main": true}

// englishWord: kesme işaretli Türkçe ekler ("Kilis'in") bölünmeden sözcük sözcük denetler.
func englishWord(s string) string {
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(unicode.IsLetter(r) || r == '\'' || r == '’') }) {
		if englishWords[w] {
			return w
		}
	}
	return ""
}

// numberCandidates: "1.188.603", "1,188,603", "105.517", "13.4", "13,4" gibi yazımların olası değerleri.
// Tek ayırıcı ve ardından tam 3 hane varsa hem ondalık hem binlik yorumu döner (ör. 105.517 → 105,517 ve 105517).
func numberCandidates(m string) []float64 {
	nd, nc := strings.Count(m, "."), strings.Count(m, ",")
	try := func(x string) []float64 {
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return []float64{f}
		}
		return nil
	}
	switch {
	case nd == 0 && nc == 0:
		return try(m)
	case nd > 0 && nc > 0: // son gelen ayırıcı ondalık
		if strings.LastIndex(m, ".") > strings.LastIndex(m, ",") {
			return try(strings.ReplaceAll(m, ",", ""))
		}
		return try(strings.Replace(strings.ReplaceAll(m, ".", ""), ",", ".", 1))
	default:
		sep := "."
		if nc > 0 {
			sep = ","
		}
		if strings.Count(m, sep) > 1 { // yalnız binlik ayırıcı
			return try(strings.ReplaceAll(m, sep, ""))
		}
		dec := try(strings.Replace(m, sep, ".", 1))
		parts := strings.Split(m, sep)
		if len(parts[1]) == 3 {
			dec = append(dec, try(parts[0]+parts[1])...)
		}
		return dec
	}
}

func numbersIn(s string) []float64 {
	out := []float64{}
	for _, m := range numRe.FindAllString(s, -1) {
		out = append(out, numberCandidates(m)...)
	}
	return out
}

// verifyAgainstEvidence: model metnindeki her sayı ve her il adı kanıtta geçmeli; İngilizce ifade kabul edilmez.
func verifyAgainstEvidence(model, evidence string) (bool, string) {
	if m := englishWord(model); m != "" {
		return false, "İngilizce ifade içeriyor: " + m
	}
	allowed := numbersIn(evidence)
	for i := 0; i <= 10; i++ {
		allowed = append(allowed, float64(i))
	}
	for _, m := range numRe.FindAllString(model, -1) {
		ok := false
		for _, n := range numberCandidates(m) {
			for _, a := range allowed {
				if math.Abs(a-n) <= 0.051 || (math.Abs(a) > 1000 && math.Abs(a-n)/math.Abs(a) < 0.0005) {
					ok = true
					break
				}
			}
			if ok {
				break
			}
		}
		if !ok {
			return false, "kanıtta olmayan sayı: " + m
		}
	}
	// ı/i katlaması: Kandilli gibi kaynaklar "TUNCELI" (ASCII I) yazar; Türkçe küçültmede "tuncelı" olur.
	fold := func(s string) string { return strings.ReplaceAll(trLower(s), "ı", "i") }
	le := fold(evidence)
	words := strings.FieldsFunc(fold(model), func(r rune) bool { return !unicode.IsLetter(r) })
	for _, wd := range words {
		for _, p0 := range turkishProvinces {
			p := fold(p0)
			// "kocaeli", "kocaeliden", "kocaeli'ye" → il adı + en fazla 4 harf ek
			if strings.HasPrefix(wd, p) && len([]rune(wd))-len([]rune(p)) <= 4 && !strings.Contains(le, p) {
				return false, "kanıtta olmayan il adı: " + p0
			}
		}
	}
	return true, ""
}

func ollamaGenerate(ctx context.Context, model, system, prompt string, format interface{}) (string, error) {
	payload := map[string]interface{}{"model": model, "system": system, "prompt": prompt, "stream": false, "options": map[string]interface{}{"temperature": 0}}
	if format != nil {
		payload["format"] = format
	}
	body, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", ollamaBase+"/api/generate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("Ollama çalışmıyor veya yanıt vermedi")
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 200000))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("Ollama HTTP %d", resp.StatusCode)
	}
	var out struct {
		Response string `json:"response"`
	}
	if json.Unmarshal(b, &out) != nil {
		return "", fmt.Errorf("Ollama yanıtı çözümlenemedi")
	}
	return out.Response, nil
}

var modelNameRe = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,100}$`)

type aiAnswer struct {
	Intent   aiIntent            `json:"intent"`
	Answer   string              `json:"answer"`
	Verified bool                `json:"verified"`
	Method   string              `json:"method"`
	Summary  string              `json:"summary,omitempty"`
	Rejected string              `json:"rejected,omitempty"`
	Sources  []map[string]string `json:"sources"`
	Evidence interface{}         `json:"evidence,omitempty"`
}

func earthquakeAnswer(ctx context.Context) (*aiAnswer, error) {
	// v6.1: Türkiye için önce AFAD (UTC saatler, M2.5+ son 24 saat); alınamazsa USGS.
	now := time.Now().UTC()
	afadURL := fmt.Sprintf("%s/apiv2/event/filter?start=%s&end=%s&format=json&minmag=2.5&orderby=timedesc&limit=500", afadBase, now.Add(-24*time.Hour).Format("2006-01-02T15:04:05"), now.Format("2006-01-02T15:04:05"))
	if b, at, err := fetchCached(ctx, fmt.Sprintf("afad_ai_%d", now.Unix()/180), afadURL, 3*time.Minute, 8<<20, nil); err == nil {
		if qs, err := parseAFAD(b); err == nil {
			sort.Slice(qs, func(i, j int) bool { return qs[i].Mag > qs[j].Mag })
			var sb strings.Builder
			sb.WriteString("Son 24 saat, M2.5+ · Kaynak: AFAD Deprem Dairesi (saatler TSİ)\n")
			if len(qs) == 0 {
				sb.WriteString("Bu aralıkta AFAD listesinde M2.5+ kayıt yok.")
			}
			for i, q := range qs {
				if i >= 10 {
					break
				}
				t, _ := time.Parse(time.RFC3339, q.Time)
				fmt.Fprintf(&sb, "• M%s (%s) · %s · %s TSİ · derinlik %s km\n", trNum(q.Mag, 1), q.MagType, q.Place, t.In(tsi).Format("02.01.2006 15:04"), trNum(q.DepthKm, 1))
			}
			return &aiAnswer{Intent: aiIntent{Kind: "earthquake"}, Answer: sb.String(), Verified: true, Method: "deterministik",
				Sources: []map[string]string{{"name": "AFAD apiv2", "url": "https://deprem.afad.gov.tr/last-earthquakes", "fetched": at.UTC().Format(time.RFC3339)}}}, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", usgsDayURL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("USGS deprem kaynağına erişilemedi")
	}
	defer resp.Body.Close()
	var fc struct {
		Features []struct {
			Properties struct {
				Mag   float64 `json:"mag"`
				Place string  `json:"place"`
				Time  int64   `json:"time"`
				URL   string  `json:"url"`
			} `json:"properties"`
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&fc) != nil {
		return nil, fmt.Errorf("USGS yanıtı okunamadı")
	}
	type q struct {
		mag         float64
		place, when string
	}
	list := []q{}
	for _, f := range fc.Features {
		c := f.Geometry.Coordinates
		if len(c) < 2 || c[1] < 35.5 || c[1] > 42.5 || c[0] < 25.5 || c[0] > 45 {
			continue
		}
		list = append(list, q{f.Properties.Mag, f.Properties.Place, time.UnixMilli(f.Properties.Time).In(time.FixedZone("TSİ", 3*3600)).Format("02.01.2006 15:04")})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mag > list[j].mag })
	var b strings.Builder
	b.WriteString("Türkiye ve yakın çevresi (enlem 35,5–42,5 · boylam 25,5–45), son 24 saat, M2.5+ · Kaynak: USGS\n")
	if len(list) == 0 {
		b.WriteString("Bu aralıkta USGS akışında kayıt yok. (AFAD/Kandilli verileri bu uygulamaya bağlı değildir.)")
	}
	for i, x := range list {
		if i >= 10 {
			break
		}
		fmt.Fprintf(&b, "• M%s · %s · %s TSİ\n", trNum(x.mag, 1), x.place, x.when)
	}
	return &aiAnswer{Intent: aiIntent{Kind: "earthquake"}, Answer: b.String(), Verified: true, Method: "deterministik",
		Sources: []map[string]string{{"name": "USGS 2.5_day GeoJSON", "url": usgsDayURL, "fetched": time.Now().UTC().Format(time.RFC3339)}}}, nil
}

func aiAsk(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST gerekli", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8000)
	var in struct {
		Model    string `json:"model"`
		Question string `json:"question"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(strings.TrimSpace(in.Question)) < 3 || len(in.Question) > 2000 {
		http.Error(w, "Geçersiz soru", 400)
		return
	}
	if in.Model != "" && !modelNameRe.MatchString(in.Model) {
		http.Error(w, "Model adı geçersiz", 400)
		return
	}
	intent := detectIntent(in.Question)
	// v6.1: genel/deprem soruları yer adlı niyetlere (hava, nüfus, görüntü tarihi, trafik, yangın, afet, yakın deprem) yönlendirilir.
	if intent.Kind == "general" || intent.Kind == "earthquake" {
		if pi := detectPlaceIntent(in.Question); pi.Kind != "general" {
			intent = pi
		}
	}
	write := func(a *aiAnswer) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(a)
	}
	switch intent.Kind {
	case "route":
		ev, err := buildRouteEvidence(r.Context(), intent)
		if err != nil {
			write(&aiAnswer{Intent: intent, Verified: false, Method: "kaynak bulunamadı",
				Answer:  "Bu soru rota sorusu olarak algılandı (" + intent.From + " → " + intent.To + ") ancak doğrulanmış veri alınamadı: " + err.Error() + ". Model tahmini yol/mesafe üretmeyecek.",
				Sources: []map[string]string{}})
			return
		}
		ans := &aiAnswer{Intent: intent, Answer: routeAnswer(ev), Verified: true, Method: "deterministik (API kanıtı)", Evidence: ev,
			Sources: []map[string]string{
				{"name": "OSRM / OpenStreetMap", "url": osrmBase, "fetched": ev.Fetched},
				{"name": "Nominatim (başlangıç)", "url": ev.From.OsmURL},
				{"name": "Nominatim (varış)", "url": ev.To.OsmURL}}}
		if in.Model != "" {
			evJSON, _ := json.Marshal(ev)
			schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"ozet": map[string]string{"type": "string"}}, "required": []string{"ozet"}}
			sys := "Türkçe yanıt ver. YALNIZCA verilen KANIT JSON'undaki bilgileri kullan. Kanıtta olmayan hiçbir yer, yol, sayı, mesafe veya süre yazma. Yalnız Türkçe kelimeler kullan, İngilizce terim yazma. En fazla 4 cümle. JSON döndür: {\"ozet\": \"...\"}"
			out, err := ollamaGenerate(r.Context(), in.Model, sys, "KANIT:\n"+string(evJSON)+"\n\nSORU: "+in.Question, schema)
			if err == nil {
				var parsed struct {
					Ozet string `json:"ozet"`
				}
				if json.Unmarshal([]byte(out), &parsed) == nil && strings.TrimSpace(parsed.Ozet) != "" {
					if ok, why := verifyAgainstEvidence(parsed.Ozet, ans.Answer+" "+string(evJSON)); ok {
						ans.Summary, ans.Method = parsed.Ozet, "API kanıtı + doğrulanmış model özeti"
					} else {
						ans.Rejected = "Model özeti doğrulamadan geçemedi (" + why + "); gösterilmedi."
					}
				} else {
					ans.Rejected = "Model yapılandırılmış JSON döndürmedi; özet gösterilmedi."
				}
			} else {
				ans.Rejected = "Model özeti alınamadı: " + err.Error()
			}
		}
		write(ans)
	case "weather", "population", "imagery", "traffic", "fire", "disaster", "quake_near":
		ans := placeAnswer(r.Context(), intent)
		if in.Model != "" && ans.Verified {
			ans.Summary, ans.Rejected = modelSummary(r.Context(), in.Model, in.Question, ans.Answer, 4)
			if ans.Summary != "" {
				ans.Method = "API kanıtı + doğrulanmış model özeti"
			}
		}
		write(ans)
	case "earthquake":
		a, err := earthquakeAnswer(r.Context())
		if err != nil {
			write(&aiAnswer{Intent: intent, Answer: "Deprem sorusu algılandı ancak kaynak alınamadı: " + err.Error(), Method: "kaynak bulunamadı", Sources: []map[string]string{}})
			return
		}
		write(a)
	default:
		write(&aiAnswer{Intent: intent, Verified: false, Method: "yönlendirilemedi",
			Answer:  "Bu soru bir veri katmanına yönlendirilemedi. Doğrulanmış yanıt verilen soru türleri: rota/mesafe (ör. \"Gaziantep ile Kilis arası alternatif yollar\"), depremler (\"Kilis çevresinde son depremler\"), hava (\"Kilis'te hava durumu\"), nüfus (\"Gaziantep nüfusu 5 km\"), uydu görüntüsü tarihi, trafik, yangın ve afet uyarıları. Serbest metin analizi kaynaksızdır ve doğrulanmamış olarak işaretlenir.",
			Sources: []map[string]string{}})
	}
}
