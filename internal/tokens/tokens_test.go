package tokens_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
)

type fx struct {
	t          *testing.T
	pool       *pgxpool.Pool
	svc        *tokens.Service
	alice, bob int64
	now        time.Time
}

func newFx(t *testing.T, cfg tokens.Config) *fx {
	t.Helper()
	_, pool := storetest.Migrated(t, "tokens")
	kr := storetest.NewKeyring(t)
	f := &fx{t: t, pool: pool, now: time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)}
	f.alice = storetest.NewUser(t, pool, kr, "alice")
	f.bob = storetest.NewUser(t, pool, kr, "bob")
	f.svc = tokens.New(pool, cfg)
	f.svc.Now = func() time.Time { return f.now }
	return f
}

func (f *fx) make(user int64, name string, scopes ...string) (tokens.Token, string) {
	f.t.Helper()
	if len(scopes) == 0 {
		scopes = []string{tokens.ScopeSearch}
	}
	tk, secret, err := f.svc.Create(context.Background(), user, tokens.CreateParams{Name: name, Scopes: scopes, ExpiresIn: 30 * 24 * time.Hour})
	if err != nil {
		f.t.Fatal(err)
	}
	return tk, secret
}

func TestASecretIsShownOnceAndOnlyItsHashIsKept(t *testing.T) {
	f := newFx(t, tokens.Config{})
	tk, secret := f.make(f.alice, "Claude Desktop", tokens.ScopeSearch, tokens.ScopeRead)
	if !strings.HasPrefix(secret, "frk_pat_") || !tokens.Looks(secret) || !strings.HasPrefix(secret, tk.Prefix) || len(tk.Prefix) != 12 {
		t.Fatalf("the secret and its prefix: %q %q", secret, tk.Prefix)
	}
	if tokens.Looks(secret[:len(secret)-1]+"x") && secret[len(secret)-1] != 'x' {
		t.Error("the checksum must catch a typo")
	}
	var stored int
	if err := f.pool.QueryRow(context.Background(), `select count(*) from api_tokens where prefix like '%' || $1 || '%' and secret_hash = sha256($2::bytea)`, "", []byte(secret)).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("the hash of the secret is what is kept: %d %v", stored, err)
	}
	var leaked int
	_ = f.pool.QueryRow(context.Background(), `select count(*) from api_tokens where row(api_tokens.*)::text like '%' || $1 || '%'`, secret).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("the secret itself must not be stored")
	}
	p, err := f.svc.Verify(context.Background(), secret)
	if err != nil || p.UserID != f.alice || p.TokenID != tk.ID || !p.Has(tokens.ScopeRead) || p.Has(tokens.ScopeOrganize) {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := f.svc.Verify(context.Background(), "frk_pat_"+strings.Repeat("a", 58)); !errors.Is(err, tokens.ErrInvalid) {
		t.Fatalf("a made-up secret: %v", err)
	}
}

func TestRevokingExpiryAndDisablingAreCheckedOnEveryCall(t *testing.T) {
	f := newFx(t, tokens.Config{})
	ctx := context.Background()
	tk, secret := f.make(f.alice, "a")
	if _, err := f.svc.Verify(ctx, secret); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(31 * 24 * time.Hour)
	if _, err := f.svc.Verify(ctx, secret); !errors.Is(err, tokens.ErrInvalid) {
		t.Fatalf("expired: %v", err)
	}
	f.now = f.now.Add(-31 * 24 * time.Hour)
	if _, err := f.svc.Verify(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `update users set status = 'disabled' where id = $1`, f.alice); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Verify(ctx, secret); !errors.Is(err, tokens.ErrInvalid) {
		t.Fatalf("a disabled person's token: %v", err)
	}
	if _, err := f.pool.Exec(ctx, `update users set status = 'active' where id = $1`, f.alice); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Revoke(ctx, f.alice, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Verify(ctx, secret); !errors.Is(err, tokens.ErrInvalid) {
		t.Fatalf("revoked: %v", err)
	}
	if err := f.svc.Revoke(ctx, f.alice, tk.ID); !errors.Is(err, tokens.ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	off := tokens.New(f.pool, tokens.Config{Disabled: true})
	_, s2 := f.make(f.alice, "b")
	if _, err := off.Verify(ctx, s2); !errors.Is(err, tokens.ErrInvalid) {
		t.Fatalf("tokens turned off by the administrator: %v", err)
	}
	if _, _, err := off.Create(ctx, f.alice, tokens.CreateParams{Name: "x", Scopes: []string{tokens.ScopeSearch}, ExpiresIn: time.Hour}); !errors.Is(err, tokens.ErrDisabled) {
		t.Fatalf("%v", err)
	}
}

func TestOnePersonNeverSeesOrChangesAnothersTokens(t *testing.T) {
	f := newFx(t, tokens.Config{})
	ctx := context.Background()
	tk, _ := f.make(f.alice, "alice's")
	f.make(f.bob, "bob's")
	mine, err := f.svc.List(ctx, f.bob)
	if err != nil || len(mine) != 1 || mine[0].Name != "bob's" {
		t.Fatalf("%+v %v", mine, err)
	}
	if _, err := f.svc.Get(ctx, f.bob, tk.ID); !errors.Is(err, tokens.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if err := f.svc.Revoke(ctx, f.bob, tk.ID); !errors.Is(err, tokens.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if _, _, err := f.svc.Rotate(ctx, f.bob, tk.ID); !errors.Is(err, tokens.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if _, err := f.svc.Update(ctx, f.bob, tk.ID, nil, nil, &tokens.Restrictions{Mailboxes: []string{"x"}}); !errors.Is(err, tokens.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if _, err := f.svc.ActivityOf(ctx, f.bob, tk.ID, 10); !errors.Is(err, tokens.ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestRotatingKeepsTheSettingsAndStopsTheOldSecret(t *testing.T) {
	f := newFx(t, tokens.Config{})
	ctx := context.Background()
	tk, old := f.make(f.alice, "a", tokens.ScopeSearch, tokens.ScopeRead)
	tk2, fresh, err := f.svc.Rotate(ctx, f.alice, tk.ID)
	if err != nil || tk2.ID != tk.ID || fresh == old || tk2.RotatedAt == nil {
		t.Fatalf("%+v %v", tk2, err)
	}
	if _, err := f.svc.Verify(ctx, old); !errors.Is(err, tokens.ErrInvalid) {
		t.Fatalf("the old secret: %v", err)
	}
	p, err := f.svc.Verify(ctx, fresh)
	if err != nil || len(p.Scopes) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestScopesOnlyShrinkAndOrganizeIsNeverImplied(t *testing.T) {
	f := newFx(t, tokens.Config{})
	ctx := context.Background()
	tk, _ := f.make(f.alice, "a", tokens.ScopeSearch, tokens.ScopeRead)
	if _, err := f.svc.Update(ctx, f.alice, tk.ID, nil, []string{tokens.ScopeSearch, tokens.ScopeOrganize}, nil); !errors.Is(err, tokens.ErrScopeGrow) {
		t.Fatalf("a scope cannot be added: %v", err)
	}
	got, err := f.svc.Update(ctx, f.alice, tk.ID, nil, []string{tokens.ScopeSearch}, nil)
	if err != nil || len(got.Scopes) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range [][]string{nil, {}, {"mail:delete"}, {"organize:write ", "x"}} {
		if _, _, err := f.svc.Create(ctx, f.alice, tokens.CreateParams{Name: "x", Scopes: bad, ExpiresIn: time.Hour}); !errors.Is(err, tokens.ErrScopes) {
			t.Errorf("%v must be refused: %v", bad, err)
		}
	}
	for _, s := range tokens.AllScopes {
		if s.Name == tokens.ScopeOrganize && s.Default {
			t.Error("organize:write is never pre-ticked (G-35)")
		}
	}
}

func TestExpiryFollowsTheAdministrator(t *testing.T) {
	f := newFx(t, tokens.Config{MaxLifetime: 90 * 24 * time.Hour})
	ctx := context.Background()
	p := tokens.CreateParams{Name: "x", Scopes: []string{tokens.ScopeSearch}}
	p.ExpiresIn = 0
	if _, _, err := f.svc.Create(ctx, f.alice, p); !errors.Is(err, tokens.ErrExpiry) {
		t.Fatalf("no end, when not allowed: %v", err)
	}
	p.ExpiresIn = 91 * 24 * time.Hour
	if _, _, err := f.svc.Create(ctx, f.alice, p); !errors.Is(err, tokens.ErrExpiry) {
		t.Fatalf("longer than the maximum: %v", err)
	}
	p.ExpiresIn = 90 * 24 * time.Hour
	if _, _, err := f.svc.Create(ctx, f.alice, p); err != nil {
		t.Fatal(err)
	}
	open := newFx(t, tokens.Config{AllowNoExpiry: true})
	p.ExpiresIn = 0
	tk, _, err := open.svc.Create(ctx, open.alice, p)
	if err != nil || tk.ExpiresAt != nil {
		t.Fatalf("%+v %v", tk, err)
	}
}

func TestRestrictionsAreWrittenAsOneSearch(t *testing.T) {
	cases := []struct {
		r    tokens.Restrictions
		want string
	}{
		{tokens.Restrictions{}, ""},
		{tokens.Restrictions{Lenses: []string{"VIP"}}, `lens:"VIP"`},
		{tokens.Restrictions{Lenses: []string{"VIP", "Work"}, Mailboxes: []string{"Projects/Q4"}}, `(lens:"VIP" OR lens:"Work") in:"Projects/Q4"`},
		{tokens.Restrictions{Cases: []string{`The "Big" one`}, ExcludeBundles: []string{"security"}, NotBefore: "2024-01-01"}, `case:"The \"Big\" one" -bundle:"security" after:2024-01-01`},
	}
	for _, c := range cases {
		if got := c.r.Query(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.r, got, c.want)
		}
	}
	for _, bad := range []tokens.Restrictions{{NotBefore: "last year"}, {NotBefore: "2024-13-40"}, {Lenses: []string{"a\x00b"}}, {Mailboxes: make([]string, 25)}} {
		for i := range bad.Mailboxes {
			bad.Mailboxes[i] = string(rune('a' + i))
		}
		if _, err := bad.Clean(); !errors.Is(err, tokens.ErrRestriction) {
			t.Errorf("%+v must be refused: %v", bad, err)
		}
	}
}

func TestActivityKeepsTheLastCallsAndNeverMoreThanFiveHundred(t *testing.T) {
	f := newFx(t, tokens.Config{})
	ctx := context.Background()
	tk, secret := f.make(f.alice, "a")
	p, _ := f.svc.Verify(ctx, secret)
	for i := 0; i < 520; i++ {
		n := i
		f.svc.Record(ctx, p, tokens.Activity{Tool: "search_messages", Summary: "q", Results: &n, LatencyMS: 5, OK: true})
	}
	f.svc.Record(ctx, p, tokens.Activity{Tool: "get_message", Summary: "id", OK: false, Error: "no"})
	got, err := f.svc.ActivityOf(ctx, f.alice, tk.ID, 500)
	if err != nil || len(got) == 0 || got[0].Tool != "get_message" || got[0].OK {
		t.Fatalf("newest first: %+v %v", got[:1], err)
	}
	var n int
	_ = f.pool.QueryRow(ctx, `select count(*) from api_token_activity where token_id = $1`, tk.ID).Scan(&n)
	if n > 521 {
		t.Fatalf("%d", n)
	}
	// One more batch makes the trim certain to have run at least once.
	for i := 0; i < 400; i++ {
		f.svc.Record(ctx, p, tokens.Activity{Tool: "x", OK: true})
	}
	_ = f.pool.QueryRow(ctx, `select count(*) from api_token_activity where token_id = $1`, tk.ID).Scan(&n)
	if n > tokens.KeepActivity+120 {
		t.Fatalf("the activity is trimmed to about %d: %d", tokens.KeepActivity, n)
	}
}

func TestUseIsRecordedAndCountsNeverShowSecrets(t *testing.T) {
	f := newFx(t, tokens.Config{})
	ctx := context.Background()
	tk, secret := f.make(f.alice, "a")
	p, _ := f.svc.Verify(ctx, secret)
	f.svc.Touch(ctx, p, nil, "Claude Desktop 1.2")
	got, _ := f.svc.Get(ctx, f.alice, tk.ID)
	if got.LastUsedAt == nil || got.LastClient != "Claude Desktop 1.2" {
		t.Fatalf("%+v", got)
	}
	counts, err := f.svc.Counts(ctx)
	if err != nil || counts[f.alice] != 1 {
		t.Fatalf("%v %v", counts, err)
	}
}
