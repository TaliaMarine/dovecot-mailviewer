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
	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeLenses struct {
	lenses   []search.LensInfo
	err      error
	patched  [2]*string
	deleted  int64
	viewedID int64
}

func (f *fakeLenses) ListLenses(context.Context, int64) ([]search.LensInfo, error) {
	return f.lenses, f.err
}
func (f *fakeLenses) CreateLens(_ context.Context, _ int64, name, text string) (search.LensInfo, error) {
	return search.LensInfo{ID: 4, Name: name, Query: text, CreatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}, f.err
}
func (f *fakeLenses) UpdateLens(_ context.Context, _, id int64, name, text *string) (search.LensInfo, error) {
	f.patched = [2]*string{name, text}
	return search.LensInfo{ID: id, Name: "Renamed", Query: "from:acme"}, f.err
}
func (f *fakeLenses) DeleteLens(_ context.Context, _, id int64) error {
	f.deleted = id
	return f.err
}
func (f *fakeLenses) ViewLens(_ context.Context, _, id int64) (search.LensInfo, error) {
	f.viewedID = id
	return search.LensInfo{ID: id, Name: "Acme", Query: "from:acme", Count: 3}, f.err
}

func lensServe(t *testing.T, f *fakeLenses, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		next(ctx)
	})
	registerLenses(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(w, req)
	return w
}

func TestTheLensesWithTheirCountsAndWeeks(t *testing.T) {
	var weeks [search.SparkWeeks]int
	weeks[11] = 5
	f := &fakeLenses{lenses: []search.LensInfo{{ID: 1, Name: "Acme", Query: "from:acme", Count: 9, New: 2, Weeks: weeks}}}
	w := lensServe(t, f, http.MethodGet, "/lenses", "")
	for _, want := range []string{`"count":9`, `"new":2`, `"weeks":[0,0,0,0,0,0,0,0,0,0,0,5]`, `"query":"from:acme"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	f.lenses = nil
	if w := lensServe(t, f, http.MethodGet, "/lenses", ""); !strings.Contains(w.Body.String(), `"lenses":[]`) {
		t.Errorf("no lenses must be an empty list: %s", w.Body)
	}
}

func TestMakingChangingAndDeletingALens(t *testing.T) {
	f := &fakeLenses{}
	if w := lensServe(t, f, http.MethodPost, "/lenses", `{"name":"Acme","query":"from:acme"}`); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"name":"Acme"`) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := lensServe(t, f, http.MethodPatch, "/lenses/4", `{"query":"from:acme has:attachment"}`); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	if f.patched[0] != nil || f.patched[1] == nil || *f.patched[1] != "from:acme has:attachment" {
		t.Fatalf("a patch with only a query must leave the name alone: %v %v", f.patched[0], f.patched[1])
	}
	if w := lensServe(t, f, http.MethodDelete, "/lenses/4", ""); w.Code != http.StatusNoContent || f.deleted != 4 {
		t.Fatalf("delete: %d %d", w.Code, f.deleted)
	}
	if w := lensServe(t, f, http.MethodPost, "/lenses/4/viewed", ""); w.Code != 200 || f.viewedID != 4 {
		t.Fatalf("viewed: %d %d", w.Code, f.viewedID)
	}
}

func TestLensTemplatesAreTheOnesThatWork(t *testing.T) {
	w := lensServe(t, &fakeLenses{}, http.MethodGet, "/lenses/templates", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Attachments this month"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestLensRefusalsAreSaidInWords(t *testing.T) {
	cases := []struct {
		err  error
		code int
		text string
	}{
		{search.ErrLensExists, http.StatusConflict, "exists already"},
		{search.ErrLensName, http.StatusBadRequest, "name"},
		{search.ErrEmptyQuery, http.StatusBadRequest, "what the lens should show"},
		{pgx.ErrNoRows, http.StatusNotFound, "no such lens"},
		{&query.Error{Msg: "this lens refers back to itself: a → b → a"}, http.StatusBadRequest, "a → b → a"},
	}
	for _, c := range cases {
		w := lensServe(t, &fakeLenses{err: c.err}, http.MethodPost, "/lenses", `{"name":"x","query":"y"}`)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.text) {
			t.Errorf("%v: %d %s", c.err, w.Code, w.Body)
		}
	}
}
