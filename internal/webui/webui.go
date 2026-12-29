// Package webui serves the single-page app that is built into the binary, so the container image is one file and the
// app has nothing to read from disk at run time (read-only root filesystem, 01 §5).
//
// The build output of web/ is copied to internal/webui/dist before `go build` (task build, the Dockerfile). A build
// without it still compiles, and the server then has no web interface: the API works and the front end is served by
// the Vite dev server instead.
package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:dist
var embedded embed.FS

// Embedded returns the build baked into the binary. ok is false when this binary was built without one.
func Embedded() (fsys fs.FS, ok bool) {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}

// CSP is the policy of the app's own document. Scripts come only from this origin. Styles may be inline because
// Vuetify writes its theme as a <style> element at run time. Images are this origin and inline data: remote images
// reach the page only through the server's image proxy, which is this origin. Message bodies sit in a sandboxed
// srcdoc frame that inherits this policy and adds its own, stricter one (web/src/mail/frame.ts).
const CSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"

// types are the content types of what a build contains. They come first, so a file is typed the same on every system:
// a minimal image has no /etc/mime.types to ask, and a developer's machine has one that may say something else.
var types = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".map": "application/json",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".ico": "image/x-icon", ".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf",
	".webmanifest": "application/manifest+json", ".txt": "text/plain; charset=utf-8",
}

func contentType(name string, body []byte) string {
	if t, ok := types[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return http.DetectContentType(body)
}

type file struct {
	name  string
	ctype string
	cache string
	body  []byte
	etag  string
	gz    []byte // nil when compression does not help or does not apply
	gzTag string
}

// Handler serves the files of one build from memory.
type Handler struct {
	files map[string]*file
	index *file
}

const maxTotal = 64 << 20

// New reads a build into memory. It needs an index.html.
func New(fsys fs.FS) (*Handler, error) {
	h := &Handler{files: map[string]*file{}}
	var total int
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(path.Base(p), ".") {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if total += len(b); total > maxTotal {
			return errors.New("webui: the build is larger than 64 MiB")
		}
		h.files[p] = newFile(p, b)
		return nil
	})
	if err != nil {
		return nil, err
	}
	h.index = h.files["index.html"]
	if h.index == nil {
		return nil, errors.New("webui: the build has no index.html")
	}
	return h, nil
}

func newFile(name string, b []byte) *file {
	f := &file{name: name, body: b}
	f.ctype = contentType(name, b)
	switch {
	case name == "index.html":
		f.cache = "no-cache" // always revalidate: it names the hashed files of the current build
	case strings.HasPrefix(name, "assets/"):
		f.cache = "public, max-age=31536000, immutable" // the file name carries a hash of the content
	default:
		f.cache = "public, max-age=3600"
	}
	sum := sha256.Sum256(b)
	tag := hex.EncodeToString(sum[:12])
	f.etag = `"` + tag + `"`
	if compressible(f.ctype) && len(b) > 256 {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		_, _ = zw.Write(b)
		_ = zw.Close()
		if buf.Len() < len(b) {
			f.gz, f.gzTag = buf.Bytes(), `"`+tag+`-gz"`
		}
	}
	return f
}

func compressible(ctype string) bool {
	switch {
	case strings.HasPrefix(ctype, "text/"), strings.Contains(ctype, "json"), strings.Contains(ctype, "javascript"), strings.Contains(ctype, "xml"):
		return true
	}
	return false
}

// reserved are the paths that belong to the server, never to the app.
var reserved = []string{"/api/", "/auth/", "/healthz", "/readyz", "/metrics"}

// Serves reports whether the app answers this request. The server's own paths and any method other than GET and HEAD
// are left to the router.
func (h *Handler) Serves(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	for _, res := range reserved {
		// "/api/" and "/auth/" are prefixes (they and everything under them are reserved);
		// "/healthz" etc. have no trailing slash, so only an exact match is reserved — otherwise
		// "/healthzone" would be misread as the health endpoint and never reach the app.
		if strings.HasSuffix(res, "/") {
			if p == strings.TrimSuffix(res, "/") || strings.HasPrefix(p, res) {
				return false
			}
		} else if p == res {
			return false
		}
	}
	return true
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	f := h.files[rel]
	switch {
	case rel == "" || f == nil && path.Ext(rel) == "":
		f = h.index // a route of the app (/m, /connect, ...): the app decides what to show
	case f == nil:
		http.NotFound(w, r) // a file that does not exist must not turn into the app's page
		return
	}

	hd := w.Header()
	hd.Set("Content-Type", f.ctype)
	hd.Set("Cache-Control", f.cache)
	hd.Add("Vary", "Accept-Encoding")
	if f == h.index {
		hd.Set("Content-Security-Policy", CSP)
	}
	body, etag := f.body, f.etag
	if f.gz != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		body, etag = f.gz, f.gzTag
		hd.Set("Content-Encoding", "gzip")
	}
	hd.Set("ETag", etag)
	http.ServeContent(w, r, f.name, time.Time{}, bytes.NewReader(body))
}

// acceptsGzip reads an Accept-Encoding value: gzip listed and not refused with q=0.
func acceptsGzip(v string) bool {
	for part := range strings.SplitSeq(v, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		params = strings.ReplaceAll(params, " ", "")
		if strings.HasPrefix(params, "q=0") && strings.Trim(strings.TrimPrefix(params, "q="), "0.") == "" {
			return false
		}
		return true
	}
	return false
}

func (h *Handler) String() string { return fmt.Sprintf("webui(%d files)", len(h.files)) }
