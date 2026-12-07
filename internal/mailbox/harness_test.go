package mailbox_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
)

// These tests run against the real dev Dovecot with the seeded mailboxes (task dev:up && task seed): the
// behaviour that matters, such as SORT, BODY.PEEK and what \Seen does, is Dovecot's and cannot be faked.

type devEnv struct {
	imapAddr, caFile string
	pw               map[string]string // DEV_IMAP_<USER>
}

func loadDevEnv(t testing.TB) devEnv {
	t.Helper()
	root, _ := os.Getwd()
	for i := 0; i < 5 && !fileExists(filepath.Join(root, "go.mod")); i++ {
		root = filepath.Dir(root)
	}
	f, err := os.Open(filepath.Join(root, "deploy/dev/.env"))
	if err != nil {
		t.Skip("deploy/dev/.env not found: run `task dev:up && task seed`")
	}
	defer f.Close()
	e := devEnv{imapAddr: "localhost:1993", caFile: filepath.Join(root, "deploy/dev/certs/tls.crt"), pw: map[string]string{}}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && strings.HasPrefix(k, "DEV_IMAP_") {
			e.pw[strings.ToLower(strings.TrimPrefix(k, "DEV_IMAP_"))] = v
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", e.imapAddr, 2*time.Second)
	if err != nil {
		t.Skipf("Dovecot is not reachable on %s: run `task dev:up`", e.imapAddr)
	}
	c.Close()
	seededOnce.Do(func() { seeded = bobIsSeeded(e) })
	if !seeded {
		t.Skip("the dev mailboxes are not seeded: run `task seed`")
	}
	return e
}

var (
	seededOnce sync.Once
	seeded     bool
)

// bobIsSeeded checks that the seeded mailboxes are there (bob has 300 messages, alice 10,000), which the tests rely on.
func bobIsSeeded(e devEnv) bool {
	s, err := imap.Dial(context.Background(), imap.Config{Addr: e.imapAddr, CAFile: e.caFile}, "bob@franking.test", e.pw["bob"])
	if err != nil {
		return false
	}
	defer s.Close()
	boxes, err := s.Mailboxes(context.Background())
	var n uint32
	for _, b := range boxes {
		if b.Selectable {
			n += b.Messages
		}
	}
	return err == nil && n == 300
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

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

type harness struct {
	t     *testing.T
	dev   devEnv
	pool  *pgxpool.Pool
	q     *db.Queries
	keys  *crypto.Keyring
	svc   *mailbox.Service
	clock *clock
	cfg   mailbox.Config
}

func newHarness(t *testing.T, mutate ...func(*mailbox.Config)) *harness {
	t.Helper()
	dev := loadDevEnv(t)
	base := os.Getenv("FRK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("FRK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("frk_mbx_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); admin.Close(ctx) })
	u, _ := url.Parse(base)
	u.Path = "/" + name
	if err := store.Migrate(ctx, u.String()); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	k, _ := crypto.NewKey()
	h := &harness{t: t, dev: dev, pool: pool, q: db.New(pool), keys: crypto.NewKeyring(k), clock: &clock{t: time.Now()}}
	h.cfg = mailbox.Config{
		IMAP: imap.Config{Addr: dev.imapAddr, CAFile: dev.caFile}, Now: h.clock.Now,
		Audit: func(ctx context.Context, e auth.AuditEvent) {
			if e.Result == "" {
				e.Result = "ok" // as auth.Service does
			}
			var details []byte
			if len(e.Details) > 0 {
				details = fmt.Append(nil, e.Details)
			}
			_, err := pool.Exec(context.Background(), `insert into audit_log (actor_user_id, actor_kind, action, result, details) values ($1,$2,$3,$4,$5::text::jsonb)`,
				e.Actor, e.Kind, e.Action, e.Result, jsonOrNull(details))
			if err != nil {
				t.Errorf("audit insert: %v", err)
			}
		},
	}
	for _, m := range mutate {
		m(&h.cfg)
	}
	h.cfg.UserDB = storetest.UserDBs(t, u.String(), pool, h.keys)
	h.svc = mailbox.New(pool, h.keys, h.cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(h.svc.Close) // open connections count against Dovecot's per-user limit
	return h
}

func jsonOrNull(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return `{"d":"` + strings.NewReplacer(`"`, `'`, `\`, `/`).Replace(string(b)) + `"}`
}

// user creates an app user with key material, as the first sign-in does.
func (h *harness) user(name string) int64 {
	h.t.Helper()
	ctx := context.Background()
	em := name + "@franking.test"
	u, err := h.q.UpsertUser(ctx, db.UpsertUserParams{OidcIssuer: "test", OidcSub: "sub-" + name, Email: &em, DisplayName: &name, Role: "user"})
	if err != nil {
		h.t.Fatal(err)
	}
	_, wrapped, err := h.keys.NewDEK(u.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.q.CreateUserSecret(ctx, db.CreateUserSecretParams{UserID: u.ID, WrappedDek: wrapped}); err != nil {
		h.t.Fatal(err)
	}
	return u.ID
}

// connected creates a user and connects the seeded mailbox of `who` ("bob" or "alice").
func (h *harness) connected(who string) int64 {
	h.t.Helper()
	id := h.user("user-" + who)
	if _, err := h.svc.Connect(context.Background(), id, who+"@franking.test", h.dev.pw[who]); err != nil {
		h.t.Fatalf("connect %s: %v", who, err)
	}
	return id
}

func (h *harness) count(q string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func decodeB64(s string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return string(b), err
}
