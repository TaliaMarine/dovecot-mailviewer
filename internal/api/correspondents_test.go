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

type fakePeople struct {
	err     error
	gotUser int64
	gotP    search.CorrespondentParams
	vip     map[string]bool
}

var may = time.Date(2025, 5, 1, 9, 0, 0, 0, time.UTC)

func (f *fakePeople) Correspondents(_ context.Context, u int64, p search.CorrespondentParams) (search.CorrespondentPage, error) {
	f.gotUser, f.gotP = u, p
	return search.CorrespondentPage{Total: 2, Next: "abc", Items: []search.Correspondent{
		{Address: "carol@other.test", Name: "Carol Jones", Domain: "other.test", Received: 4, Sent: 2, FirstAt: may, LastAt: may, VIP: true},
	}}, f.err
}
func (f *fakePeople) Organisations(_ context.Context, u int64, p search.CorrespondentParams) (search.OrganisationPage, error) {
	f.gotUser, f.gotP = u, p
	return search.OrganisationPage{Total: 1, Items: []search.Organisation{{Domain: "other.test", People: 3, Received: 9, Sent: 4, VIPs: 1, FirstAt: may, LastAt: may}}}, f.err
}
func (f *fakePeople) Correspondent(_ context.Context, u int64, a string) (search.CorrespondentCard, error) {
	f.gotUser = u
	secs := 86400.0
	return search.CorrespondentCard{Address: a, Domain: "other.test", Names: []search.NameCount{{Name: "Carol Jones", Count: 3}}, Received: 3, Sent: 1, FirstAt: may, LastAt: may, Threads: 2,
		Monthly: []search.MonthVolume{{Month: "2025-05", Received: 3, Sent: 1}}, SharedFiles: 1, SharedAttachments: 2, MyReplySecs: &secs}, f.err
}
func (f *fakePeople) SetVIP(_ context.Context, _ int64, a string, vip bool) error {
	if f.vip == nil {
		f.vip = map[string]bool{}
	}
	f.vip[a] = vip
	return f.err
}

func peopleServe(t *testing.T, f *fakePeople, signedIn bool, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if signedIn {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		}
		next(ctx)
	})
	registerCorrespondents(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1"+target, strings.NewReader("")))
	return w
}

func TestPeopleEndpointsNeedASession(t *testing.T) {
	for _, c := range [][2]string{{"GET", "/correspondents"}, {"GET", "/correspondents/a@b.test"}, {"PUT", "/correspondents/a@b.test/vip"},
		{"DELETE", "/correspondents/a@b.test/vip"}, {"GET", "/organisations"}} {
		if w := peopleServe(t, &fakePeople{}, false, c[0], c[1]); w.Code != 401 {
			t.Errorf("%s %s without a session: %d", c[0], c[1], w.Code)
		}
	}
}

func TestTheListOfPeopleIsScopedToTheSignedInUserAndLinksToSearch(t *testing.T) {
	f := &fakePeople{}
	w := peopleServe(t, f, true, "GET", "/correspondents?q=newer:1y&search=car&org=other.test&vip=true&sort=recent&limit=10&cursor=xyz")
	if w.Code != 200 || f.gotUser != 7 {
		t.Fatalf("%d user %d: %s", w.Code, f.gotUser, w.Body)
	}
	if p := f.gotP; p.Query != "newer:1y" || p.Search != "car" || p.Org != "other.test" || !p.VIP || p.Sort != "recent" || p.Limit != 10 || p.Cursor != "xyz" {
		t.Errorf("what the service got: %+v", p)
	}
	for _, want := range []string{`"address":"carol@other.test"`, `"name":"Carol Jones"`, `"received":4`, `"sent":2`, `"vip":true`, `"total":2`, `"next_cursor":"abc"`,
		`"from_search":"from:carol@other.test"`, `"to_search":"to:carol@other.test"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	if w := peopleServe(t, f, true, "GET", "/correspondents?sort=age"); w.Code != 422 {
		t.Errorf("an unknown order: %d", w.Code)
	}
	if w := peopleServe(t, &fakePeople{err: search.ErrCorrespondentCursor}, true, "GET", "/correspondents?cursor=bad"); w.Code != 400 {
		t.Errorf("a cursor that was not given: %d", w.Code)
	}
}

func TestAPersonCardAndTheVIPMark(t *testing.T) {
	f := &fakePeople{}
	w := peopleServe(t, f, true, "GET", "/correspondents/Carol@Other.test")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, want := range []string{`"names":[{"name":"Carol Jones","count":3}]`, `"aliases":[]`, `"monthly":[{"month":"2025-05","received":3,"sent":1}]`, `"shared_files":1`,
		`"my_reply_secs":86400`, `"threads":2`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	if strings.Contains(w.Body.String(), "their_reply_secs") {
		t.Errorf("a reply time nobody measured is not in the card: %s", w.Body)
	}
	if w := peopleServe(t, f, true, "PUT", "/correspondents/carol@other.test/vip"); w.Code != 204 || !f.vip["carol@other.test"] {
		t.Errorf("mark: %d %v", w.Code, f.vip)
	}
	if w := peopleServe(t, f, true, "DELETE", "/correspondents/carol@other.test/vip"); w.Code != 204 || f.vip["carol@other.test"] {
		t.Errorf("clear: %d %v", w.Code, f.vip)
	}
	for err, want := range map[error]int{search.ErrNoCorrespondent: 404, search.ErrAddress: 400} {
		if w := peopleServe(t, &fakePeople{err: err}, true, "GET", "/correspondents/x@y.test"); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
		if w := peopleServe(t, &fakePeople{err: err}, true, "PUT", "/correspondents/x@y.test/vip"); w.Code != want {
			t.Errorf("put, %v: %d, want %d", err, w.Code, want)
		}
	}
}

func TestOrganisationsAreListedWithTheirSearch(t *testing.T) {
	f := &fakePeople{}
	w := peopleServe(t, f, true, "GET", "/organisations?sort=name")
	if w.Code != 200 || f.gotP.Sort != "name" {
		t.Fatalf("%d %+v", w.Code, f.gotP)
	}
	for _, want := range []string{`"domain":"other.test"`, `"people":3`, `"vips":1`, `"from_search":"from:@other.test"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
}
