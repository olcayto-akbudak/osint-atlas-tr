package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postJSON(h http.HandlerFunc, path string, body interface{}) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestRoadRoutesStartEndValidation(t *testing.T) {
	fakeOSRM(t, 40)
	k, kd := refCenters["kilis"], refCenters["kadirli"]
	rec := postJSON(roadRoutes, "/api/road-routes", map[string]interface{}{"startLat": k[0], "startLon": k[1], "endLat": kd[0], "endLon": kd[1]})
	if rec.Code != 200 {
		t.Fatalf("kod %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Routes     []osrmRoute     `json:"routes"`
		Validation routeValidation `json:"validation"`
		Traffic    bool            `json:"trafficIncluded"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.Validation.OK || out.Traffic || len(out.Routes) != 1 {
		t.Fatalf("doğrulama: %+v", out.Validation)
	}
	c := out.Routes[0].Geometry.Coordinates
	if haversineM(k[0], k[1], c[0][1], c[0][0]) > 100 || haversineM(kd[0], kd[1], c[len(c)-1][1], c[len(c)-1][0]) > 100 {
		t.Fatal("geometri uçları başlangıç/varışa denk gelmeli")
	}
}

func TestRoadRoutesFarSnapWarns(t *testing.T) {
	fakeOSRM(t, 4800) // örn. il sınırı merkezi dağlık alanda → yola 4,8 km
	rec := postJSON(roadRoutes, "/api/road-routes", map[string]interface{}{"startLat": 37.4618, "startLon": 36.1694, "endLat": 36.7184, "endLon": 37.1212})
	var out struct {
		Validation routeValidation `json:"validation"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Validation.OK || len(out.Validation.Warnings) == 0 || !strings.Contains(out.Validation.Warnings[0], "uzak") {
		t.Fatalf("uzak eşleme uyarısı beklenir: %+v", out.Validation)
	}
}

func TestRoadRoutesInputValidation(t *testing.T) {
	cases := []map[string]interface{}{
		{"startLat": 95, "startLon": 1, "endLat": 1, "endLon": 2},
		{"startLat": 1, "startLon": 1, "endLat": 1, "endLon": 1},
		{"startLat": 1, "startLon": 1, "endLat": 2, "endLon": 2, "via": [][]float64{{1, 1.5}, {1, 1.6}, {1, 1.7}, {1, 1.8}}},
	}
	for i, c := range cases {
		if rec := postJSON(roadRoutes, "/api/road-routes", c); rec.Code != 400 {
			t.Fatalf("durum %d: kod %d", i, rec.Code)
		}
	}
}

func TestOSRMURLWithVia(t *testing.T) {
	u := osrmURL([][2]float64{{37, 37}, {36.9, 37.2}, {36.7, 37.1}})
	if !strings.Contains(u, "alternatives=false") || strings.Count(u, ";") != 2 {
		t.Fatal(u)
	}
}

func TestValidateChunkRejectsStraightLines(t *testing.T) {
	// v5.9: 200 km rotadan 14 nokta → aralar ~15 km düz çizgi; yol dışı alan taranıyordu.
	if _, err := validateChunk([][]float64{{36.7, 37.1}, {36.85, 37.2}}); err == nil {
		t.Fatal("3 km'yi aşan aralık reddedilmeli")
	}
	if _, err := validateChunk([][]float64{{36.7, 37.1}, {36.71, 37.1}, {36.72, 37.11}}); err != nil {
		t.Fatal(err)
	}
}

func TestParseSafetyNoInventedLimitsAndCorridor(t *testing.T) {
	raw := `{"elements":[
	 {"type":"way","id":1,"center":{"lat":36.8,"lon":37.1},"timestamp":"2025-03-01T10:00:00Z","tags":{"highway":"primary","ref":"D850","maxspeed":"90","check_date:maxspeed":"2024-06-01"}},
	 {"type":"way","id":2,"center":{"lat":36.81,"lon":37.1},"tags":{"highway":"primary","name":"Sınırsız Yol"}},
	 {"type":"way","id":3,"center":{"lat":36.82,"lon":37.1},"tags":{"highway":"trunk","maxspeed:forward":"110","maxspeed:backward":"90"}},
	 {"type":"node","id":10,"lat":36.8,"lon":37.1,"timestamp":"2023-01-01T00:00:00Z","tags":{"highway":"speed_camera","maxspeed":"90","direction":"45"}},
	 {"type":"node","id":11,"lat":36.9,"lon":37.15,"tags":{"highway":"speed_camera"}},
	 {"type":"relation","id":100,"members":[{"type":"node","ref":10,"role":"device"},{"type":"node","ref":11,"role":"to"}],"tags":{"type":"enforcement","enforcement":"average_speed","name":"Kilis – Gaziantep EDS koridoru"}}
	]}`
	roads, cams, err := parseSafety([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(roads) != 2 {
		t.Fatalf("hız sınırı olmayan yol listelenmemeli; %d", len(roads))
	}
	if roads[0].CheckDate != "2024-06-01" || roads[0].LastEdit == "" || roads[1].MaxForward != "110" {
		t.Fatalf("güncellik/yön alanları: %+v", roads)
	}
	if len(cams) != 2 || cams[0].Enforcement != "average_speed" || cams[0].Direction != "45" || cams[1].Corridor == "" {
		t.Fatalf("ortalama hız koridoru işaretlenmeli: %+v", cams)
	}
}

func TestRouteSafetyHandlerUsesOverpassAndClassifiesErrors(t *testing.T) {
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) })
	rec := postJSON(routeSafety, "/api/route-safety", map[string]interface{}{"points": [][]float64{{36.7, 37.1}, {36.71, 37.1}}})
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "rate_limit") {
		t.Fatalf("429 → kind rate_limit beklenir: %d %s", rec.Code, rec.Body.String())
	}
}

func TestParseSafetyEmptyIsArrayNotNull(t *testing.T) {
	roads, cams, err := parseSafety([]byte(`{"elements":[]}`))
	if err != nil || roads == nil || cams == nil {
		t.Fatal("boş sonuç null değil [] olmalı")
	}
}
