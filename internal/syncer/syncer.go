// Package syncer mirrors a user's Dovecot mailbox into the user's own database (04 §3).
//
// It only ever reads from IMAP. A pass over one mailbox compares what the server has with what the index holds:
//
//   - UIDs on the server that the index lacks are fetched, newest first, in batches that are each one transaction,
//     so the newest mail is searchable first and a pass that is interrupted loses nothing;
//   - UIDs the index holds that the server no longer lists were expunged, and a message left with no copy becomes a
//     tombstone;
//   - flags that changed since the last pass are updated (CONDSTORE), or all of them are compared when the server
//     has no CONDSTORE;
//   - a changed UIDVALIDITY means every UID the index knew is meaningless, so they are dropped and the mailbox is
//     fetched again. Messages that exist in other folders, or come back, are matched by their Message-ID.
//
// There are no checkpoints to keep: the difference between the server and the index is the progress, so a pass can
// be stopped anywhere, repeated, or run twice at once (an advisory lock keeps it to one) without harm.
package syncer

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

// Source is the part of an IMAP session that the sync reads from. *imap.Session is one.
type Source interface {
	Mailboxes(ctx context.Context) ([]imap.Mailbox, error)
	Examine(ctx context.Context, mailbox string) (imap.MailboxState, error)
	AllUIDs(ctx context.Context) ([]uint32, error)
	Meta(ctx context.Context, uids []uint32) ([]imap.Meta, error)
	FlagsSince(ctx context.Context, modseq uint64) ([]imap.FlagState, error)
	Bodies(ctx context.Context, uids []uint32) ([]imap.Body, error)
}

// Connector lends a Source for one user. The IMAP pool is one: it reconnects, serialises a user's work, and never
// retries a wrong password.
type Connector interface {
	Do(ctx context.Context, userID int64, fn func(Source) error) error
}

// FromSessions adapts any function that lends an IMAP session, such as the mailbox service's Background.
func FromSessions(do func(ctx context.Context, userID int64, fn func(*imap.Session) error) error) Connector {
	return sessionConnector(do)
}

type sessionConnector func(ctx context.Context, userID int64, fn func(*imap.Session) error) error

func (c sessionConnector) Do(ctx context.Context, userID int64, fn func(Source) error) error {
	return c(ctx, userID, func(s *imap.Session) error { return fn(s) })
}

// FromPool adapts an IMAP pool to a Connector.
func FromPool(p *imap.Pool) Connector { return poolConnector{p} }

type poolConnector struct{ p *imap.Pool }

func (c poolConnector) Do(ctx context.Context, userID int64, fn func(Source) error) error {
	return c.p.Do(ctx, userID, func(s *imap.Session) error { return fn(s) })
}

// Config configures a Syncer.
type Config struct {
	// BatchSize is how many messages are fetched and stored at a time. Default 200.
	BatchSize int
	Log       *slog.Logger
	// afterBatch is called after each batch of metadata is stored. Tests stop a pass here.
	afterBatch func(done int)
	// afterText is called after each batch of text is stored, with the texts read so far in the pass.
	afterText func(done int)
	// Extractor reads the text of attachments. Nil makes one that finds pdftotext on the PATH, if there is one.
	Extractor *extract.Extractor
	// ExtractWorkers is how many messages of a batch are read at once. Default 4.
	ExtractWorkers int
	// OCR reads pictures and scanned PDFs. Nil turns OCR off: those attachments stay "waiting for OCR".
	OCR *extract.OCR
	// OCRParallel is how many messages the OCR job reads at once. Default 2.
	OCRParallel int
}

// Syncer mirrors mailboxes. It is safe for concurrent use.
type Syncer struct {
	users *userdb.Manager
	conn  Connector
	cfg   Config
}

// New creates a Syncer.
func New(users *userdb.Manager, conn Connector, cfg Config) *Syncer {
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 200
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.OCRParallel <= 0 {
		cfg.OCRParallel = 2
	}
	if cfg.ExtractWorkers <= 0 {
		cfg.ExtractWorkers = 4
	}
	if cfg.Extractor == nil {
		cfg.Extractor = extract.New("")
	}
	return &Syncer{users: users, conn: conn, cfg: cfg}
}

// Errors.
var (
	// ErrBusy means another pass over the same mailbox is running.
	ErrBusy = errors.New("syncer: this mailbox is already being synced")
	// ErrUnknownMailbox means Discover has not seen the mailbox.
	ErrUnknownMailbox = errors.New("syncer: unknown mailbox: discover first")
)

// MailboxRef names a mailbox that should be synced.
type MailboxRef struct {
	Name       string
	SpecialUse string
	Excluded   bool
}

// Discover lists the user's folders on the server and records them. It returns the ones to sync.
func (s *Syncer) Discover(ctx context.Context, userID int64) ([]MailboxRef, error) {
	q, err := s.users.Queries(ctx, userID)
	if err != nil {
		return nil, err
	}
	var listed []imap.Mailbox
	if err := s.conn.Do(ctx, userID, func(src Source) error {
		var err error
		listed, err = src.Mailboxes(ctx)
		return err
	}); err != nil {
		return nil, err
	}
	var names []string
	var out []MailboxRef
	for _, m := range listed {
		if !m.Selectable {
			continue
		}
		names = append(names, m.Name)
		row, err := q.UpsertMailbox(ctx, udb.UpsertMailboxParams{
			Name: m.Name, Delimiter: strPtr(m.Delimiter), SpecialUse: strPtr(m.SpecialUse), Messages: int32(m.Messages), Unseen: int32(m.Unseen),
		})
		if err != nil {
			return nil, err
		}
		if !row.Excluded {
			out = append(out, MailboxRef{Name: m.Name, SpecialUse: m.SpecialUse})
		}
	}
	if names == nil {
		names = []string{}
	}
	if err := q.MarkMailboxesGone(ctx, names); err != nil {
		return nil, err
	}
	return out, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Result says what one pass did.
type Result struct {
	Added        int  // messages whose metadata was fetched
	Read         int  // messages whose text was read
	Expunged     int  // copies that are gone from the server
	FlagsChanged int  // copies whose flags changed
	Reset        bool // the server's UIDVALIDITY changed
	Tombstoned   int  // messages left with no copy
}

// SyncMailbox brings the index of one mailbox up to date with the server.
func (s *Syncer) SyncMailbox(ctx context.Context, userID int64, name string) (res Result, err error) {
	pool, err := s.users.For(ctx, userID)
	if err != nil {
		return res, err
	}
	q := udb.New(pool)
	mb, err := q.GetMailbox(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, ErrUnknownMailbox
	}
	if err != nil {
		return res, err
	}

	// One pass per mailbox at a time, across processes.
	lock, err := pool.Acquire(ctx)
	if err != nil {
		return res, err
	}
	defer lock.Release()
	var got bool
	if err := lock.QueryRow(ctx, "select pg_try_advisory_lock($1)", mb.ID).Scan(&got); err != nil {
		return res, err
	}
	if !got {
		return res, ErrBusy
	}
	defer func() { _, _ = lock.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", mb.ID) }()

	if err := q.BeginMailboxSync(ctx, mb.ID); err != nil {
		return res, err
	}
	defer func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			_ = q.FailMailboxSync(context.WithoutCancel(ctx), udb.FailMailboxSyncParams{ID: mb.ID, LastError: strPtr(shorten(err))})
		}
	}()

	err = s.conn.Do(ctx, userID, func(src Source) error {
		var e error
		res, e = s.pass(ctx, pool, q, mb, src)
		return e
	})
	return res, err
}

// shorten keeps an error's text short enough to show a person, and never includes more than the first line.
func shorten(err error) string {
	m, _, _ := strings.Cut(err.Error(), "\n")
	if len(m) > 300 {
		m = m[:300]
	}
	return m
}

func (s *Syncer) pass(ctx context.Context, pool *pgxpool.Pool, q *udb.Queries, mb udb.Mailbox, src Source) (res Result, err error) {
	st, err := src.Examine(ctx, mb.Name)
	if err != nil {
		return res, err
	}
	validity := int64(st.UIDValidity)
	touched := map[int64]bool{} // messages that may have lost their last copy

	// A different UIDVALIDITY: the UIDs the index holds mean nothing now.
	if mb.Uidvalidity != nil && *mb.Uidvalidity != validity {
		res.Reset = true
		if err := s.dropMailbox(ctx, pool, mb.ID, touched); err != nil {
			return res, err
		}
		mb.HighestModseq = nil
	}

	server, err := src.AllUIDs(ctx)
	if err != nil {
		return res, err
	}
	knownRows, err := q.LiveUIDs(ctx, udb.LiveUIDsParams{MailboxID: mb.ID, Uidvalidity: validity})
	if err != nil {
		return res, err
	}
	known := make([]uint32, len(knownRows))
	for i, u := range knownRows {
		known[i] = uint32(u)
	}
	fresh, gone := diff(server, known)

	// New messages, newest first.
	if err := q.SetMailboxProgress(ctx, udb.SetMailboxProgressParams{ID: mb.ID, Pending: int32(len(fresh))}); err != nil {
		return res, err
	}
	for i := 0; i < len(fresh); i += s.cfg.BatchSize {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		batch := fresh[i:min(i+s.cfg.BatchSize, len(fresh))]
		metas, err := src.Meta(ctx, batch)
		if err != nil {
			return res, err
		}
		if err := store(ctx, pool, mb.ID, validity, metas); err != nil {
			return res, err
		}
		res.Added += len(metas)
		s.progress("indexing", mb.Name, res.Added, len(fresh))
		if err := q.SetMailboxProgress(ctx, udb.SetMailboxProgressParams{ID: mb.ID, Pending: int32(len(fresh) - i - len(batch))}); err != nil {
			return res, err
		}
		if s.cfg.afterBatch != nil {
			s.cfg.afterBatch(res.Added)
		}
	}

	// Copies the server no longer has.
	if len(gone) > 0 {
		ids, err := q.ExpungeLocations(ctx, udb.ExpungeLocationsParams{MailboxID: mb.ID, Uidvalidity: validity, Column3: toInt64(gone)})
		if err != nil {
			return res, err
		}
		res.Expunged = len(ids)
		for _, id := range ids {
			touched[id] = true
		}
	}
	if len(touched) > 0 {
		ids := make([]int64, 0, len(touched))
		for id := range touched {
			ids = append(ids, id)
		}
		n, err := q.TombstoneOrphans(ctx, ids)
		if err != nil {
			return res, err
		}
		res.Tombstoned = int(n)
	}

	// Flags of the copies that were already known.
	if len(known) > 0 && !res.Reset {
		var since uint64
		if mb.HighestModseq != nil && st.HighestModSeq > 0 {
			since = uint64(*mb.HighestModseq)
		}
		changed, err := src.FlagsSince(ctx, since)
		if err != nil {
			return res, err
		}
		present := toSet(known)
		var upd []imap.FlagState
		for _, f := range changed {
			if present[f.UID] { // new messages brought their flags along; gone ones are handled above
				upd = append(upd, f)
			}
		}
		n, err := updateFlags(ctx, pool, mb.ID, validity, upd)
		if err != nil {
			return res, err
		}
		res.FlagsChanged = n
	}

	// The text of the messages that have none yet, after their metadata (the second pass of 04 §3).
	read, err := s.textPass(ctx, pool, q, mb, validity, src)
	res.Read = read
	if err != nil {
		return res, err
	}

	// Conversations: only new messages can join or start one, so a pass that added none leaves the threads as they are,
	// unless some message has no thread yet (an index built before threads existed).
	var unthreaded bool
	if err := pool.QueryRow(ctx, "select exists (select 1 from contents where thread_id is null)").Scan(&unthreaded); err != nil {
		return res, err
	}
	if res.Added > 0 || unthreaded {
		if _, err := RebuildThreads(ctx, pool); err != nil {
			return res, err
		}
	}

	modseq := int64(st.HighestModSeq)
	err = q.FinishMailboxSync(ctx, udb.FinishMailboxSyncParams{
		ID: mb.ID, Uidvalidity: &validity, Uidnext: ptr(int64(st.UIDNext)), HighestModseq: ptr(modseq),
	})
	return res, err
}

func ptr[T any](v T) *T { return &v }

// diff returns the UIDs the server has and the index lacks (newest first), and the ones the index holds that the
// server no longer lists. Both inputs are ascending.
func diff(server, known []uint32) (fresh, gone []uint32) {
	have := toSet(known)
	on := toSet(server)
	for i := len(server) - 1; i >= 0; i-- {
		if !have[server[i]] {
			fresh = append(fresh, server[i])
		}
	}
	for _, u := range known {
		if !on[u] {
			gone = append(gone, u)
		}
	}
	return fresh, gone
}

func toSet(a []uint32) map[uint32]bool {
	m := make(map[uint32]bool, len(a))
	for _, u := range a {
		m[u] = true
	}
	return m
}

func toInt64(a []uint32) []int64 {
	out := make([]int64, len(a))
	for i, u := range a {
		out[i] = int64(u)
	}
	return out
}

// dropMailbox forgets every location of a mailbox, remembering which messages they were copies of.
func (s *Syncer) dropMailbox(ctx context.Context, pool *pgxpool.Pool, mailboxID int64, touched map[int64]bool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	rows, err := tx.Query(ctx, "select distinct content_id from message_locations where mailbox_id = $1", mailboxID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		touched[id] = true
	}
	rows.Close()
	if err := udb.New(tx).ResetMailbox(ctx, mailboxID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// sortedFlags splits the flags the server gave into system flags and keywords, each sorted, so two copies of the
// same state compare equal.
func sortedFlags(in []string) (flags, keywords []string) {
	flags, keywords = []string{}, []string{}
	for _, f := range in {
		if strings.HasPrefix(f, `\`) {
			flags = append(flags, f)
		} else {
			keywords = append(keywords, f)
		}
	}
	slices.Sort(flags)
	slices.Sort(keywords)
	return flags, keywords
}

// MailboxStatus says how far the index of one folder is.
type MailboxStatus struct {
	Name         string
	SpecialUse   string
	State        string // new, syncing, ready or error
	Indexed      int    // messages the index holds
	OnServer     int    // messages the server held when last looked at
	Pending      int    // still to fetch in the running pass
	TextPending  int    // messages whose metadata is in but whose text is not yet read
	LastSyncedAt *time.Time
	Failing      bool
	Excluded     bool
}

// Status reports the state of the index of every folder of a user, for the "index is still being built" notice. It
// never contacts Dovecot.
func (s *Syncer) Status(ctx context.Context, userID int64) ([]MailboxStatus, error) {
	q, err := s.users.Queries(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListMailboxStatus(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MailboxStatus, 0, len(rows))
	for _, r := range rows {
		m := MailboxStatus{Name: r.Name, State: r.SyncState, Indexed: int(r.Indexed), OnServer: int(r.OnServer), Pending: int(r.Pending),
			TextPending:  int(r.TextPending),
			LastSyncedAt: r.LastSyncedAt, Failing: r.Failing, Excluded: r.Excluded}
		if r.SpecialUse != nil {
			m.SpecialUse = *r.SpecialUse
		}
		out = append(out, m)
	}
	return out, nil
}

// progress says, at Info, how far a long pass has got, so that a folder of thousands of messages is not silent until it ends.
// It speaks about once for every 1,000 messages and at the end, never for each batch of a short pass.
func (s *Syncer) progress(stage, mailbox string, done, total int) {
	if total < 1000 {
		return
	}
	if done == total || done/1000 != (done-s.cfg.BatchSize)/1000 {
		s.cfg.Log.Info("pass progress", "stage", stage, "mailbox", mailbox, "done", done, "of", total)
	}
}
