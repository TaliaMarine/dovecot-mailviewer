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

type fakeShelf struct {
	err    error
	gotP   search.ShelfParams
	gotSHA string
	user   int64
}

const sha1hex = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func (f *fakeShelf) Shelf(_ context.Context, u int64, p search.ShelfParams) (search.ShelfPage, error) {
	f.user, f.gotP = u, p
	return search.ShelfPage{Total: 2, Pending: 3, Next: "recent.5.ab", Items: []search.ShelfItem{
		{SHA256: sha1hex, Filename: "contract.pdf", Mime: "application/pdf", Kind: "pdf", Ext: "pdf", Size: 5000, Copies: 7, Threads: 4, FirstAt: may, LastAt: may,
			Latest: search.ShelfMessage{ID: 9, Index: 1, Filename: "contract.pdf", Subject: "Contract", FromAddr: "carol@other.test", ReceivedAt: may, Mailbox: "INBOX", UID: 3, UIDValidity: 11, ThreadID: 2}},
		{SHA256: strings.Repeat("b", 64), Filename: "logo.png", Names: []string{"logo2.png"}, Mime: "image/png", Kind: "image", Ext: "png", Size: 10, Copies: 1, Threads: 1, FirstAt: may, LastAt: may},
		{SHA256: strings.Repeat("c", 64), Filename: "icon.svg", Mime: "image/svg+xml", Kind: "image", Ext: "svg", Size: 10, Copies: 1, Threads: 1, FirstAt: may, LastAt: may},
	}, Facets: search.ShelfFacets{Kinds: []search.FacetValue{{Key: "pdf", Count: 1}}}}, f.err
}

func (f *fakeShelf) ShelfMessages(_ context.Context, u int64, sha string, _ int, _ string) ([]search.ShelfMessage, string, error) {
	f.user, f.gotSHA = u, sha
	return []search.ShelfMessage{{ID: 9, Index: 1, Filename: "contract.pdf", Subject: "Contract", ReceivedAt: may, Mailbox: "INBOX", UID: 3, UIDValidity: 11}}, "", f.err
}

func shelfServe(t *testing.T, f *fakeShelf, signedIn bool, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if signedIn {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		}
		next(ctx)
	})
	registerShelf(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1"+target, nil))
	return w
}

func TestShelfNeedsASession(t *testing.T) {
	f := &fakeShelf{}
	for _, target := range []string{"/attachments", "/attachments/" + sha1hex + "/messages"} {
		if w := shelfServe(t, f, false, target); w.Code != 401 {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
	if f.user != 0 {
		t.Error("the service was asked without a session")
	}
}

func TestShelfItemsCarryTheirCountsAndWhereToDownload(t *testing.T) {
	f := &fakeShelf{}
	w := shelfServe(t, f, true, "/attachments?q=ext:pdf&kind=pdf&ext=pdf&size=small&sender=carol@other.test&year=2025&name=contr&sort=copies&limit=10&cursor=c1")
	if w.Code != 200 || f.user != 7 {
		t.Fatalf("%d user %d: %s", w.Code, f.user, w.Body)
	}
	if p := f.gotP; p.Query != "ext:pdf" || p.Sort != "copies" || p.Limit != 10 || p.Cursor != "c1" ||
		p.Filter != (search.ShelfFilter{Kind: "pdf", Ext: "pdf", Size: "small", Sender: "carol@other.test", Year: 2025, Name: "contr"}) {
		t.Errorf("what the service got: %+v", p)
	}
	id := mailbox.EncodeID("INBOX", 11, 3)
	for _, want := range []string{`"sha256":"` + sha1hex + `"`, `"copies":7`, `"threads":4`, `"attachment_index":1`, `"message_id":"` + id + `"`, `"pending":3`, `"total":2`,
		`"next_cursor":"recent.5.ab"`, `"facets":{"kinds":[{"key":"pdf","count":1}]`, `"other_names":["logo2.png"]`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	// Only the four picture types that cannot run are marked previewable: a PDF is opened, an SVG is never drawn.
	body := w.Body.String()
	if strings.Count(body, `"previewable":true`) != 1 || strings.Count(body, `"previewable":false`) != 2 {
		t.Errorf("previewable: %s", body)
	}
	for _, bad := range []string{"?kind=movie", "?size=huge", "?sort=name", "?limit=0", "?limit=201", "?year=1"} {
		if w := shelfServe(t, &fakeShelf{}, true, "/attachments"+bad); w.Code != 422 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	for err, want := range map[error]int{search.ErrShelfCursor: 400, search.ErrShelfFilter: 400} {
		if w := shelfServe(t, &fakeShelf{err: err}, true, "/attachments"); w.Code != want {
			t.Errorf("%v: %d", err, w.Code)
		}
	}
}

func TestEveryMessageOfAFile(t *testing.T) {
	f := &fakeShelf{}
	w := shelfServe(t, f, true, "/attachments/"+strings.ToUpper(sha1hex)+"/messages")
	if w.Code != 200 || f.gotSHA != strings.ToUpper(sha1hex) || !strings.Contains(w.Body.String(), `"subject":"Contract"`) {
		t.Fatalf("%d %s (asked for %q)", w.Code, w.Body, f.gotSHA)
	}
	for _, bad := range []string{"/attachments/xyz/messages", "/attachments/" + sha1hex[:63] + "/messages"} {
		if w := shelfServe(t, f, true, bad); w.Code != 422 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := shelfServe(t, &fakeShelf{err: search.ErrShelfSHA}, true, "/attachments/"+sha1hex+"/messages"); w.Code != 400 {
		t.Errorf("a service that refuses the name: %d", w.Code)
	}
}
