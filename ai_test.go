package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectIntentTurkishPhrasings(t *testing.T) {
	cases := map[string][2]string{
		"gaziantep kilis arasında yer alan alternatif yolları göster": {"gaziantep", "kilis"}, // hata görselindeki soru
		"Gaziantep ile Kilis arası alternatif yollar":                 {"gaziantep", "kilis"},
		"Gaziantep–Kilis alternatif yolları":                          {"gaziantep", "kilis"},
		"Kilis'ten Kadirli'ye nasıl gidilir?":                         {"kilis", "kadirli"},
		"İstanbul - Ankara kaç km":                                    {"istanbul", "ankara"},
		"kilisten kadirli nasıl giderim":                              {"kilis", "kadirli"},
	}
	for q, want := range cases {
		in := detectIntent(q)
		if in.Kind != "route" || in.From != want[0] || in.To != want[1] {
			t.Errorf("%q → %+v, beklenen %v", q, in, want)
		}
	}
	if detectIntent("Son depremler nerede oldu?").Kind != "earthquake" {
		t.Error("deprem niyeti")
	}
	if detectIntent("Bu haberi özetle").Kind != "general" {
		t.Error("genel niyet")
	}
}

func TestVerifyRejectsKocaeliHallucination(t *testing.T) {
	ev := "Gaziantep → Kilis 1. güzergâh: 61,9 km · yaklaşık 48 dk · ana yollar: D850 (50 km)"
	bad := "Y4 yolu Gaziantep'ten Kilis'e yaklaşık 300 km mesafede, Kocaeli ilçesindeki Çamlıca köyü üzerinden geçer."
	if ok, why := verifyAgainstEvidence(bad, ev); ok {
		t.Fatal("uydurma yanıt kabul edildi")
	} else if !strings.Contains(why, "300") && !strings.Contains(why, "kocaeli") {
		t.Fatal(why)
	}
	if ok, why := verifyAgainstEvidence("Kocaeli üzerinden gidilir.", ev); ok || !strings.Contains(why, "kocaeli") {
		t.Fatal("kanıtta olmayan il reddedilmeli: " + why)
	}
	good := "Gaziantep'ten Kilis'e OSRM 1 güzergâh buldu: 61,9 km, yaklaşık 48 dakika; ağırlıklı olarak D850 kullanılır."
	if ok, why := verifyAgainstEvidence(good, ev); !ok {
		t.Fatal("doğru özet reddedildi: " + why)
	}
}

func TestAIAskRouteEndToEndRejectsHallucinatedSummary(t *testing.T) {
	resetCache()
	fakeNominatim(t)
	fakeOSRM(t, 30)
	oll := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["format"] == nil {
			t.Error("yapılandırılmış JSON formatı istenmeli")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"response": `{"ozet":"Kocaeli üzerinden 300 km alternatif yol vardır."}`})
	}))
	defer oll.Close()
	old := ollamaBase
	ollamaBase = oll.URL
	defer func() { ollamaBase = old }()

	rec := postJSON(aiAsk, "/api/ai-ask", map[string]string{"model": "qwen2.5:3b", "question": "gaziantep kilis arasında yer alan alternatif yolları göster"})
	var a aiAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.Intent.Kind != "route" || !a.Verified {
		t.Fatalf("rota niyeti ve doğrulanmış yanıt beklenir: %+v", a)
	}
	if a.Summary != "" || a.Rejected == "" {
		t.Fatalf("uydurma özet reddedilmeli: %+v", a)
	}
	if strings.Contains(trLower(a.Answer), "kocaeli") || !strings.Contains(a.Answer, "OSRM") || len(a.Sources) < 2 {
		t.Fatalf("deterministik yanıt kaynaklı olmalı: %s", a.Answer)
	}
	if !strings.Contains(a.Answer, "tek güzergâh") {
		t.Fatal("tek rota döndüğünde alternatif uydurulmadığı belirtilmeli")
	}
}

func TestAIAskUnknownPlaceSaysNoSource(t *testing.T) {
	resetCache()
	fakeNominatim(t)
	rec := postJSON(aiAsk, "/api/ai-ask", map[string]string{"question": "Zzyx ile Qqwv arası yol"})
	var a aiAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.Verified || !strings.Contains(a.Answer, "doğrulanmış veri alınamadı") {
		t.Fatalf("kaynak yoksa açıkça söylenmeli: %+v", a)
	}
}

func TestAIAskRejectsBadModelName(t *testing.T) {
	if rec := postJSON(aiAsk, "/api/ai-ask", map[string]string{"model": "x;rm -rf", "question": "kilis ile gaziantep arası"}); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
}

func TestVerifyNumberFormatsAndEnglish(t *testing.T) {
	ev := "Gaziantep · Tahmini yerleşik nüfus ≈ 1188603 kişi · yoğunluk ≈ 15085 kişi/km² · Sıcaklık: 13.4 °C · 105517"
	for _, ok := range []string{"Gaziantep'in nüfusu yaklaşık 1.188.603 kişi.", "Yaklaşık 1.188.603 kişi yaşıyor.", "Nüfus 1,188,603 kişi.", "Sıcaklık 13,4 derece.", "Yoğunluk 15.085 kişi/km².", "105.517 kişi"} {
		if v, why := verifyAgainstEvidence(ok, ev); !v {
			t.Errorf("kabul edilmeli: %q (%s)", ok, why)
		}
	}
	for _, bad := range []string{"Yaklaşık 1.288.603 kişi.", "In Kilis sıcaklık 13,4.", "Sıcaklık 19 derece."} {
		if v, _ := verifyAgainstEvidence(bad, ev); v {
			t.Errorf("reddedilmeli: %q", bad)
		}
	}
}
