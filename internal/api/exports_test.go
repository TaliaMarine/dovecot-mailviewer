package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/syncer"
)

type fakeExports struct {
	err     error
	sel     search.Selection
	format  string
	opts    syncer.ExportOptions
	deleted int64
	body    string
}

func (f *fakeExports) info(state string) syncer.ExportInfo {
	return syncer.ExportInfo{ID: 3, Format: "mbox", State: state, Total: 120, Done: 40, Filename: "franking-export-20261210-101500.mbox", Size: int64(len(f.body)),
		CreatedAt: time.Date(2026, 12, 10, 10, 15, 0, 0, time.UTC), ExpiresAt: time.Date(2026, 12, 13, 10, 15, 0, 0, time.UTC)}
}
func (f *fakeExports) CreateWith(_ context.Context, _ int64, sel search.Selection, format string, opts syncer.ExportOptions) (syncer.ExportInfo, error) {
	f.sel, f.format, f.opts = sel, format, opts
	return f.info("queued"), f.err
}
func (f *fakeExports) Get(context.Context, int64, int64) (syncer.ExportInfo, error) {
	return f.info("running"), f.err
}
func (f *fakeExports) List(context.Context, int64, int) ([]syncer.ExportInfo, error) {
	return []syncer.ExportInfo{f.info("done")}, f.err
}
func (f *fakeExports) Delete(_ context.Context, _, id int64) error { f.deleted = id; return f.err }
func (f *fakeExports) Download(context.Context, int64, int64) (io.ReadCloser, syncer.ExportInfo, error) {
	return io.NopCloser(strings.NewReader(f.body)), f.info("done"), f.err
}

func exportServe(t *testing.T, f *fakeExports, signedIn bool, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerExports(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	mux.ServeHTTP(w, req)
	return w
}

func TestExportEndpointsNeedASession(t *testing.T) {
	for _, c := range [][3]string{{"POST", "/exports", `{"selection":{"query":"a"},"format":"csv"}`}, {"GET", "/exports", ""}, {"GET", "/exports/3", ""}, {"DELETE", "/exports/3", ""}, {"GET", "/exports/3/download", ""}} {
		if w := exportServe(t, &fakeExports{}, false, c[0], c[1], c[2]); w.Code != 401 {
			t.Errorf("%s %s without a session: %d", c[0], c[1], w.Code)
		}
	}
}

func TestAnExportIsStartedPolledListedAndDeleted(t *testing.T) {
	f := &fakeExports{}
	w := exportServe(t, f, true, "POST", "/exports", `{"selection":{"query":"tag:taxes","exclude_ids":[4]},"format":"mbox"}`)
	if w.Code != 202 || f.sel.Query != "tag:taxes" || len(f.sel.ExcludeIDs) != 1 || f.format != "mbox" {
		t.Fatalf("%d %s (%+v %q)", w.Code, w.Body, f.sel, f.format)
	}
	for _, want := range []string{`"state":"queued"`, `"total":120`, `"done":40`, `"format":"mbox"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	if w := exportServe(t, f, true, "GET", "/exports/3", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"running"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := exportServe(t, f, true, "GET", "/exports", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"exports":[`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := exportServe(t, f, true, "DELETE", "/exports/3", ""); w.Code != 204 || f.deleted != 3 {
		t.Fatalf("%d", w.Code)
	}
	if w := exportServe(t, f, true, "POST", "/exports", `{"selection":{"query":"a"},"format":"docx"}`); w.Code != 422 {
		t.Errorf("a format that is not offered is refused by the schema: %d", w.Code)
	}
}

// A download is always an attachment, never sniffed and never cached.
func TestADownloadIsAnAttachmentThatIsNeverSniffed(t *testing.T) {
	f := &fakeExports{body: "From a@example.test Mon Dec  7 10:00:00 2026\nSubject: x\n\nhello\n"}
	w := exportServe(t, f, true, "GET", "/exports/3/download", "")
	if w.Code != 200 || w.Body.String() != f.body {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	h := w.Header()
	if h.Get("Content-Disposition") != `attachment; filename="franking-export-20261210-101500.mbox"` || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Cache-Control"), "no-store") || h.Get("Content-Type") != "application/mbox" {
		t.Fatalf("headers: %v", h)
	}
}

func TestWhatCanGoWrongWithAnExportSaysSo(t *testing.T) {
	for err, want := range map[error]int{
		syncer.ErrExportEmpty: 400, syncer.ErrExportTooLarge: 413, syncer.ErrExportNotFound: 404, syncer.ErrExportNotReady: 409, syncer.ErrExportExpired: 410,
		search.ErrSelection: 400, syncer.ErrExportFormat: 400, syncer.ErrExportOptions: 400, syncer.ErrExportFormatLimit: 413,
	} {
		if w := exportServe(t, &fakeExports{err: err}, true, "GET", "/exports/3", ""); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
}

func TestTheNewFormatsAndTheirOptionsAreAccepted(t *testing.T) {
	for _, format := range []string{"xlsx", "maildir-zip", "attachments-zip", "pdf"} {
		f := &fakeExports{}
		w := exportServe(t, f, true, "POST", "/exports", `{"selection":{"query":"a"},"format":"`+format+`"}`)
		if w.Code != 202 || f.format != format {
			t.Errorf("%s: %d %s", format, w.Code, w.Body)
		}
	}
	f := &fakeExports{}
	if w := exportServe(t, f, true, "POST", "/exports", `{"selection":{"query":"a"},"format":"attachments-zip","options":{"layout":"by-message"}}`); w.Code != 202 || f.opts.Layout != "by-message" {
		t.Fatalf("%d %s %+v", w.Code, w.Body, f.opts)
	}
	if w := exportServe(t, &fakeExports{}, true, "POST", "/exports", `{"selection":{"query":"a"},"format":"attachments-zip","options":{"layout":"nested"}}`); w.Code != 422 {
		t.Errorf("a layout that does not exist is refused by the schema: %d", w.Code)
	}
}
