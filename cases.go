package main

// v6.1: API anahtarları (genel DPAPI deposu), vaka dosyası, kanıt dosyaları (SHA256) ve Wayback Machine.
// Vaka verileri yalnız bu bilgisayarda: %AppData%\OSINT-Atlas-TR\cases-v6.json ve evidence\<sha256>.<uzantı>

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ---------------- Genel şifreli anahtar deposu ----------------

var secretFiles = map[string]string{"tomtom": "tomtom.dpapi", "firms": "firms.dpapi", "opencellid": "opencellid.dpapi"}
var secretMu sync.Mutex

func secretPath(name string) (string, error) {
	f, ok := secretFiles[name]
	if !ok {
		return "", fmt.Errorf("bilinmeyen anahtar")
	}
	return filepath.Join(dataDir(), f), nil
}

func saveSecret(name, key string) error {
	p, err := secretPath(name)
	if err != nil {
		return err
	}
	c, err := encryptSecret([]byte(key))
	if err != nil {
		return err
	}
	secretMu.Lock()
	defer secretMu.Unlock()
	if err := os.WriteFile(p+".tmp", c, 0600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

func loadSecret(name string) (string, error) {
	p, err := secretPath(name)
	if err != nil {
		return "", err
	}
	secretMu.Lock()
	defer secretMu.Unlock()
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	plain, err := decryptSecret(b)
	return string(plain), err
}

func keysHandler(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "tomtom" || secretFiles[name] == "" {
		http.Error(w, "Anahtar adı geçersiz (TomTom için Yol trafiği kartını kullanın)", 400)
		return
	}
	switch r.Method {
	case "GET":
		k, err := loadSecret(name)
		writeJSON(w, map[string]bool{"saved": err == nil && k != ""})
	case "POST":
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		var in struct {
			Key string `json:"key"`
		}
		k := ""
		if json.NewDecoder(r.Body).Decode(&in) == nil {
			k = strings.TrimSpace(in.Key)
		}
		if len(k) < 8 || len(k) > 200 || strings.ContainsAny(k, "/?#& \t\r\n") {
			http.Error(w, "Geçersiz anahtar", 400)
			return
		}
		if err := saveSecret(name, k); err != nil {
			http.Error(w, "Anahtar kaydedilemedi: "+err.Error(), 500)
			return
		}
		writeJSON(w, map[string]bool{"saved": true})
	case "DELETE":
		p, _ := secretPath(name)
		secretMu.Lock()
		err := os.Remove(p)
		secretMu.Unlock()
		if err != nil && !os.IsNotExist(err) {
			http.Error(w, "Silinemedi", 500)
			return
		}
		writeJSON(w, map[string]bool{"saved": false})
	default:
		http.Error(w, "Desteklenmeyen yöntem", 405)
	}
}

// ---------------- Vaka dosyası ----------------

type caseItem struct {
	ID      string   `json:"id"`
	Type    string   `json:"type"` // note | place | link | file | layer
	Title   string   `json:"title"`
	Note    string   `json:"note,omitempty"`
	URL     string   `json:"url,omitempty"`
	Lat     *float64 `json:"lat,omitempty"`
	Lon     *float64 `json:"lon,omitempty"`
	At      string   `json:"at"`
	Source  string   `json:"source,omitempty"`
	SHA256  string   `json:"sha256,omitempty"`
	Mime    string   `json:"mime,omitempty"`
	Size    int64    `json:"size,omitempty"`
	Archive string   `json:"archive,omitempty"`
}

type caseFile struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Created string     `json:"created"`
	Updated string     `json:"updated"`
	Items   []caseItem `json:"items"`
}

var casesMu sync.Mutex

func casesPath() string { return filepath.Join(dataDir(), "cases-v6.json") }
func evidenceDir() string {
	d := filepath.Join(dataDir(), "evidence")
	_ = os.MkdirAll(d, 0700)
	return d
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func loadCases() []caseFile {
	b, err := os.ReadFile(casesPath())
	if err != nil {
		return []caseFile{}
	}
	var c []caseFile
	if json.Unmarshal(b, &c) != nil {
		return []caseFile{}
	}
	return c
}

func saveCases(c []caseFile) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(casesPath()+".tmp", b, 0600); err != nil {
		return err
	}
	return os.Rename(casesPath()+".tmp", casesPath())
}

func cleanText(s string, max int) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

func validateItem(it *caseItem) error {
	it.Title = cleanText(it.Title, 200)
	it.Note = cleanText(it.Note, 5000)
	it.Source = cleanText(it.Source, 300)
	if it.Title == "" {
		return fmt.Errorf("Başlık gerekli")
	}
	switch it.Type {
	case "note", "place", "link", "layer":
	default:
		return fmt.Errorf("Kayıt türü geçersiz")
	}
	if it.URL != "" {
		u, err := url.Parse(it.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || len(it.URL) > 2000 {
			return fmt.Errorf("Bağlantı http/https olmalı")
		}
	}
	if (it.Lat == nil) != (it.Lon == nil) || (it.Lat != nil && !validLatLon(*it.Lat, *it.Lon)) {
		return fmt.Errorf("Koordinat geçersiz")
	}
	return nil
}

func casesHandler(w http.ResponseWriter, r *http.Request) {
	casesMu.Lock()
	defer casesMu.Unlock()
	cases := loadCases()
	if r.Method == "GET" {
		writeJSON(w, cases)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Desteklenmeyen yöntem", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in struct {
		Op     string   `json:"op"`
		CaseID string   `json:"caseId"`
		ItemID string   `json:"itemId"`
		Name   string   `json:"name"`
		Item   caseItem `json:"item"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "Geçersiz istek", 400)
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	find := func(id string) int {
		for i := range cases {
			if cases[i].ID == id {
				return i
			}
		}
		return -1
	}
	switch in.Op {
	case "create":
		name := cleanText(in.Name, 120)
		if name == "" {
			http.Error(w, "Vaka adı gerekli", 400)
			return
		}
		if len(cases) >= 200 {
			http.Error(w, "En fazla 200 vaka", 400)
			return
		}
		cases = append(cases, caseFile{ID: newID(), Name: name, Created: now, Updated: now, Items: []caseItem{}})
	case "rename", "delete", "add", "remove":
		i := find(in.CaseID)
		if i < 0 {
			http.Error(w, "Vaka bulunamadı", 404)
			return
		}
		switch in.Op {
		case "rename":
			name := cleanText(in.Name, 120)
			if name == "" {
				http.Error(w, "Vaka adı gerekli", 400)
				return
			}
			cases[i].Name = name
		case "delete":
			// Kanıt dosyaları başka vakada da kullanılabileceğinden silinmez; yalnız vaka kaydı kaldırılır.
			cases = append(cases[:i], cases[i+1:]...)
		case "add":
			it := in.Item
			if err := validateItem(&it); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			if len(cases[i].Items) >= 2000 {
				http.Error(w, "Vaka başına en fazla 2000 kayıt", 400)
				return
			}
			it.ID, it.At, it.SHA256, it.Mime, it.Size = newID(), now, "", "", 0
			if it.Type != "file" {
				h := sha256.Sum256([]byte(it.Title + "\n" + it.Note + "\n" + it.URL))
				it.SHA256 = hex.EncodeToString(h[:]) // metin kaydının içerik özeti
			}
			cases[i].Items = append(cases[i].Items, it)
		case "remove":
			items := cases[i].Items[:0]
			for _, it := range cases[i].Items {
				if it.ID != in.ItemID {
					items = append(items, it)
				}
			}
			cases[i].Items = items
		}
		if in.Op != "delete" {
			cases[i].Updated = now
		}
	default:
		http.Error(w, "Geçersiz işlem", 400)
		return
	}
	if err := saveCases(cases); err != nil {
		http.Error(w, "Vaka kaydedilemedi", 500)
		return
	}
	writeJSON(w, cases)
}

var evidenceMimes = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif", "application/pdf": ".pdf", "text/plain": ".txt"}
var shaRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func sniffMime(b []byte) string {
	m := http.DetectContentType(b)
	if i := strings.Index(m, ";"); i > 0 {
		m = m[:i]
	}
	if m == "application/octet-stream" && len(b) > 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		m = "image/webp"
	}
	return m
}

// evidenceHandler: POST kanıt dosyası yükler (SHA256 + gerçek içerik türü denetimi), GET sunar.
func evidenceHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		sha := r.URL.Query().Get("sha")
		if !shaRe.MatchString(sha) {
			http.Error(w, "Geçersiz özet", 400)
			return
		}
		for mime, ext := range evidenceMimes {
			p := filepath.Join(evidenceDir(), sha+ext)
			if b, err := os.ReadFile(p); err == nil {
				w.Header().Set("Content-Type", mime)
				w.Header().Set("Content-Security-Policy", "sandbox")
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write(b)
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Desteklenmeyen yöntem", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 17<<20)
	var in struct {
		CaseID string   `json:"caseId"`
		Name   string   `json:"name"`
		Note   string   `json:"note"`
		Data   string   `json:"dataBase64"`
		Lat    *float64 `json:"lat"`
		Lon    *float64 `json:"lon"`
		Source string   `json:"source"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "Geçersiz istek veya dosya 12 MB'tan büyük", 400)
		return
	}
	data, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil || len(data) == 0 || len(data) > 12<<20 {
		http.Error(w, "Dosya okunamadı veya 12 MB'tan büyük", 400)
		return
	}
	mime := sniffMime(data)
	ext, ok := evidenceMimes[mime]
	if !ok {
		http.Error(w, "Desteklenmeyen dosya türü ("+mime+"); JPEG, PNG, WebP, GIF, PDF veya düz metin", 400)
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	p := filepath.Join(evidenceDir(), sha+ext)
	if _, err := os.Stat(p); err != nil {
		if err := os.WriteFile(p, data, 0600); err != nil {
			http.Error(w, "Kanıt kaydedilemedi", 500)
			return
		}
	}
	it := caseItem{ID: newID(), Type: "file", Title: cleanText(in.Name, 200), Note: cleanText(in.Note, 5000), Source: cleanText(in.Source, 300), At: time.Now().UTC().Format(time.RFC3339), SHA256: sha, Mime: mime, Size: int64(len(data))}
	if it.Title == "" {
		it.Title = "Kanıt dosyası"
	}
	if in.Lat != nil && in.Lon != nil && validLatLon(*in.Lat, *in.Lon) {
		it.Lat, it.Lon = in.Lat, in.Lon
	}
	casesMu.Lock()
	defer casesMu.Unlock()
	cases := loadCases()
	for i := range cases {
		if cases[i].ID == in.CaseID {
			cases[i].Items = append(cases[i].Items, it)
			cases[i].Updated = it.At
			if err := saveCases(cases); err != nil {
				http.Error(w, "Vaka kaydedilemedi", 500)
				return
			}
			writeJSON(w, map[string]interface{}{"item": it, "cases": cases})
			return
		}
	}
	http.Error(w, "Vaka bulunamadı", 404)
}

// ---------------- Wayback Machine ----------------

// publicURL: arşive gönderilecek bağlantı herkese açık bir http/https adresi olmalı (yerel/özel ağ adresleri gönderilmez).
func publicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2000 || u.User != nil {
		return "", fmt.Errorf("Geçerli bir http/https bağlantısı girin")
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".localhost") || !strings.Contains(h, ".") {
		return "", fmt.Errorf("Yerel adresler arşive gönderilmez")
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return "", fmt.Errorf("Özel ağ adresleri arşive gönderilmez")
	}
	return u.String(), nil
}

var snapshotRe = regexp.MustCompile(`/web/(\d{14})/`)

func archiveHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET": // mevcut en yakın arşiv kopyası (yalnız okuma)
		u, err := publicURL(r.URL.Query().Get("url"))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		b, _, ferr := fetchCached(r.Context(), "wb_avail_"+u, archiveBase+"/wayback/available?url="+url.QueryEscape(u), 10*time.Minute, 1<<20, nil)
		if ferr != nil {
			http.Error(w, "Wayback Machine sorgulanamadı: "+ferr.Error(), 502)
			return
		}
		var d struct {
			Snap struct {
				Closest *struct {
					URL       string `json:"url"`
					Timestamp string `json:"timestamp"`
					Status    string `json:"status"`
				} `json:"closest"`
			} `json:"archived_snapshots"`
		}
		_ = json.Unmarshal(b, &d)
		out := map[string]interface{}{"url": u, "found": d.Snap.Closest != nil}
		if c := d.Snap.Closest; c != nil {
			out["snapshot"] = strings.Replace(c.URL, "http://web.archive.org", "https://web.archive.org", 1)
			if t, err := time.Parse("20060102150405", c.Timestamp); err == nil {
				out["timestamp"] = t.UTC().Format(time.RFC3339)
			}
			out["status"] = c.Status
		}
		writeJSON(w, out)
	case "POST": // yeni arşiv kopyası iste (kullanıcı onayıyla, arayüzde)
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var in struct {
			URL string `json:"url"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			http.Error(w, "Geçersiz istek", 400)
			return
		}
		u, err := publicURL(in.URL)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 100*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", spnBase+"/save/"+u, nil)
		req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal evidence archiving)")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, "Wayback Machine'e ulaşılamadı veya zaman aşımı (arşivleme arka planda sürüyor olabilir; birkaç dakika sonra “Arşivi kontrol et” deneyin)", 504)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))
		final := resp.Request.URL.String()
		if m := snapshotRe.FindStringSubmatch(final); m != nil && resp.StatusCode < 400 {
			t, _ := time.Parse("20060102150405", m[1])
			writeJSON(w, map[string]interface{}{"url": u, "snapshot": final, "timestamp": t.UTC().Format(time.RFC3339)})
			return
		}
		msg := fmt.Sprintf("Wayback Machine arşivlemeyi tamamlamadı (HTTP %d)", resp.StatusCode)
		if resp.StatusCode == 429 {
			msg = "Wayback Machine hız sınırı (429): birkaç dakika sonra yeniden deneyin"
		}
		http.Error(w, msg, 502)
	default:
		http.Error(w, "Desteklenmeyen yöntem", 405)
	}
}
