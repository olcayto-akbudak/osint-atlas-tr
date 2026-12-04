package main

// v6: Yerel sunucu koruması.
// - DNS rebinding: Host başlığı yalnız 127.0.0.1:<port> / localhost:<port> olabilir.
// - CSRF: başka sitelerden gelen (Sec-Fetch-Site: cross-site / yabancı Origin) API çağrıları reddedilir;
//   POST gövdesi application/json olmalı (düz HTML form ile tetiklenemez).
// Böylece kötü niyetli bir web sayfası TomTom kotasını harcayamaz, yerel kayıtları değiştiremez/okuyamaz.

import (
	"net/http"
	"net/url"
	"strings"
)

func localGuard(next http.Handler, port string) http.Handler {
	allowed := map[string]bool{"127.0.0.1:" + port: true, "localhost:" + port: true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[strings.ToLower(r.Host)] {
			http.Error(w, "Yalnız yerel adres kabul edilir", http.StatusMisdirectedRequest)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// "no-referrer" KULLANILMAZ: OSM karo sunucusu (tile.openstreetmap.org) Referer'sız istekleri
		// "403 Access blocked" ile engeller (v6.0-dev EXE'de görüldü). Yalnız köken (http://127.0.0.1:port/) gönderilir; yol/sorgu gönderilmez.
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if s := r.Header.Get("Sec-Fetch-Site"); s == "cross-site" || s == "same-site" {
				http.Error(w, "Başka sitelerden API erişimi engellendi", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" && o != "null" {
				u, err := url.Parse(o)
				if err != nil || !allowed[strings.ToLower(u.Host)] {
					http.Error(w, "Başka sitelerden API erişimi engellendi", http.StatusForbidden)
					return
				}
			} else if o == "null" {
				http.Error(w, "Başka sitelerden API erişimi engellendi", http.StatusForbidden)
				return
			}
			// Tek istisna: OpenCellID dosya içe aktarma ham gövde alır (Origin/Host/Sec-Fetch denetimleri yine geçerli).
			ct := strings.ToLower(r.Header.Get("Content-Type"))
			rawOK := r.URL.Path == "/api/opencellid/import-file" && (strings.HasPrefix(ct, "application/gzip") || strings.HasPrefix(ct, "application/x-gzip") || strings.HasPrefix(ct, "application/octet-stream") || strings.HasPrefix(ct, "text/csv"))
			if r.Method == http.MethodPost && !rawOK && !strings.HasPrefix(ct, "application/json") {
				http.Error(w, "JSON gövde gerekli", http.StatusUnsupportedMediaType)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
