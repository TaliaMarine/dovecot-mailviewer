// Package keyrotate moves the stored data keys from one master key to another, and checks that they all open.
//
// Every user has a data key that encrypts their secrets. The master key only wraps that data key (02 §4), so
// rotating the master key means re-wrapping each user's data key, nothing more: the data key stays the same, so the
// stored mailbox password and every other sealed value remain valid and are never touched.
//
// The procedure (docs/spec/02 §4, runbook in docs/ops/keys.md):
//  1. Generate a new key. Start the app with it as FRK_MASTER_KEY_FILE and the old one in
//     FRK_MASTER_KEY_PREVIOUS_FILES. Everything old still opens, everything new is sealed with the new key.
//  2. Run `frk keys rotate`. It re-wraps every data key that is not yet under the new key.
//  3. `frk keys status` shows nothing left under the old key. Remove it from FRK_MASTER_KEY_PREVIOUS_FILES.
//
// Nothing here ever prints or logs key material, or any part of a secret.
package keyrotate

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

// ErrIncomplete means the run finished but something needs attention: a key that could not be opened or a row that
// changed under us. The report says which. Nothing that failed was modified.
var ErrIncomplete = errors.New("keyrotate: not everything could be processed")

// Fixed phrases, so a failure never carries anything from the data.
const (
	reasonUnknownKey = "wrapped under a master key that this process does not have (check FRK_MASTER_KEY_FILE and FRK_MASTER_KEY_PREVIOUS_FILES)"
	reasonDamaged    = "the wrapped data key is damaged or does not belong to this user"
	reasonPassword   = "the stored mailbox password cannot be opened with the data key"
	reasonDBPassword = "the stored password of the user's own database cannot be opened with the data key"
)

// Failure is one user whose data could not be processed.
type Failure struct {
	UserID int64
	Reason string
}

// KeyCount says how many users' data keys are wrapped under one master key.
type KeyCount struct {
	ID    string // the key's short id, hex
	Role  string // "primary", "previous" or "unknown"
	Count int
}

// Report is what a run found and did.
type Report struct {
	Total     int
	Keys      []KeyCount
	Current   int // already under the primary key
	Rewrapped int // re-wrapped (rotate), or would be (dry run)
	Raced     int // changed by someone else between reading and writing; run again
	// PasswordsChecked counts stored mailbox passwords opened with their data key (verify only).
	PasswordsChecked int
	// DatabasePasswordsChecked counts the sealed passwords of users' own databases that opened (verify only).
	DatabasePasswordsChecked int
	Failures                 []Failure
}

// Options tune a run.
type Options struct {
	// DryRun reports what would change and changes nothing.
	DryRun bool
	// BatchSize is how many users are read at a time.
	BatchSize int32

	// afterRead is called after a row was read and before it is written (tests make a concurrent change here).
	afterRead func(userID int64)
}

func (o Options) batch() int32 {
	if o.BatchSize < 1 {
		return 200
	}
	return o.BatchSize
}

type scanner struct {
	q    *db.Queries
	kr   *crypto.Keyring
	rep  Report
	byID map[string]*KeyCount
}

func newScanner(q *db.Queries, kr *crypto.Keyring) *scanner {
	return &scanner{q: q, kr: kr, byID: map[string]*KeyCount{}}
}

// count records which master key a wrapped data key is under.
func (s *scanner) count(wrapped []byte) {
	s.rep.Total++
	id, ok := crypto.KeyIDOf(wrapped)
	label, role := "invalid", "unknown"
	if ok {
		label = hex.EncodeToString(id[:])
		known, primary := s.kr.Knows(wrapped)
		switch {
		case primary:
			role = "primary"
		case known:
			role = "previous"
		}
	}
	kc := s.byID[label]
	if kc == nil {
		kc = &KeyCount{ID: label, Role: role}
		s.byID[label] = kc
	}
	kc.Count++
}

func (s *scanner) finish() Report {
	for _, kc := range s.byID {
		s.rep.Keys = append(s.rep.Keys, *kc)
	}
	order := map[string]int{"primary": 0, "previous": 1, "unknown": 2}
	sort.Slice(s.rep.Keys, func(i, j int) bool {
		a, b := s.rep.Keys[i], s.rep.Keys[j]
		return order[a.Role] < order[b.Role] || order[a.Role] == order[b.Role] && a.ID < b.ID
	})
	sort.Slice(s.rep.Failures, func(i, j int) bool { return s.rep.Failures[i].UserID < s.rep.Failures[j].UserID })
	return s.rep
}

func (s *scanner) fail(uid int64, reason string) {
	s.rep.Failures = append(s.rep.Failures, Failure{UserID: uid, Reason: reason})
}

// each calls fn for every user's secrets, a page at a time.
func (s *scanner) each(ctx context.Context, batch int32, fn func(db.ListSecretsForKeysRow) error) error {
	var after int64
	for {
		rows, err := s.q.ListSecretsForKeys(ctx, db.ListSecretsForKeysParams{UserID: after, Limit: batch})
		if err != nil {
			return fmt.Errorf("keyrotate: reading user secrets: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			if err := fn(r); err != nil {
				return err
			}
			after = r.UserID
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// unknownOrDamaged says why a wrapped key does not open: it names a master key we were not given (a configuration
// problem, fixable), or it is not a sealed value at all or fails its integrity check (damage).
func unknownOrDamaged(kr *crypto.Keyring, wrapped []byte) string {
	if _, sealed := crypto.KeyIDOf(wrapped); !sealed {
		return reasonDamaged
	}
	if known, _ := kr.Knows(wrapped); !known {
		return reasonUnknownKey
	}
	return reasonDamaged
}

// Status counts the wrapped data keys per master key. It changes nothing.
func Status(ctx context.Context, q *db.Queries, kr *crypto.Keyring, o Options) (Report, error) {
	s := newScanner(q, kr)
	err := s.each(ctx, o.batch(), func(r db.ListSecretsForKeysRow) error {
		s.count(r.WrappedDek)
		return nil
	})
	return s.finish(), err
}

// Rotate re-wraps every data key that is not under the primary key. It is safe to repeat and safe to interrupt:
// each user is one atomic update, written only if the stored value is still the one that was read. A key that
// cannot be opened is reported and left exactly as it was.
func Rotate(ctx context.Context, q *db.Queries, kr *crypto.Keyring, o Options) (Report, error) {
	s := newScanner(q, kr)
	err := s.each(ctx, o.batch(), func(r db.ListSecretsForKeysRow) error {
		s.count(r.WrappedDek)
		out, changed, err := kr.Rewrap(r.UserID, r.WrappedDek)
		switch {
		case err != nil:
			s.fail(r.UserID, unknownOrDamaged(kr, r.WrappedDek))
		case !changed:
			s.rep.Current++
		case o.DryRun:
			s.rep.Rewrapped++
		default:
			if o.afterRead != nil {
				o.afterRead(r.UserID)
			}
			n, err := q.RewrapDEK(ctx, db.RewrapDEKParams{UserID: r.UserID, WrappedDek: r.WrappedDek, WrappedDek_2: out})
			if err != nil {
				return fmt.Errorf("keyrotate: writing the new wrapped key: %w", err)
			}
			if n == 0 {
				s.rep.Raced++
			} else {
				s.rep.Rewrapped++
			}
		}
		return nil
	})
	rep := s.finish()
	if err != nil {
		return rep, err
	}
	if !o.DryRun {
		if aerr := audit(ctx, q, rep); aerr != nil {
			return rep, aerr
		}
	}
	if len(rep.Failures) > 0 || rep.Raced > 0 {
		return rep, ErrIncomplete
	}
	return rep, nil
}

// Verify opens every wrapped data key and every stored mailbox password with it. A backup restored somewhere else
// passes only if the backup and the master key together are enough to read the data (the restore drill).
func Verify(ctx context.Context, q *db.Queries, kr *crypto.Keyring, o Options) (Report, error) {
	s := newScanner(q, kr)
	err := s.each(ctx, o.batch(), func(r db.ListSecretsForKeysRow) error {
		s.count(r.WrappedDek)
		dek, err := kr.UnwrapDEK(r.UserID, r.WrappedDek)
		if err != nil {
			s.fail(r.UserID, unknownOrDamaged(kr, r.WrappedDek))
			return nil
		}
		if _, primary := kr.Knows(r.WrappedDek); primary {
			s.rep.Current++
		}
		if len(r.ImapPasswordEnc) > 0 {
			if _, err := kr.Open(dek, r.UserID, "imap-password", r.ImapPasswordEnc); err != nil {
				s.fail(r.UserID, reasonPassword)
				return nil
			}
			s.rep.PasswordsChecked++
		}
		if len(r.UserdbPasswordEnc) > 0 {
			if _, err := kr.Open(dek, r.UserID, "userdb-password", r.UserdbPasswordEnc); err != nil {
				s.fail(r.UserID, reasonDBPassword)
				return nil
			}
			s.rep.DatabasePasswordsChecked++
		}
		return nil
	})
	rep := s.finish()
	if err != nil {
		return rep, err
	}
	if len(rep.Failures) > 0 {
		return rep, ErrIncomplete
	}
	return rep, nil
}

// audit records that a rotation ran, with counts only.
func audit(ctx context.Context, q *db.Queries, rep Report) error {
	result := "ok"
	if len(rep.Failures) > 0 || rep.Raced > 0 {
		result = "partial"
	}
	details, _ := json.Marshal(map[string]int{"total": rep.Total, "rewrapped": rep.Rewrapped, "current": rep.Current, "raced": rep.Raced, "failed": len(rep.Failures)})
	return q.InsertAudit(ctx, db.InsertAuditParams{ActorKind: "system", Action: "keys.rotate", Result: result, Details: details})
}
