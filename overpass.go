package main

// v6: Ortak Overpass istemcisi.
// - Sunucu failover (sırayla), 429/504/zaman aşımında üstel bekleme ile yeniden deneme
// - Süreç geneli hız sınırı (aynı anda en fazla 2 sorgu, başlangıçlar arası en az 1 sn)
// - Sorgu metnine göre önbellek (TTL)
// - Yanıltmayan hata ayrımı: zaman aşımı / hız sınırı / sunucu / ağ / geçersiz yanıt / iptal
// HTTP 200 dönüp "remark: runtime error: Query timed out" içeren yanıtlar da zaman aşımı sayılır.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var overpassServers = []string{
	"https://overpass-api.de/api/interpreter",
	"https://overpass.private.coffee/api/interpreter",
	"https://overpass.kumi.systems/api/interpreter",
}

// Testlerde kısaltılabilir.
var (
	overpassAttemptTimeout = 36 * time.Second
	overpassBackoffBase    = 1500 * time.Millisecond
	overpassMinInterval    = 1 * time.Second
)

var overpassSlots = make(chan struct{}, 2)
var overpassPace = struct {
	sync.Mutex
	last time.Time
}{}

type upstreamError struct {
	Kind    string `json:"kind"`
	Message string `json:"error"`
	Tried   int    `json:"tried"`
	Status  int    `json:"-"`
}

func (e *upstreamError) Error() string { return e.Message }

var upstreamMessages = map[string]string{
	"timeout":    "Overpass sorgusu zaman aşımına uğradı (sunucu yoğun veya sorgu parçası çok uzun)",
	"rate_limit": "Overpass hız sınırına takıldı (HTTP 429); bir süre sonra yeniden deneyin",
	"server":     "Overpass sunucusu hata döndürdü",
	"network":    "Overpass sunucularına bağlanılamadı (internet, DNS veya güvenlik duvarı)",
	"invalid":    "Overpass geçersiz veya eksik yanıt döndürdü",
	"canceled":   "İstek kullanıcı veya tarayıcı tarafından iptal edildi",
}

func upstreamStatus(kind string) int {
	switch kind {
	case "timeout":
		return http.StatusGatewayTimeout
	case "rate_limit":
		return http.StatusTooManyRequests
	case "canceled":
		return 499
	default:
		return http.StatusBadGateway
	}
}

func writeUpstreamError(w http.ResponseWriter, err error) {
	var ue *upstreamError
	if !errors.As(err, &ue) {
		ue = &upstreamError{Kind: "server", Message: err.Error()}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(upstreamStatus(ue.Kind))
	_ = json.NewEncoder(w).Encode(ue)
}

type overpassResult struct {
	Body   []byte
	At     time.Time
	Server string
	Cached bool
	// Stale: TTL'i geçmiş kayıt, yalnız tüm sunucular başarısız olduğunda (FailKind nedeniyle) döndürülür.
	Stale    bool
	FailKind string
}

func overpassCacheKey(q string) string {
	h := sha1.Sum([]byte(q))
	return "ovp_" + hex.EncodeToString(h[:])
}

// classifyOverpassBody: 200 yanıtı içinde gizlenmiş Overpass çalışma hatalarını ayırır.
func classifyOverpassBody(body []byte) string {
	if !json.Valid(body) {
		return "invalid"
	}
	var probe struct {
		Remark   string            `json:"remark"`
		Elements []json.RawMessage `json:"elements"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return "invalid"
	}
	rm := strings.ToLower(probe.Remark)
	if strings.Contains(rm, "timed out") || strings.Contains(rm, "timeout") {
		return "timeout"
	}
	if strings.Contains(rm, "out of memory") || strings.Contains(rm, "runtime error") {
		return "server"
	}
	return ""
}

func classifyNetErr(ctx context.Context, err error) string {
	if ctx.Err() == context.Canceled {
		return "canceled"
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return "timeout"
	}
	return "network"
}

func overpassWait(ctx context.Context) error {
	select {
	case overpassSlots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	overpassPace.Lock()
	d := time.Until(overpassPace.last.Add(overpassMinInterval))
	if d > 0 {
		overpassPace.last = overpassPace.last.Add(overpassMinInterval)
	} else {
		overpassPace.last = time.Now()
	}
	overpassPace.Unlock()
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			<-overpassSlots
			return ctx.Err()
		}
	}
	return nil
}

func overpassQuery(ctx context.Context, query string, ttl time.Duration) (*overpassResult, error) {
	return overpassQueryT(ctx, query, ttl, overpassAttemptTimeout)
}

// overpassQueryT: ağır sorgular için deneme başına özel süre (ör. il ölçeğinde kule sorgusu).
func overpassQueryT(ctx context.Context, query string, ttl, attemptTimeout time.Duration) (*overpassResult, error) {
	key := overpassCacheKey(query)
	cache.Lock()
	old, ok := cache.m[key]
	cache.Unlock()
	if ok && time.Since(old.at) < ttl {
		return &overpassResult{Body: old.data, At: old.at, Server: "önbellek", Cached: true}, nil
	}
	// Kalıcı disk önbelleği (uygulama yeniden açıldığında da geçerli).
	disk, diskOK := diskCacheGet(key)
	if diskOK && time.Since(disk.FetchedAt) < ttl {
		cache.Lock()
		cache.m[key] = entry{at: disk.FetchedAt, data: disk.Body, status: 200}
		cache.Unlock()
		return &overpassResult{Body: disk.Body, At: disk.FetchedAt, Server: "disk önbelleği (" + disk.Server + ")", Cached: true}, nil
	}
	if err := overpassWait(ctx); err != nil {
		return nil, &upstreamError{Kind: "canceled", Message: upstreamMessages["canceled"]}
	}
	defer func() { <-overpassSlots }()

	lastKind, tried := "network", 0
	for i, server := range activeOverpassServers() {
		if i > 0 {
			// Üstel bekleme: 429/504 sonrası aynı yükü hemen başka sunucuya yığma.
			back := overpassBackoffBase * time.Duration(1<<uint(i-1))
			if lastKind != "rate_limit" && lastKind != "timeout" {
				back = back / 3
			}
			t := time.NewTimer(back)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil, &upstreamError{Kind: "canceled", Message: upstreamMessages["canceled"], Tried: tried}
			}
		}
		tried++
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		req, err := http.NewRequestWithContext(actx, "POST", server, strings.NewReader("data="+url.QueryEscape(query)))
		if err != nil {
			cancel()
			lastKind = "invalid"
			continue
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "OSINT-Atlas-TR/"+appVersion+" (personal OSM route data lookup)")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			lastKind = classifyNetErr(ctx, err)
			if lastKind != "network" && actx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
				lastKind = "timeout"
			}
			cancel()
			if lastKind == "canceled" {
				break
			}
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
		resp.Body.Close()
		cancel()
		switch {
		case rerr != nil:
			lastKind = classifyNetErr(ctx, rerr)
			continue
		case resp.StatusCode == 429:
			lastKind = "rate_limit"
			continue
		case resp.StatusCode == 504:
			lastKind = "timeout"
			continue
		case resp.StatusCode != 200:
			lastKind = "server"
			continue
		}
		if k := classifyOverpassBody(body); k != "" {
			lastKind = k
			continue
		}
		rec := entry{at: time.Now(), data: body, status: 200}
		cache.Lock()
		cache.m[key] = rec
		cache.Unlock()
		diskCachePut(key, hostOf(server), body, rec.at)
		return &overpassResult{Body: body, At: rec.at, Server: hostOf(server)}, nil
	}
	// Tüm sunucular başarısız: eski ama gerçek veri, gerçek alınma tarihi ve "eski" etiketiyle döner.
	if lastKind != "canceled" {
		if ok && time.Since(old.at) < staleMaxAge {
			return &overpassResult{Body: old.data, At: old.at, Server: "eski önbellek", Cached: true, Stale: true, FailKind: lastKind}, nil
		}
		if diskOK && time.Since(disk.FetchedAt) < staleMaxAge {
			return &overpassResult{Body: disk.Body, At: disk.FetchedAt, Server: "eski disk önbelleği (" + disk.Server + ")", Cached: true, Stale: true, FailKind: lastKind}, nil
		}
	}
	msg := upstreamMessages[lastKind]
	if lastKind != "canceled" {
		msg = fmt.Sprintf("%s (%d sunucu denendi)", msg, tried)
	}
	return nil, &upstreamError{Kind: lastKind, Message: msg, Tried: tried}
}

func hostOf(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	return u.Host
}
