package userdb_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

type fixture struct {
	t       *testing.T
	url     string
	control *pgxpool.Pool
	keys    *crypto.Keyring
	prefix  string
	log     *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	u, control := storetest.Migrated(t, "udb")
	f := &fixture{t: t, url: u, control: control, keys: storetest.NewKeyring(t), prefix: fmt.Sprintf("frkt%d_u", time.Now().UnixNano()), log: &bytes.Buffer{}}
	// Databases and roles live on the shared server, not in the control database that the test removes.
	t.Cleanup(func() { storetest.DropPrefixed(t, f.prefix) })
	return f
}

func (f *fixture) manager() *userdb.Manager {
	f.t.Helper()
	m, err := userdb.NewManager(f.control, f.keys, userdb.Config{ControlURL: f.url, Prefix: f.prefix, Log: slog.New(slog.NewTextHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(m.Close)
	return m
}

func (f *fixture) user(sub string) int64 { return storetest.NewUser(f.t, f.control, f.keys, sub) }

// connectAs opens a plain connection with the given role and password to the given database of the same server.
func (f *fixture) connectAs(role, password, database string) (*pgx.Conn, error) {
	u, _ := url.Parse(f.url)
	u.User = url.UserPassword(role, password)
	u.Path = "/" + database
	return pgx.Connect(context.Background(), u.String())
}

// password reads a user's database password the way the manager does. Only tests may do this.
func (f *fixture) password(userID int64) string {
	f.t.Helper()
	ctx := context.Background()
	q := db.New(f.control)
	sec, err := q.GetUserSecret(ctx, userID)
	if err != nil {
		f.t.Fatal(err)
	}
	dek, err := f.keys.UnwrapDEK(userID, sec.WrappedDek)
	if err != nil {
		f.t.Fatal(err)
	}
	row, err := q.GetUserDatabase(ctx, userID)
	if err != nil {
		f.t.Fatal(err)
	}
	pw, err := f.keys.Open(dek, userID, "userdb-password", row.PasswordEnc)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(pw)
}

func TestAUsersDatabaseIsMadeOnFirstUseAndReused(t *testing.T) {
	f := newFixture(t)
	m := f.manager()
	id := f.user("alice")
	ctx := context.Background()

	pool, err := m.For(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.For(ctx, id)
	if err != nil || again != pool {
		t.Fatalf("the pool is not reused: %v", err)
	}
	dbName, role := m.Names(id)
	if !strings.HasPrefix(dbName, f.prefix) || dbName != role {
		t.Errorf("names: %q %q", dbName, role)
	}

	// It is the user's own database, run by the user's own role.
	var cur, who string
	if err := pool.QueryRow(ctx, "select current_database(), current_user").Scan(&cur, &who); err != nil || cur != dbName || who != role {
		t.Fatalf("connected to %q as %q (%v), want %q as %q", cur, who, err, dbName, role)
	}
	var super bool
	_ = pool.QueryRow(ctx, "select rolsuper or rolcreatedb or rolcreaterole or rolbypassrls from pg_roles where rolname = current_user").Scan(&super)
	if super {
		t.Error("the user's role has privileges beyond its own database")
	}
	owner, err := udb.New(pool).GetOwner(ctx)
	if err != nil || owner != id {
		t.Errorf("owner %d %v, want %d", owner, err, id)
	}
	// The schema is the newest, and the control database knows.
	want, _ := userdb.SchemaVersion()
	row, err := db.New(f.control).GetUserDatabase(ctx, id)
	if err != nil || row.State != "ready" || row.SchemaVersion == nil || *row.SchemaVersion != want || row.DbName != dbName || row.ReadyAt == nil {
		t.Errorf("control row: %+v %v", row, err)
	}
	for _, ext := range []string{"pg_trgm", "unaccent", "btree_gin", "citext", "vector", "ltree"} {
		var n int
		_ = pool.QueryRow(ctx, "select count(*) from pg_extension where extname = $1", ext).Scan(&n)
		if n != 1 {
			t.Errorf("extension %s is missing", ext)
		}
	}
	// The tables are the user's own.
	var tableOwner string
	_ = pool.QueryRow(ctx, "select tableowner from pg_tables where tablename = 'owner'").Scan(&tableOwner)
	if tableOwner != role {
		t.Errorf("the tables belong to %q, not to the user", tableOwner)
	}
}

func TestOneUsersDatabaseIsClosedToEveryoneElse(t *testing.T) {
	f := newFixture(t)
	m := f.manager()
	a, b := f.user("alice"), f.user("bob")
	ctx := context.Background()
	poolA, err := m.For(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.For(ctx, b); err != nil {
		t.Fatal(err)
	}
	dbA, roleA := m.Names(a)
	dbB, roleB := m.Names(b)
	pwA, pwB := f.password(a), f.password(b)
	if pwA == pwB || len(pwA) < 40 {
		t.Fatal("the database passwords are weak or shared")
	}

	// Alice writes something that is hers.
	if err := udb.New(poolA).AllowImageSender(ctx, "news@example.test"); err != nil {
		t.Fatal(err)
	}

	// Bob's own credentials open Bob's database and nothing else.
	for name, c := range map[string]struct{ role, pw, database string }{
		"bob into alice's database":     {roleB, pwB, dbA},
		"alice into bob's database":     {roleA, pwA, dbB},
		"bob into the control database": {roleB, pwB, mustDB(t, f.control)},
		"alice with bob's password":     {roleA, pwB, dbA},
		"alice with no password":        {roleA, "", dbA},
		"a role that does not exist":    {"nobody_at_all", pwA, dbA},
	} {
		if conn, err := f.connectAs(c.role, c.pw, c.database); err == nil {
			conn.Close(ctx)
			t.Errorf("%s: the connection was accepted", name)
		}
	}
	if conn, err := f.connectAs(roleB, pwB, dbB); err != nil {
		t.Errorf("bob cannot open his own database: %v", err)
	} else {
		var n int
		if err := conn.QueryRow(ctx, "select count(*) from image_senders").Scan(&n); err != nil || n != 0 {
			t.Errorf("bob sees %d of alice's trusted senders (%v)", n, err)
		}
		// And a role is not a way to make more roles, databases, or to read the cluster's secrets.
		for _, stmt := range []string{"create database stolen", "create role stolen login", "select rolpassword from pg_authid", "alter role " + pgx.Identifier{roleA}.Sanitize() + " password 'x'", "drop database " + pgx.Identifier{dbA}.Sanitize()} {
			if _, err := conn.Exec(ctx, stmt); err == nil {
				t.Errorf("bob's role could run: %s", stmt)
			}
		}
		conn.Close(ctx)
	}
}

// TestABackupRoleCanConnectAndNothingElse checks what Config.BackupRole actually grants: only CONNECT, on the
// control database and on a user's own database, which REVOKE ALL FROM PUBLIC would otherwise refuse it too. Table
// access (pg_read_all_data, bypassrls) is someone else's grant, outside this package, so this role is deliberately
// plain: if it could read a row, the test would not be proving what this package adds.
func TestABackupRoleCanConnectAndNothingElse(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	backupRole := fmt.Sprintf("%sbackup", f.prefix)
	if _, err := f.control.Exec(ctx, "create role "+pgx.Identifier{backupRole}.Sanitize()+" login password 'backuptestpw'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.control.Exec(context.Background(), "drop role if exists "+pgx.Identifier{backupRole}.Sanitize())
	})

	m, err := userdb.NewManager(f.control, f.keys, userdb.Config{
		ControlURL: f.url, Prefix: f.prefix, BackupRole: backupRole,
		Log: slog.New(slog.NewTextHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	a := f.user("alice")
	if _, err := m.For(ctx, a); err != nil {
		t.Fatal(err)
	}
	dbA, _ := m.Names(a)
	controlDB := mustDB(t, f.control)

	for _, c := range []struct{ database, table string }{{dbA, "owner"}, {controlDB, "users"}} {
		conn, err := f.connectAs(backupRole, "backuptestpw", c.database)
		if err != nil {
			t.Errorf("the backup role cannot connect to %s: %v", c.database, err)
			continue
		}
		if _, err := conn.Exec(ctx, "select 1 from "+c.table); err == nil {
			t.Errorf("the backup role could read %s in %s without being granted pg_read_all_data", c.table, c.database)
		}
		conn.Close(ctx)
	}
}

func mustDB(t *testing.T, p *pgxpool.Pool) string {
	t.Helper()
	var n string
	if err := p.QueryRow(context.Background(), "select current_database()").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheOwnerRowCannotBeChangedAndAMixUpIsRefused(t *testing.T) {
	f := newFixture(t)
	m := f.manager()
	a := f.user("alice")
	ctx := context.Background()
	pool, err := m.For(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"update owner set user_id = 999", "delete from owner", "insert into owner (user_id) values (999)"} {
		if _, err := pool.Exec(ctx, stmt); err == nil {
			t.Errorf("the user's own role could run: %s", stmt)
		}
	}
	var n int
	_ = pool.QueryRow(ctx, "select count(*) from owner").Scan(&n)
	if n != 1 {
		t.Errorf("%d owner rows", n)
	}

	// A mix-up: the database that gets opened for user A holds somebody else's owner row (a dump of the wrong
	// database restored into the wrong place). Forced here by a database administrator, since the user's own role
	// cannot.
	m.Close()
	dbA, _ := m.Names(a)
	admin, err := pgx.Connect(ctx, adminURL(f.url, dbA))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	for _, stmt := range []string{"alter table owner disable trigger owner_update", "update owner set user_id = 999", "alter table owner enable trigger owner_update"} {
		if _, err := admin.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.manager().For(ctx, a); !errors.Is(err, userdb.ErrWrongOwner) {
		t.Fatalf("a database that belongs to someone else was opened: %v", err)
	}
}

func adminURL(base, database string) string {
	u, _ := url.Parse(base)
	u.Path = "/" + database
	return u.String()
}

func TestProvisioningFinishesWhateverWasLeftHalfDone(t *testing.T) {
	ctx := context.Background()
	t.Run("a role without a database", func(t *testing.T) {
		f := newFixture(t)
		m := f.manager()
		id := f.user("alice")
		// What a crash after the role was made would leave.
		_, role := m.Names(id)
		if _, err := f.control.Exec(ctx, "create role "+pgx.Identifier{role}.Sanitize()+" login password 'something-else'"); err != nil {
			t.Fatal(err)
		}
		pool, err := m.For(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := pool.Ping(ctx); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a database without a schema", func(t *testing.T) {
		f := newFixture(t)
		m := f.manager()
		id := f.user("alice")
		dbName, role := m.Names(id)
		if _, err := f.control.Exec(ctx, "create role "+pgx.Identifier{role}.Sanitize()+" login"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.control.Exec(ctx, "create database "+pgx.Identifier{dbName}.Sanitize()+" owner "+pgx.Identifier{role}.Sanitize()); err != nil {
			t.Fatal(err)
		}
		pool, err := m.For(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := pool.QueryRow(ctx, "select count(*) from owner").Scan(&n); err != nil || n != 1 {
			t.Fatalf("%d %v", n, err)
		}
	})
	t.Run("a role whose password was changed behind our back", func(t *testing.T) {
		f := newFixture(t)
		m := f.manager()
		id := f.user("alice")
		if _, err := m.For(ctx, id); err != nil {
			t.Fatal(err)
		}
		_, role := m.Names(id)
		if _, err := f.control.Exec(ctx, "alter role "+pgx.Identifier{role}.Sanitize()+" password 'changed'"); err != nil {
			t.Fatal(err)
		}
		m.Close()
		pool, err := f.manager().For(ctx, id) // a new process: the stored password is the truth
		if err != nil {
			t.Fatal(err)
		}
		if err := pool.Ping(ctx); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a new process finds an existing database and keeps its data", func(t *testing.T) {
		f := newFixture(t)
		id := f.user("alice")
		m1 := f.manager()
		p1, err := m1.For(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := udb.New(p1).AllowImageSender(ctx, "keep@example.test"); err != nil {
			t.Fatal(err)
		}
		m1.Close()
		p2, err := f.manager().For(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := udb.New(p2).ImageSenderAllowed(ctx, "keep@example.test")
		if err != nil || !ok {
			t.Fatalf("the data did not survive a restart: %v %v", ok, err)
		}
	})
}

func TestSeveralProcessesAskingAtOnceMakeOneDatabase(t *testing.T) {
	f := newFixture(t)
	id := f.user("alice")
	ctx := context.Background()
	managers := []*userdb.Manager{f.manager(), f.manager(), f.manager()} // three "replicas"
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	start := make(chan struct{})
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			p, err := managers[i%3].For(ctx, id)
			if err == nil {
				err = p.Ping(ctx)
			}
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	var n int
	_ = f.control.QueryRow(ctx, "select count(*) from user_databases where user_id = $1", id).Scan(&n)
	if n != 1 {
		t.Errorf("%d records", n)
	}
	admin, _ := pgx.Connect(ctx, storetest.BaseURL(t))
	defer admin.Close(ctx)
	_ = admin.QueryRow(ctx, "select count(*) from pg_database where datname like $1", f.prefix+"%").Scan(&n)
	if n != 1 {
		t.Errorf("%d databases", n)
	}
}

func TestThePasswordIsSealedAndNeverLogged(t *testing.T) {
	f := newFixture(t)
	m := f.manager()
	id := f.user("alice")
	ctx := context.Background()
	if _, err := m.For(ctx, id); err != nil {
		t.Fatal(err)
	}
	pw := f.password(id)
	row, _ := db.New(f.control).GetUserDatabase(ctx, id)
	if bytes.Contains(row.PasswordEnc, []byte(pw)) {
		t.Error("the password is stored in the clear")
	}
	if strings.Contains(f.log.String(), pw) {
		t.Error("the password is in the logs")
	}
	// Without the master key it cannot be read. The wrong user's data key does not open it either.
	other := f.user("bob")
	secOther, _ := db.New(f.control).GetUserSecret(ctx, other)
	dekOther, _ := f.keys.UnwrapDEK(other, secOther.WrappedDek)
	if _, err := f.keys.Open(dekOther, id, "userdb-password", row.PasswordEnc); err == nil {
		t.Error("another user's data key opened the password")
	}
	if _, err := f.keys.Open(dekOther, other, "userdb-password", row.PasswordEnc); err == nil {
		t.Error("a password copied to another user opened")
	}
}

func TestDroppingErasesTheDatabaseAndTheRole(t *testing.T) {
	f := newFixture(t)
	m := f.manager()
	a, b := f.user("alice"), f.user("bob")
	ctx := context.Background()
	pa, _ := m.For(ctx, a)
	pb, err := m.For(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := udb.New(pa).AllowImageSender(ctx, "gone@example.test"); err != nil {
		t.Fatal(err)
	}
	dbA, roleA := m.Names(a)
	if err := m.Drop(ctx, a); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = f.control.QueryRow(ctx, "select count(*) from pg_database where datname = $1", dbA).Scan(&n)
	var r int
	_ = f.control.QueryRow(ctx, "select count(*) from pg_roles where rolname = $1", roleA).Scan(&r)
	var rows int
	_ = f.control.QueryRow(ctx, "select count(*) from user_databases where user_id = $1", a).Scan(&rows)
	if n != 0 || r != 0 || rows != 0 {
		t.Errorf("left behind: %d database, %d role, %d record", n, r, rows)
	}
	if err := pb.Ping(ctx); err != nil {
		t.Errorf("dropping one user disturbed another: %v", err)
	}
	if err := m.Drop(ctx, a); err != nil {
		t.Errorf("dropping twice: %v", err)
	}
	// Asking again starts over, empty, with a password of its own.
	pa2, err := m.For(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := udb.New(pa2).ImageSenderAllowed(ctx, "gone@example.test"); ok {
		t.Error("an erased user's data came back")
	}
}

func TestConfigurationMistakesAreRefusedEarly(t *testing.T) {
	f := newFixture(t)
	for _, prefix := range []string{"Upper", "1digit", "has space", "semi;colon", "quote\"", strings.Repeat("a", 41)} {
		if _, err := userdb.NewManager(f.control, f.keys, userdb.Config{ControlURL: f.url, Prefix: prefix}); err == nil {
			t.Errorf("prefix %q accepted", prefix)
		}
	}
	if _, err := userdb.NewManager(f.control, f.keys, userdb.Config{ControlURL: ""}); err == nil {
		t.Error("no URL accepted")
	}
	m := f.manager()
	ctx := context.Background()
	if _, err := m.For(ctx, 0); err == nil {
		t.Error("user 0 accepted")
	}
	// A user who has never signed in has no data key to seal the password with.
	if _, err := m.For(ctx, 987654); err == nil || !strings.Contains(err.Error(), "data key") {
		t.Errorf("a user without a data key: %v", err)
	}
	m.Close()
	if _, err := m.For(ctx, 1); err != userdb.ErrClosed {
		t.Errorf("after Close: %v", err)
	}
}

func TestADatabaseKeepsItsNamesWhenThePrefixChanges(t *testing.T) {
	f := newFixture(t)
	id := f.user("alice")
	ctx := context.Background()
	m1 := f.manager()
	p1, err := m1.For(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := udb.New(p1).AllowImageSender(ctx, "stay@example.test"); err != nil {
		t.Fatal(err)
	}
	was, _ := m1.NamesOf(ctx, id)
	m1.Close()

	m2, err := userdb.NewManager(f.control, f.keys, userdb.Config{ControlURL: f.url, Prefix: f.prefix + "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	p2, err := m2.For(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if now, _ := m2.NamesOf(ctx, id); now != was {
		t.Errorf("the database was renamed from %q to %q", was, now)
	}
	if ok, err := udb.New(p2).ImageSenderAllowed(ctx, "stay@example.test"); err != nil || !ok {
		t.Errorf("a changed prefix made an empty second database: %v %v", ok, err)
	}
	admin, _ := pgx.Connect(ctx, storetest.BaseURL(t))
	defer admin.Close(ctx)
	var n int
	_ = admin.QueryRow(ctx, "select count(*) from pg_database where datname like $1", f.prefix+"%").Scan(&n)
	if n != 1 {
		t.Errorf("%d databases for one user", n)
	}
}

func TestTheSharedDatabasesCanBeClosedToTheUsersRoles(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.user("alice")
	// By default the server's shared databases are left alone, since other applications may use them.
	plain := f.manager()
	if _, err := plain.For(ctx, id); err != nil {
		t.Fatal(err)
	}
	_, role := plain.Names(id)
	pw := f.password(id)
	if conn, err := f.connectAs(role, pw, "postgres"); err != nil {
		t.Errorf("by default the shared database is left as it was: %v", err)
	} else {
		// Reachable, but there is nothing in it for this role.
		for _, stmt := range []string{"create table t (x int)", "select rolpassword from pg_authid"} {
			if _, err := conn.Exec(ctx, stmt); err == nil {
				t.Errorf("the role could run %q in a shared database", stmt)
			}
		}
		conn.Close(ctx)
	}
	// On a server that is Franking's own, they can be closed.
	t.Cleanup(func() { // put back as they were, so other tests on this server are not affected
		for _, d := range []string{"postgres", "template1"} {
			_, _ = f.control.Exec(context.Background(), "GRANT CONNECT ON DATABASE "+pgx.Identifier{d}.Sanitize()+" TO PUBLIC")
		}
	})
	m, err := userdb.NewManager(f.control, f.keys, userdb.Config{ControlURL: f.url, Prefix: f.prefix, RevokeSharedDatabases: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	other := f.user("bob")
	if _, err := m.For(ctx, other); err != nil {
		t.Fatal(err)
	}
	_, roleB := m.Names(other)
	for _, d := range []string{"postgres", "template1"} {
		if conn, err := f.connectAs(roleB, f.password(other), d); err == nil {
			conn.Close(ctx)
			t.Errorf("the role could still connect to %s", d)
		}
	}
}

// A caller that gives up does not stop the provisioning: a migration that rewrites a big table must be able to finish although
// the request or job that asked first has a short deadline. The next caller gets the finished database.
func TestACallerThatGivesUpDoesNotStopTheMigration(t *testing.T) {
	f := newFixture(t)
	m := f.manager()
	uid := f.user("impatient")
	short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := m.For(short, uid); err == nil {
		t.Log("provisioning finished within a millisecond; the test still checks the next call")
	}
	p, err := m.For(context.Background(), uid)
	if err != nil {
		t.Fatalf("the provisioning must finish for the next caller: %v", err)
	}
	if err := p.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	want, _ := userdb.SchemaVersion()
	var got int64
	if err := p.QueryRow(context.Background(), "select max(version_id) from goose_db_version where is_applied").Scan(&got); err != nil || got != want {
		t.Fatalf("migrated to %d, want %d (%v)", got, want, err)
	}
}
