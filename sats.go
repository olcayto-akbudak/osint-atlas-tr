package main

// Uydu yörünge verisi (TLE).
//
// v6.3: CelesTrak kurallarına uyum.
//   - Her grup diske yazılır (tle-<grup>.json); 2 saatten önce CelesTrak'a tekrar gidilmez (yeniden başlatmada da).
//   - 403/429 alınırsa 12 saat CelesTrak'a hiç gidilmez (celestrak-block.json); engel aşılmaya çalışılmaz.
//
// v6.4 (canlı ölçüm 15.11.2026: CelesTrak yeniden 200; 403 geçiciydi):
//   - Yedek zinciri: diskteki eski TLE (≤14 gün) → SatNOGS DB + TLE API (tle.ivanstanojevic.me, CelesTrak aynası) birleşik.
//     SatNOGS tek başına çok dardı (Sentinel/Landsat yok, GPS 2, Starlink 6 uydu); TLE API bu boşlukları kapatır.
//   - Aynı uydu birden çok kaynakta varsa NORAD numarasına göre tekilleştirilir, epoch'u en yeni olan tutulur.
//   - Enkaz (DEB) ve roket gövdesi (R/B) kayıtları atılır.
//   - CelesTrak "son indirmeden beri güncellenmedi" derse diskteki veri GÜNCEL sayılır (eskiden yanlışlıkla yedeğe düşüyordu).
//   - Yeni gruplar: "resource" (yer gözlem) haritada seçilebilir; "turkey" (Türk uyduları, CelesTrak NAME sorgularıyla).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	celestrakBase  = "https://celestrak.org"
	satnogsTLEURL  = "https://db.satnogs.org/api/tle/?format=json"
	tleAPIBase     = "https://tle.ivanstanojevic.me/api/tle/"
	tleMinRefetch  = 2 * time.Hour
	tleBlockFor    = 12 * time.Hour
	tleMaxStale    = 14 * 24 * time.Hour
	tleFallbackTTL = 6 * time.Hour
	tleQueryGap    = 700 * time.Millisecond // aynı kaynağa ardışık sorgular arası bekleme
	// Yedekte epoch'u bundan eski kayıt atılır (atmosfere girmiş / artık izlenmeyen nesne).
	tleFallbackMaxEpochAge = 30 * 24 * time.Hour
)

type tleSat struct {
	Name string `json:"OBJECT_NAME"`
	ID   string `json:"NORAD_CAT_ID"`
	L1   string `json:"TLE_LINE1"`
	L2   string `json:"TLE_LINE2"`
}

type tleFile struct {
	Fetched time.Time `json:"fetched"`
	Checked time.Time `json:"checked,omitempty"` // CelesTrak'a en son sorulan an ("güncellenmedi" yanıtı dahil)
	Source  string    `json:"source"`
	Sats    []tleSat  `json:"sats"`
}

func (f *tleFile) lastCheck() time.Time {
	if f.Checked.After(f.Fetched) {
		return f.Checked
	}
	return f.Fetched
}

// satGroup: bir uydu grubunun birincil (CelesTrak) ve yedek kaynaklarda nasıl bulunacağı.
type satGroup struct {
	Label     string
	CTQueries []string       // CelesTrak gp.php sorguları ("GROUP=stations", "NAME=TURKSAT")
	Match     *regexp.Regexp // yedek kaynaklardan süzme
	Search    []string       // TLE API arama terimleri
	Pages     int            // TLE API terim başına sayfa (100 kayıt/sayfa)
}

var satGroups = map[string]satGroup{
	"stations": {Label: "Uzay istasyonları", CTQueries: []string{"GROUP=stations"},
		Match:  regexp.MustCompile(`^(ISS|CSS|TIANZHOU|SHENZHOU|SOYUZ|PROGRESS|DRAGON|CREW DRAGON|CYGNUS)\b`),
		Search: []string{"ISS (", "CSS (", "SHENZHOU", "TIANZHOU", "SOYUZ MS", "PROGRESS MS", "DRAGON", "CYGNUS"}},
	"visual": {Label: "Görünür uydular", CTQueries: []string{"GROUP=visual"},
		Match:  regexp.MustCompile(`^(ISS|CSS|HST|TIANGONG)\b`),
		Search: []string{"ISS (", "CSS (", "HST"}},
	"weather": {Label: "Meteoroloji", CTQueries: []string{"GROUP=weather"},
		Match:  regexp.MustCompile(`^(NOAA|METEOR|METOP|GOES|FENGYUN|FY-|HIMAWARI|METEOSAT|DMSP|SUOMI|JPSS|ELEKTRO|ARKTIKA)`),
		Search: []string{"NOAA", "METEOR", "METOP", "GOES", "FENGYUN", "HIMAWARI", "METEOSAT"}},
	"gps-ops": {Label: "GPS", CTQueries: []string{"GROUP=gps-ops"},
		Match:  regexp.MustCompile(`^(NAVSTAR|GPS)`),
		Search: []string{"NAVSTAR"}},
	"starlink": {Label: "Starlink", CTQueries: []string{"GROUP=starlink"},
		Match:  regexp.MustCompile(`^STARLINK`),
		Search: []string{"STARLINK"}, Pages: 3},
	"resource": {Label: "Yer gözlem", CTQueries: []string{"GROUP=resource", "NAME=SENTINEL-1"}, // resource grubunda Sentinel-1C/1D yok (ölçüldü 15.11.2026)
		Match:  regexp.MustCompile(`^(SENTINEL|LANDSAT|TERRA|AQUA|SPOT|PLEIADES|WORLDVIEW|KOMPSAT|RESURS|GAOFEN|GOKTURK|RASAT|IMECE)`),
		Search: []string{"SENTINEL", "LANDSAT", "TERRA", "AQUA", "SPOT", "PLEIADES", "WORLDVIEW", "GOKTURK", "IMECE", "RASAT"}},
	"turkey": {Label: "Türk uyduları", CTQueries: []string{"NAME=TURKSAT", "NAME=GOKTURK", "NAME=IMECE", "NAME=RASAT", "NAME=BILSAT"},
		Match:  regexp.MustCompile(`^(TURKSAT|GOKTURK|IMECE|RASAT|BILSAT)`),
		Search: []string{"TURKSAT", "GOKTURK", "IMECE", "RASAT", "BILSAT"}},
}

var debrisRe = regexp.MustCompile(`\b(DEB|R/B|AKM|PLAT)\b`)

var tleMu sync.Mutex
var tleMem = map[string]*tleFile{}

func tlePath(name string) string { return filepath.Join(dataDir(), "tle-"+name+".json") }
func blockPath() string          { return filepath.Join(dataDir(), "celestrak-block.json") }

func readTLEFile(name string) *tleFile {
	b, err := os.ReadFile(tlePath(name))
	if err != nil {
		return nil
	}
	var f tleFile
	if json.Unmarshal(b, &f) != nil || len(f.Sats) == 0 {
		return nil
	}
	return &f
}

func writeTLEFile(name string, f *tleFile) {
	b, _ := json.Marshal(f)
	p := tlePath(name)
	if os.WriteFile(p+".tmp", b, 0600) == nil {
		_ = os.Rename(p+".tmp", p)
	}
}

func memTLE(name string) *tleFile {
	tleMu.Lock()
	defer tleMu.Unlock()
	return tleMem[name]
}

func storeTLE(name string, f *tleFile, disk bool) {
	if disk {
		writeTLEFile(name, f)
	}
	tleMu.Lock()
	tleMem[name] = f
	tleMu.Unlock()
}

func celestrakBlockedUntil() time.Time {
	var b struct {
		Until  time.Time `json:"until"`
		Reason string    `json:"reason"`
	}
	if raw, err := os.ReadFile(blockPath()); err == nil && json.Unmarshal(raw, &b) == nil {
		return b.Until
	}
	return time.Time{}
}

func setCelestrakBlock(reason string) {
	b, _ := json.Marshal(map[string]interface{}{"until": time.Now().Add(tleBlockFor), "reason": reason})
	_ = os.WriteFile(blockPath(), b, 0600)
	log.Printf("CelesTrak erişimi %s nedeniyle %v duraklatıldı", reason, tleBlockFor)
}

// parseTLEText: 3 satırlı TLE metni → kayıtlar.
func parseTLEText(raw string) []tleSat {
	lines := strings.Split(strings.ReplaceAll(raw, "\r", ""), "\n")
	out := []tleSat{}
	for i := 0; i+2 < len(lines); i++ {
		name, l1, l2 := strings.TrimSpace(lines[i]), strings.TrimSpace(lines[i+1]), strings.TrimSpace(lines[i+2])
		if strings.HasPrefix(l1, "1 ") && strings.HasPrefix(l2, "2 ") && len(l1) >= 69 && len(l2) >= 69 {
			id := strings.TrimLeft(strings.TrimSpace(l1[2:7]), "0")
			if id == "" {
				id = "0"
			}
			out = append(out, tleSat{Name: strings.TrimPrefix(name, "0 "), ID: id, L1: l1, L2: l2})
			i += 2
		}
	}
	return out
}

// tleEpoch: 1. satırdaki epoch → yıl*1000+gün (karşılaştırma için). Okunamazsa 0.
func tleEpoch(l1 string) float64 {
	if len(l1) < 32 {
		return 0
	}
	yy, err1 := strconv.Atoi(strings.TrimSpace(l1[18:20]))
	day, err2 := strconv.ParseFloat(strings.TrimSpace(l1[20:32]), 64)
	if err1 != nil || err2 != nil {
		return 0
	}
	year := 2000 + yy
	if yy >= 57 {
		year = 1900 + yy
	}
	return float64(year)*1000 + day
}

// tleEpochTime: 1. satırdaki epoch → UTC zaman. Okunamazsa sıfır zaman.
func tleEpochTime(l1 string) time.Time {
	e := tleEpoch(l1)
	if e == 0 {
		return time.Time{}
	}
	year := int(e / 1000)
	day := e - float64(year)*1000
	return time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration((day - 1) * 24 * float64(time.Hour)))
}

// mergeSats: NORAD numarasına göre tekilleştirir (en yeni epoch kalır), enkaz/roket gövdesini atar, ada göre sıralar.
func mergeSats(lists ...[]tleSat) []tleSat {
	best := map[string]tleSat{}
	order := []string{}
	for _, list := range lists {
		for _, s := range list {
			if s.ID == "" || debrisRe.MatchString(strings.ToUpper(s.Name)) {
				continue
			}
			old, ok := best[s.ID]
			if !ok {
				order = append(order, s.ID)
				best[s.ID] = s
			} else if tleEpoch(s.L1) > tleEpoch(old.L1) {
				best[s.ID] = s
			}
		}
	}
	out := make([]tleSat, 0, len(order))
	for _, id := range order {
		out = append(out, best[id])
	}
	return out
}

func satnogsAll(ctx context.Context) (*tleFile, error) {
	if f := memTLE("_satnogs"); f != nil && time.Since(f.Fetched) < tleFallbackTTL {
		return f, nil
	}
	if f := readTLEFile("_satnogs"); f != nil && time.Since(f.Fetched) < tleFallbackTTL {
		storeTLE("_satnogs", f, false)
		return f, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", satnogsTLEURL, nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research; cached 6h)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("SatNOGS'a bağlanılamadı")
	}
	defer resp.Body.Close()
	var rows []struct{ Tle0, Tle1, Tle2 string }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 20<<20)).Decode(&rows) != nil {
		return nil, fmt.Errorf("SatNOGS yanıtı alınamadı (HTTP %d)", resp.StatusCode)
	}
	f := &tleFile{Fetched: time.Now().UTC(), Source: "SatNOGS DB"}
	for _, r := range rows {
		if s := parseTLEText(r.Tle0 + "\n" + r.Tle1 + "\n" + r.Tle2); len(s) == 1 {
			f.Sats = append(f.Sats, s[0])
		}
	}
	f.Sats = mergeSats(f.Sats)
	storeTLE("_satnogs", f, true)
	return f, nil
}

// tleAPIGroup: TLE API'den (CelesTrak aynası) grubun arama terimleriyle kayıt toplar. 6 saat diskte tutulur.
func tleAPIGroup(ctx context.Context, group string, g satGroup) (*tleFile, error) {
	key := "_tleapi-" + group
	if f := memTLE(key); f != nil && time.Since(f.Fetched) < tleFallbackTTL {
		return f, nil
	}
	if f := readTLEFile(key); f != nil && time.Since(f.Fetched) < tleFallbackTTL {
		storeTLE(key, f, false)
		return f, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	pages := g.Pages
	if pages < 1 {
		pages = 1
	}
	var all []tleSat
	var lastErr error
	ok, sent := 0, 0
	for _, term := range g.Search {
		for p := 1; p <= pages; p++ {
			if sent++; sent > 1 {
				select {
				case <-ctx.Done():
					return nil, fmt.Errorf("TLE API zaman aşımı")
				case <-time.After(tleQueryGap):
				}
			}
			u := tleAPIBase + "?" + url.Values{"search": {term}, "page-size": {"100"}, "page": {strconv.Itoa(p)}}.Encode()
			req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
			req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research; fallback, cached 6h)")
			req.Header.Set("Accept", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				lastErr = fmt.Errorf("TLE API'ye bağlanılamadı")
				break
			}
			var body struct {
				Total  int `json:"totalItems"`
				Member []struct {
					ID    int    `json:"satelliteId"`
					Name  string `json:"name"`
					Line1 string `json:"line1"`
					Line2 string `json:"line2"`
				} `json:"member"`
			}
			derr := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body)
			resp.Body.Close()
			if resp.StatusCode != 200 || derr != nil {
				lastErr = fmt.Errorf("TLE API HTTP %d", resp.StatusCode)
				break
			}
			ok++
			for _, m := range body.Member {
				if s := parseTLEText(m.Name + "\n" + m.Line1 + "\n" + m.Line2); len(s) == 1 {
					all = append(all, s[0])
				}
			}
			if p*100 >= body.Total {
				break
			}
		}
	}
	if ok == 0 {
		if lastErr == nil {
			lastErr = fmt.Errorf("TLE API yanıt vermedi")
		}
		return nil, lastErr
	}
	f := &tleFile{Fetched: time.Now().UTC(), Source: "TLE API (CelesTrak aynası)", Sats: all}
	storeTLE(key, f, true)
	return f, nil
}

type tleResult struct {
	Sats    []tleSat `json:"sats"`
	Group   string   `json:"group"`
	Label   string   `json:"label"`
	Fetched string   `json:"fetched"`
	AgeH    float64  `json:"ageHours"`
	Source  string   `json:"source"`
	Stale   bool     `json:"stale"`
	Partial bool     `json:"partial"`
	Note    string   `json:"note,omitempty"`
	Blocked string   `json:"celestrakPausedUntil,omitempty"`
}

func asResult(group string, f *tleFile, stale, partial bool, note string) *tleResult {
	r := &tleResult{Sats: f.Sats, Group: group, Label: satGroups[group].Label, Fetched: f.Fetched.UTC().Format(time.RFC3339), AgeH: float64(int(time.Since(f.Fetched).Hours()*10)) / 10, Source: f.Source, Stale: stale, Partial: partial, Note: strings.TrimSpace(note)}
	if until := celestrakBlockedUntil(); until.After(time.Now()) {
		r.Blocked = until.UTC().Format(time.RFC3339)
	}
	return r
}

var tleFetchMu sync.Mutex // aynı anda tek CelesTrak isteği

// errNotUpdated: CelesTrak "son indirmeden beri güncellenmedi" dedi → elimizdeki veri güncel.
var errNotUpdated = fmt.Errorf("CelesTrak: veri son indirmeden beri güncellenmedi")

func getTLE(ctx context.Context, group string) (*tleResult, error) {
	g := satGroups[group]
	mem := memTLE(group)
	if mem == nil {
		if mem = readTLEFile(group); mem != nil {
			storeTLE(group, mem, false)
		}
	}
	if mem != nil && time.Since(mem.lastCheck()) < tleMinRefetch {
		return asResult(group, mem, false, false, ""), nil
	}
	note := ""
	if until := celestrakBlockedUntil(); until.After(time.Now()) {
		note = fmt.Sprintf("CelesTrak erişimi %s TSİ'ye kadar duraklatıldı (daha önce HTTP 403/429 alındı; sık indirme engeli). Engel aşılmaya çalışılmaz.", until.In(tsi).Format("02.01 15:04"))
	} else {
		tleFetchMu.Lock()
		f, err := fetchCelestrak(ctx, g.CTQueries, g.Match)
		tleFetchMu.Unlock()
		if err == nil {
			storeTLE(group, f, true)
			return asResult(group, f, false, false, ""), nil
		}
		if err == errNotUpdated && mem != nil {
			cp := *mem
			cp.Checked = time.Now().UTC()
			storeTLE(group, &cp, true)
			return asResult(group, &cp, false, false, "CelesTrak'ta yeni veri yok; diskteki TLE günceldir."), nil
		}
		note = err.Error()
		log.Printf("TLE %s: %s", group, note)
	}
	if mem != nil && time.Since(mem.Fetched) < tleMaxStale {
		return asResult(group, mem, true, false, note+fmt.Sprintf(" Diskteki %.0f saat önceki TLE kullanılıyor (yörünge tahmini birkaç gün için yeterli doğrulukta; yaş arttıkça sapma büyür).", time.Since(mem.Fetched).Hours())), nil
	}
	return fallbackTLE(ctx, group, g, note)
}

// fallbackTLE: SatNOGS + TLE API birleşik yedek. İkisi de yoksa açık hata.
func fallbackTLE(ctx context.Context, group string, g satGroup, note string) (*tleResult, error) {
	type res struct {
		f   *tleFile
		err error
	}
	snc, apic := make(chan res, 1), make(chan res, 1)
	go func() { f, err := satnogsAll(ctx); snc <- res{f, err} }()
	go func() { f, err := tleAPIGroup(ctx, group, g); apic <- res{f, err} }()
	sn, api := <-snc, <-apic

	var lists [][]tleSat
	var sources, failures []string
	var oldest time.Time
	dropped := 0
	use := func(r res, name string) {
		if r.err != nil {
			failures = append(failures, name+": "+r.err.Error())
			return
		}
		var sub []tleSat
		for _, s := range r.f.Sats {
			if g.Match != nil && !g.Match.MatchString(strings.ToUpper(s.Name)) {
				continue
			}
			// Yedek kaynaklar atmosfere girmiş / artık izlenmeyen nesnelerin son TLE'sini de tutar (ölçüldü:
			// "CREW DRAGON 6" 1168 gün). Epoch'u çok eski kayıt yanlış konum çizer → atılır.
			if et := tleEpochTime(s.L1); et.IsZero() || time.Since(et) > tleFallbackMaxEpochAge {
				dropped++
				continue
			}
			sub = append(sub, s)
		}
		if len(sub) == 0 {
			return
		}
		lists = append(lists, sub)
		sources = append(sources, fmt.Sprintf("%s (%d)", r.f.Source, len(sub)))
		if oldest.IsZero() || r.f.Fetched.Before(oldest) {
			oldest = r.f.Fetched
		}
	}
	use(api, "TLE API")
	use(sn, "SatNOGS")
	merged := mergeSats(lists...)
	if len(merged) == 0 {
		why := "Yedek kaynaklarda bu grup için uydu yok."
		if len(failures) > 0 {
			why = "Yedek kaynaklar da alınamadı (" + strings.Join(failures, "; ") + ")."
		}
		return nil, fmt.Errorf("%s %s", note, why)
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Name < merged[j].Name })
	f := &tleFile{Fetched: oldest, Source: strings.Join(sources, " + ") + " · yedek", Sats: merged}
	extra := fmt.Sprintf(" Yedek kaynak kullanılıyor: %d uydu. CelesTrak grubuyla birebir aynı olmayabilir (ad süzgeci).", len(merged))
	if dropped > 0 {
		extra += fmt.Sprintf(" Epoch'u %d günden eski %d kayıt (atmosfere girmiş/izlenmeyen) çıkarıldı.", int(tleFallbackMaxEpochAge.Hours()/24), dropped)
	}
	if len(failures) > 0 {
		extra += " Ulaşılamayan yedek: " + strings.Join(failures, "; ") + "."
	}
	return asResult(group, f, false, true, note+extra), nil
}

// fetchCelestrak: grubun tüm CelesTrak sorgularını sırayla yapar; 403/429'da tüm CelesTrak erişimi duraklatılır.
// NAME= sorguları alt dize eşleşmesidir (ör. RASAT → ELARASAT); sonuçları grubun ad süzgecinden geçer.
func fetchCelestrak(ctx context.Context, queries []string, match *regexp.Regexp) (*tleFile, error) {
	var all []tleSat
	notUpdated := 0
	for i, q := range queries {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("CelesTrak sorgusu iptal edildi.")
			case <-time.After(tleQueryGap):
			}
		}
		s, err := celestrakQuery(ctx, q)
		if err == errNotUpdated {
			notUpdated++
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, x := range s {
			if !strings.HasPrefix(q, "NAME=") || match == nil || match.MatchString(strings.ToUpper(x.Name)) {
				all = append(all, x)
			}
		}
	}
	if notUpdated > 0 {
		// Çok sorgulu grupta bir kısmı bile "güncellenmedi" dese eksik veri kaydetmektense eldekini koru.
		return nil, errNotUpdated
	}
	all = mergeSats(all)
	if len(all) == 0 {
		return nil, fmt.Errorf("CelesTrak yanıtında TLE yok (grup adı geçersiz olabilir).")
	}
	return &tleFile{Fetched: time.Now().UTC(), Checked: time.Now().UTC(), Source: "CelesTrak", Sats: all}, nil
}

func celestrakQuery(ctx context.Context, q string) ([]tleSat, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", celestrakBase+"/NORAD/elements/gp.php?"+q+"&FORMAT=TLE", nil)
	req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal research; cached, max once per 2h per group)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("CelesTrak'a bağlanılamadı (internet/zaman aşımı).")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode == 403 || resp.StatusCode == 429:
		setCelestrakBlock(fmt.Sprintf("HTTP %d", resp.StatusCode))
		return nil, fmt.Errorf("CelesTrak HTTP %d: bu IP sık indirme nedeniyle geçici engellenmiş olabilir; 12 saat tekrar denenmeyecek.", resp.StatusCode)
	case resp.StatusCode != 200:
		return nil, fmt.Errorf("CelesTrak HTTP %d.", resp.StatusCode)
	}
	txt := string(raw)
	low := strings.ToLower(txt)
	if strings.Contains(low, "has not updated since your last") {
		return nil, errNotUpdated
	}
	s := parseTLEText(txt)
	if len(s) == 0 && strings.HasPrefix(q, "GROUP=") {
		return nil, fmt.Errorf("CelesTrak yanıtında TLE yok (grup adı geçersiz olabilir).")
	}
	return s, nil // NAME= sorgusunda boş sonuç hata değildir
}

func sats(w http.ResponseWriter, r *http.Request) {
	group := r.URL.Query().Get("group")
	if _, ok := satGroups[group]; !ok {
		http.Error(w, "Grup desteklenmiyor", 400)
		return
	}
	res, err := getTLE(r.Context(), group)
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), 502)
		return
	}
	w.Header().Set("X-Data-Fetched", res.Fetched)
	writeJSON(w, res)
}

func tleStatus() map[string]interface{} {
	out := map[string]interface{}{}
	for g := range satGroups {
		if f := readTLEFile(g); f != nil {
			out[g] = map[string]interface{}{"fetched": f.Fetched, "checked": f.Checked, "source": f.Source, "count": len(f.Sats)}
		}
		if f := readTLEFile("_tleapi-" + g); f != nil {
			out["yedek-"+g] = map[string]interface{}{"fetched": f.Fetched, "source": f.Source, "count": len(f.Sats)}
		}
	}
	if f := readTLEFile("_satnogs"); f != nil {
		out["yedek-satnogs"] = map[string]interface{}{"fetched": f.Fetched, "count": len(f.Sats)}
	}
	if u := celestrakBlockedUntil(); u.After(time.Now()) {
		out["celestrakPausedUntil"] = u
	}
	return out
}
