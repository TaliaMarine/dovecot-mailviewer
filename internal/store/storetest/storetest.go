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

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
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
