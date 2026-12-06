package httpx

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/telemetry"
)

func newInstrumented(t *testing.T, limiter *Limiter) (http.Handler, *telemetry.Telemetry, *tracetest.InMemoryExporter) {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tel, err := telemetry.New(context.Background(), telemetry.Options{Exporter: exp})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Build: api.Build{Version: "test"}, Telemetry: tel, Limiter: limiter})
	return h, tel, exp
}

func metricsText(t *testing.T, h http.Handler) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return w.Body.String()
}

func TestMetricsUseRoutePatternsNotPaths(t *testing.T) {
	h, _, _ := newInstrumented(t, nil)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil))
	for _, p := range []string{"/nope/1", "/nope/2", "/api/v1/messages/42", "/api/v1/messages/43"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, p, nil))
	}
	m := metricsText(t, h)
	if !strings.Contains(m, `frk_http_requests_total{method="GET",route="/api/v1/meta",status="200"} 1`) {
		t.Errorf("missing the labelled counter for the matched route:\n%s", grep(m, "frk_http_requests_total"))
	}
	// Unknown paths share a few series however many there are: one for the unknown API paths (they land on the
	// "/api/" catch-all), one for everything else.
	if !strings.Contains(m, `route="unmatched",status="404"} 2`) || !strings.Contains(m, `route="/api/",status="404"} 2`) {
		t.Errorf("unknown paths should share one series each:\n%s", grep(m, "frk_http_requests_total"))
	}
	for _, leak := range []string{"/nope/1", "/messages/42"} {
		if strings.Contains(m, leak) {
			t.Errorf("raw path %q became a metric label: unbounded cardinality", leak)
		}
	}
	for _, want := range []string{"frk_http_request_duration_seconds_bucket", "go_goroutines", "process_cpu_seconds_total", "frk_http_requests_in_flight"} {
		if !strings.Contains(m, want) {
			t.Errorf("metric %s is missing", want)
		}
	}
}

func TestSpansAreNamedAfterTheRoute(t *testing.T) {
	h, tel, exp := newInstrumented(t, nil)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil))
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	spans := exp.GetSpans()
	if len(spans) != 1 || spans[0].Name != "GET /api/v1/meta" {
		t.Fatalf("spans = %+v", spans)
	}
	var route string
	for _, a := range spans[0].Attributes {
		if a.Key == "http.route" {
			route = a.Value.AsString()
		}
	}
	if route != "/api/v1/meta" {
		t.Errorf("http.route = %q", route)
	}
}

func TestRateLimitThroughTheFullHandler(t *testing.T) {
	h, _, _ := newInstrumented(t, NewLimiter(0.001, 3))
	get := func(path string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "203.0.113.9:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 3; i++ {
		if c := get("/api/v1/meta"); c != 200 {
			t.Fatalf("request %d inside the burst got %d", i+1, c)
		}
	}
	if c := get("/api/v1/meta"); c != http.StatusTooManyRequests {
		t.Fatalf("4th request got %d, want 429", c)
	}
	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if c := get(p); c != 200 {
			t.Errorf("%s was limited (%d)", p, c)
		}
	}
	if m := metricsText(t, h); !strings.Contains(m, `status="429"`) {
		t.Error("a limited request should show up in the metrics")
	}
}

func grep(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
