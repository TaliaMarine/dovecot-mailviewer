package httpx

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limiter is a token bucket per key (normally the client IP). It is deliberately small: with five
// users the point is to blunt password guessing and runaway scripts, not to shape traffic.
type Limiter struct {
	rate  float64 // tokens per second
	burst float64
	now   func() time.Time

	// OnLimit answers a refused request. Nil means 429 problem+json with Retry-After.
	OnLimit func(w http.ResponseWriter, r *http.Request, retryAfter time.Duration)

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

const maxBuckets = 50_000

// NewLimiter allows `burst` requests at once and `perSecond` on average after that.
func NewLimiter(perSecond float64, burst int) *Limiter {
	return &Limiter{rate: perSecond, burst: float64(burst), now: time.Now, buckets: map[string]*bucket{}}
}

// Allow takes one token for key. When it refuses, it says how long until one is available.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)

	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
}

// sweep drops buckets that have refilled completely: forgetting them changes nothing. It keeps memory
// bounded when many different addresses touch the server once. Caller holds mu.
func (l *Limiter) sweep(now time.Time) {
	if len(l.buckets) < maxBuckets/2 && now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) > maxBuckets { // under attack from many addresses: start over rather than grow
		l.buckets = map[string]*bucket{}
	}
}

// Middleware rejects requests over the limit with 429 problem+json and a Retry-After header.
// exempt paths (probes, metrics) are never limited.
func (l *Limiter) Middleware(client func(*http.Request) string, exempt ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, p := range exempt {
				if r.URL.Path == p {
					next.ServeHTTP(w, r)
					return
				}
			}
			if ok, wait := l.Allow(client(r)); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(max(int(math.Ceil(wait.Seconds())), 1)))
				if l.OnLimit != nil {
					l.OnLimit(w, r, wait)
					return
				}
				tooMany(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func tooMany(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"type":"about:blank#rate-limited","title":"Too Many Requests","status":429,"detail":"Slow down and try again shortly."}`))
}

// RedirectNavigations sends refused browser navigations (GET) to a friendly page instead of showing raw JSON, and
// answers everything else (the SPA's own fetches) with 429 problem+json. Use it for the sign-in endpoints.
func RedirectNavigations(page string) func(http.ResponseWriter, *http.Request, time.Duration) {
	return func(w http.ResponseWriter, r *http.Request, _ time.Duration) {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, page, http.StatusSeeOther)
			return
		}
		tooMany(w)
	}
}

// ClientIP returns the address to rate limit and log. X-Forwarded-For is believed only when the
// connection comes from a trusted proxy, and then the right-most address that is not itself a trusted
// proxy is used, so a client cannot choose its own identity by sending the header.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	if !isTrusted(peer, trusted) {
		return peer.String()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break // garbage from the client side of the chain: stop trusting
		}
		if a = a.Unmap(); !isTrusted(a, trusted) {
			return a.String()
		}
	}
	return peer.String()
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
