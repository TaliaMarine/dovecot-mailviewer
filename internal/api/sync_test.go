package api

import (
	"context"
	"errors"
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
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/syncer"
)

type fakeSync struct {
	list      []syncer.MailboxStatus
	err       error
	refreshed []int64
	gotUser   int64
}

func (f *fakeSync) Status(_ context.Context, u int64) ([]syncer.MailboxStatus, error) {
	f.gotUser = u
	return f.list, f.err
}
func (f *fakeSync) Refresh(_ context.Context, u int64) error {
	f.refreshed = append(f.refreshed, u)
	return f.err
}

func syncServe(t *testing.T, f *fakeSync, signedIn bool, method string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if signedIn {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
		}
		next(ctx)
	})
	registerSync(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/sync", nil))
	return w
}

func TestSyncStatusSaysWhetherTheIndexIsStillBeingBuilt(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	f := &fakeSync{list: []syncer.MailboxStatus{
		{Name: "INBOX", State: "ready", Indexed: 100, OnServer: 100, LastSyncedAt: &now},
		{Name: "Archive", SpecialUse: "archive", State: "syncing", Indexed: 40, OnServer: 100, Pending: 60},
	}}
	w := syncServe(t, f, true, http.MethodGet)
	if w.Code != 200 || f.gotUser != 7 {
		t.Fatalf("%d user %d: %s", w.Code, f.gotUser, w.Body)
	}
	for _, want := range []string{`"indexing":true`, `"name":"Archive"`, `"pending":60`, `"special_use":"archive"`, `"last_synced_at":"2026-12-06T10:00:00Z"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body)
		}
	}
	// Once everything is ready the notice goes away.
	f.list = f.list[:1]
	if w := syncServe(t, f, true, http.MethodGet); !strings.Contains(w.Body.String(), `"indexing":false`) {
		t.Errorf("a finished index is still 'indexing': %s", w.Body)
	}
	// Messages whose text is still unread keep the index unfinished, even with every folder at rest.
	f.list = []syncer.MailboxStatus{{Name: "INBOX", State: "ready", Indexed: 100, OnServer: 100, TextPending: 12}}
	if w := syncServe(t, f, true, http.MethodGet); !strings.Contains(w.Body.String(), `"indexing":true`) || !strings.Contains(w.Body.String(), `"text_pending":12`) {
		t.Errorf("text still to read does not show: %s", w.Body)
	}
	// A folder the user left out of the index does not make it look unfinished.
	f.list = []syncer.MailboxStatus{{Name: "Junk", State: "new", Excluded: true}}
	if w := syncServe(t, f, true, http.MethodGet); !strings.Contains(w.Body.String(), `"indexing":false`) {
		t.Errorf("an excluded folder counts as unfinished: %s", w.Body)
	}
	// Nothing at all is an empty list, not null.
	f.list = nil
	if w := syncServe(t, f, true, http.MethodGet); !strings.Contains(w.Body.String(), `"mailboxes":[]`) {
		t.Errorf("%s", w.Body)
	}
}

func TestSyncStatusNeverCarriesErrorDetails(t *testing.T) {
	f := &fakeSync{list: []syncer.MailboxStatus{{Name: "INBOX", State: "error", Failing: true}}}
	w := syncServe(t, f, true, http.MethodGet)
	if !strings.Contains(w.Body.String(), `"failing":true`) || strings.Contains(w.Body.String(), "last_error") {
		t.Errorf("%s", w.Body)
	}
	f.err = errors.New("pq: connection to 10.0.0.5:5432 refused")
	if w := syncServe(t, f, true, http.MethodGet); w.Code != 500 || strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestRefreshQueuesAPassForTheSignedInUserOnly(t *testing.T) {
	f := &fakeSync{}
	if w := syncServe(t, f, true, http.MethodPost); w.Code != http.StatusAccepted || len(f.refreshed) != 1 || f.refreshed[0] != 7 {
		t.Errorf("%d %v", w.Code, f.refreshed)
	}
	f2 := &fakeSync{}
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		if w := syncServe(t, f2, false, m); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", m, w.Code)
		}
	}
	if len(f2.refreshed) != 0 || f2.gotUser != 0 {
		t.Error("the service was reached without a session")
	}
}
