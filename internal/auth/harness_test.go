package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	t     *testing.T
	idp   *fakeIDP
	pool  *pgxpool.Pool
	svc   *auth.Service
	srv   *httptest.Server
	base  string
	clock *clock
	logs  *strings.Builder
	keys  *crypto.Keyring
}

// newEnv starts the app against a fresh database and a fake IdP with three people:
// alice (mail-users), bob (mail-admins) and carol (no group).
func newEnv(t *testing.T) *env {
	t.Helper()
	baseURL := os.Getenv("FRK_TEST_DATABASE_URL")
	if baseURL == "" {
		t.Skip("FRK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	admin, err := pgx.Connect(ctx, baseURL)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("frk_auth_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		admin.Close(ctx)
	})
	u, _ := url.Parse(baseURL)
	u.Path = "/" + name
	if err := store.Migrate(ctx, u.String()); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	e := &env{t: t, pool: pool, clock: &clock{t: time.Now()}, logs: &strings.Builder{}}
	e.idp = newFakeIDP(t, "frk-test", "client-secret")
	e.idp.now = e.clock.Now
	e.idp.addPerson("sub-alice", "alice@franking.test", "Alice Example", "mail-users")
	e.idp.addPerson("sub-bob", "bob@franking.test", "Bob Example", "mail-admins")
	e.idp.addPerson("sub-carol", "carol@franking.test", "Carol Example")

	e.srv = httptest.NewUnstartedServer(nil)
	e.base = "http://" + e.srv.Listener.Addr().String()
	bu, _ := url.Parse(e.base)

	k, _ := crypto.NewKey()
	e.keys = crypto.NewKeyring(k)
	logger := slog.New(slog.NewTextHandler(&lockedWriter{w: e.logs}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.svc, err = auth.NewService(auth.Config{
		BaseURL: bu, IssuerURL: e.idp.issuer(), ClientID: "frk-test", ClientSecret: "client-secret",
		RoleClaim: "groups", AdminGroups: []string{"mail-admins"}, UserGroups: []string{"mail-users"},
		IdleTimeout: 8 * time.Hour, AbsoluteTimeout: 7 * 24 * time.Hour, GroupsRecheck: 15 * time.Minute,
	}, pool, e.keys, logger, auth.Options{Now: e.clock.Now})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	// The mailbox endpoints talk to the dev Dovecot. Constructing the service does not connect, so tests that do not
	// touch mail work without it.
	mailSvc := mailbox.New(pool, e.keys, mailbox.Config{
		IMAP:  imap.Config{Addr: "localhost:1993", CAFile: devCAFile()},
		Audit: e.svc.Audit,
	}, logger)
	t.Cleanup(mailSvc.Close)
	a := api.New(mux, api.Build{Version: "test"}, api.Options{Auth: e.svc, Mail: mailSvc, Log: logger})
	// A state-changing operation, so the CSRF check on the API middleware can be exercised.
	type echoOut struct {
		Body struct {
			OK bool `json:"ok"`
		}
	}
	huma.Register(a, huma.Operation{OperationID: "test-echo", Method: http.MethodPost, Path: "/echo"},
		func(context.Context, *struct{}) (*echoOut, error) { o := &echoOut{}; o.Body.OK = true; return o, nil })
	e.svc.Routes(mux, nil)
	e.srv.Config.Handler = mux
	e.srv.Start()
	t.Cleanup(e.srv.Close)
	return e
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// client returns an HTTP client with its own cookie jar that does not follow redirects, so each hop can be checked.
func (e *env) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 20 * time.Second}
}

func (e *env) do(c *http.Client, method, path string, hdr map[string]string, body io.Reader) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// signIn walks login -> IdP -> callback as `sub` and returns the final response (the redirect after callback).
func (e *env) signIn(c *http.Client, sub, returnTo string) *http.Response {
	e.t.Helper()
	e.idp.mu.Lock()
	e.idp.loginAs = sub
	e.idp.mu.Unlock()
	path := "/auth/login"
	if returnTo != "" {
		path += "?return=" + url.QueryEscape(returnTo)
	}
	r1 := e.do(c, "GET", path, nil, nil)
	if r1.StatusCode != http.StatusFound || !strings.HasPrefix(r1.Header.Get("Location"), e.idp.issuer()+"/authorize") {
		e.t.Fatalf("login did not redirect to the IdP: %d %s", r1.StatusCode, r1.Header.Get("Location"))
	}
	r2 := e.get(c, r1.Header.Get("Location")) // IdP authorize
	if r2.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(r2.Body)
		e.t.Fatalf("IdP authorize: %d %s", r2.StatusCode, body)
	}
	return e.get(c, r2.Header.Get("Location")) // the app's callback
}

func (e *env) get(c *http.Client, absolute string) *http.Response {
	e.t.Helper()
	resp, err := c.Get(absolute)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// me returns the response of GET /api/v1/me.
func (e *env) me(c *http.Client) *http.Response { return e.do(c, "GET", "/api/v1/me", nil, nil) }

type meBody struct {
	ID, Name, Email, Role string
	MailboxConnected      bool   `json:"mailbox_connected"`
	CSRFToken             string `json:"csrf_token"`
}

func (e *env) meJSON(c *http.Client) meBody {
	e.t.Helper()
	r := e.me(c)
	if r.StatusCode != 200 {
		e.t.Fatalf("GET /me = %d", r.StatusCode)
	}
	var m meBody
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) audits() []string {
	rows, err := e.pool.Query(context.Background(), "select action || ':' || result from audit_log order by id")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func hasAudit(audits []string, want string) bool {
	for _, a := range audits {
		if a == want {
			return true
		}
	}
	return false
}

func t0(t *testing.T) context.Context { return t.Context() }

// devCAFile and devPasswords locate the dev Dovecot's certificate and the generated mailbox passwords.
func repoRoot() string {
	d, _ := os.Getwd()
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		d = filepath.Dir(d)
	}
	return "."
}

func devCAFile() string { return filepath.Join(repoRoot(), "deploy/dev/certs/tls.crt") }

func devPasswords(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(), "deploy/dev/.env"))
	if err != nil {
		t.Skip("deploy/dev/.env not found: run `task dev:up && task seed`")
	}
	c, err := net.DialTimeout("tcp", "localhost:1993", 2*time.Second)
	if err != nil {
		t.Skip("Dovecot is not reachable: run `task dev:up`")
	}
	c.Close()
	out := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && strings.HasPrefix(k, "DEV_IMAP_") {
			out[strings.ToLower(strings.TrimPrefix(k, "DEV_IMAP_"))] = v
		}
	}
	return out
}
