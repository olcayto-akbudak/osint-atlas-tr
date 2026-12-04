package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func withOverpass(t *testing.T, handlers ...http.HandlerFunc) []*int32 {
	t.Helper()
	resetCache()
	freshDataDir(t) // her test kendi boş disk önbelleği ve ayarlarıyla
	counts := []*int32{}
	urls := []string{}
	for _, h := range handlers {
		var c int32
		counts = append(counts, &c)
		hh := h
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&c, 1); hh(w, r) }))
		t.Cleanup(s.Close)
		urls = append(urls, s.URL)
	}
	old, ob, oi, ot := overpassServers, overpassBackoffBase, overpassMinInterval, overpassAttemptTimeout
	overpassServers, overpassBackoffBase, overpassMinInterval, overpassAttemptTimeout = urls, 5*time.Millisecond, time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() {
		overpassServers, overpassBackoffBase, overpassMinInterval, overpassAttemptTimeout = old, ob, oi, ot
	})
	return counts
}

const okBody = `{"elements":[]}`

func TestOverpassFailoverOn429(t *testing.T) {
	c := withOverpass(t,
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) },
		func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(okBody)) })
	res, err := overpassQuery(context.Background(), "q1", time.Minute)
	if err != nil || string(res.Body) != okBody {
		t.Fatalf("ikinci sunucuya geçmeli: %v", err)
	}
	if *c[0] != 1 || *c[1] != 1 {
		t.Fatalf("çağrı sayıları %d/%d", *c[0], *c[1])
	}
	// Önbellek: ikinci çağrı ağ kullanmaz
	res, err = overpassQuery(context.Background(), "q1", time.Minute)
	if err != nil || !res.Cached || *c[1] != 1 {
		t.Fatal("önbellekten dönmeli")
	}
}

func TestOverpassRemarkTimeoutIsTimeout(t *testing.T) {
	withOverpass(t,
		func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"elements":[],"remark":"runtime error: Query timed out in \"query\" at line 1 after 25 seconds."}`))
		})
	_, err := overpassQuery(context.Background(), "q2", time.Minute)
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.Kind != "timeout" {
		t.Fatalf("200+remark zaman aşımı olarak sınıflanmalı: %v", err)
	}
}

func TestOverpassSlowServerTimeoutThenSuccess(t *testing.T) {
	withOverpass(t,
		func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(900 * time.Millisecond)
			_, _ = w.Write([]byte(okBody))
		},
		func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(okBody)) })
	res, err := overpassQuery(context.Background(), "q3", time.Minute)
	if err != nil || res.Server == "" {
		t.Fatalf("yavaş sunucudan sonra yedek kullanılmalı: %v", err)
	}
}

func TestOverpassAllFailDistinctKinds(t *testing.T) {
	withOverpass(t,
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(504) },
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(504) })
	_, err := overpassQuery(context.Background(), "q4", time.Minute)
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.Kind != "timeout" || ue.Tried != 2 {
		t.Fatalf("504 → timeout, 2 deneme beklenir: %+v", err)
	}
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>hata</html>")) })
	_, err = overpassQuery(context.Background(), "q5", time.Minute)
	if !errors.As(err, &ue) || ue.Kind != "invalid" {
		t.Fatalf("HTML yanıt geçersiz sayılmalı: %+v", err)
	}
}

func TestOverpassCanceled(t *testing.T) {
	withOverpass(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) })
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_, err := overpassQuery(ctx, "q6", time.Minute)
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.Kind != "canceled" {
		t.Fatalf("iptal ayrı sınıflanmalı (\"signal is aborted\" karışıklığı): %+v", err)
	}
}

func TestWriteUpstreamErrorJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	writeUpstreamError(rec, &upstreamError{Kind: "rate_limit", Message: "x"})
	if rec.Code != 429 || rec.Header().Get("Content-Type") == "" {
		t.Fatalf("kod %d", rec.Code)
	}
}
