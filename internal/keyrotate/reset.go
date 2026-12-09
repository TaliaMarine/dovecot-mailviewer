package keyrotate

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
)

// Reset is the way back when a master key is lost (docs/ops/keys.md). Without the key a person's data key cannot be
// unwrapped, so their stored mailbox password and the password of their own database are unreadable and sign-in stops at
// "unwrap data key". Reset erases what cannot be read, and what depends on it, so that the next sign-in starts clean:
//
//   - the person's own database and its role (the mail index is rebuilt from the server by the next sync; what Franking
//     itself owns in it, such as lenses, ignore rules and read state, is lost),
//   - their sessions,
//   - their stored secrets: the wrapped data key and the mailbox password.
//
// The next sign-in makes a new data key under the current master key, and the mailbox is connected again.
//
// It refuses when the current key still opens the person's data key, because then nothing is lost and nothing needs
// resetting, unless force is set. The order makes a run that stopped halfway safe to run again: the database goes first,
// because it is the part that is kept in step with the secrets.

// ErrKeyWorks means the master key opens this person's data key: nothing to reset.
var ErrKeyWorks = errors.New("keyrotate: the master key opens this person's data key, so there is nothing to reset (force erases anyway)")

// ErrNoSecrets means the person has no stored secrets.
var ErrNoSecrets = errors.New("keyrotate: this person has no stored secrets")

// Dropper erases a person's own database and role (userdb.Manager is one).
type Dropper interface {
	Drop(ctx context.Context, userID int64) error
}

// Reset erases one person's secrets and database. It never prints or logs key material.
func Reset(ctx context.Context, pool *pgxpool.Pool, drop Dropper, kr *crypto.Keyring, userID int64, force bool) error {
	var wrapped []byte
	err := pool.QueryRow(ctx, "select wrapped_dek from user_secrets where user_id = $1", userID).Scan(&wrapped)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoSecrets
	}
	if err != nil {
		return err
	}
	if _, err := kr.UnwrapDEK(userID, wrapped); err == nil && !force {
		return ErrKeyWorks
	}
	if err := drop.Drop(ctx, userID); err != nil {
		return fmt.Errorf("erasing the person's database: %w", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	if _, err := tx.Exec(ctx, "delete from sessions where user_id = $1", userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "delete from user_secrets where user_id = $1", userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into audit_log (actor_kind, target_user_id, action, details)
values ('system', $1, 'keys.reset', jsonb_build_object('forced', $2::boolean))`, userID, force); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
