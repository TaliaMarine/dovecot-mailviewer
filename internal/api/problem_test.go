package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// Validation errors must never repeat what the client sent: bodies here hold passwords.
func TestValidationErrorsNeverEchoInput(t *testing.T) {
	mux := http.NewServeMux()
	a := humago.New(mux, huma.DefaultConfig("t", "1"))
	type in struct {
		Body struct {
			Login    string `json:"login" minLength:"3"`
			Password string `json:"password,omitempty"`
		}
		Q string `query:"q" maxLength:"5"`
	}
	huma.Register(a, huma.Operation{OperationID: "t", Method: http.MethodPost, Path: "/t"}, func(context.Context, *in) (*struct{}, error) { return nil, nil })

	secret := "Hunter2-secret-value"
	for name, c := range map[string]struct{ query, body string }{
		"unexpected property": {"", `{"login":"abcd","password":"` + secret + `","extra":1}`},
		"malformed JSON":      {"", `{"login":"abcd","password":"` + secret + `"`},
		"wrong type":          {"", `{"login":5,"password":"` + secret + `"}`},
		"too short":           {"", `{"login":"a","password":"` + secret + `"}`},
		"query too long":      {"?q=" + secret, `{"login":"abcd"}`},
		"missing required":    {"", `{"password":"` + secret + `"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/t"+c.query, strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: expected a client error, got %d", name, w.Code)
		}
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), `"value"`) {
			t.Errorf("%s: the error repeats input: %s", name, w.Body.String())
		}
	}
}

func TestDownloadTypeNeverLetsABrowserRenderAnAttachment(t *testing.T) {
	for in, want := range map[string]string{
		"application/pdf": "application/pdf", "image/png": "image/png", "text/plain; charset=utf-8": "text/plain", "application/zip": "application/zip",
		"text/html": "application/octet-stream", "TEXT/HTML; charset=x": "application/octet-stream", "application/xhtml+xml": "application/octet-stream",
		"image/svg+xml": "application/octet-stream", "application/xml": "application/octet-stream", "text/xml": "application/octet-stream",
		"application/javascript": "application/octet-stream", "text/javascript": "application/octet-stream", "text/css": "application/octet-stream",
		"": "application/octet-stream", "multipart/mixed": "application/octet-stream", "not a type": "application/octet-stream",
		"application/x-shockwave-flash": "application/octet-stream",
	} {
		if got := downloadType(in); got != want {
			t.Errorf("downloadType(%q) = %q, want %q", in, got, want)
		}
	}
}
