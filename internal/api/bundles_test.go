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
	"github.com/TaliaMarine/dovecot-mailviewer/internal/bundles"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeBundles struct {
	err     error
	query   string
	sender  string
	bundle  bundles.Bundle
	cleared string
	gotUser int64
}

func (f *fakeBundles) ContentIDOf(_ context.Context, u int64, _ string, _, _ uint32) (int64, error) {
	f.gotUser = u
	return 42, f.err
}
func (f *fakeBundles) BundleCounts(_ context.Context, _ int64, q string) (search.BundleSummary, error) {
	f.query = q
	s := search.BundleSummary{Pending: 3}
	for i, in := range bundles.All {
		s.Counts = append(s.Counts, search.BundleCount{Bundle: in.Bundle, Count: i * 10})
	}
	return s, f.err
}
func (f *fakeBundles) BundleOf(context.Context, int64, int64) (search.BundleInfo, error) {
	return search.BundleInfo{Bundle: bundles.Receipts, Confidence: 0.93, Why: []string{"“invoice” in the subject"}, Source: "rules", Sender: "billing@acme.example",
		ScoredAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}, f.err
}
func (f *fakeBundles) ListBundleOverrides(context.Context, int64) ([]search.Override, error) {
	return []search.Override{{Sender: "a@b.example", Bundle: bundles.Human, CreatedAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}}, f.err
}
func (f *fakeBundles) SetBundleOverride(_ context.Context, _ int64, sender string, b bundles.Bundle) (search.OverrideResult, error) {
	f.sender, f.bundle = sender, b
	return search.OverrideResult{Sender: sender, Bundle: b, Matched: 5, Changed: 4}, f.err
}
func (f *fakeBundles) ClearBundleOverride(_ context.Context, _ int64, sender string) (search.OverrideResult, error) {
	f.cleared = sender
	return search.OverrideResult{Sender: sender, Bundle: bundles.Newsletters, Matched: 5, Changed: 5}, f.err
}

func bundleServe(t *testing.T, f *fakeBundles, signedIn bool, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerBundles(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	mux.ServeHTTP(w, req)
	return w
}

func TestBundleEndpointsNeedASession(t *testing.T) {
	id := mailbox.EncodeID("INBOX", 77, 9)
	for _, c := range [][3]string{{"GET", "/bundles", ""}, {"GET", "/bundles/overrides", ""}, {"GET", "/messages/" + id + "/bundle", ""},
		{"PUT", "/bundles/overrides/a@b.example", `{"bundle":"human"}`}, {"DELETE", "/bundles/overrides/a@b.example", ""}} {
		if w := bundleServe(t, &fakeBundles{}, false, c[0], c[1], c[2]); w.Code != 401 {
			t.Errorf("%s %s without a session: %d", c[0], c[1], w.Code)
		}
	}
}

func TestTheBundleListHasEveryBundleWithItsCount(t *testing.T) {
	f := &fakeBundles{}
	w := bundleServe(t, f, true, "GET", "/bundles?q=from%3Aacme", "")
	if w.Code != 200 || f.query != "from:acme" {
		t.Fatalf("%d %s (%q)", w.Code, w.Body, f.query)
	}
	body := w.Body.String()
	for _, want := range []string{`"name":"human"`, `"name":"receipts"`, `"label":"Receipts and invoices"`, `"count":20`, `"pending":3`, `"name":"personal"`, `"automatic":false`} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks %s: %s", want, body)
		}
	}
	// A query that cannot be planned is the person's mistake, with its place.
	if w := bundleServe(t, &fakeBundles{err: &query.Error{Msg: "bundle: write one of human"}}, true, "GET", "/bundles?q=bundle%3Aspam", ""); w.Code != 400 {
		t.Errorf("%d", w.Code)
	}
}

func TestTheBundleOfAMessageSaysWhy(t *testing.T) {
	id := mailbox.EncodeID("INBOX", 77, 9)
	f := &fakeBundles{}
	w := bundleServe(t, f, true, "GET", "/messages/"+id+"/bundle", "")
	if w.Code != 200 || f.gotUser != 7 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, want := range []string{`"bundle":"receipts"`, `"label":"Receipts and invoices"`, `"confidence":0.93`, `invoice`, `"source":"rules"`, `"overridden":false`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("lacks %s: %s", want, w.Body)
		}
	}
	for err, want := range map[error]int{search.ErrNotScored: 404, search.ErrNotIndexed: 404} {
		if w := bundleServe(t, &fakeBundles{err: err}, true, "GET", "/messages/"+id+"/bundle", ""); w.Code != want {
			t.Errorf("%v: %d", err, w.Code)
		}
	}
	if w := bundleServe(t, &fakeBundles{}, true, "GET", "/messages/not-an-id/bundle", ""); w.Code < 400 || w.Code >= 500 {
		t.Errorf("%d", w.Code)
	}
}

func TestACorrectionIsSetAndClearedAndSaysHowManyChanged(t *testing.T) {
	f := &fakeBundles{}
	w := bundleServe(t, f, true, "PUT", "/bundles/overrides/writer@letters.example", `{"bundle":"human"}`)
	if w.Code != 200 || f.sender != "writer@letters.example" || f.bundle != bundles.Human || !strings.Contains(w.Body.String(), `"changed":4`) || !strings.Contains(w.Body.String(), `"matched":5`) {
		t.Fatalf("%d %s (%q %q)", w.Code, w.Body, f.sender, f.bundle)
	}
	// The name as the sidebar writes it is understood, and what is not a bundle is refused by the schema.
	if w := bundleServe(t, f, true, "PUT", "/bundles/overrides/x@y.example", `{"bundle":"spam"}`); w.Code != 422 {
		t.Errorf("%d", w.Code)
	}
	w = bundleServe(t, f, true, "DELETE", "/bundles/overrides/writer@letters.example", "")
	if w.Code != 200 || f.cleared != "writer@letters.example" || !strings.Contains(w.Body.String(), `"changed":5`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := bundleServe(t, f, true, "GET", "/bundles/overrides", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"sender":"a@b.example"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for err, want := range map[error]int{search.ErrBundleOverrideNotFound: 404, search.ErrBundleSender: 400, search.ErrBundleName: 400} {
		if w := bundleServe(t, &fakeBundles{err: err}, true, "DELETE", "/bundles/overrides/a@b.example", ""); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
}
