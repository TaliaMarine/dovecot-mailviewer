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
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
)

type fakeTokens struct {
	err     error
	created tokens.CreateParams
	revoked int64
}

func (f *fakeTokens) Config() tokens.Config { return tokens.Config{MaxLifetime: 90 * 24 * time.Hour} }
func (f *fakeTokens) Create(_ context.Context, _ int64, p tokens.CreateParams) (tokens.Token, string, error) {
	f.created = p
	return tokens.Token{ID: 3, Name: p.Name, Prefix: "frk_pat_ab12", Scopes: p.Scopes, Restrictions: p.Restrictions}, "frk_pat_SECRET", f.err
}
func (f *fakeTokens) List(context.Context, int64) ([]tokens.Token, error) {
	return []tokens.Token{{ID: 3, Name: "Claude", Prefix: "frk_pat_ab12", Scopes: []string{"mail:search"}, Restrictions: tokens.Restrictions{Lenses: []string{"VIP"}}}}, f.err
}
func (f *fakeTokens) Get(_ context.Context, _, id int64) (tokens.Token, error) {
	return tokens.Token{ID: id, Prefix: "frk_pat_ab12"}, f.err
}
func (f *fakeTokens) Update(_ context.Context, _, id int64, name *string, scopes []string, _ *tokens.Restrictions) (tokens.Token, error) {
	return tokens.Token{ID: id, Name: "renamed", Scopes: scopes}, f.err
}
func (f *fakeTokens) Rotate(_ context.Context, _, id int64) (tokens.Token, string, error) {
	return tokens.Token{ID: id, Prefix: "frk_pat_cd34"}, "frk_pat_NEWSECRET", f.err
}
func (f *fakeTokens) Revoke(_ context.Context, _, id int64) error   { f.revoked = id; return f.err }
func (f *fakeTokens) RevokeAll(context.Context, int64) (int, error) { return 2, f.err }
func (f *fakeTokens) ActivityOf(context.Context, int64, int64, int) ([]tokens.Activity, error) {
	n := 4
	return []tokens.Activity{{Tool: "search_messages", Summary: `{"query":"x"}`, Results: &n, LatencyMS: 12, OK: true}}, f.err
}

func tokenServe(t *testing.T, f *fakeTokens, signedIn bool, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerTokens(a, f, nil, "https://mcp.internal/mcp", slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	mux.ServeHTTP(w, req)
	return w
}

func TestTokenEndpointsNeedASession(t *testing.T) {
	for _, c := range [][3]string{
		{"GET", "/tokens", ""}, {"POST", "/tokens", `{"name":"x","scopes":["mail:search"],"expires_in_days":7}`}, {"PATCH", "/tokens/1", `{"name":"y"}`},
		{"POST", "/tokens/1/rotate", ""}, {"DELETE", "/tokens/1", ""}, {"POST", "/tokens/revoke-all", ""}, {"GET", "/tokens/1/activity", ""},
	} {
		if w := tokenServe(t, &fakeTokens{}, false, c[0], c[1], c[2]); w.Code != 401 {
			t.Errorf("%s %s without a session: %d", c[0], c[1], w.Code)
		}
	}
}

func TestTokensAreListedMadeRotatedAndRevokedAndTheSecretComesOnlyFromMakingAndRotating(t *testing.T) {
	f := &fakeTokens{}
	w := tokenServe(t, f, true, "GET", "/tokens", "")
	for _, want := range []string{`"name":"Claude"`, `"restriction_query":"lens:\"VIP\""`, `"url":"https://mcp.internal/mcp"`, `"max_lifetime_days":90`, `"name":"organize:write"`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %d %s", want, w.Code, w.Body)
		}
	}
	if strings.Contains(w.Body.String(), "SECRET") || strings.Contains(w.Body.String(), `"secret"`) {
		t.Error("the list never holds a secret")
	}
	w = tokenServe(t, f, true, "POST", "/tokens", `{"name":"Claude","scopes":["mail:search","mail:read"],"restrictions":{"lenses":["VIP"],"not_before":"2024-01-01"},"expires_in_days":30}`)
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"secret":"frk_pat_SECRET"`) || f.created.ExpiresIn != 30*24*time.Hour || f.created.Restrictions.NotBefore != "2024-01-01" {
		t.Fatalf("%d %s %+v", w.Code, w.Body, f.created)
	}
	if w := tokenServe(t, f, true, "POST", "/tokens", `{"name":"x","scopes":[],"expires_in_days":7}`); w.Code != 422 {
		t.Errorf("a token needs a scope: %d", w.Code)
	}
	if w := tokenServe(t, f, true, "POST", "/tokens", `{"name":"x","scopes":["mail:search"],"restrictions":{"not_before":"last year"},"expires_in_days":7}`); w.Code != 422 {
		t.Errorf("a date floor is a date: %d", w.Code)
	}
	if w := tokenServe(t, f, true, "POST", "/tokens/3/rotate", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "NEWSECRET") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tokenServe(t, f, true, "DELETE", "/tokens/3", ""); w.Code != 204 || f.revoked != 3 {
		t.Fatalf("%d", w.Code)
	}
	if w := tokenServe(t, f, true, "POST", "/tokens/revoke-all", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"revoked":2`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := tokenServe(t, f, true, "GET", "/tokens/3/activity", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"tool":"search_messages"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for err, want := range map[error]int{tokens.ErrNotFound: 404, tokens.ErrScopeGrow: 400, tokens.ErrExpiry: 400, tokens.ErrDisabled: 403, tokens.ErrTooMany: 409, tokens.ErrName: 400} {
		if w := tokenServe(t, &fakeTokens{err: err}, true, "POST", "/tokens", `{"name":"x","scopes":["mail:search"],"expires_in_days":7}`); w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
	}
}
