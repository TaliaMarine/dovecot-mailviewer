package imgproxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/netguard"
)

// A 1x1 PNG and GIF, and a JPEG and WebP header, enough for content sniffing.
var (
	png, _  = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	gif     = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
	jpeg    = append([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, bytes.Repeat([]byte{1}, 40)...)
	webp    = append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), bytes.Repeat([]byte{0}, 40)...)
	svg     = []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script></svg>`)
	htmlDoc = []byte(`<html><body><script>alert(1)</script></body></html>`)
)

// serve starts a local image server and a proxy allowed to reach it (and nothing else local).
func serve(t *testing.T, h http.HandlerFunc, opts ...func(*Options)) (*Proxy, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	var port int
	fmt.Sscanf(u.Port(), "%d", &port)
	o := Options{Guard: &netguard.Guard{Ports: []int{port}, AllowForTest: func(ap netip.AddrPort) bool { return ap.Addr().IsLoopback() && int(ap.Port()) == port }}}
	for _, f := range opts {
		f(&o)
	}
	return New(o), srv.URL
}

func TestFetchesAndIdentifiesRealImagesByTheirBytes(t *testing.T) {
	for name, c := range map[string]struct {
		body []byte
		want string
	}{"png": {png, "image/png"}, "gif": {gif, "image/gif"}, "jpeg": {jpeg, "image/jpeg"}, "webp": {webp, "image/webp"}} {
		p, base := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain") // the server's claim is ignored
			_, _ = w.Write(c.body)
		})
		img, err := p.Fetch(context.Background(), 1, base+"/x")
		if err != nil || img.Type != c.want || !bytes.Equal(img.Data, c.body) {
			t.Errorf("%s: %q %v", name, img.Type, err)
		}
	}
}

func TestAnythingThatIsNotARasterImageIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		ctype string
		body  []byte
	}{
		"svg with script, declared as an image": {"image/png", svg}, "svg declared as svg": {"image/svg+xml", svg}, "html declared as png": {"image/png", htmlDoc},
		"html": {"text/html", htmlDoc}, "javascript": {"application/javascript", []byte("alert(1)")}, "json": {"application/json", []byte(`{"a":1}`)},
		"empty": {"image/png", nil}, "pdf": {"image/png", []byte("%PDF-1.4 ...")}, "a png header glued to an html tail is still judged by its start": {"image/png", append([]byte("<html>"), png...)},
	} {
		p, base := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", c.ctype)
			_, _ = w.Write(c.body)
		})
		if _, err := p.Fetch(context.Background(), 1, base+"/x"); !errors.Is(err, ErrNotImage) {
			t.Errorf("%s: want ErrNotImage, got %v", name, err)
		}
	}
}

func TestLimitsOnSizeStatusAndTime(t *testing.T) {
	big := append(append([]byte{}, png...), bytes.Repeat([]byte{0}, 3000)...)
	p, base := serve(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(big) }, func(o *Options) { o.MaxBytes = 2000 })
	if _, err := p.Fetch(context.Background(), 1, base+"/x"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("an image over the limit: %v", err)
	}

	// A body that never ends and says nothing about its length must be cut at the limit, not read to the end:
	// reading it all would be memory the server does not have. The server writes until the client hangs up, so a
	// proxy that does not stop reading at the cap runs into the request timeout instead of reporting "too large".
	endless, base2 := serve(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(png)
		chunk := bytes.Repeat([]byte{0}, 1024)
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}, func(o *Options) { o.MaxBytes = 4096; o.Guard.Timeout = 3 * time.Second })
	start := time.Now()
	if _, err := endless.Fetch(context.Background(), 1, base2+"/x"); !errors.Is(err, ErrTooLarge) || time.Since(start) > 2*time.Second {
		t.Errorf("an endless body: %v after %v", err, time.Since(start))
	}

	// Gzip: a few hundred bytes on the wire that expand to megabytes are limited on the expanded size.
	bomb, base3 := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = zw.Write(png)
		_, _ = zw.Write(bytes.Repeat([]byte{0}, 20<<20))
		zw.Close()
	}, func(o *Options) { o.MaxBytes = 100 << 10 })
	if _, err := bomb.Fetch(context.Background(), 1, base3+"/x"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a decompression bomb: %v", err)
	}

	for _, status := range []int{301, 404, 403, 500, 204} {
		p, base := serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
		if _, err := p.Fetch(context.Background(), 1, base+"/x"); err == nil {
			t.Errorf("status %d produced an image", status)
		}
	}

	slow, base4 := serve(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(2 * time.Second) }, func(o *Options) { o.Guard.Timeout = 300 * time.Millisecond })
	start = time.Now()
	if _, err := slow.Fetch(context.Background(), 1, base4+"/x"); err == nil || time.Since(start) > time.Second {
		t.Errorf("a slow server: %v after %v", err, time.Since(start))
	}
}

func TestTheRequestCarriesNothingOfTheReader(t *testing.T) {
	var got http.Header
	p, base := serve(t, func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone(); _, _ = w.Write(png) })
	if _, err := p.Fetch(context.Background(), 1, base+"/pixel.gif?u=alice"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"Cookie", "Referer", "Authorization", "X-Forwarded-For", "Origin", "Accept-Language", "X-Real-Ip", "Forwarded"} {
		if got.Get(h) != "" {
			t.Errorf("the image server was sent %s: %q", h, got.Get(h))
		}
	}
	if ua := got.Get("User-Agent"); strings.Contains(strings.ToLower(ua), "franking") || strings.Contains(ua, "Playwright") || strings.Contains(ua, "Mac") {
		t.Errorf("the user agent identifies the reader or the product: %q", ua)
	}
}

func TestAServerRedirectingIntoThePrivateNetworkGetsNothing(t *testing.T) {
	var hits int
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; _, _ = w.Write(png) }))
	defer internal.Close()
	p, base := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, internal.URL, http.StatusFound) })
	if _, err := p.Fetch(context.Background(), 1, base+"/x"); err == nil {
		t.Error("a redirect into the private network was followed")
	}
	if hits != 0 {
		t.Errorf("the internal server was reached %d times", hits)
	}
}

func TestRefusedURLsNeverLeaveTheServer(t *testing.T) {
	p := New(Options{})
	for _, raw := range []string{"http://127.0.0.1/x.png", "http://localhost/x.png", "http://169.254.169.254/latest/meta-data/", "http://[::1]/", "http://10.0.0.1/", "file:///etc/passwd", "http://example.com:22/x", "http://user@example.com/x.png", "http://2130706433/"} {
		// The refusal is the guard's own, and comes before any lookup or connection: not a DNS error, not a timeout.
		if _, err := p.Fetch(context.Background(), 1, raw); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: want the guard's refusal, got %v", raw, err)
		}
	}
}

func TestOneUserCannotTieUpTheProxy(t *testing.T) {
	var mu sync.Mutex
	inflight, peak := 0, 0
	release := make(chan struct{})
	p, base := serve(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inflight++
		peak = max(peak, inflight)
		mu.Unlock()
		<-release
		mu.Lock()
		inflight--
		mu.Unlock()
		_, _ = w.Write(png)
	}, func(o *Options) { o.PerUser = 3 })

	var wg sync.WaitGroup
	busy := make(chan error, 20)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.Fetch(context.Background(), 7, base+"/x")
			if errors.Is(err, ErrBusy) {
				busy <- err
			}
		}()
	}
	time.Sleep(300 * time.Millisecond)
	// Another user is not held up by the first one's backlog.
	other := make(chan error, 1)
	go func() { _, err := p.Fetch(context.Background(), 8, base+"/x"); other <- err }()
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	if err := <-other; err != nil {
		t.Errorf("another user was affected: %v", err)
	}
	if peak > 3+1 { // user 8's one request may overlap
		t.Errorf("%d fetches ran at once for two users with a limit of 3 each", peak)
	}
	if len(busy) < 6 {
		t.Errorf("only %d of 12 simultaneous requests were refused as busy", len(busy))
	}
}
