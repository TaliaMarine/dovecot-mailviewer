package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"testing/fstest"
)

var big = strings.Repeat("function app(){return 1}\n", 200)

func build() fstest.MapFS {
	return fstest.MapFS{
		"index.html":               {Data: []byte(`<!doctype html><div id="app"></div><script type="module" src="/assets/index-abc.js"></script>`)},
		"favicon.svg":              {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"assets/index-abc.js":      {Data: []byte(big)},
		"assets/index-abc.css":     {Data: []byte(strings.Repeat("a{color:red}\n", 100))},
		"assets/font-xyz.woff2":    {Data: []byte("wOF2\x00\x01\x00\x00binary")},
		"assets/font-xyz.woff":     {Data: []byte("wOFF\x00\x01\x00\x00binary")},
		"assets/tiny.js":           {Data: []byte("x=1")},
		".gitkeep":                 {Data: nil},
		"assets/.hidden-secret.js": {Data: []byte("nope")},
	}
}

func handler(t *testing.T) *Handler {
	t.Helper()
	h, err := New(build())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(h http.Handler, method, target string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestEveryRouteOfTheAppGetsTheAppWithItsPolicy(t *testing.T) {
	h := handler(t)
	for _, p := range []string{"/", "/m", "/m/inbox", "/connect", "/denied", "/some/deep/route"} {
		w := do(h, "GET", p)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `id="app"`) {
			t.Errorf("%s: %d %q", p, w.Code, w.Body.String())
		}
		if w.Header().Get("Content-Type") != "text/html; charset=utf-8" || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %q %q", p, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
		}
		if w.Header().Get("Content-Security-Policy") != CSP {
			t.Errorf("%s: the page has no policy", p)
		}
	}
}

func TestThePolicyAllowsNoRemoteScriptsAndNoEval(t *testing.T) {
	for _, bad := range []string{"unsafe-eval", "http:", "https:", "*", "script-src 'self' 'unsafe-inline'", "data: 'self'; script"} {
		if strings.Contains(CSP, bad) {
			t.Errorf("the policy contains %q", bad)
		}
	}
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'", "connect-src 'self'"} {
		if !strings.Contains(CSP, want) {
			t.Errorf("the policy lacks %q", want)
		}
	}
}

func TestAssetsAreCachedForeverAndTypedByTheirExtension(t *testing.T) {
	h := handler(t)
	for path, ctype := range map[string]string{
		"/assets/index-abc.js":   "text/javascript; charset=utf-8",
		"/assets/index-abc.css":  "text/css; charset=utf-8",
		"/assets/font-xyz.woff2": "font/woff2",
		"/assets/font-xyz.woff":  "font/woff",
		"/favicon.svg":           "image/svg+xml",
	} {
		w := do(h, "GET", path)
		if w.Code != 200 || w.Header().Get("Content-Type") != ctype {
			t.Errorf("%s: %d %q, want %q", path, w.Code, w.Header().Get("Content-Type"), ctype)
		}
		if w.Header().Get("Content-Security-Policy") != "" {
			t.Errorf("%s: a script should not carry the page's policy", path)
		}
	}
	if cc := do(h, "GET", "/assets/index-abc.js").Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("hashed asset: %q", cc)
	}
	if cc := do(h, "GET", "/favicon.svg").Header().Get("Cache-Control"); strings.Contains(cc, "immutable") || !strings.Contains(cc, "max-age=3600") {
		t.Errorf("an unhashed file must not be cached forever: %q", cc)
	}
}

func TestAMissingFileIsNotTheApp(t *testing.T) {
	h := handler(t)
	for _, p := range []string{"/assets/nope.js", "/nope.css", "/assets/index-abc.js.map", "/.gitkeep", "/assets/.hidden-secret.js", "/robots.txt"} {
		if w := do(h, "GET", p); w.Code != 404 || strings.Contains(w.Body.String(), `id="app"`) {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestPathTricksCannotLeaveTheBuild(t *testing.T) {
	h := handler(t)
	for _, p := range []string{"/../etc/passwd", "/assets/../../etc/passwd", "/%2e%2e/etc/passwd", "/assets/%2e%2e/%2e%2e/etc/passwd", "//etc/passwd", "/assets//index-abc.js", `/assets\..\index.html`} {
		w := do(h, "GET", p)
		if strings.Contains(w.Body.String(), "root:") {
			t.Errorf("%s: read outside the build", p)
		}
		if w.Code != 200 && w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestCompressionIsOfferedOnlyWhenAskedForAndNeverBreaksTheContent(t *testing.T) {
	h := handler(t)
	plain := do(h, "GET", "/assets/index-abc.js")
	if plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != big {
		t.Fatal("plain request was compressed")
	}
	for _, ae := range []string{"gzip", "br, gzip;q=0.8, deflate", "GZIP", "identity, gzip"} {
		z := do(h, "GET", "/assets/index-abc.js", "Accept-Encoding", ae)
		if z.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("%q: not compressed", ae)
			continue
		}
		zr, err := gzip.NewReader(z.Body)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(zr)
		if string(got) != big {
			t.Errorf("%q: the content changed in compression", ae)
		}
		if z.Header().Get("ETag") == plain.Header().Get("ETag") {
			t.Errorf("%q: both encodings share an ETag, so a cache could mix them up", ae)
		}
		if !strings.Contains(z.Header().Get("Vary"), "Accept-Encoding") {
			t.Error("no Vary: Accept-Encoding")
		}
	}
	for _, ae := range []string{"gzip;q=0", "gzip; q=0.0", "identity", "br", ""} {
		if do(h, "GET", "/assets/index-abc.js", "Accept-Encoding", ae).Header().Get("Content-Encoding") != "" {
			t.Errorf("%q: compressed against the client's wish", ae)
		}
	}
	// Binary and tiny files are sent as they are.
	if do(h, "GET", "/assets/font-xyz.woff2", "Accept-Encoding", "gzip").Header().Get("Content-Encoding") != "" || do(h, "GET", "/assets/tiny.js", "Accept-Encoding", "gzip").Header().Get("Content-Encoding") != "" {
		t.Error("a font or a tiny file was compressed")
	}
}

func TestRevalidationAnswersNotModified(t *testing.T) {
	h := handler(t)
	first := do(h, "GET", "/assets/index-abc.js")
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	w := do(h, "GET", "/assets/index-abc.js", "If-None-Match", etag)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("%d, %d bytes", w.Code, w.Body.Len())
	}
	if w := do(h, "GET", "/assets/index-abc.js", "If-None-Match", `"something-else"`); w.Code != 200 {
		t.Errorf("a different ETag: %d", w.Code)
	}
}

func TestOnlyReadingMethodsAreServed(t *testing.T) {
	h := handler(t)
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		w := do(h, m, "/m")
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d %q", m, w.Code, w.Header().Get("Allow"))
		}
	}
	head := do(h, "HEAD", "/m")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Security-Policy") != CSP {
		t.Errorf("HEAD: %d, %d bytes", head.Code, head.Body.Len())
	}
}

func TestServesLeavesTheServersOwnPathsAlone(t *testing.T) {
	h := handler(t)
	for path, want := range map[string]bool{
		"/": true, "/m": true, "/assets/x.js": true, "/connect": true,
		"/api": false, "/api/v1/meta": false, "/api/": false, "/auth/login": false, "/auth/callback": false,
		"/healthz": false, "/readyz": false, "/metrics": false,
		"/apiary": true, "/authors": true, // only the real prefixes are the server's
		"/healthzone": true, "/readyzone": true, "/metricsabc": true, // exact-match reserved paths aren't prefixes
	} {
		if got := h.Serves(httptest.NewRequest("GET", path, nil)); got != want {
			t.Errorf("Serves(%s) = %v, want %v", path, got, want)
		}
	}
	if h.Serves(httptest.NewRequest("POST", "/m", nil)) {
		t.Error("POST is not the app's")
	}
}

func TestABuildWithoutAnIndexIsRefused(t *testing.T) {
	if _, err := New(fstest.MapFS{"assets/a.js": {Data: []byte("x")}}); err == nil {
		t.Error("a build with no index.html was accepted")
	}
	// What this repository holds before the web app is built: only a placeholder.
	if fsys, ok := Embedded(); ok {
		if _, err := New(fsys); err != nil {
			t.Errorf("the embedded build is unusable: %v", err)
		}
	}
}

func TestTheBodyIsExactlyTheFile(t *testing.T) {
	h := handler(t)
	if !bytes.Equal(do(h, "GET", "/favicon.svg").Body.Bytes(), build()["favicon.svg"].Data) {
		t.Error("the favicon was altered")
	}
}

// A minimal image has no system table of content types, so every extension a build contains must be in ours.
func TestTheTypeTableCoversWhatABuildContains(t *testing.T) {
	for _, ext := range []string{".html", ".js", ".css", ".svg", ".woff2", ".woff", ".map", ".json", ".png", ".ico"} {
		if types[ext] == "" {
			t.Errorf("no content type for %s", ext)
		}
	}
	if fsys, ok := Embedded(); ok { // the real build, when it has been made
		h, err := New(fsys)
		if err != nil {
			t.Fatal(err)
		}
		for name := range h.files {
			if _, ok := types[strings.ToLower(path.Ext(name))]; !ok {
				t.Errorf("%s: its extension has no entry in the type table", name)
			}
		}
	}
}

// The PDF preview host (decision FB-A3): a static page that runs pdf.js in an iframe without an origin. Its files are the one
// place the app lets itself be framed, so its headers are tested here, and the rest of the build is shown not to share them.
func hostBuild() fstest.MapFS {
	b := build()
	b["pdf-host/index.html"] = &fstest.MapFile{Data: []byte(`<!doctype html><script type="module" src="host.mjs"></script>`)}
	b["pdf-host/host.mjs"] = &fstest.MapFile{Data: []byte(`import "./vendor/pdf.min.mjs"`)}
	b["pdf-host/vendor/pdf.min.mjs"] = &fstest.MapFile{Data: []byte(big)}
	b["pdf-host/vendor/pdf.worker.classic.js"] = &fstest.MapFile{Data: []byte(big)}
	b["pdf-host/vendor/wasm/openjpeg.wasm"] = &fstest.MapFile{Data: []byte("\x00asm\x01\x00\x00\x00")}
	b["pdf-host/vendor/cmaps/78-EUC-H.bcmap"] = &fstest.MapFile{Data: []byte("\x01\x02")}
	return b
}

func TestThePDFHostPageHasItsOwnPolicyAndMayBeFramedByTheApp(t *testing.T) {
	h, err := New(hostBuild())
	if err != nil {
		t.Fatal(err)
	}
	w := do(h, "GET", "/pdf-host/index.html")
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if got := w.Header().Get("Content-Security-Policy"); got != PDFHostCSP {
		t.Errorf("policy %q", got)
	}
	if got := w.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options %q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("a frame without an origin reads its own script by CORS: %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("its files are not named by a hash: %q", got)
	}
}

func TestThePDFHostPolicyIsAsNarrowAsPdfJsAllows(t *testing.T) {
	directives := map[string]string{}
	for _, d := range strings.Split(PDFHostCSP, "; ") {
		name, value, _ := strings.Cut(d, " ")
		directives[name] = value
	}
	want := map[string]string{
		"default-src":     "'none'",
		"script-src":      "'self' 'wasm-unsafe-eval'", // never inline, never eval
		"worker-src":      "blob: 'self'",
		"connect-src":     "'self'",
		"img-src":         "blob: data:",
		"frame-ancestors": "'self'",
		"base-uri":        "'none'",
		"form-action":     "'none'",
	}
	for name, v := range want {
		if directives[name] != v {
			t.Errorf("%s: %q, want %q", name, directives[name], v)
		}
	}
	// WebAssembly may compile ('wasm-unsafe-eval'); JavaScript may not be made from strings.
	withoutWasm := strings.ReplaceAll(PDFHostCSP, "'wasm-unsafe-eval'", "")
	for _, bad := range []string{"unsafe-eval", "http:", "https:", "*", "ws:"} {
		if strings.Contains(withoutWasm, bad) {
			t.Errorf("the host's policy contains %q", bad)
		}
	}
	if strings.Contains(directives["script-src"], "unsafe-inline") {
		t.Error("inline script is allowed")
	}
	// The app's own policy now names frames, and only this origin's.
	if !strings.Contains(CSP, "frame-src 'self'") || !strings.Contains(CSP, "frame-ancestors 'none'") {
		t.Errorf("the app's policy: %q", CSP)
	}
}

func TestOnlyTheHostsFilesCarryTheFramingAndCORSHeaders(t *testing.T) {
	h, err := New(hostBuild())
	if err != nil {
		t.Fatal(err)
	}
	// Every file of the host is readable by its frame, but only the page has the policy and the framing exception.
	for _, p := range []string{"/pdf-host/host.mjs", "/pdf-host/vendor/pdf.min.mjs", "/pdf-host/vendor/pdf.worker.classic.js", "/pdf-host/vendor/wasm/openjpeg.wasm", "/pdf-host/vendor/cmaps/78-EUC-H.bcmap"} {
		w := do(h, "GET", p)
		if w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: no CORS header", p)
		}
		if w.Header().Get("Content-Security-Policy") != "" || w.Header().Get("X-Frame-Options") != "" {
			t.Errorf("%s: a file that is not the page has page headers: %q %q", p, w.Header().Get("Content-Security-Policy"), w.Header().Get("X-Frame-Options"))
		}
		if w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %q", p, w.Header().Get("Cache-Control"))
		}
	}
	// And the rest of the app does not get them: it is never framed, and not readable across origins.
	for _, p := range []string{"/", "/m", "/assets/index-abc.js", "/favicon.svg"} {
		w := do(h, "GET", p)
		if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("X-Frame-Options") == "SAMEORIGIN" {
			t.Errorf("%s leaked the host's headers", p)
		}
	}
	if do(h, "GET", "/").Header().Get("Content-Security-Policy") != CSP {
		t.Error("the app's page lost its policy")
	}
	if ct := do(h, "GET", "/pdf-host/vendor/wasm/openjpeg.wasm").Header().Get("Content-Type"); ct != "application/wasm" {
		t.Errorf("wasm is typed %q: the browser refuses to compile anything else", ct)
	}
	if do(h, "GET", "/pdf-host/vendor/missing.mjs").Code != 404 {
		t.Error("a missing file of the host is not a 404")
	}
	if w := do(h, "GET", "/pdf-host/../index.html"); w.Header().Get("X-Frame-Options") == "SAMEORIGIN" {
		t.Error("a path trick reached the framing exception")
	}
}
