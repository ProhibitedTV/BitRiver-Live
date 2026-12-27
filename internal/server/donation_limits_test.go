package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestDonationClientBudgets(t *testing.T) {
	cfg := RateLimitConfig{TrustedProxies: []string{"192.0.2.10/32"}}
	rl, err := newRateLimiter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	resolver, err := newClientIPResolver(cfg)
	if err != nil {
		t.Fatal(err)
	}
	clock := newRateLimiterTestClock()
	rl.now = clock.Now
	handler := rateLimitMiddleware(rl, resolver, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	const base = "/api/channels/a/monetization/donations"
	const other = "/api/channels/b/monetization/donations"
	const proxy = "192.0.2.10:8080"
	const client = "198.51.100.9"
	check := func(method, path, remote, forwarded, retry string) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		want := http.StatusNoContent
		if retry != "" {
			want = http.StatusTooManyRequests
			if w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("cacheable limit response")
			}
		}
		if w.Code != want || w.Header().Get("Retry-After") != retry {
			t.Fatalf("%s %s got %d retry=%q want %d retry=%q", method, path, w.Code, w.Header().Get("Retry-After"), want, retry)
		}
	}
	for range 10 {
		check("POST", base, proxy, client, "")
	}
	check("POST", other, proxy, client, "60")
	check("POST", other+"/", proxy, client, "60")
	check("POST", base, client+":4567", "198.51.100.10", "60")
	check("POST", base, proxy, "198.51.100.10", "")
	for range 120 {
		check("POST", base+"/status", proxy, client, "")
	}
	check("POST", other+"/status", proxy, client, "60")
	check("POST", other+"/status/", proxy, client, "60")
	check("GET", base, proxy, client, "")
	check("GET", "/api/channels/a/playback", proxy, client, "")
	check("POST", base+"/store", proxy, client, "")
	check("POST", "/api/auth/login", proxy, client, "")
	clock.Advance(59*time.Second + time.Millisecond)
	check("POST", base, proxy, client, "1")
	clock.Advance(time.Second)
	check("POST", base, proxy, client, "")
	for range 12 {
		check("POST", base+"/status", proxy, client, "")
		clock.Advance(5 * time.Second)
	}
}

func TestDonationBudgetCapacity(t *testing.T) {
	var d donationBudgets
	now := time.Now()
	for i := range maxDonationClients {
		if d.retryAfter(strconv.Itoa(i), issueInvoice, now) != 0 {
			t.Fatal("early limit")
		}
	}
	if d.retryAfter("new", issueInvoice, now) <= 0 || len(d.clients) != maxDonationClients {
		t.Fatal("client cap")
	}
	if d.retryAfter("0", pollInvoice, now) != 0 {
		t.Fatal("existing client blocked at capacity")
	}
	if d.retryAfter("new", issueInvoice, now.Add(time.Minute)) != 0 || len(d.clients) != 1 {
		t.Fatal("expired clients retained")
	}
}
