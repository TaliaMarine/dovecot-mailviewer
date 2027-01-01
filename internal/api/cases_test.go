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

type fakeCases struct {
	err     error
	noted   [3]int64
	deleted int64
}

func (f *fakeCases) ListCases(context.Context, int64) ([]search.CaseInfo, error) {
	return []search.CaseInfo{{ID: 1, Name: "Landlord", Status: "open", Count: 4}}, f.err
}
func (f *fakeCases) GetCase(_ context.Context, _, id int64) (search.CaseInfo, error) {
	return search.CaseInfo{ID: id, Name: "Landlord", Status: "open"}, f.err
}
func (f *fakeCases) CreateCase(_ context.Context, _ int64, name, _ string) (search.CaseInfo, error) {
	return search.CaseInfo{ID: 2, Name: name, Status: "open"}, f.err
}
func (f *fakeCases) UpdateCase(_ context.Context, _, id int64, name, _, status *string) (search.CaseInfo, error) {
	k := search.CaseInfo{ID: id, Name: "Landlord", Status: "open"}
	if status != nil {
		k.Status = *status
	}
	return k, f.err
}
func (f *fakeCases) DeleteCase(_ context.Context, _, id int64) error { f.deleted = id; return f.err }
func (f *fakeCases) CaseTimeline(_ context.Context, _, id int64, gap int) (search.CaseTimeline, error) {
	t := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return search.CaseTimeline{Case: search.CaseInfo{ID: id, Name: "Landlord", Status: "open", Count: 3},
		Items:  []search.CaseItem{{ID: 9, Subject: "Notice", ReceivedAt: t, Source: "user"}, {ID: 10, Subject: "Gone", ReceivedAt: t.AddDate(0, 0, 40), Removed: true, Source: "rule"}},
		Gaps:   []search.CaseGap{{From: t, To: t.AddDate(0, 0, 40), Days: 40}},
		Hidden: 1}, f.err
}
func (f *fakeCases) SetCaseItemNote(_ context.Context, _, caseID, contentID int64, _ string) error {
	f.noted = [3]int64{caseID, contentID, 1}
	return f.err
}

func caseServe(t *testing.T, f *fakeCases, signedIn bool, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerCases(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	mux.ServeHTTP(w, req)
	return w
}

func TestCaseEndpointsNeedASession(t *testing.T) {
	for _, c := range [][3]string{
		{"GET", "/cases", ""}, {"POST", "/cases", `{"name":"x"}`}, {"GET", "/cases/1", ""}, {"PATCH", "/cases/1", `{"status":"closed"}`},
		{"DELETE", "/cases/1", ""}, {"GET", "/cases/1/timeline", ""}, {"PUT", "/cases/1/items/2/note", `{"note":"x"}`},
	} {
		if w := caseServe(t, &fakeCases{}, false, c[0], c[1], c[2]); w.Code != 401 {
			t.Errorf("%s %s without a session: %d", c[0], c[1], w.Code)
		}
	}
}

func TestCasesAreMadeClosedAndShownAsATimeline(t *testing.T) {
	f := &fakeCases{}
	if w := caseServe(t, f, true, "GET", "/cases", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Landlord"`) || !strings.Contains(w.Body.String(), `"count":4`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := caseServe(t, f, true, "POST", "/cases", `{"name":"New"}`); w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := caseServe(t, f, true, "PATCH", "/cases/1", `{"status":"closed"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"closed"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := caseServe(t, f, true, "PATCH", "/cases/1", `{"status":"archived"}`); w.Code != 422 {
		t.Fatalf("a status is open or closed: %d", w.Code)
	}
	w := caseServe(t, f, true, "GET", "/cases/1/timeline", "")
	for _, want := range []string{`"subject":"Notice"`, `"removed":true`, `"days":40`, `"hidden":1`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %d %s", want, w.Code, w.Body)
		}
	}
	if w := caseServe(t, f, true, "PUT", "/cases/1/items/9/note", `{"note":"sent on the 3rd"}`); w.Code != 204 || f.noted != [3]int64{1, 9, 1} {
		t.Fatalf("%d %v", w.Code, f.noted)
	}
	if w := caseServe(t, f, true, "DELETE", "/cases/1", ""); w.Code != 204 || f.deleted != 1 {
		t.Fatalf("%d", w.Code)
	}
	for err, want := range map[error]int{search.ErrCaseExists: 409, search.ErrCaseName: 400, search.ErrCaseNotFound: 404, search.ErrCaseItem: 404} {
		if w := caseServe(t, &fakeCases{err: err}, true, "POST", "/cases", `{"name":"x"}`); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
}
