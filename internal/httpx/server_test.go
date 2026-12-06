package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/telemetry"
)

func newTestHandler(ready func(context.Context) error) http.Handler {
	tel, err := telemetry.New(context.Background(), telemetry.Options{})
	if err != nil {
		panic(err)
	}
	return NewHandler(Deps{
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Build:     api.Build{Version: "test"},
		Telemetry: tel,
		Ready:     ready,
	})
}

func get(h http.Handler, path string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHealthAndMetrics(t *testing.T) {
	h := newTestHandler(nil)
	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if w := get(h, p); w.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", p, w.Code)
		}
	}
}

func TestReadyzReflectsDependency(t *testing.T) {
	h := newTestHandler(func(context.Context) error { return errors.New("db down: secret-host") })
	w := get(h, "/readyz")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz = %d, want 503", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret-host") {
		t.Fatal("readyz leaked the dependency error to an unauthenticated caller")
	}
}

func TestMeta(t *testing.T) {
	w := get(newTestHandler(nil), "/api/v1/meta")
	if w.Code != http.StatusOK {
		t.Fatalf("meta = %d: %s", w.Code, w.Body)
	}
	var got struct {
		Name  string
		Build struct{ Version string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "Franking" || got.Build.Version != "test" {
		t.Fatalf("unexpected body: %s", w.Body)
	}
}

func TestUnknownAPIPathIsProblemJSON(t *testing.T) {
	w := get(newTestHandler(nil), "/api/v1/does-not-exist")
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestRequestID(t *testing.T) {
	h := newTestHandler(nil)
	if id := get(h, "/healthz").Header().Get("X-Request-Id"); len(id) < 8 {
		t.Fatalf("no generated request id: %q", id)
	}
	if id := get(h, "/healthz", "X-Request-Id", "client-supplied-123").Header().Get("X-Request-Id"); id != "client-supplied-123" {
		t.Fatalf("safe client id not kept: %q", id)
	}
	if id := get(h, "/healthz", "X-Request-Id", "bad id\nwith newline").Header().Get("X-Request-Id"); strings.ContainsAny(id, " \n") {
		t.Fatalf("unsafe client id was echoed: %q", id)
	}
}

func TestRecoverReturnsProblemJSON(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := Recover(log)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("content-type = %q", ct)
	}
	if strings.Contains(w.Body.String(), "boom") {
		t.Fatal("panic value leaked to the client")
	}
}
