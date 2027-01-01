// Package userdb gives every user a database of their own (ISO-1).
//
// A user's mail, everything derived from it and everything they own (trusted senders, later tags and lenses) lives in
// a Postgres database that only that user's role can open. The control database (internal/store) keeps identity,
// sessions and the audit log, and records here where each user's database is and how to connect to it.
//
// The Manager makes a database the first time it is asked for one, and every step can be repeated, so a crash halfway
// (after the role, before the database; after the database, before the schema) is finished by the next call. Several
// processes can ask at once: they queue on a Postgres advisory lock per user.
package userdb

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

const passwordPurpose = "userdb-password"

// Config configures a Manager.
type Config struct {
	// ControlURL is the control database. It is also the account that makes the users' databases, so it needs the
	// right to create databases and roles (a superuser in development), and the users' connections reuse its host,
	// port and TLS settings.
	ControlURL string
	// Prefix starts every database and role name: Prefix + the user id. It keeps installations that share one
	// Postgres server apart. Default "frk_u".
	Prefix string
	// MaxConns bounds the connections one user's pool opens. Default 6.
	MaxConns int32
	// RevokeSharedDatabases also takes the right to connect to the server's shared databases (postgres, template1)
	// away from everyone. Leave it off on a server that other applications use: they may rely on that right. On a
	// server that is only Franking's, turn it on; production should also give each role only its own database in
	// pg_hba.conf (docs/ops/databases.md).
	RevokeSharedDatabases bool
	// Template is the database new ones are copied from. Default "template0". An account that is not a superuser cannot
	// create an extension that is not "trusted" (pgvector is one), so a server like that needs a template that has the
	// extensions already (template1 on CloudNativePG, where the superuser makes them at bootstrap).
	Template string
	// BackupRole, when set, is granted CONNECT (and nothing more) on the control database and on every user
	// database made from here on, so a backup system that already reads with its own privileges (CloudNativePG's
	// pg_read_all_data, granted on the role outside this package) can actually open the connection to use them.
	// Nobody but a user's own role may connect to their database otherwise (docs/ops/databases.md).
	BackupRole string
	Log        *slog.Logger
}

// Errors.
var (
	// ErrWrongOwner means the database that was opened is not this user's. It should be impossible.
	ErrWrongOwner = errors.New("userdb: this database belongs to another user")
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("userdb: manager is closed")
)

// Manager makes, finds and drops users' databases.
type Manager struct {
	control *pgxpool.Pool
	q       *db.Queries
	keys    *crypto.Keyring
	cfg     Config
	base    *url.URL

	mu      sync.Mutex
	pools   map[int64]*pgxpool.Pool
	flights map[int64]*flight
	closed  bool
}

// NewManager creates a Manager. It opens nothing until a user's database is asked for.
func NewManager(control *pgxpool.Pool, keys *crypto.Keyring, cfg Config) (*Manager, error) {
	base, err := url.Parse(cfg.ControlURL)
	if err != nil || base.Host == "" && base.Query().Get("host") == "" {
		return nil, errors.New("userdb: the control database URL needs a host")
	}
	if cfg.Prefix == "" {
		cfg.Prefix = "frk_u"
	}
	if !validPrefix(cfg.Prefix) {
		return nil, fmt.Errorf("userdb: prefix %q must be lower-case letters, digits and underscores, starting with a letter", cfg.Prefix)
	}
	if cfg.MaxConns < 1 {
		cfg.MaxConns = 6
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Manager{control: control, q: db.New(control), keys: keys, cfg: cfg, base: base, pools: map[int64]*pgxpool.Pool{}, flights: map[int64]*flight{}}, nil
}

func validPrefix(p string) bool {
	if len(p) == 0 || len(p) > 40 || p[0] < 'a' || p[0] > 'z' {
		return false
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// Names returns the database and role name a NEW database for this user gets. A database that already exists keeps
// the names it was made with, even if the prefix is changed later (see NamesOf).
func (m *Manager) Names(userID int64) (database, role string) {
	n := m.cfg.Prefix + strconv.FormatInt(userID, 10)
	return n, n
}

// NamesOf returns the names a user's database actually has: the recorded ones, or the ones it would get.
func (m *Manager) NamesOf(ctx context.Context, userID int64) (database, role string) {
	if row, err := m.q.GetUserDatabase(ctx, userID); err == nil {
		return row.DbName, row.RoleName
	}
	return m.Names(userID)
}

// For returns the connection pool of a user's own database, making and migrating the database first when needed.
// The pool is kept and shared. Do not close it.
func (m *Manager) For(ctx context.Context, userID int64) (*pgxpool.Pool, error) {
	if userID <= 0 {
		return nil, errors.New("userdb: no such user")
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	if p, ok := m.pools[userID]; ok {
		m.mu.Unlock()
		return p, nil
	}
	f := m.flights[userID]
	if f == nil {
		// The first caller starts the provisioning; every caller waits for it, each as long as its own context allows. It runs on a
		// context of its own: a migration that rewrites a table of a large archive takes longer than a request or a job is given, and
		// one cut off half way is started again by the next caller and cut off again, for ever (seen with 00019 in production).
		f = &flight{done: make(chan struct{})}
		m.flights[userID] = f
		go m.fly(ctx, userID, f)
	}
	m.mu.Unlock()

	select {
	case <-f.done:
		return f.pool, f.err
	case <-ctx.Done():
		return nil, fmt.Errorf("userdb: the database is still being prepared: %w", ctx.Err())
	}
}

// ProvisionTimeout is how long making and migrating one user's database may take. It is not the caller's deadline (see For).
const ProvisionTimeout = 2 * time.Hour

// flight is one provisioning of a user's database that callers wait for.
type flight struct {
	done chan struct{}
	pool *pgxpool.Pool
	err  error
}

func (m *Manager) fly(parent context.Context, userID int64, f *flight) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), ProvisionTimeout)
	defer cancel()
	pool, err := m.provision(ctx, userID)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.flights, userID)
	switch {
	case err != nil:
		f.err = err
	case m.closed:
		pool.Close()
		f.err = ErrClosed
	default:
		m.pools[userID] = pool
		f.pool = pool
	}
	close(f.done)
}

// Queries is For, with the user's queries around the pool.
func (m *Manager) Queries(ctx context.Context, userID int64) (*udb.Queries, error) {
	p, err := m.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	return udb.New(p), nil
}

// Close closes every pool. The databases stay.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for id, p := range m.pools {
		p.Close()
		delete(m.pools, id)
	}
}

func (m *Manager) lockKey(userID int64) int64 { return int64(0x66726b75)<<32 | (userID & 0xffffffff) }

// provision makes everything a user's database needs, in an order that can be repeated from any point.
func (m *Manager) provision(ctx context.Context, userID int64) (*pgxpool.Pool, error) {
	lock, err := m.control.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("userdb: %w", err)
	}
	defer lock.Release()
	if _, err := lock.Exec(ctx, "select pg_advisory_lock($1)", m.lockKey(userID)); err != nil {
		return nil, fmt.Errorf("userdb: %w", err)
	}
	defer func() {
		_, _ = lock.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", m.lockKey(userID))
	}()

	rec, password, err := m.recordFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	dbName, role := rec.DbName, rec.RoleName // the recorded names: a changed prefix must not make a second database
	admin := lock.Conn()                     // the control connection: makes roles and databases
	if err := m.ensureRole(ctx, admin, role, password); err != nil {
		return nil, err
	}
	if err := m.ensureDatabase(ctx, admin, dbName, role); err != nil {
		return nil, err
	}
	if err := m.ensureExtensions(ctx, dbName); err != nil {
		return nil, err
	}
	m.harden(ctx, admin)

	userURL := m.urlFor(dbName, role, password)
	version, err := migrate(ctx, userURL)
	if err != nil {
		return nil, err
	}
	pool, err := m.open(ctx, userID, userURL)
	if err != nil {
		return nil, err
	}
	if err := m.q.MarkUserDatabaseReady(ctx, db.MarkUserDatabaseReadyParams{UserID: userID, SchemaVersion: &version}); err != nil {
		pool.Close()
		return nil, fmt.Errorf("userdb: %w", err)
	}
	return pool, nil
}

// recordFor returns the user's record and the role's password: the stored ones, or new ones stored first. Storing
// them before the role exists is what makes a crash between the two harmless.
func (m *Manager) recordFor(ctx context.Context, userID int64) (db.UserDatabase, string, error) {
	sec, err := m.q.GetUserSecret(ctx, userID)
	if err != nil {
		return db.UserDatabase{}, "", fmt.Errorf("userdb: user %d has no data key yet: %w", userID, err)
	}
	dek, err := m.keys.UnwrapDEK(userID, sec.WrappedDek)
	if err != nil {
		return db.UserDatabase{}, "", fmt.Errorf("userdb: %w", err)
	}
	row, err := m.q.GetUserDatabase(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		var raw [32]byte
		if _, rerr := rand.Read(raw[:]); rerr != nil {
			return db.UserDatabase{}, "", rerr
		}
		enc, serr := m.keys.Seal(dek, userID, passwordPurpose, []byte(base64.RawURLEncoding.EncodeToString(raw[:])))
		if serr != nil {
			return db.UserDatabase{}, "", serr
		}
		dbName, role := m.Names(userID)
		// If another process wins the race, its record, and so its password, is the one that comes back.
		row, err = m.q.InsertUserDatabase(ctx, db.InsertUserDatabaseParams{UserID: userID, DbName: dbName, RoleName: role, PasswordEnc: enc})
	}
	if err != nil {
		return db.UserDatabase{}, "", fmt.Errorf("userdb: %w", err)
	}
	pw, err := m.keys.Open(dek, userID, passwordPurpose, row.PasswordEnc)
	if err != nil {
		return db.UserDatabase{}, "", fmt.Errorf("userdb: the stored database password cannot be opened: %w", err)
	}
	return row, string(pw), nil
}

func (m *Manager) ensureRole(ctx context.Context, c *pgx.Conn, role, password string) error {
	var exists bool
	if err := c.QueryRow(ctx, "select exists (select 1 from pg_roles where rolname = $1)", role).Scan(&exists); err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	// The server quotes the identifier and the password itself, so neither can break out of the statement.
	var stmt string
	verb := "CREATE"
	if !exists {
		err := c.QueryRow(ctx, `select format('CREATE ROLE %I LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 24', $1::text, $2::text)`,
			role, password).Scan(&stmt)
		if err != nil {
			return fmt.Errorf("userdb: %w", err)
		}
	} else {
		verb = "ALTER"
		// The stored password is the truth, whatever the role was left with. Since PostgreSQL 16 an account that has CREATEROLE
		// but is not a superuser may not even name REPLICATION or BYPASSRLS in an ALTER, so the privileges are not re-stated:
		// they are checked instead, and a role that has any is refused rather than trusted.
		var super, createdb, createrole, replication, bypass bool
		if err := c.QueryRow(ctx, `select rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls from pg_roles where rolname = $1`, role).
			Scan(&super, &createdb, &createrole, &replication, &bypass); err != nil {
			return fmt.Errorf("userdb: %w", err)
		}
		if super || createdb || createrole || replication || bypass {
			return fmt.Errorf("userdb: the role %s has privileges it must not have (superuser, createdb, createrole, replication or bypassrls); remove them or drop the role", role)
		}
		if err := c.QueryRow(ctx, `select format('ALTER ROLE %I LOGIN PASSWORD %L CONNECTION LIMIT 24', $1::text, $2::text)`, role, password).Scan(&stmt); err != nil {
			return fmt.Errorf("userdb: %w", err)
		}
	}
	if _, err := c.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("userdb: %s role: %w", verb, err)
	}
	return m.ensureMembership(ctx, c, role)
}

// ensureMembership lets the account that makes the databases act as the owner of each one. A superuser needs nothing. Any
// other account needs, since PostgreSQL 16, to be able to SET ROLE to the owner to create a database for it, and to inherit
// the owner's rights to connect to a database nobody else may connect to and to harden it. It may do that because it made
// the role and so administers it. It holds the passwords of these roles in any case: nothing is gained that it did not have.
func (m *Manager) ensureMembership(ctx context.Context, c *pgx.Conn, role string) error {
	var super bool
	var version int
	if err := c.QueryRow(ctx, `select (select rolsuper from pg_roles where rolname = current_user), current_setting('server_version_num')::int`).Scan(&super, &version); err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	if super {
		return nil
	}
	grant := "GRANT %I TO CURRENT_USER"
	if version >= 160000 {
		grant = "GRANT %I TO CURRENT_USER WITH INHERIT TRUE, SET TRUE"
	}
	var stmt string
	if err := c.QueryRow(ctx, `select format($1::text, $2::text)`, grant, role).Scan(&stmt); err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	if _, err := c.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("userdb: granting the owner role to the account that makes the databases: %w", err)
	}
	return nil
}

func (m *Manager) ensureDatabase(ctx context.Context, c *pgx.Conn, dbName, role string) error {
	var exists bool
	if err := c.QueryRow(ctx, "select exists (select 1 from pg_database where datname = $1)", dbName).Scan(&exists); err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	if !exists {
		template := m.cfg.Template
		if template == "" {
			template = "template0"
		}
		stmt := fmt.Sprintf("CREATE DATABASE %s OWNER %s TEMPLATE %s ENCODING 'UTF8'", ident(dbName), ident(role), ident(template))
		if _, err := c.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("userdb: create database: %w", err)
		}
	}
	// Nobody else may even connect: not another user's role, not a role that exists for some other purpose.
	if _, err := c.Exec(ctx, fmt.Sprintf("REVOKE ALL ON DATABASE %s FROM PUBLIC", ident(dbName))); err != nil {
		return fmt.Errorf("userdb: revoke: %w", err)
	}
	if err := m.grantBackupConnect(ctx, c, dbName); err != nil {
		return err
	}
	if _, err := c.Exec(ctx, fmt.Sprintf("ALTER ROLE %s SET idle_in_transaction_session_timeout = '120s'", ident(role))); err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	return nil
}

// grantBackupConnect lets Config.BackupRole, when set, connect to dbName. Nothing else: the role reads with its own
// privileges (pg_read_all_data, granted outside this package), this only opens the door REVOKE ALL just shut.
func (m *Manager) grantBackupConnect(ctx context.Context, c *pgx.Conn, dbName string) error {
	if m.cfg.BackupRole == "" {
		return nil
	}
	if _, err := c.Exec(ctx, fmt.Sprintf("GRANT CONNECT ON DATABASE %s TO %s", ident(dbName), ident(m.cfg.BackupRole))); err != nil {
		return fmt.Errorf("userdb: granting the backup role connect: %w", err)
	}
	return nil
}

// extensions every user database has (03 §1). They need more rights than the user's role has, so the account that
// makes the database creates them.
var extensions = []string{"pg_trgm", "unaccent", "btree_gin", "citext", "pgcrypto", "vector", "ltree"}

func (m *Manager) ensureExtensions(ctx context.Context, dbName string) error {
	c, err := pgx.Connect(ctx, m.adminURL(dbName))
	if err != nil {
		return fmt.Errorf("userdb: connecting to make extensions: %w", err)
	}
	defer c.Close(context.WithoutCancel(ctx))
	for _, e := range extensions {
		if _, err := c.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS "+ident(e)); err != nil {
			return fmt.Errorf("userdb: extension %s: %w", e, err)
		}
	}
	return nil
}

// harden stops other roles from connecting to the control database, and, when asked to, to the server's shared
// databases. Their tables are not readable to those roles in any case; this closes the door as well. A failure only
// warns: the account may not own the database.
func (m *Manager) harden(ctx context.Context, c *pgx.Conn) {
	var name string
	if err := c.QueryRow(ctx, "select current_database()").Scan(&name); err != nil {
		return
	}
	targets := []string{name}
	if m.cfg.RevokeSharedDatabases {
		targets = append(targets, "postgres", "template1")
	}
	for _, t := range targets {
		if _, err := c.Exec(ctx, fmt.Sprintf("REVOKE CONNECT ON DATABASE %s FROM PUBLIC", ident(t))); err != nil {
			m.cfg.Log.Warn("userdb: could not revoke public access to a database", "database", t, "error", err)
		}
	}
	// Only the control database, not the shared ones above: a backup of postgres/template1 themselves is pointless.
	if err := m.grantBackupConnect(ctx, c, name); err != nil {
		m.cfg.Log.Warn("userdb: could not grant the backup role connect to the control database", "error", err)
	}
}

func (m *Manager) open(ctx context.Context, userID int64, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("userdb: %w", err)
	}
	cfg.MaxConns = m.cfg.MaxConns
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.ConnConfig.RuntimeParams["application_name"] = "frk-user-" + strconv.FormatInt(userID, 10)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("userdb: %w", err)
	}
	// The database must be this user's. The first time, the row is written; after that it must match.
	q := udb.New(pool)
	if err := q.SetOwner(ctx, userID); err != nil {
		pool.Close()
		return nil, fmt.Errorf("userdb: %w", err)
	}
	got, err := q.GetOwner(ctx)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("userdb: %w", err)
	}
	if got != userID {
		pool.Close()
		return nil, ErrWrongOwner
	}
	return pool, nil
}

// migrate applies the user schema as the user's own role and returns the newest version.
func migrate(ctx context.Context, dsn string) (int64, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return 0, fmt.Errorf("userdb: %w", err)
	}
	sqldb := stdlib.OpenDB(*cfg)
	defer sqldb.Close()
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return 0, err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, sqldb, sub)
	if err != nil {
		return 0, fmt.Errorf("userdb: %w", err)
	}
	if _, err := p.Up(ctx); err != nil {
		return 0, fmt.Errorf("userdb: migrate: %w", err)
	}
	v, err := p.GetDBVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("userdb: %w", err)
	}
	return v, nil
}

// SchemaVersion is the newest migration this build knows, for tests and diagnostics.
func SchemaVersion() (int64, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return 0, err
	}
	var newest int64
	for _, e := range entries {
		var v int64
		if _, err := fmt.Sscanf(e.Name(), "%d_", &v); err == nil && v > newest {
			newest = v
		}
	}
	return newest, nil
}

// Drop removes a user's database and role and forgets them, whatever state they are in. It is for erasing a user
// (GDPR) and for tests. Connections to the database are ended first.
func (m *Manager) Drop(ctx context.Context, userID int64) error {
	dbName, role := m.NamesOf(ctx, userID)
	m.mu.Lock()
	if p, ok := m.pools[userID]; ok {
		p.Close()
		delete(m.pools, userID)
	}
	m.mu.Unlock()
	lock, err := m.control.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	defer lock.Release()
	if _, err := lock.Exec(ctx, "select pg_advisory_lock($1)", m.lockKey(userID)); err != nil {
		return fmt.Errorf("userdb: %w", err)
	}
	defer func() {
		_, _ = lock.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", m.lockKey(userID))
	}()
	c := lock.Conn()
	if _, err := c.Exec(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", ident(dbName))); err != nil {
		return fmt.Errorf("userdb: drop database: %w", err)
	}
	if _, err := c.Exec(ctx, fmt.Sprintf("DROP ROLE IF EXISTS %s", ident(role))); err != nil {
		return fmt.Errorf("userdb: drop role: %w", err)
	}
	return m.q.DeleteUserDatabase(ctx, userID)
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

// urlFor is the control URL with this user's name, password and database.
func (m *Manager) urlFor(dbName, role, password string) string {
	u := *m.base
	u.User = url.UserPassword(role, password)
	u.Path = "/" + dbName
	u.RawPath = ""
	return u.String()
}

// adminURL is the control URL pointing at another database: the account that makes the database sets it up.
func (m *Manager) adminURL(dbName string) string {
	u := *m.base
	u.Path = "/" + dbName
	u.RawPath = ""
	return u.String()
}
