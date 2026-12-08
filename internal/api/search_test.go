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
	suggestions []search.Suggestion
	facets      search.Facets
	buckets     []search.Bucket
	hits        []search.Hit
	err         error
	gotUser     int64
	gotQuery    string
	gotLimit    int
	gotGroup    search.Group
	callCount   int
}

func (f *fakeSearch) SearchBy(_ context.Context, u int64, q string, limit int, group search.Group) ([]search.Hit, error) {
	f.callCount++
	f.gotUser, f.gotQuery, f.gotLimit, f.gotGroup = u, q, limit, group
	return f.hits, f.err
}

func (f *fakeSearch) Facets(_ context.Context, _ int64, _ string) (search.Facets, error) {
	return f.facets, f.err
}

func (f *fakeSearch) Suggest(_ context.Context, _ int64, field, prefix string, _ int) ([]search.Suggestion, error) {
	f.gotQuery = field + ":" + prefix
	return f.suggestions, f.err
}

func (f *fakeSearch) Histogram(_ context.Context, _ int64, _ string) ([]search.Bucket, error) {
	return f.buckets, f.err
}

// searchServe runs the search endpoints of the API with the given service, for the path and query in target.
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
	path := "/api/v1/search"
	if strings.HasPrefix(target, "/") {
		path, target, _ = strings.Cut(target, "?")
		path = "/api/v1" + path
	}
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?"+target, nil))
	return w
}

func TestSearchReturnsTheHitsOfTheSignedInUser(t *testing.T) {
	sent := time.Date(2025, 3, 20, 9, 0, 0, 0, time.UTC)
	f := &fakeSearch{hits: []search.Hit{{
		ID: 42, Subject: "Invoice 4471", FromName: "Acme", FromAddr: "billing@acme.test", SentAt: &sent,
		ReceivedAt: sent, Snippet: "Please pay 4471 by Friday.", HasAttachments: true, Mailbox: "INBOX", UID: 9, Rank: 0.5,
		SnippetParts: []search.Part{{Text: "Please pay "}, {Text: "4471", Match: true}, {Text: " by Friday."}},
	}}}
	w := searchServe(t, f, true, url.Values{"q": {"invoice 4471"}}.Encode())
	if w.Code != 200 || f.gotUser != 7 || f.gotQuery != "invoice 4471" || f.gotLimit != 50 {
		t.Fatalf("%d user %d query %q limit %d: %s", w.Code, f.gotUser, f.gotQuery, f.gotLimit, w.Body)
	}
	for _, want := range []string{
		`"id":42`, `"subject":"Invoice 4471"`, `"name":"Acme"`, `"address":"billing@acme.test"`,
		`"sent_at":"2025-03-20T09:00:00Z"`, `"snippet":"Please pay 4471 by Friday."`, `"has_attachments":true`,
		`"mailbox":"INBOX"`, `"uid":9`,
		`"snippet_parts":[{"text":"Please pay "},{"text":"4471","match":true},{"text":" by Friday."}]`,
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

func TestFacetsCountTheFoldersAndAttachments(t *testing.T) {
	f := &fakeSearch{facets: search.Facets{
		Total:             5,
		Mailboxes:         []search.MailboxCount{{Name: "INBOX", Count: 3}, {Name: "Archive", SpecialUse: "archive", Count: 2}},
		WithAttachments:   1,
		WithoutAttachment: 4,
	}}
	w := searchServe(t, f, true, "/search/facets?q=from:alice")
	if w.Code != 200 {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	for _, want := range []string{`"total":5`, `"name":"Archive"`, `"special_use":"archive"`, `"count":3`, `"with":1`, `"without":4`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	f.facets = search.Facets{}
	if w := searchServe(t, f, true, "/search/facets"); !strings.Contains(w.Body.String(), `"mailboxes":[]`) {
		t.Errorf("no folders must be an empty list: %s", w.Body)
	}
}

func TestHistogramIsTheMonthsOldestFirst(t *testing.T) {
	f := &fakeSearch{buckets: []search.Bucket{{Month: "2019-05", Count: 1}, {Month: "2025-03", Count: 3}}}
	w := searchServe(t, f, true, "/search/histogram?q=budget")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"buckets":[{"month":"2019-05","count":1},{"month":"2025-03","count":3}]`) {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	if w := searchServe(t, &fakeSearch{}, false, "/search/histogram"); w.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", w.Code)
	}
	if w := searchServe(t, &fakeSearch{buckets: []search.Bucket{}}, true, "/search/histogram"); !strings.Contains(w.Body.String(), `"buckets":[]`) {
		t.Errorf("no months must be an empty list: %s", w.Body)
	}
}

func TestSuggestionsComeWithTheirLabelsAndCounts(t *testing.T) {
	f := &fakeSearch{suggestions: []search.Suggestion{{Value: "alice@acme.test", Label: "Alice Smith <alice@acme.test>", Count: 12}}}
	w := searchServe(t, f, true, "/search/suggest?field=from&prefix=ali")
	if w.Code != 200 || f.gotQuery != "from:ali" {
		t.Fatalf("%d (asked %q): %s", w.Code, f.gotQuery, w.Body)
	}
	for _, want := range []string{`"value":"alice@acme.test"`, `"label":"Alice Smith <alice@acme.test>"`, `"count":12`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	f.suggestions = nil
	if w := searchServe(t, f, true, "/search/suggest?field=from&prefix=zzz"); !strings.Contains(w.Body.String(), `"suggestions":[]`) {
		t.Errorf("no suggestions must be an empty list: %s", w.Body)
	}
	if w := searchServe(t, f, true, "/search/suggest?field=subject&prefix=x"); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a field with nothing to suggest: %d", w.Code)
	}
	if w := searchServe(t, f, false, "/search/suggest?field=from&prefix=a"); w.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", w.Code)
	}
}

func TestSearchPassesTheGroupingOn(t *testing.T) {
	f := &fakeSearch{hits: []search.Hit{{ID: 1, Subject: "Re: plan", GroupCount: 4, Mailbox: "INBOX", UID: 1}}}
	w := searchServe(t, f, true, url.Values{"q": {"plan"}, "group": {"thread"}}.Encode())
	if w.Code != 200 || f.gotGroup != search.GroupThread || !strings.Contains(w.Body.String(), `"group_count":4`) {
		t.Fatalf("%d group %q: %s", w.Code, f.gotGroup, w.Body)
	}
	if w := searchServe(t, f, true, url.Values{"q": {"plan"}, "group": {"nonsense"}}.Encode()); w.Code != 422 {
		t.Fatalf("an unknown grouping must be refused: %d", w.Code)
	}
}
