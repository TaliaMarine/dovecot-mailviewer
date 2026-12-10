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
)

type fakeTags struct {
	err      error
	staged   search.Selection
	action   search.BulkAction
	applied  int64
	undone   int64
	deleted  int64
	batchErr error
}

func (f *fakeTags) ListTags(context.Context, int64) ([]search.TagInfo, error) {
	return []search.TagInfo{{ID: 1, Name: "2026 Taxes", Color: "#336699", Count: 12}}, f.err
}
func (f *fakeTags) CreateTag(_ context.Context, _ int64, name, color string) (search.TagInfo, error) {
	return search.TagInfo{ID: 2, Name: name, Color: color}, f.err
}
func (f *fakeTags) UpdateTag(_ context.Context, _, id int64, name, _ *string) (search.TagInfo, error) {
	return search.TagInfo{ID: id, Name: *name}, f.err
}
func (f *fakeTags) DeleteTag(_ context.Context, _, id int64) error { f.deleted = id; return f.err }
func (f *fakeTags) StageBulk(_ context.Context, _ int64, sel search.Selection, act search.BulkAction) (search.Batch, error) {
	f.staged, f.action = sel, act
	return search.Batch{ID: 5, Kind: act.Kind, Tag: act.Tag, State: "staged", Matched: 18204, WouldChange: 18000,
		Samples:   []search.Sample{{ID: 9, Subject: "Invoice", FromName: "Acme", FromAddr: "a@acme.test", Mailbox: "INBOX"}},
		ByMailbox: []search.BatchMailbox{{Name: "INBOX", Count: 12001}, {Name: "Archive", Count: 6203}}, Selection: sel, ExpiresAt: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}, f.batchErr
}
func (f *fakeTags) ApplyBulk(_ context.Context, _, id int64) (search.Batch, error) {
	f.applied = id
	return search.Batch{ID: id, State: "applied", Kind: "tag.add", Tag: "T", Matched: 18516, Changed: 18000, Drift: 312}, f.batchErr
}
func (f *fakeTags) UndoBulk(_ context.Context, _, id int64) (search.Batch, error) {
	f.undone = id
	return search.Batch{ID: id, State: "undone", Kind: "tag.add", Tag: "T"}, f.batchErr
}
func (f *fakeTags) GetBatch(_ context.Context, _, id int64) (search.Batch, error) {
	return search.Batch{ID: id, State: "staged", Kind: "tag.add", Tag: "T"}, f.batchErr
}
func (f *fakeTags) ListBatches(context.Context, int64, int) ([]search.Batch, error) {
	return []search.Batch{{ID: 5, State: "applied", Kind: "tag.add", Tag: "T"}}, f.batchErr
}

func tagServe(t *testing.T, f *fakeTags, signedIn bool, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerTags(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	mux.ServeHTTP(w, req)
	return w
}

func TestTagEndpointsNeedASession(t *testing.T) {
	for _, c := range [][3]string{
		{"GET", "/tags", ""}, {"POST", "/tags", `{"name":"x"}`}, {"PATCH", "/tags/1", `{"name":"y"}`}, {"DELETE", "/tags/1", ""},
		{"POST", "/bulk", `{"selection":{"query":"a"},"action":{"kind":"tag.add","tag":"x"}}`}, {"POST", "/bulk/5/apply", ""}, {"POST", "/bulk/5/undo", ""},
		{"GET", "/bulk", ""}, {"GET", "/bulk/5", ""},
	} {
		if w := tagServe(t, &fakeTags{}, false, c[0], c[1], c[2]); w.Code != 401 {
			t.Errorf("%s %s without a session: %d", c[0], c[1], w.Code)
		}
	}
}

func TestTagsAreListedMadeRenamedAndDeleted(t *testing.T) {
	f := &fakeTags{}
	w := tagServe(t, f, true, "GET", "/tags", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"2026 Taxes"`) || !strings.Contains(w.Body.String(), `"count":12`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tagServe(t, f, true, "POST", "/tags", `{"name":"Legal","color":"#aa0000"}`); w.Code != 201 || !strings.Contains(w.Body.String(), `"name":"Legal"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tagServe(t, f, true, "PATCH", "/tags/2", `{"name":"Legal affairs"}`); w.Code != 200 || !strings.Contains(w.Body.String(), "Legal affairs") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tagServe(t, f, true, "DELETE", "/tags/2", ""); w.Code != 204 || f.deleted != 2 {
		t.Fatalf("%d", w.Code)
	}
	for err, want := range map[error]int{search.ErrTagExists: 409, search.ErrTagName: 400, search.ErrTagNotFound: 404} {
		if w := tagServe(t, &fakeTags{err: err}, true, "POST", "/tags", `{"name":"x"}`); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
	if w := tagServe(t, f, true, "POST", "/tags", `{"name":""}`); w.Code != 422 {
		t.Errorf("an empty name is refused before it reaches the service: %d", w.Code)
	}
}

func TestBulkIsStagedAppliedAndUndone(t *testing.T) {
	f := &fakeTags{}
	w := tagServe(t, f, true, "POST", "/bulk", `{"selection":{"query":"from:acme","exclude_ids":[3]},"action":{"kind":"tag.add","tag":"2026 Taxes"}}`)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f.staged.Query != "from:acme" || len(f.staged.ExcludeIDs) != 1 || f.action.Kind != "tag.add" || f.action.Tag != "2026 Taxes" {
		t.Fatalf("what the service got: %+v %+v", f.staged, f.action)
	}
	for _, want := range []string{`"matched":18204`, `"would_change":18000`, `"state":"staged"`, `"by_folder":[{"name":"INBOX","count":12001},{"name":"Archive","count":6203}]`, `"subject":"Invoice"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	if w := tagServe(t, f, true, "POST", "/bulk/5/apply", ""); w.Code != 200 || f.applied != 5 || !strings.Contains(w.Body.String(), `"drift":312`) || !strings.Contains(w.Body.String(), `"changed":18000`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tagServe(t, f, true, "POST", "/bulk/5/undo", ""); w.Code != 200 || f.undone != 5 || !strings.Contains(w.Body.String(), `"state":"undone"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tagServe(t, f, true, "GET", "/bulk", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"batches":[`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// What can go wrong says so in the right words and status.
	for err, want := range map[error]int{search.ErrBatchState: 409, search.ErrBatchExpired: 410, search.ErrBatchNotFound: 404, search.ErrSelection: 400, search.ErrBulkAction: 400, search.ErrTagNotFound: 404} {
		if w := tagServe(t, &fakeTags{batchErr: err}, true, "POST", "/bulk/5/apply", ""); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
	if w := tagServe(t, f, true, "POST", "/bulk", `{"selection":{"query":"x"},"action":{"kind":"mail.delete","tag":"x"}}`); w.Code != 422 {
		t.Errorf("an action that is not tagging is refused by the schema: %d", w.Code)
	}
}
