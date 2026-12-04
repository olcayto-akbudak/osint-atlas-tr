package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Gerçek sınıflar/koordinatlar 14.11.2026 canlı Nominatim (jsonv2, countrycodes=tr) ölçümünden alınmıştır.
var nominatimFixtures = map[string]string{
	"kilis": `[
	 {"place_id":1,"osm_type":"relation","osm_id":223122,"lat":"36.7797","lon":"37.1417","category":"boundary","type":"administrative","place_rank":8,"addresstype":"province","name":"Kilis","display_name":"Kilis, Güneydoğu Anadolu Bölgesi, Türkiye"},
	 {"place_id":2,"osm_type":"relation","osm_id":1240868,"lat":"36.7166","lon":"37.1146","category":"boundary","type":"administrative","place_rank":12,"addresstype":"city","name":"Kilis Merkez","display_name":"Kilis Merkez, Kilis, Güneydoğu Anadolu Bölgesi, Türkiye"}]`,
	"kadirli": `[
	 {"place_id":3,"osm_type":"relation","osm_id":1248435,"lat":"37.4618","lon":"36.1694","category":"boundary","type":"administrative","place_rank":12,"addresstype":"county","name":"Kadirli","display_name":"Kadirli, Osmaniye, Akdeniz Bölgesi, Türkiye"},
	 {"place_id":4,"osm_type":"relation","osm_id":7070601,"lat":"37.3740","lon":"36.0975","category":"boundary","type":"administrative","place_rank":14,"addresstype":"town","name":"Kadirli İlçe Merkezi","display_name":"Kadirli İlçe Merkezi, Kadirli, Osmaniye, Akdeniz Bölgesi, Türkiye"}]`,
	"gaziantep": `[
	 {"place_id":5,"osm_type":"node","osm_id":26487670,"lat":"37.0628","lon":"37.3793","category":"place","type":"city","place_rank":16,"addresstype":"city","name":"Gaziantep","display_name":"Gaziantep, Şahinbey, Gaziantep, Güneydoğu Anadolu Bölgesi, 27220, Türkiye"},
	 {"place_id":6,"osm_type":"relation","osm_id":223139,"lat":"36.9666","lon":"37.4074","category":"boundary","type":"administrative","place_rank":8,"addresstype":"province","name":"Gaziantep","display_name":"Gaziantep, Güneydoğu Anadolu Bölgesi, Türkiye"}]`,
	// Yalnız idari alan dönen örnek: admin_centre çözümlemesi tetiklenmeli
	"ornekil": `[
	 {"place_id":7,"osm_type":"relation","osm_id":999,"lat":"38.0","lon":"35.0","category":"boundary","type":"administrative","place_rank":8,"addresstype":"province","name":"Örnekil","display_name":"Örnekil, Türkiye"}]`,
	"yeni mahalle kadirli": `[
	 {"place_id":8,"osm_type":"way","osm_id":55,"lat":"37.3801","lon":"36.0912","category":"place","type":"neighbourhood","place_rank":20,"addresstype":"neighbourhood","name":"Yeni Mahalle","display_name":"Yeni Mahalle, Kadirli, Osmaniye, Türkiye"}]`,
}

// Gerçek merkez referansları (OSM yerleşim noktaları).
var refCenters = map[string][2]float64{
	"gaziantep": {37.0662, 37.3833},
	"kilis":     {36.7184, 37.1212},
	"kadirli":   {37.3737, 36.0989},
}

func fmtSscanf(s string, lon, lat *float64) (int, error) { return fmt.Sscanf(s, "%f,%f", lon, lat) }
func ftoa(f float64) string                              { return strconv.FormatFloat(f, 'f', 6, 64) }

func resetCache() {
	cache.Lock()
	cache.m = map[string]entry{}
	cache.Unlock()
}

func fakeNominatim(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		q = strings.ReplaceAll(q, ",", "")
		body, ok := nominatimFixtures[q]
		if !ok {
			body = "[]"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	old, oldI := nominatimBase, nominatimInterval
	nominatimBase, nominatimInterval = s.URL, time.Millisecond
	t.Cleanup(func() { nominatimBase, nominatimInterval = old, oldI; s.Close() })
	return s
}

// fakeOSRM: düz çizgi boyunca sık noktalı geometri + adımlar üretir; mesafe = 1,25 × kuş uçuşu.
func fakeOSRM(t *testing.T, snapM float64) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/route/v1/driving/"), ";")
		type ll struct{ lat, lon float64 }
		pts := []ll{}
		for _, p := range parts {
			var lon, lat float64
			_, _ = fmtSscanf(p, &lon, &lat)
			pts = append(pts, ll{lat, lon})
		}
		a, b := pts[0], pts[len(pts)-1]
		d := haversineM(a.lat, a.lon, b.lat, b.lon) * 1.25
		coords := ""
		for i := 0; i <= 50; i++ {
			f := float64(i) / 50
			if i > 0 {
				coords += ","
			}
			coords += "[" + ftoa(a.lon+(b.lon-a.lon)*f) + "," + ftoa(a.lat+(b.lat-a.lat)*f) + "]"
		}
		body := `{"code":"Ok","waypoints":[{"name":"Başlangıç Cd.","location":[` + ftoa(a.lon) + `,` + ftoa(a.lat) + `],"distance":` + ftoa(snapM) + `},{"name":"Varış Cd.","location":[` + ftoa(b.lon) + `,` + ftoa(b.lat) + `],"distance":12}],
		 "routes":[{"distance":` + ftoa(d) + `,"duration":` + ftoa(d/22) + `,"geometry":{"type":"LineString","coordinates":[` + coords + `]},
		 "legs":[{"distance":` + ftoa(d) + `,"duration":` + ftoa(d/22) + `,"summary":"D850","steps":[
		  {"distance":` + ftoa(d*0.8) + `,"duration":1,"name":"","ref":"D850","maneuver":{"type":"depart","location":[` + ftoa(a.lon) + `,` + ftoa(a.lat) + `]}},
		  {"distance":` + ftoa(d*0.2) + `,"duration":1,"name":"İnönü Caddesi","maneuver":{"type":"turn","modifier":"right","location":[` + ftoa(b.lon) + `,` + ftoa(b.lat) + `]}},
		  {"distance":0,"duration":0,"name":"İnönü Caddesi","maneuver":{"type":"arrive","location":[` + ftoa(b.lon) + `,` + ftoa(b.lat) + `]}}]}]}]}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	old := osrmBase
	osrmBase = s.URL
	t.Cleanup(func() { osrmBase = old; s.Close() })
	return s
}
