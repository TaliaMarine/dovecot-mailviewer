package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/netguard"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeImages struct {
	img     imgproxy.Image
	err     error
	senders []string
	gotUser int64
	gotTok  string
}

func (f *fakeImages) ImageSenders(_ context.Context, u int64) ([]string, error) {
	return f.senders, f.err
}
func (f *fakeImages) AllowImageSender(_ context.Context, u int64, a string) error {
	f.gotUser = u
	f.senders = append(f.senders, a)
	return f.err
}
func (f *fakeImages) ForgetImageSender(_ context.Context, u int64, a string) error {
	f.gotUser = u
	return f.err
}
func (f *fakeImages) FetchImage(_ context.Context, u int64, tok string) (imgproxy.Image, error) {
	f.gotUser, f.gotTok = u, tok
	return f.img, f.err
}

// serve runs the image endpoints with a session for user 7 (or none).
func serve(t *testing.T, f *fakeImages, signedIn bool, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if signedIn {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		}
		next(ctx)
	})
	registerImages(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestProxiedImagesAreServedAsInertImages(t *testing.T) {
	f := &fakeImages{img: imgproxy.Image{Type: "image/png", Data: []byte("PNGDATA")}}
	w := serve(t, f, true, http.MethodGet, "/api/v1/proxy/image?t=abc")
	if w.Code != 200 || w.Body.String() != "PNGDATA" {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	if f.gotUser != 7 || f.gotTok != "abc" {
		t.Errorf("the link was opened for user %d with %q", f.gotUser, f.gotTok)
	}
	h := w.Header()
	for name, want := range map[string]string{
		"Content-Type":                 "image/png",
		"X-Content-Type-Options":       "nosniff",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Referrer-Policy":              "no-referrer",
	} {
		if h.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, h.Get(name), want)
		}
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP %q", csp)
	}
	if cc := h.Get("Cache-Control"); !strings.HasPrefix(cc, "private") {
		t.Errorf("an image of one user's mail must not be cached for others: %q", cc)
	}
}

func TestImageEndpointsNeedASession(t *testing.T) {
	f := &fakeImages{img: imgproxy.Image{Type: "image/png", Data: []byte("x")}}
	for _, c := range []struct{ method, target string }{
		{"GET", "/api/v1/proxy/image?t=abc"}, {"GET", "/api/v1/image-senders"},
		{"PUT", "/api/v1/image-senders/a@b.test"}, {"DELETE", "/api/v1/image-senders/a@b.test"},
	} {
		if w := serve(t, f, false, c.method, c.target); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session: %d", c.method, c.target, w.Code)
		}
	}
	if f.gotTok != "" || len(f.senders) != 0 {
		t.Error("the service was reached without a session")
	}
}

func TestImageFailuresAreSpecificAndLeakNothing(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		slug   string
	}{
		{mailbox.ErrBadImageToken, 400, "image-link-invalid"},
		{netguard.ErrBlocked, 403, "image-blocked"},
		{fmt.Errorf("dial 10.1.2.3: %w", netguard.ErrBlocked), 403, "image-blocked"},
		{imgproxy.ErrNotImage, 415, "image-unsupported"},
		{imgproxy.ErrTooLarge, 413, "image-too-large"},
		{imgproxy.ErrBusy, 429, "image-busy"},
		{imgproxy.ErrUpstream, 502, "image-unavailable"},
		{netguard.ErrNoSuchHost, 502, "image-unavailable"},
		{errors.New("something unexpected at http://secret.internal/x"), 500, ""},
	} {
		w := serve(t, &fakeImages{err: c.err}, true, http.MethodGet, "/api/v1/proxy/image?t=abc")
		if w.Code != c.status || (c.slug != "" && !strings.Contains(w.Body.String(), "#"+c.slug)) {
			t.Errorf("%v: %d %s", c.err, w.Code, w.Body.String())
		}
		for _, leak := range []string{"10.1.2.3", "secret.internal"} {
			if strings.Contains(w.Body.String(), leak) {
				t.Errorf("%v: the answer names %q: %s", c.err, leak, w.Body.String())
			}
		}
	}
}

func TestTrustedSenderEndpoints(t *testing.T) {
	f := &fakeImages{senders: []string{"news@example.test"}}
	if w := serve(t, f, true, http.MethodGet, "/api/v1/image-senders"); w.Code != 200 || !strings.Contains(w.Body.String(), "news@example.test") {
		t.Errorf("list: %d %s", w.Code, w.Body.String())
	}
	if w := serve(t, &fakeImages{}, true, http.MethodGet, "/api/v1/image-senders"); !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Errorf("an empty list must be [], not null: %s", w.Body.String())
	}
	if w := serve(t, f, true, http.MethodPut, "/api/v1/image-senders/a@b.test"); w.Code != http.StatusNoContent || f.gotUser != 7 {
		t.Errorf("allow: %d", w.Code)
	}
	if w := serve(t, f, true, http.MethodDelete, "/api/v1/image-senders/a@b.test"); w.Code != http.StatusNoContent {
		t.Errorf("forget: %d", w.Code)
	}
	if w := serve(t, &fakeImages{err: mailbox.ErrTooManySenders}, true, http.MethodPut, "/api/v1/image-senders/a@b.test"); w.Code != http.StatusConflict {
		t.Errorf("too many: %d", w.Code)
	}
	if w := serve(t, &fakeImages{err: mailbox.ErrBadInput}, true, http.MethodPut, "/api/v1/image-senders/nonsense"); w.Code < 400 || w.Code >= 500 {
		t.Errorf("bad address: %d", w.Code)
	}
}
