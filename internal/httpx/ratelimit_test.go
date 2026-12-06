package httpx

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestLimiterBurstThenRefill(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(2, 5) // 2 per second, burst 5
	l.now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d inside the burst was refused", i+1)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait <= 0 || wait > 600*time.Millisecond {
		t.Fatalf("6th request: ok=%v wait=%v, want refused with ~500ms", ok, wait)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("another client was affected")
	}
	now = now.Add(time.Second) // two tokens back
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("no refill after a second")
	}
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("second token missing")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("more than the refill rate was allowed")
	}
	now = now.Add(time.Hour) // refill is capped at the burst
	for i := 0; i < 5; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatal("full burst unavailable after a long pause")
		}
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("an idle hour must not bank more than the burst")
	}
}

func TestLimiterForgetsIdleClients(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(1, 3)
	l.now = func() time.Time { return now }
	for i := 0; i < 1000; i++ {
		l.Allow(string(rune('a'+i%26)) + strings.Repeat("x", i))
	}
	now = now.Add(time.Hour)
	l.Allow("trigger")
	if n := len(l.buckets); n > 2 {
		t.Fatalf("%d buckets kept after an idle hour", n)
	}
}

func TestMiddleware429AndExemptPaths(t *testing.T) {
	l := NewLimiter(0.001, 2)
	h := l.Middleware(func(r *http.Request) string { return "same" }, "/healthz")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	do := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	do("/x")
	do("/x")
	w := do("/x")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("got %d %v", w.Code, w.Header())
	}
	for i := 0; i < 20; i++ {
		if do("/healthz").Code != http.StatusNoContent {
			t.Fatal("a probe was rate limited")
		}
	}
}

func TestClientIPOnlyTrustsForwardedHeaderFromTrustedProxies(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	mk := func(remote, xff string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return r
	}
	cases := []struct{ name, remote, xff, want string }{
		{"direct client ignores the header", "203.0.113.9:5555", "1.2.3.4", "203.0.113.9"},
		{"trusted proxy: believe the client address", "10.1.2.3:4444", "198.51.100.7", "198.51.100.7"},
		{"a spoofed leading entry is skipped", "10.1.2.3:4444", "6.6.6.6, 198.51.100.7", "198.51.100.7"},
		{"chain of trusted proxies", "10.1.2.3:4444", "198.51.100.7, 10.9.9.9", "198.51.100.7"},
		{"trusted proxy without header", "10.1.2.3:4444", "", "10.1.2.3"},
		{"garbage in the header", "10.1.2.3:4444", "not-an-ip", "10.1.2.3"},
		{"ipv4-mapped ipv6 peer", "[::ffff:10.1.2.3]:80", "198.51.100.7", "198.51.100.7"},
	}
	for _, c := range cases {
		if got := ClientIP(mk(c.remote, c.xff), trusted); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	if got := ClientIP(mk("10.1.2.3:1", "198.51.100.7"), nil); got != "10.1.2.3" {
		t.Errorf("with no trusted proxies the header must be ignored, got %s", got)
	}
}

func TestRedirectNavigationsSendsBrowsersToAFriendlyPage(t *testing.T) {
	l := NewLimiter(0.001, 1)
	l.OnLimit = RedirectNavigations("/slow-down")
	h := l.Middleware(func(*http.Request) string { return "x" })(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	do := func(method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/auth/login", nil))
		return w
	}
	do(http.MethodGet) // uses the single token
	if w := do(http.MethodGet); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/slow-down" || w.Header().Get("Retry-After") == "" {
		t.Errorf("a refused navigation: %d %v", w.Code, w.Header())
	}
	if w := do(http.MethodPost); w.Code != http.StatusTooManyRequests || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("a refused fetch must stay a 429 problem: %d %v", w.Code, w.Header())
	}
}
