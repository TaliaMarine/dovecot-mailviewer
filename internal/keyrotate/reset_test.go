package keyrotate

import (
	"context"
	"errors"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
)

type fakeDrop struct {
	dropped []int64
	err     error
}

func (d *fakeDrop) Drop(_ context.Context, id int64) error {
	d.dropped = append(d.dropped, id)
	return d.err
}

func (f *fixture) rows(q string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// A lost master key is the case Reset is for: the new key cannot open what the old one wrapped.
func TestResetErasesWhatALostKeyLeavesUnreadable(t *testing.T) {
	f := newFixture(t, 2)
	ctx := context.Background()
	lost, other := f.ids[0], f.ids[1]
	for _, id := range f.ids {
		if _, err := f.pool.Exec(ctx, `insert into sessions (id_hash, user_id, csrf_secret, groups_checked_at, expires_at)
values (decode(lpad($1::bigint::text, 64, '0'), 'hex'), $1::bigint, 'x', now(), now() + interval '1 day')`, id); err != nil {
			t.Fatal(err)
		}
	}
	drop := &fakeDrop{}
	if err := Reset(ctx, f.pool, drop, crypto.NewKeyring(f.newK), lost, false); err != nil {
		t.Fatal(err)
	}
	if len(drop.dropped) != 1 || drop.dropped[0] != lost {
		t.Fatalf("its database is erased: %v", drop.dropped)
	}
	if n := f.rows("select count(*) from user_secrets where user_id = $1", lost); n != 0 {
		t.Fatalf("the stored secrets must be gone: %d", n)
	}
	if n := f.rows("select count(*) from sessions where user_id = $1", lost); n != 0 {
		t.Fatalf("the sessions must be gone: %d", n)
	}
	if n := f.rows("select count(*) from audit_log where action = 'keys.reset' and target_user_id = $1", lost); n != 1 {
		t.Fatalf("the reset is audited: %d", n)
	}
	// Somebody else is untouched.
	if n := f.rows("select count(*) from user_secrets where user_id = $1", other); n != 1 {
		t.Fatalf("another person's secrets must stay: %d", n)
	}
	if n := f.rows("select count(*) from sessions where user_id = $1", other); n != 1 {
		t.Fatalf("another person's sessions must stay: %d", n)
	}
	// Running it again finds nothing left to reset.
	if err := Reset(ctx, f.pool, drop, crypto.NewKeyring(f.newK), lost, false); !errors.Is(err, ErrNoSecrets) {
		t.Fatalf("the second run: %v", err)
	}
}

// With the right key there is nothing to reset, and nothing is erased by mistake.
func TestResetRefusesWhenTheKeyStillWorks(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	drop := &fakeDrop{}
	err := Reset(ctx, f.pool, drop, crypto.NewKeyring(f.oldK), f.ids[0], false)
	if !errors.Is(err, ErrKeyWorks) || len(drop.dropped) != 0 {
		t.Fatalf("%v, dropped %v", err, drop.dropped)
	}
	if n := f.rows("select count(*) from user_secrets where user_id = $1", f.ids[0]); n != 1 {
		t.Fatal("nothing may be erased")
	}
	if err := Reset(ctx, f.pool, drop, crypto.NewKeyring(f.oldK), f.ids[0], true); err != nil || len(drop.dropped) != 1 {
		t.Fatalf("force erases anyway: %v %v", err, drop.dropped)
	}
}

// If the database cannot be erased, the secrets stay, so the run can be repeated.
func TestResetKeepsTheSecretsWhenTheDatabaseCannotBeErased(t *testing.T) {
	f := newFixture(t, 1)
	drop := &fakeDrop{err: errors.New("server unreachable")}
	if err := Reset(context.Background(), f.pool, drop, crypto.NewKeyring(f.newK), f.ids[0], false); err == nil {
		t.Fatal("the failure must be reported")
	}
	if n := f.rows("select count(*) from user_secrets where user_id = $1", f.ids[0]); n != 1 {
		t.Fatal("the secrets must stay until the database is gone")
	}
}
