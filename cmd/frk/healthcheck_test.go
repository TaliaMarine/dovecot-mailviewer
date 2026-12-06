package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestHealthURLAsksTheLocalServer(t *testing.T) {
	for in, want := range map[string]string{
		"":                "http://127.0.0.1:8080/healthz",
		":8080":           "http://127.0.0.1:8080/healthz",
		"0.0.0.0:9000":    "http://127.0.0.1:9000/healthz",
		"[::]:9000":       "http://127.0.0.1:9000/healthz",
		"127.0.0.1:18080": "http://127.0.0.1:18080/healthz",
		"localhost:7":     "http://localhost:7/healthz",
	} {
		if got, err := healthURL(in, false); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if got, _ := healthURL(":8080", true); got != "http://127.0.0.1:8080/readyz" {
		t.Errorf("ready: %q", got)
	}
	for _, bad := range []string{"8080", "nonsense", ":"} {
		if _, err := healthURL(bad, false); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestHealthcheckPassesOnlyOn200(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	t.Setenv("FRK_HTTP_ADDR", u.Host)

	if err := runHealthcheck(nil); err != nil {
		t.Errorf("healthy: %v", err)
	}
	if err := runHealthcheck([]string{"-ready"}); err == nil {
		t.Error("a server that is not ready passed")
	}
	status = http.StatusInternalServerError
	if err := runHealthcheck(nil); err == nil {
		t.Error("a 500 passed")
	}
	srv.Close()
	if err := runHealthcheck(nil); err == nil {
		t.Error("a dead server passed")
	}
}
