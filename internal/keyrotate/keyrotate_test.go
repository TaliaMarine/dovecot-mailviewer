package keyrotate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
)

type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	q     *db.Queries
	oldK  crypto.Key
	newK  crypto.Key
	deks  map[int64]crypto.Key
	pws   map[int64]string
	dbs   int // users with a database record
	ids   []int64
	apply *crypto.Keyring // the keyring a rotation runs with: new primary, old previous
}

func mustKey(t *testing.T) crypto.Key {
	t.Helper()
	k, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// newFixture makes n users the way the app does: a data key wrapped under the OLD master key, and for most of them a
// mailbox password sealed under that data key.
func newFixture(t *testing.T, n int) *fixture {
	t.Helper()
	_, pool := storetest.Migrated(t, "keys")
	f := &fixture{t: t, pool: pool, q: db.New(pool), oldK: mustKey(t), newK: mustKey(t), deks: map[int64]crypto.Key{}, pws: map[int64]string{}}
	old := crypto.NewKeyring(f.oldK)
	ctx := context.Background()
	for i := range n {
		var id int64
		if err := pool.QueryRow(ctx, `insert into users (oidc_issuer, oidc_sub, role) values ('https://idp.test', $1, 'user') returning id`, fmt.Sprintf("sub-%d", i)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		dek, wrapped, err := old.NewDEK(id)
		if err != nil {
			t.Fatal(err)
		}
		var sealed []byte
		if i%4 != 3 { // some users never connected a mailbox
			pw := fmt.Sprintf("mailbox-password-%d", i)
			if sealed, err = old.Seal(dek, id, "imap-password", []byte(pw)); err != nil {
				t.Fatal(err)
			}
			f.pws[id] = pw
		}
		if _, err := pool.Exec(ctx, `insert into user_secrets (user_id, wrapped_dek, imap_password_enc) values ($1,$2,$3)`, id, wrapped, sealed); err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 { // some users have their own database already
			enc, err := old.Seal(dek, id, "userdb-password", []byte("db-password"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `insert into user_databases (user_id, db_name, role_name, password_enc) values ($1,$2,$2,$3)`, id, fmt.Sprintf("frk_u%d", id), enc); err != nil {
				t.Fatal(err)
			}
			f.dbs++
		}
		f.deks[id] = dek
		f.ids = append(f.ids, id)
	}
	kr, err := crypto.NewKeyringWithPrevious(f.newK, f.oldK)
	if err != nil {
		t.Fatal(err)
	}
	f.apply = kr
	return f
}

func (f *fixture) wrapped(id int64) []byte {
	f.t.Helper()
	var w []byte
	if err := f.pool.QueryRow(context.Background(), `select wrapped_dek from user_secrets where user_id=$1`, id).Scan(&w); err != nil {
		f.t.Fatal(err)
	}
	return w
}

func (f *fixture) setWrapped(id int64, w []byte) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), `update user_secrets set wrapped_dek=$2 where user_id=$1`, id, w); err != nil {
		f.t.Fatal(err)
	}
}

func hexID(k crypto.Key) string { id := k.ID(); return fmt.Sprintf("%x", id[:]) }

func TestRotationMovesEveryUserToTheNewKeyAndLosesNothing(t *testing.T) {
	f := newFixture(t, 23) // more than a few batches
	ctx := context.Background()

	before, err := Status(ctx, f.q, f.apply, Options{BatchSize: 5})
	if err != nil || before.Total != 23 || len(before.Keys) != 1 || before.Keys[0].Role != "previous" || before.Keys[0].ID != hexID(f.oldK) || before.Keys[0].Count != 23 {
		t.Fatalf("before: %+v %v", before, err)
	}

	rep, err := Rotate(ctx, f.q, f.apply, Options{BatchSize: 5})
	if err != nil || rep.Rewrapped != 23 || rep.Current != 0 || rep.Raced != 0 || len(rep.Failures) != 0 {
		t.Fatalf("rotate: %+v %v", rep, err)
	}

	// The OLD key is no longer needed: a keyring with only the new one reads everything, and every secret that was
	// sealed under a data key is still there, because the data keys themselves did not change.
	only := crypto.NewKeyring(f.newK)
	for _, id := range f.ids {
		dek, err := only.UnwrapDEK(id, f.wrapped(id))
		if err != nil || dek != f.deks[id] {
			t.Fatalf("user %d: data key after rotation: %v", id, err)
		}
	}
	var sealedPws int
	rows, err := f.pool.Query(ctx, `select user_id, imap_password_enc from user_secrets where imap_password_enc is not null`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var enc []byte
		if err := rows.Scan(&id, &enc); err != nil {
			t.Fatal(err)
		}
		pw, err := only.Open(f.deks[id], id, "imap-password", enc)
		if err != nil || string(pw) != f.pws[id] {
			t.Fatalf("user %d: mailbox password after rotation: %q %v", id, pw, err)
		}
		sealedPws++
	}
	if sealedPws != len(f.pws) {
		t.Fatalf("passwords: %d of %d", sealedPws, len(f.pws))
	}
	// And the old key alone reads nothing any more: the rotation really moved them.
	if _, err := crypto.NewKeyring(f.oldK).UnwrapDEK(f.ids[0], f.wrapped(f.ids[0])); err == nil {
		t.Error("a data key is still wrapped under the old master key")
	}

	after, _ := Status(ctx, f.q, f.apply, Options{})
	if len(after.Keys) != 1 || after.Keys[0].Role != "primary" || after.Keys[0].Count != 23 {
		t.Errorf("after: %+v", after.Keys)
	}
	// The run is on record, with counts and nothing else.
	var n int
	var details string
	if err := f.pool.QueryRow(ctx, `select count(*), coalesce(max(details::text),'') from audit_log where action='keys.rotate' and actor_kind='system' and result='ok'`).Scan(&n, &details); err != nil || n != 1 {
		t.Fatalf("audit rows: %d %v", n, err)
	}
	if !strings.Contains(details, `"rewrapped": 23`) || strings.Contains(details, hexID(f.oldK)) || strings.Contains(details, hexID(f.newK)) {
		t.Errorf("audit details: %s", details)
	}
}

func TestRotatingAgainChangesNothing(t *testing.T) {
	f := newFixture(t, 9)
	ctx := context.Background()
	if _, err := Rotate(ctx, f.q, f.apply, Options{}); err != nil {
		t.Fatal(err)
	}
	snap := map[int64]string{}
	for _, id := range f.ids {
		snap[id] = string(f.wrapped(id))
	}
	rep, err := Rotate(ctx, f.q, f.apply, Options{})
	if err != nil || rep.Rewrapped != 0 || rep.Current != 9 {
		t.Fatalf("second run: %+v %v", rep, err)
	}
	for _, id := range f.ids {
		if string(f.wrapped(id)) != snap[id] {
			t.Errorf("user %d: a current key was rewritten", id)
		}
	}
}

func TestADryRunReportsAndChangesNothing(t *testing.T) {
	f := newFixture(t, 6)
	ctx := context.Background()
	snap := map[int64]string{}
	for _, id := range f.ids {
		snap[id] = string(f.wrapped(id))
	}
	rep, err := Rotate(ctx, f.q, f.apply, Options{DryRun: true})
	if err != nil || rep.Rewrapped != 6 {
		t.Fatalf("%+v %v", rep, err)
	}
	for _, id := range f.ids {
		if string(f.wrapped(id)) != snap[id] {
			t.Errorf("user %d: a dry run wrote", id)
		}
	}
	var n int
	_ = f.pool.QueryRow(ctx, `select count(*) from audit_log where action='keys.rotate'`).Scan(&n)
	if n != 0 {
		t.Error("a dry run was recorded as a rotation")
	}
}

func TestWhatCannotBeOpenedIsReportedAndLeftAlone(t *testing.T) {
	f := newFixture(t, 8)
	ctx := context.Background()
	stranger := crypto.NewKeyring(mustKey(t))
	_, foreign, _ := stranger.NewDEK(f.ids[1]) // wrapped under a key nobody gave us
	f.setWrapped(f.ids[1], foreign)
	f.setWrapped(f.ids[2], []byte("not a sealed value"))
	// Wrapped for a different user: the key is ours but it was copied into the wrong row.
	_, other, _ := crypto.NewKeyring(f.oldK).NewDEK(f.ids[0])
	f.setWrapped(f.ids[3], other)
	before := map[int64]string{}
	for _, id := range []int64{f.ids[1], f.ids[2], f.ids[3]} {
		before[id] = string(f.wrapped(id))
	}

	rep, err := Rotate(ctx, f.q, f.apply, Options{BatchSize: 3})
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want ErrIncomplete so the command exits non-zero", err)
	}
	if rep.Rewrapped != 5 || len(rep.Failures) != 3 {
		t.Fatalf("one bad row must not stop the others: %+v", rep)
	}
	got := map[int64]string{}
	for _, fl := range rep.Failures {
		got[fl.UserID] = fl.Reason
	}
	if !strings.Contains(got[f.ids[1]], "does not have") || !strings.Contains(got[f.ids[2]], "damaged") || !strings.Contains(got[f.ids[3]], "damaged") {
		t.Errorf("reasons: %v", got)
	}
	for id, b := range before {
		if string(f.wrapped(id)) != b {
			t.Errorf("user %d: a row that could not be opened was modified", id)
		}
	}
	// The healthy users were rotated.
	only := crypto.NewKeyring(f.newK)
	for _, id := range []int64{f.ids[0], f.ids[4], f.ids[7]} {
		if _, err := only.UnwrapDEK(id, f.wrapped(id)); err != nil {
			t.Errorf("user %d was not rotated: %v", id, err)
		}
	}
	// Failures name the user and a fixed phrase, never key material.
	for _, fl := range rep.Failures {
		if strings.Contains(fl.Reason, hexID(f.oldK)) || strings.Contains(fl.Reason, "mailbox-password") {
			t.Errorf("a failure leaks: %q", fl.Reason)
		}
	}
	var res string
	_ = f.pool.QueryRow(ctx, `select result from audit_log where action='keys.rotate'`).Scan(&res)
	if res != "partial" {
		t.Errorf("audit result %q, want partial", res)
	}
}

func TestAConcurrentChangeIsNeverOverwritten(t *testing.T) {
	f := newFixture(t, 4)
	ctx := context.Background()
	victim := f.ids[2]
	// Between the read and the write, something else (a user re-keyed, a restore) changes the row.
	_, replacement, _ := crypto.NewKeyring(f.oldK).NewDEK(victim)
	rep, err := Rotate(ctx, f.q, f.apply, Options{BatchSize: 10, afterRead: func(id int64) {
		if id == victim {
			f.setWrapped(id, replacement)
		}
	}})
	if !errors.Is(err, ErrIncomplete) || rep.Raced != 1 || rep.Rewrapped != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	if string(f.wrapped(victim)) != string(replacement) {
		t.Error("the rotation overwrote a value that changed after it was read")
	}
	// Running again finishes the job.
	rep, err = Rotate(ctx, f.q, f.apply, Options{})
	if err != nil || rep.Rewrapped != 1 || rep.Current != 3 {
		t.Fatalf("second run: %+v %v", rep, err)
	}
}

func TestVerifyOpensEveryKeyAndEveryStoredPassword(t *testing.T) {
	f := newFixture(t, 12)
	ctx := context.Background()
	rep, err := Verify(ctx, f.q, f.apply, Options{BatchSize: 4})
	if err != nil || rep.Total != 12 || rep.PasswordsChecked != len(f.pws) || rep.DatabasePasswordsChecked != f.dbs || f.dbs == 0 || len(rep.Failures) != 0 {
		t.Fatalf("healthy: %+v %v", rep, err)
	}

	// The master key is lost or the wrong one is configured: every user fails, none of them silently.
	wrong := crypto.NewKeyring(mustKey(t))
	rep, err = Verify(ctx, f.q, wrong, Options{})
	if !errors.Is(err, ErrIncomplete) || len(rep.Failures) != 12 || rep.PasswordsChecked != 0 {
		t.Fatalf("wrong key: %+v %v", rep, err)
	}
	if rep.Keys[0].Role != "unknown" {
		t.Errorf("the report should say the keys are unknown: %+v", rep.Keys)
	}

	// The sealed password of a user's own database that does not open: a restored database that cannot be reached.
	if _, err := f.pool.Exec(ctx, `update user_databases set password_enc = '\x0102030405'::bytea where user_id = $1`, f.ids[0]); err != nil {
		t.Fatal(err)
	}
	rep, err = Verify(ctx, f.q, f.apply, Options{})
	if !errors.Is(err, ErrIncomplete) || len(rep.Failures) != 1 || rep.Failures[0].UserID != f.ids[0] || !strings.Contains(rep.Failures[0].Reason, "own database") {
		t.Fatalf("damaged database password: %+v %v", rep, err)
	}
	// A stored password that does not open with its data key (a damaged backup).
	id := f.ids[0]
	if _, err := f.pool.Exec(ctx, `update user_secrets set imap_password_enc = '\x0102030405'::bytea where user_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	rep, err = Verify(ctx, f.q, f.apply, Options{})
	if !errors.Is(err, ErrIncomplete) || len(rep.Failures) != 1 || rep.Failures[0].UserID != id || !strings.Contains(rep.Failures[0].Reason, "mailbox password") {
		t.Fatalf("damaged password: %+v %v", rep, err)
	}
}

func TestAnEmptyDatabaseRotatesToNothing(t *testing.T) {
	_, pool := storetest.Migrated(t, "keys")
	kr := crypto.NewKeyring(mustKey(t))
	rep, err := Rotate(context.Background(), db.New(pool), kr, Options{})
	if err != nil || rep.Total != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
}
