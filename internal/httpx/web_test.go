package httpx

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/telemetry"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/webui"
)

func appHandler(t *testing.T, hsts bool, lim *Limiter) http.Handler {
	t.Helper()
	web, err := webui.New(fstest.MapFS{
		"index.html":                            {Data: []byte(`<div id="app"></div>`)},
		"assets/app-1.js":                       {Data: []byte("x=1")},
		"assets/app-1.css":                      {Data: []byte("a{}")},
		"pdf-host/index.html":                   {Data: []byte(`<script type="module" src="host.mjs"></script>`)},
		"pdf-host/host.mjs":                     {Data: []byte("x=1")},
		"pdf-host/vendor/pdf.worker.classic.js": {Data: []byte("y=1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	tel, err := telemetry.New(context.Background(), telemetry.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Build: api.Build{Version: "test"}, Telemetry: tel, Web: web, HSTS: hsts, Limiter: lim})
}

func TestEveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	h := appHandler(t, false, nil)
	for _, p := range []string{"/", "/m", "/assets/app-1.js", "/healthz", "/readyz", "/metrics", "/api/v1/meta", "/api/v1/nope", "/auth/nope", "/missing.css"} {
		w := get(h, p)
		for name, want := range map[string]string{
			"X-Content-Type-Options":     "nosniff",
			"Referrer-Policy":            "no-referrer",
			"X-Frame-Options":            "DENY",
			"Cross-Origin-Opener-Policy": "same-origin",
		} {
			if w.Header().Get(name) != want {
				t.Errorf("%s: %s = %q", p, name, w.Header().Get(name))
			}
		}
		csp := w.Header().Get("Content-Security-Policy")
		if csp == "" || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: policy %q", p, csp)
		}
		if w.Header().Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS over plain HTTP", p)
		}
	}
	// The page has the app's policy, everything else the strict default that lets nothing load.
	if got := get(h, "/m").Header().Get("Content-Security-Policy"); got != webui.CSP {
		t.Errorf("the page's policy: %q", got)
	}
	for _, p := range []string{"/api/v1/meta", "/healthz", "/assets/app-1.js"} {
		if got := get(h, p).Header().Get("Content-Security-Policy"); got != "default-src 'none'; frame-ancestors 'none'" {
			t.Errorf("%s: policy %q", p, got)
		}
	}
}

func TestHSTSOnlyWhenServedOverHTTPS(t *testing.T) {
	if got := get(appHandler(t, true, nil), "/m").Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("hsts on: %q", got)
	}
	if got := get(appHandler(t, false, nil), "/m").Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("hsts off: %q", got)
	}
}

func TestAHandlerCanOverrideTheDefaultPolicy(t *testing.T) {
	// An attachment sets its own, stricter policy. The defaults must not run after it.
	h := SecurityHeaders(false)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}))
	if got := get(h, "/x").Header().Get("Content-Security-Policy"); got != "sandbox; default-src 'none'" {
		t.Errorf("%q", got)
	}
}

func TestTheAppAndTheServerDoNotMix(t *testing.T) {
	h := appHandler(t, false, nil)
	if w := get(h, "/connect"); w.Code != 200 || !strings.Contains(w.Body.String(), `id="app"`) {
		t.Errorf("/connect: %d", w.Code)
	}
	for _, p := range []string{"/api/v1/does-not-exist", "/api/", "/auth/nothing", "/auth/"} {
		w := get(h, p)
		if w.Code != 404 || strings.Contains(w.Body.String(), `id="app"`) || w.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: %d %q %q", p, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
	}
	// "/api" is sent on to "/api/" by the router, never to the app.
	if w := get(h, "/api"); w.Code != http.StatusTemporaryRedirect || strings.Contains(w.Body.String(), `id="app"`) {
		t.Errorf("/api: %d", w.Code)
	}
	// Other methods on the server's paths are not the app's either.
	for _, m := range []string{"POST", "DELETE"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(m, "/api/v1/does-not-exist", nil))
		if r.Code != 404 || strings.Contains(r.Body.String(), `id="app"`) {
			t.Errorf("%s: %d", m, r.Code)
		}
	}
	// The probes and the API still work with the app mounted.
	for p, want := range map[string]string{"/healthz": "ok", "/readyz": "ready", "/api/v1/meta": "Franking", "/metrics": "frk_http_requests_total"} {
		if w := get(h, p); w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %q", p, w.Code, w.Body.String())
		}
	}
	if w := get(h, "/missing.js"); w.Code != 404 {
		t.Errorf("a missing file: %d", w.Code)
	}
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest("POST", "/m", nil))
	if r.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST to the app: %d", r.Code)
	}
}

func TestLoadingTheAppDoesNotUseUpTheAPIAllowance(t *testing.T) {
	h := appHandler(t, false, NewLimiter(0.001, 3)) // three requests, then nothing for a long time
	for i := range 40 {
		if w := get(h, "/assets/app-1.js"); w.Code != 200 {
			t.Fatalf("static request %d: %d", i, w.Code)
		}
		if w := get(h, "/m"); w.Code != 200 {
			t.Fatalf("page request %d: %d", i, w.Code)
		}
	}
	// The same address still has its whole allowance for the API.
	for i := range 3 {
		if w := get(h, "/api/v1/meta"); w.Code != 200 {
			t.Fatalf("api request %d: %d", i, w.Code)
		}
	}
	if w := get(h, "/api/v1/meta"); w.Code != http.StatusTooManyRequests {
		t.Errorf("the API is not limited: %d", w.Code)
	}
	// The limit also protects unknown API paths, so they cannot be used to probe without cost.
	if w := get(h, "/api/v1/zzz"); w.Code != http.StatusTooManyRequests {
		t.Errorf("an unknown API path escaped the limit: %d", w.Code)
	}
}

// Decision FB-A3: the PDF preview host is the one page that may be framed, and the only one that may run script in a frame. Its
// headers are narrowed to that one route, and nothing else of the server is any less strict for it.
func TestOnlyThePDFHostMayBeFramed(t *testing.T) {
	h := appHandler(t, false, nil)

	host := get(h, "/pdf-host/index.html")
	if host.Code != 200 {
		t.Fatalf("the host page: %d", host.Code)
	}
	if got := host.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("the host page: X-Frame-Options %q", got)
	}
	csp := host.Header().Get("Content-Security-Policy")
	if csp != webui.PDFHostCSP || !strings.Contains(csp, "frame-ancestors 'self'") || strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("the host page: policy %q", csp)
	}
	// The security headers every answer gets are still there.
	for name, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cross-Origin-Opener-Policy": "same-origin"} {
		if host.Header().Get(name) != want {
			t.Errorf("the host page: %s = %q", name, host.Header().Get(name))
		}
	}

	// Its script may be read by a frame without an origin; it is not itself a page.
	js := get(h, "/pdf-host/host.mjs")
	if js.Header().Get("Access-Control-Allow-Origin") != "*" || js.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("the host script: %v", js.Header())
	}
	if js.Header().Get("X-Frame-Options") != "DENY" || js.Header().Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" {
		t.Errorf("a script of the host may be framed or has a page policy: %v", js.Header())
	}

	// Nothing else may be framed: the app's page, the API, an attachment, a probe. And none of them is readable across origins.
	for _, p := range []string{"/", "/m", "/pdf-host", "/assets/app-1.js", "/api/v1/meta", "/api/v1/messages/x/attachments/0", "/healthz", "/metrics", "/mcp"} {
		w := get(h, p)
		if got := w.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options %q", p, got)
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: policy %q", p, w.Header().Get("Content-Security-Policy"))
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: readable across origins", p)
		}
	}
	// The app's page may frame a page of its own origin (the host), and no other address.
	if page := get(h, "/m").Header().Get("Content-Security-Policy"); !strings.Contains(page, "frame-src 'self'") {
		t.Errorf("the app's page could not frame the host: %q", page)
	}
}
