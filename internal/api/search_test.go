package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeSearch struct {
	hits      []search.Hit
	err       error
	gotUser   int64
	gotQuery  string
	gotLimit  int
	callCount int
}

func (f *fakeSearch) Search(_ context.Context, u int64, q string, limit int) ([]search.Hit, error) {
	f.callCount++
	f.gotUser, f.gotQuery, f.gotLimit = u, q, limit
	return f.hits, f.err
}

func searchServe(t *testing.T, f *fakeSearch, signedIn bool, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if signedIn {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		}
		next(ctx)
	})
	registerSearch(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/search?"+target, nil))
	return w
}

func TestSearchReturnsTheHitsOfTheSignedInUser(t *testing.T) {
	sent := time.Date(2025, 3, 20, 9, 0, 0, 0, time.UTC)
	f := &fakeSearch{hits: []search.Hit{{
		ID: 42, Subject: "Invoice 4471", FromName: "Acme", FromAddr: "billing@acme.test", SentAt: &sent,
		ReceivedAt: sent, Snippet: "Please pay 4471 by Friday.", HasAttachments: true, Mailbox: "INBOX", UID: 9, Rank: 0.5,
	}}}
	w := searchServe(t, f, true, url.Values{"q": {"invoice 4471"}}.Encode())
	if w.Code != 200 || f.gotUser != 7 || f.gotQuery != "invoice 4471" || f.gotLimit != 50 {
		t.Fatalf("%d user %d query %q limit %d: %s", w.Code, f.gotUser, f.gotQuery, f.gotLimit, w.Body)
	}
	for _, want := range []string{
		`"id":42`, `"subject":"Invoice 4471"`, `"name":"Acme"`, `"address":"billing@acme.test"`,
		`"sent_at":"2025-03-20T09:00:00Z"`, `"snippet":"Please pay 4471 by Friday."`, `"has_attachments":true`,
		`"mailbox":"INBOX"`, `"uid":9`,
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
}

func TestSearchWithNoHitsIsAnEmptyListNotNull(t *testing.T) {
	f := &fakeSearch{}
	w := searchServe(t, f, true, url.Values{"q": {"nothing"}}.Encode())
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hits":[]`) {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
}

func TestSearchNeedsASignIn(t *testing.T) {
	f := &fakeSearch{}
	w := searchServe(t, f, false, url.Values{"q": {"x"}}.Encode())
	if w.Code != http.StatusUnauthorized || f.callCount != 0 {
		t.Fatalf("%d, searched %d times", w.Code, f.callCount)
	}
}

func TestSearchRefusesAnEmptyQuery(t *testing.T) {
	f := &fakeSearch{err: search.ErrEmptyQuery}
	w := searchServe(t, f, true, url.Values{"q": {"   "}}.Encode())
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Type something to search for.") {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
}

func TestSearchRefusesQueriesAndLimitsOutOfRange(t *testing.T) {
	f := &fakeSearch{}
	if w := searchServe(t, f, true, url.Values{"q": {strings.Repeat("a", 501)}}.Encode()); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a 501-byte query: %d", w.Code)
	}
	if w := searchServe(t, f, true, url.Values{"q": {"a"}, "limit": {"201"}}.Encode()); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("limit 201: %d", w.Code)
	}
	if w := searchServe(t, f, true, url.Values{}.Encode()); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("no query: %d", w.Code)
	}
	if f.callCount != 0 {
		t.Errorf("the search ran for a request that should have been refused")
	}
}
