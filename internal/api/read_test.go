package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeRead struct {
	err      error
	set      []bool
	lookedUp []string
	read     []string
}

func (f *fakeRead) SetRead(_ context.Context, _ int64, _ search.MessageRef, read bool) error {
	f.set = append(f.set, read)
	return f.err
}
func (f *fakeRead) ReadIDs(_ context.Context, _ int64, ids []string) ([]string, error) {
	f.lookedUp = ids
	return f.read, f.err
}

func readServe(t *testing.T, f *fakeRead, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		next(ctx)
	})
	registerRead(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(w, req)
	return w
}

func TestMarkingReadAndUnreadAnswersNoContent(t *testing.T) {
	id := mailbox.EncodeID("INBOX", 7, 42)
	f := &fakeRead{}
	if w := readServe(t, f, http.MethodPut, "/messages/"+id+"/read", ""); w.Code != http.StatusNoContent {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
	if w := readServe(t, f, http.MethodDelete, "/messages/"+id+"/read", ""); w.Code != http.StatusNoContent {
		t.Fatalf("unread: %d %s", w.Code, w.Body)
	}
	if len(f.set) != 2 || !f.set[0] || f.set[1] {
		t.Fatalf("the calls reached the service as %v", f.set)
	}
	if w := readServe(t, f, http.MethodPut, "/messages/not-an-id/read", ""); w.Code != http.StatusBadRequest {
		t.Errorf("a made-up id: %d", w.Code)
	}
	f.err = search.ErrNotInIndex
	if w := readServe(t, f, http.MethodPut, "/messages/"+id+"/read", ""); w.Code != http.StatusNotFound {
		t.Errorf("a message the index does not hold: %d", w.Code)
	}
}

func TestTheLookupAnswersWithTheReadIDs(t *testing.T) {
	f := &fakeRead{read: []string{"msg_a"}}
	w := readServe(t, f, http.MethodPost, "/read-state/lookup", `{"ids":["msg_a","msg_b"]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"read":["msg_a"]`) || len(f.lookedUp) != 2 {
		t.Fatalf("%d %s (asked %v)", w.Code, w.Body, f.lookedUp)
	}
	f.read = nil
	if w := readServe(t, f, http.MethodPost, "/read-state/lookup", `{"ids":[]}`); !strings.Contains(w.Body.String(), `"read":[]`) {
		t.Errorf("nothing read must be an empty list: %s", w.Body)
	}
}
