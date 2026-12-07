package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeIgnore struct {
	rules       []search.RuleInfo
	err         error
	ignored     []uint32
	restoredExc bool
	deleted     int64
}

func (f *fakeIgnore) ListRules(context.Context, int64) ([]search.RuleInfo, error) {
	return f.rules, f.err
}
func (f *fakeIgnore) PreviewRule(context.Context, int64, string) (search.RulePreview, error) {
	return search.RulePreview{Count: 2, Mailboxes: []string{"INBOX"}}, f.err
}
func (f *fakeIgnore) CreateRule(_ context.Context, _ int64, name, text string) (search.RuleInfo, error) {
	return search.RuleInfo{ID: 5, Name: name, Query: text, Active: true, Matches: 2}, f.err
}
func (f *fakeIgnore) DeleteRule(_ context.Context, _ int64, id int64) (search.RuleDeleted, error) {
	f.deleted = id
	return search.RuleDeleted{HiddenBefore: 3, HiddenAfter: 1}, f.err
}
func (f *fakeIgnore) IgnoreMessage(_ context.Context, _ int64, _ string, _, uid uint32) error {
	f.ignored = append(f.ignored, uid)
	return f.err
}
func (f *fakeIgnore) RestoreMessage(context.Context, int64, string, uint32, uint32) (bool, error) {
	return f.restoredExc, f.err
}

func ignoreServe(t *testing.T, f *fakeIgnore, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		next(ctx)
	})
	registerIgnore(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(w, req)
	return w
}

func TestTheRulesAndWhatTheyMatch(t *testing.T) {
	f := &fakeIgnore{rules: []search.RuleInfo{{ID: 1, Name: "Acme", Query: "from:acme", Active: true, Matches: 4}}}
	w := ignoreServe(t, f, http.MethodGet, "/ignore/rules", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"matches":4`) || !strings.Contains(w.Body.String(), `"query":"from:acme"`) {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	f.rules = nil
	if w := ignoreServe(t, f, http.MethodGet, "/ignore/rules", ""); !strings.Contains(w.Body.String(), `"rules":[]`) {
		t.Fatalf("no rules must be an empty list: %s", w.Body)
	}
}

func TestAPreviewChangesNothingAndCreatingReturns201(t *testing.T) {
	f := &fakeIgnore{}
	w := ignoreServe(t, f, http.MethodPost, "/ignore/rules/preview", `{"query":"from:acme"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"count":2`) || !strings.Contains(w.Body.String(), `"sample":[]`) {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	w = ignoreServe(t, f, http.MethodPost, "/ignore/rules", `{"name":"Acme","query":"from:acme"}`)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"name":"Acme"`) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := ignoreServe(t, f, http.MethodPost, "/ignore/rules/preview", `{"query":""}`); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("an empty rule: %d", w.Code)
	}
}

func TestDeletingReportsTheCountsBeforeAndAfter(t *testing.T) {
	f := &fakeIgnore{}
	w := ignoreServe(t, f, http.MethodDelete, "/ignore/rules/9", "")
	if w.Code != 200 || f.deleted != 9 || !strings.Contains(w.Body.String(), `"hidden_before":3`) || !strings.Contains(w.Body.String(), `"hidden_after":1`) {
		t.Fatalf("%d %d %s", w.Code, f.deleted, w.Body)
	}
	f.err = pgx.ErrNoRows
	if w := ignoreServe(t, f, http.MethodDelete, "/ignore/rules/9", ""); w.Code != http.StatusNotFound {
		t.Errorf("a rule that is not there: %d", w.Code)
	}
}

func TestIgnoringAndRestoringOneMessage(t *testing.T) {
	id := mailbox.EncodeID("INBOX", 7, 42)
	f := &fakeIgnore{}
	if w := ignoreServe(t, f, http.MethodPut, "/ignore/messages/"+id, ""); w.Code != http.StatusNoContent {
		t.Fatalf("ignore: %d %s", w.Code, w.Body)
	}
	if len(f.ignored) != 1 || f.ignored[0] != 42 {
		t.Fatalf("the ignore reached the service as %v", f.ignored)
	}
	f.restoredExc = true
	w := ignoreServe(t, f, http.MethodDelete, "/ignore/messages/"+id, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"exception":true`) {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	if w := ignoreServe(t, f, http.MethodPut, "/ignore/messages/not-an-id", ""); w.Code != http.StatusBadRequest {
		t.Errorf("a made-up id: %d", w.Code)
	}
	f.err = search.ErrNotInIndex
	if w := ignoreServe(t, f, http.MethodPut, "/ignore/messages/"+id, ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "not in the index") {
		t.Errorf("a message the index does not hold: %d %s", w.Code, w.Body)
	}
}

func TestARuleThatRefersToTheHiddenMessagesIsRefusedWithItsReason(t *testing.T) {
	f := &fakeIgnore{err: &query.Error{Msg: "a rule cannot use is:ignored or in:ignored: a rule is what hides mail"}}
	w := ignoreServe(t, f, http.MethodPost, "/ignore/rules", `{"query":"in:ignored"}`)
	var body struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != http.StatusBadRequest || !strings.Contains(body.Detail, "is what hides mail") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
