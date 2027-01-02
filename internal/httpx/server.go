package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/telemetry"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/webui"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// Deps are what the router needs from the rest of the process.
type Deps struct {
	Log   *slog.Logger
	Build api.Build
	// Telemetry supplies the metrics registry and the tracer. Required.
	Telemetry *telemetry.Telemetry
	// Ready reports whether the instance can serve traffic (for /readyz).
	// Nil means always ready.
	Ready func(context.Context) error
	// Auth provides sign-in and protects the API. Nil leaves the API unprotected and is only for tests.
	Auth *auth.Service
	// Mail serves the mailbox endpoints. Nil leaves them out.
	Mail *mailbox.Service
	// Sync reports on the search index. Nil leaves the endpoints out.
	Sync api.SyncService
	// Search finds messages in the index. Nil leaves the endpoint out.
	Search api.SearchService
	// Ignore holds and releases mail. Nil leaves the endpoints out.
	Ignore api.IgnoreService
	// Lenses are saved queries with live counts. Nil leaves the endpoints out.
	Lenses api.LensService
	// Tags and the bulk actions that apply them. Nil leaves the endpoints out.
	Tags api.TagService
	// Cases are the person's collections of messages. Nil leaves the endpoints out.
	Cases api.CaseService
	// Rules tag and collect new mail by a query. Nil leaves the endpoints out.
	Rules api.AutoRuleService
	// Tokens are the access tokens of the MCP endpoint. Nil leaves the endpoints out.
	Tokens api.TokenService
	// AttachmentTexts give the text read from an attachment. Nil leaves the endpoint out.
	AttachmentTexts api.AttachmentTextService
	// MCP is the MCP endpoint, served at /mcp. Nil leaves it out.
	MCP http.Handler
	// MCPURL and Features go to the API (the token form, and what the interface shows).
	MCPURL   string
	Features api.Features
	// Exports write selections of messages to files. Nil leaves the endpoints out.
	Exports api.ExportService
	// Notes are the person's private notes on messages. Nil leaves the endpoints out.
	Notes api.NoteService
	// Bundles sort mail by intent, with corrections for senders. Nil leaves the endpoints out.
	Bundles api.BundleService
	// Read is the app's own read state. Nil leaves the endpoints out.
	Read api.ReadService
	// Correspondents are the people and organisations in the mail, and the VIP marks. Nil leaves the endpoints out.
	Correspondents api.CorrespondentService
	// Shelf lists every attachment, deduplicated by hash. Nil leaves the endpoints out.
	Shelf api.ShelfService
	// Files is the file browser: a virtual file system over the attachments. Nil leaves the endpoints out.
	Files api.FilesService
	// Limiter throttles requests per client address. Nil disables it.
	Limiter *Limiter
	// AuthLimiter is the stricter limit on the sign-in endpoints. Nil disables it.
	AuthLimiter *Limiter
	// TrustedProxies are the proxies whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
	// Web serves the single-page app. Nil leaves it out (development: the Vite server serves it).
	Web *webui.Handler
	// HSTS tells browsers to insist on HTTPS. Set it when the app is served over HTTPS.
	HSTS bool
}

// NewHandler builds the full HTTP handler: probes, metrics and the API.
func NewHandler(d Deps) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if d.Ready != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := d.Ready(ctx); err != nil {
				d.Log.WarnContext(r.Context(), "not ready", "error", err)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("not ready\n")) // no detail: probes are unauthenticated
				return
			}
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(d.Telemetry.Registry, promhttp.HandlerOpts{}))

	api.New(mux, d.Build, api.Options{Auth: d.Auth, Mail: d.Mail, Sync: d.Sync, Search: d.Search, Ignore: d.Ignore, Lenses: d.Lenses, Tags: d.Tags, Cases: d.Cases, Rules: d.Rules, Tokens: d.Tokens, AttachmentTexts: d.AttachmentTexts, MCPURL: d.MCPURL, Features: d.Features, Exports: d.Exports, Notes: d.Notes, Read: d.Read, Bundles: d.Bundles, Correspondents: d.Correspondents, Shelf: d.Shelf, Files: d.Files, Log: d.Log})
	if d.Auth != nil {
		var wrap func(http.Handler) http.Handler
		if d.AuthLimiter != nil {
			wrap = d.AuthLimiter.Middleware(func(r *http.Request) string { return ClientIP(r, d.TrustedProxies) })
		}
		d.Auth.Routes(mux, wrap)
	}

	if d.MCP != nil {
		mux.Handle("/mcp", d.MCP)
	}

	// Whatever is left under the server's own prefixes does not exist. Without these the app's page would answer it.
	mux.HandleFunc("/api/", notFound)
	mux.HandleFunc("/auth/", notFound)
	if d.Web != nil {
		mux.Handle("/", d.Web) // all methods, so that "/api/" and "/auth/" below are the more specific patterns
	}

	// Innermost first. Instrument must wrap the mux with nothing in between that copies the request,
	// or it cannot see which route matched.
	var h http.Handler = mux
	if d.Limiter != nil {
		limited := d.Limiter.Middleware(func(r *http.Request) string { return ClientIP(r, d.TrustedProxies) }, "/healthz", "/readyz", "/metrics")(mux)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if d.Web != nil && d.Web.Serves(r) {
				mux.ServeHTTP(w, r) // the app's own files do not use up the allowance of the API
				return
			}
			limited.ServeHTTP(w, r)
		})
	}
	h = Instrument(d.Telemetry.Registry)(h)
	h = AccessLog(d.Log)(h)
	h = Recover(d.Log)(h)
	h = SecurityHeaders(d.HSTS)(h)
	h = WithRequestID(h)
	return otelhttp.NewHandler(h, "http", otelhttp.WithTracerProvider(d.Telemetry.Provider))
}

// NewMCPHandler serves the MCP endpoint alone, for a listener that only the internal network reaches (G-34): /mcp and a probe.
// The endpoint has its own rate limit per token and its own authentication, so nothing else is in front of it.
func NewMCPHandler(log *slog.Logger, mcp http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("/mcp", mcp)
	var h http.Handler = mux
	h = AccessLog(log)(h)
	h = Recover(log)(h)
	h = SecurityHeaders(false)(h)
	return WithRequestID(h)
}
