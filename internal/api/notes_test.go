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
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeNotes struct {
	err      error
	gotBox   string
	gotValid uint32
	gotUID   uint32
	text     string
	deleted  int64
}

func (f *fakeNotes) ContentIDOf(_ context.Context, _ int64, mb string, validity, uid uint32) (int64, error) {
	f.gotBox, f.gotValid, f.gotUID = mb, validity, uid
	return 42, f.err
}
func (f *fakeNotes) GetNote(context.Context, int64, int64) (search.NoteInfo, error) {
	return search.NoteInfo{Text: "call them", UpdatedAt: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}, f.err
}
func (f *fakeNotes) SetNote(_ context.Context, _, _ int64, text string) (search.NoteInfo, error) {
	f.text = text
	return search.NoteInfo{Text: text, UpdatedAt: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}, f.err
}
func (f *fakeNotes) DeleteNote(_ context.Context, _, id int64) error { f.deleted = id; return f.err }

func noteServe(t *testing.T, f *fakeNotes, signedIn bool, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerNotes(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	mux.ServeHTTP(w, req)
	return w
}

func TestNotesNeedASessionAndAGoodID(t *testing.T) {
	id := mailbox.EncodeID("Archive/2019", 77, 9)
	for _, c := range [][3]string{{"GET", "/messages/" + id + "/note", ""}, {"PUT", "/messages/" + id + "/note", `{"text":"x"}`}, {"DELETE", "/messages/" + id + "/note", ""}} {
		if w := noteServe(t, &fakeNotes{}, false, c[0], c[1], c[2]); w.Code != 401 {
			t.Errorf("%s without a session: %d", c[0], w.Code)
		}
	}
	if w := noteServe(t, &fakeNotes{}, true, "GET", "/messages/not-an-id/note", ""); w.Code < 400 || w.Code >= 500 {
		t.Errorf("an id that is not ours: %d", w.Code)
	}
}

func TestANoteIsWrittenReadAndDeletedThroughTheMessageID(t *testing.T) {
	f := &fakeNotes{}
	id := mailbox.EncodeID("Archive/2019", 77, 9)
	w := noteServe(t, f, true, "PUT", "/messages/"+id+"/note", `{"text":"call them on Monday"}`)
	if w.Code != 200 || f.text != "call them on Monday" || f.gotBox != "Archive/2019" || f.gotValid != 77 || f.gotUID != 9 {
		t.Fatalf("%d %s (%q %d %d)", w.Code, w.Body, f.gotBox, f.gotValid, f.gotUID)
	}
	if w := noteServe(t, f, true, "GET", "/messages/"+id+"/note", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"text":"call them"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := noteServe(t, f, true, "DELETE", "/messages/"+id+"/note", ""); w.Code != 204 || f.deleted != 42 {
		t.Fatalf("%d %d", w.Code, f.deleted)
	}
	if w := noteServe(t, f, true, "PUT", "/messages/"+id+"/note", `{"text":""}`); w.Code != 422 {
		t.Errorf("an empty note is refused by the schema: %d", w.Code)
	}
	for err, want := range map[error]int{search.ErrNoteNotFound: 404, search.ErrNotIndexed: 404, search.ErrNoteText: 400} {
		if w := noteServe(t, &fakeNotes{err: err}, true, "GET", "/messages/"+id+"/note", ""); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
}
