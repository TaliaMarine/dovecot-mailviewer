package store

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Integration tests need a real Postgres 18 with pgvector. They are skipped
// unless FRK_TEST_DATABASE_URL is set (task test starts one).
func testURL(t *testing.T) string {
	t.Helper()
	u := os.Getenv("FRK_TEST_DATABASE_URL")
	if u == "" {
		t.Skip("FRK_TEST_DATABASE_URL not set")
	}
	return u
}

func TestMigrateIsIdempotent(t *testing.T) {
	url := testURL(t)
	ctx := context.Background()
	for range 2 {
		if err := Migrate(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWithUserIsTransactionLocal(t *testing.T) {
	url := testURL(t)
	ctx := context.Background()
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var inside string
	err = WithUser(ctx, pool, "usr_alice", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT frk_current_user()").Scan(&inside)
	})
	if err != nil {
		t.Fatal(err)
	}
	if inside != "usr_alice" {
		t.Fatalf("inside tx frk_current_user() = %q", inside)
	}

	// Force reuse of the same pooled connection: the setting must be gone.
	// A leak here would let one user's RLS identity bleed into the next request.
	var after *string
	if err := pool.QueryRow(ctx, "SELECT frk_current_user()").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != nil {
		t.Fatalf("frk.user_id leaked outside the transaction: %q", *after)
	}
}

// Replicas that start together must queue behind the migration lock instead of colliding. The race is
// timing dependent (without the lock it fails in roughly a third of single attempts), so this repeats it
// on several fresh databases and releases all the goroutines at the same instant.
func TestConcurrentMigrationsOnAFreshDatabase(t *testing.T) {
	base := testURL(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)

	for round := range 5 {
		name := fmt.Sprintf("frk_migrate_test_%d_%d", time.Now().UnixNano(), round)
		if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
		u, _ := url.Parse(base)
		u.Path = "/" + name

		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for range 8 {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; errs <- Migrate(ctx, u.String()) }()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("round %d: concurrent migrate failed: %v", round, err)
			}
		}

		db, err := pgx.Connect(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		var n int
		err = db.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_name IN ('river_job','goose_db_version')").Scan(&n)
		db.Close(ctx)
		if err != nil || n != 2 {
			t.Fatalf("round %d: expected both goose and river schemas, got %d tables, err %v", round, n, err)
		}
	}
}
