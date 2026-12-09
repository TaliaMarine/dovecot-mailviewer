package userdb_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
)

// On a managed PostgreSQL (CloudNativePG) the account of the application is not a superuser: it has CREATEDB and CREATEROLE
// and nothing else, and pgvector is made for it, in a template, by the superuser. Development uses the superuser, which hides
// three things that PostgreSQL 16 and later enforce: an account may not name REPLICATION or BYPASSRLS when it alters a role,
// it must be able to SET ROLE to the owner to create a database for it, and it must inherit the owner's rights to connect to
// a database that nobody else may connect to.
func TestAccountWithOnlyCreatedbAndCreateroleCanRunEveryUsersDatabase(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	super, err := pgx.Connect(ctx, f.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { super.Close(context.Background()) })

	stamp := time.Now().UnixNano()
	admin, tpl := fmt.Sprintf("frkt_admin_%d", stamp), fmt.Sprintf("frkt_tpl_%d", stamp)
	var controlDB string
	if err := super.QueryRow(ctx, "select current_database()").Scan(&controlDB); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD 'adm-pw' CREATEDB CREATEROLE", admin),
		fmt.Sprintf("GRANT ALL ON ALL TABLES IN SCHEMA public TO %s", admin),
		fmt.Sprintf("GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO %s", admin),
		fmt.Sprintf("CREATE DATABASE %s TEMPLATE template0", tpl),
	} {
		if _, err := super.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = super.Exec(c, fmt.Sprintf("ALTER DATABASE %s IS_TEMPLATE false", tpl))
		_, _ = super.Exec(c, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", tpl))
	})
	// The superuser makes the extensions in the template, once, as CloudNativePG's bootstrap does.
	tu, _ := url.Parse(f.url)
	tu.Path = "/" + tpl
	tc, err := pgx.Connect(ctx, tu.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"vector", "ltree", "pg_trgm", "unaccent", "btree_gin", "citext", "pgcrypto"} {
		if _, err := tc.Exec(ctx, "CREATE EXTENSION "+e); err != nil {
			t.Fatalf("extension %s: %v", e, err)
		}
	}
	tc.Close(ctx)
	if _, err := super.Exec(ctx, fmt.Sprintf("ALTER DATABASE %s IS_TEMPLATE true", tpl)); err != nil {
		t.Fatal(err)
	}

	au, _ := url.Parse(f.url)
	au.User = url.UserPassword(admin, "adm-pw")
	pool, err := pgxpool.New(ctx, au.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var isSuper bool
	if err := pool.QueryRow(ctx, "select rolsuper from pg_roles where rolname = current_user").Scan(&isSuper); err != nil || isSuper {
		t.Fatalf("the account must not be a superuser: %v %v", isSuper, err)
	}
	t.Cleanup(func() {
		_, _ = super.Exec(context.Background(), fmt.Sprintf("DROP OWNED BY %s", admin))
		_, _ = super.Exec(context.Background(), "DROP ROLE IF EXISTS "+admin)
	})

	newManager := func() *userdb.Manager {
		m, err := userdb.NewManager(pool, f.keys, userdb.Config{ControlURL: au.String(), Prefix: f.prefix, Template: tpl, Log: slog.New(slog.NewTextHandler(f.log, nil))})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	uid := f.user("alice")

	// The first sign-in makes the role, the database and the extensions.
	m := newManager()
	p, err := m.For(ctx, uid)
	if err != nil {
		t.Fatalf("the first call: %v", err)
	}
	var ext int
	if err := p.QueryRow(ctx, "select count(*) from pg_extension where extname in ('vector','ltree','pg_trgm','unaccent','btree_gin','citext','pgcrypto')").Scan(&ext); err != nil || ext != 7 {
		t.Fatalf("the person's database has %d of the 7 extensions: %v", ext, err)
	}
	var owner string
	if err := super.QueryRow(ctx, "select pg_get_userbyid(datdba) from pg_database where datname = $1", dbNameOf(ctx, m, uid)).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	m.Close()

	// A restart finds the role already there: this is the ALTER that failed in production.
	m2 := newManager()
	defer m2.Close()
	if _, err := m2.For(ctx, uid); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	// A role that was left with a privilege it must not have is refused, not trusted.
	_, role := m2.NamesOf(ctx, uid)
	if _, err := super.Exec(ctx, fmt.Sprintf("ALTER ROLE %s CREATEDB", role)); err != nil {
		t.Fatal(err)
	}
	m3 := newManager()
	defer m3.Close()
	if _, err := m3.For(ctx, uid); err == nil {
		t.Fatal("a role with CREATEDB must be refused")
	}
	if _, err := super.Exec(ctx, fmt.Sprintf("ALTER ROLE %s NOCREATEDB", role)); err != nil {
		t.Fatal(err)
	}
	// And the person can be erased by the same account.
	m4 := newManager()
	defer m4.Close()
	if err := m4.Drop(ctx, uid); err != nil {
		t.Fatalf("erasing: %v", err)
	}
}

func dbNameOf(ctx context.Context, m *userdb.Manager, uid int64) string {
	name, _ := m.NamesOf(ctx, uid)
	return name
}
