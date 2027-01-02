package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeFiles struct {
	err                  error
	user                 int64
	root, q              string
	path                 []string
	gotP                 search.FilesParams
	dirsCalled, filesHit bool
}

func (f *fakeFiles) Dirs(_ context.Context, u int64, root string, path []string, q string) ([]search.Dir, error) {
	f.user, f.root, f.path, f.q, f.dirsCalled = u, root, path, q, true
	return []search.Dir{
		{Name: "Acme", Path: []string{"Clients", "Acme"}, Files: 3, Messages: 2, HasChildren: true, Query: `tag:"Clients/Acme/*"`, QueryExact: true},
		{Name: "(no label)", Path: []string{"(no label)"}, Files: 1, Messages: 1, Pseudo: true, Query: "-has:tag", QueryExact: true},
		{Name: "dave@example.test", Title: "Dave", Path: []string{"example.test", "dave@example.test"}, Files: 2, Messages: 2, Query: "from:dave@example.test", QueryExact: true},
	}, f.err
}

func (f *fakeFiles) Files(_ context.Context, u int64, root string, path []string, p search.FilesParams) (search.FilesPage, error) {
	f.user, f.root, f.path, f.gotP, f.filesHit = u, root, path, p, true
	return search.FilesPage{Total: 2, Pending: 1, Next: "recent.5.ab", Items: []search.FileItem{
		{ShelfItem: search.ShelfItem{SHA256: sha1hex, Filename: "contract.pdf", Mime: "application/pdf", Kind: "pdf", Ext: "pdf", Size: 5000, Copies: 7, Threads: 4, FirstAt: may, LastAt: may,
			Latest: search.ShelfMessage{ID: 9, Index: 1, Filename: "contract.pdf", Subject: "Contract", FromAddr: "carol@other.test", ReceivedAt: may, Mailbox: "INBOX", UID: 3, UIDValidity: 11, ThreadID: 2}},
			Labels: []string{"Clients/Acme"}, Preview: "pdf",
			Paths: []search.FilePath{{Root: "label", Path: []string{"Clients", "Acme"}}, {Root: "folder", Path: []string{"INBOX"}}}},
		{ShelfItem: search.ShelfItem{SHA256: strings.Repeat("c", 64), Filename: "icon.svg", Mime: "image/svg+xml", Kind: "image", Ext: "svg", Size: 10, Copies: 1, Threads: 1, FirstAt: may, LastAt: may},
			Preview: "none"},
	}}, f.err
}

func filesServe(t *testing.T, f *fakeFiles, signedIn bool, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if signedIn {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		}
		next(ctx)
	})
	registerFiles(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1"+target, nil))
	return w
}

func TestFileBrowserNeedsASession(t *testing.T) {
	f := &fakeFiles{}
	for _, target := range []string{"/files/dirs?root=label", "/files?root=label"} {
		if w := filesServe(t, f, false, target); w.Code != 401 {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
	if f.user != 0 || f.dirsCalled || f.filesHit {
		t.Error("the service was asked without a session")
	}
}

func TestDirectoriesCarryTheirCountsAndTheirQuery(t *testing.T) {
	f := &fakeFiles{}
	// Each level of the path is a parameter of its own, so a name may hold a comma, a slash, a space or an accent.
	w := filesServe(t, f, true, "/files/dirs?root=label&path=Clients&path=Acme,%20Inc%2FEU&path=%C3%A9t%C3%A9&q=has:pdf+from:carol")
	if w.Code != 200 || f.user != 7 {
		t.Fatalf("%d user %d: %s", w.Code, f.user, w.Body)
	}
	if f.root != "label" || !slices.Equal(f.path, []string{"Clients", "Acme, Inc/EU", "été"}) || f.q != "has:pdf from:carol" {
		t.Errorf("what the service got: %q %q %q", f.root, f.path, f.q)
	}
	var got struct {
		Root string   `json:"root"`
		Path []string `json:"path"`
		Dirs []struct {
			Name        string   `json:"name"`
			Title       string   `json:"title"`
			Path        []string `json:"path"`
			Files       int      `json:"files"`
			Messages    int      `json:"messages"`
			HasChildren bool     `json:"has_children"`
			Pseudo      bool     `json:"pseudo"`
			Query       string   `json:"query"`
			QueryExact  bool     `json:"query_exact"`
		} `json:"dirs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Root != "label" || len(got.Path) != 3 || len(got.Dirs) != 3 {
		t.Fatalf("%+v", got)
	}
	acme, nl, dave := got.Dirs[0], got.Dirs[1], got.Dirs[2]
	if acme.Name != "Acme" || acme.Files != 3 || acme.Messages != 2 || !acme.HasChildren || acme.Query != `tag:"Clients/Acme/*"` || !acme.QueryExact || !slices.Equal(acme.Path, []string{"Clients", "Acme"}) {
		t.Errorf("Acme: %+v", acme)
	}
	if !nl.Pseudo || nl.Query != "-has:tag" || dave.Title != "Dave" {
		t.Errorf("%+v %+v", nl, dave)
	}
	// The root has an empty path that is written [] and not null.
	w = filesServe(t, f, true, "/files/dirs?root=person")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"path":[]`) || f.root != "person" || len(f.path) != 0 || f.q != "" {
		t.Errorf("the root: %d %s", w.Code, w.Body)
	}
	// What the service refuses is a 400 that says what to fix.
	for err, want := range map[error]int{search.ErrFileRoot: 400, search.ErrFilePath: 400, search.ErrFilesIgnored: 400, &query.Error{Msg: "bad"}: 400} {
		if w := filesServe(t, &fakeFiles{err: err}, true, "/files/dirs?root=nonsense"); w.Code != want || !strings.Contains(w.Header().Get("Content-Type"), "problem+json") {
			t.Errorf("%v: %d %s", err, w.Code, w.Header().Get("Content-Type"))
		}
	}
	if w := filesServe(t, &fakeFiles{}, true, "/files/dirs"); w.Code != 422 {
		t.Errorf("no root at all: %d", w.Code)
	}
	if w := filesServe(t, &fakeFiles{}, true, "/files/dirs?root=label&path=a&path=b&path=c&path=d&path=e&path=f&path=g&path=h&path=i&path=j&path=k&path=l&path=m"); w.Code != 422 {
		t.Errorf("a path that is too deep: %d", w.Code)
	}
}

func TestFilesCarryLabelsPreviewAndWhereToOpenThem(t *testing.T) {
	f := &fakeFiles{}
	w := filesServe(t, f, true, "/files?root=folder&path=Projects&path=Q4&recursive=true&q=ext:pdf&sort=copies&limit=10&cursor=c1")
	if w.Code != 200 || f.user != 7 {
		t.Fatalf("%d user %d: %s", w.Code, f.user, w.Body)
	}
	if f.root != "folder" || !slices.Equal(f.path, []string{"Projects", "Q4"}) ||
		f.gotP != (search.FilesParams{Query: "ext:pdf", Recursive: true, Sort: "copies", Limit: 10, Cursor: "c1"}) {
		t.Errorf("what the service got: %q %q %+v", f.root, f.path, f.gotP)
	}
	id := mailbox.EncodeID("INBOX", 11, 3)
	for _, want := range []string{`"sha256":"` + sha1hex + `"`, `"copies":7`, `"labels":["Clients/Acme"]`, `"preview":"pdf"`, `"preview":"none"`, `"labels":[]`,
		`"paths":[{"root":"label","path":["Clients","Acme"]},{"root":"folder","path":["INBOX"]}]`, `"message_id":"` + id + `"`, `"attachment_index":1`, `"other_names":[]`,
		`"pending":1`, `"total":2`, `"next_cursor":"recent.5.ab"`, `"recursive":true`, `"root":"folder"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	// The defaults.
	filesServe(t, f, true, "/files?root=label")
	if f.gotP != (search.FilesParams{Sort: "recent", Limit: 50}) {
		t.Errorf("defaults: %+v", f.gotP)
	}
	for _, bad := range []string{"?root=label&sort=name", "?root=label&limit=0", "?root=label&limit=201", "?sort=recent"} {
		if w := filesServe(t, &fakeFiles{}, true, "/files"+bad); w.Code != 422 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	for err, want := range map[error]int{search.ErrShelfCursor: 400, search.ErrShelfFilter: 400, search.ErrFileRoot: 400, search.ErrFilePath: 400, search.ErrFilesIgnored: 400} {
		if w := filesServe(t, &fakeFiles{err: err}, true, "/files?root=label"); w.Code != want {
			t.Errorf("%v: %d", err, w.Code)
		}
	}
}
