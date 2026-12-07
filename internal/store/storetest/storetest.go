// Package storetest gives integration tests a database of their own. Tests that touch every row of a table (key
// rotation, retention, purges) cannot share the common test database, since other packages' tests run at the same
// time against it.
package storetest

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
)

// BaseURL is the shared test server (FRK_TEST_DATABASE_URL). The test is skipped when it is not set.
func BaseURL(t testing.TB) string {
	t.Helper()
	u := os.Getenv("FRK_TEST_DATABASE_URL")
	if u == "" {
		t.Skip("FRK_TEST_DATABASE_URL not set")
	}
	return u
}

// Create makes an empty database on the test server and removes it when the test ends. It returns the URL.
func Create(t testing.TB, prefix string) string {
	t.Helper()
	base := BaseURL(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("frk_%s_%d", prefix, time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		admin.Close(context.Background())
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// Migrated is Create followed by every migration, with a pool that is closed when the test ends.
func Migrated(t testing.TB, prefix string) (string, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	u := Create(t, prefix)
	if err := store.Migrate(ctx, u); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return u, pool
}

// NewUser makes a user with a data key, the way the first sign-in does, and returns the user's id. sub makes the
// OIDC subject, so several users can be made in one database.
func NewUser(t testing.TB, pool *pgxpool.Pool, kr *crypto.Keyring, sub string) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := pool.QueryRow(ctx, `insert into users (oidc_issuer, oidc_sub, role) values ('https://idp.test', $1, 'user') returning id`, sub).Scan(&id); err != nil {
		t.Fatal(err)
	}
	_, wrapped, err := kr.NewDEK(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into user_secrets (user_id, wrapped_dek) values ($1, $2)`, id, wrapped); err != nil {
		t.Fatal(err)
	}
	return id
}

// NewKeyring makes a keyring with a random master key.
func NewKeyring(t testing.TB) *crypto.Keyring {
	t.Helper()
	k, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return crypto.NewKeyring(k)
}

// DropPrefixed removes every database and role whose name starts with prefix. Databases and roles belong to the
// server, not to the control database that a test removes, so tests that make per-user databases must clean up.
func DropPrefixed(t testing.TB, prefix string) {
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, BaseURL(t))
	if err != nil {
		return
	}
	defer admin.Close(ctx)
	names := func(query string) []string {
		rows, err := admin.Query(ctx, query, prefix+"%")
		if err != nil {
			return nil
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				out = append(out, n)
			}
		}
		return out
	}
	for _, n := range names("select datname from pg_database where datname like $1") {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
	}
	for _, n := range names("select rolname from pg_roles where rolname like $1") {
		_, _ = admin.Exec(ctx, "DROP ROLE IF EXISTS "+pgx.Identifier{n}.Sanitize())
	}
}

// UserDBs returns a manager of per-user databases whose names are unique to this test. Its databases and roles are
// removed when the test ends.
func UserDBs(t testing.TB, controlURL string, control *pgxpool.Pool, kr *crypto.Keyring) *userdb.Manager {
	t.Helper()
	prefix := fmt.Sprintf("frkt%d_u", time.Now().UnixNano())
	m, err := userdb.NewManager(control, kr, userdb.Config{ControlURL: controlURL, Prefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Close()
		DropPrefixed(t, prefix)
	})
	return m
}
