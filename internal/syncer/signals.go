package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/bundles"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
)

// Header signals for mail that was indexed before the scorer existed (docs/spec/06 §2). New mail gets its signals in the
// metadata pass, in the same fetch. Older mail has none (NULL), and this job gives it its signals by asking the server for
// just the headers and the structure of each message: BODY.PEEK[HEADER.FIELDS (...)], BODYSTRUCTURE and the envelope. That is
// what the metadata pass costs, and a fraction of what the text pass costs (a whole message, its attachments read and OCR'd): a
// re-read like migration 00011's would download every message again to learn a handful of header facts, and text.go does not
// keep headers. The job is idempotent and resumes by itself: it only looks at messages whose signals are still NULL.

// SignalsArgs reads the missing header signals of one user's mail.
type SignalsArgs struct {
	UserID int64 `json:"user_id"`
}

func (SignalsArgs) Kind() string { return "header_signals" }

func (SignalsArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 3, UniqueOpts: unique()}
}

type signalsWorker struct {
	river.WorkerDefaults[SignalsArgs]
	sy  *Syncer
	log *slog.Logger
}

func (w *signalsWorker) Timeout(*river.Job[SignalsArgs]) time.Duration { return LongJob }

func (w *signalsWorker) Work(ctx context.Context, job *river.Job[SignalsArgs]) error {
	n, err := w.sy.BackfillSignals(ctx, job.Args.UserID)
	if n > 0 {
		w.log.InfoContext(ctx, "header signals read", "user", job.Args.UserID, "messages", n)
		if qerr := EnqueueBundles(ctx, river.ClientFromContext[pgx.Tx](ctx), job.Args.UserID); qerr != nil && err == nil {
			err = qerr
		}
	}
	if err != nil && permanent(err) {
		return river.JobCancel(err)
	}
	return err
}

// EnqueueSignals queues the reading of a user's missing header signals. It does nothing if one is waiting or running.
func EnqueueSignals(ctx context.Context, c *river.Client[pgx.Tx], userID int64) error {
	_, err := c.Insert(ctx, SignalsArgs{UserID: userID}, nil)
	return err
}

// signalSource is the part of a session that reads header signals. It is not part of Source: a fake that does not need it
// need not have it.
type signalSource interface {
	Signals(ctx context.Context, uids []uint32) ([]imap.SignalSet, error)
}

// errNoSignals means the connection cannot read header signals.
var errNoSignals = errors.New("syncer: this connection cannot read header signals")

// signalChunk is how many messages are looked up, and asked about, at a time.
const signalChunk = 2000

type signalTarget struct {
	id          int64
	mailbox     string
	uidvalidity int64
	uid         uint32
}

// BackfillSignals gives every message whose signals are not known its signals, from the server, in the order of their ids. A message the server no longer has gets the signal "unknown", so that it is not asked for again; one whose
// folder was renumbered since is left for the next pass. It returns how many messages it gave signals to.
func (s *Syncer) BackfillSignals(ctx context.Context, userID int64) (int, error) {
	pool, err := s.users.For(ctx, userID)
	if err != nil {
		return 0, err
	}
	done, after := 0, int64(0)
	for ctx.Err() == nil {
		targets, err := signalTargets(ctx, pool, after, signalChunk)
		if err != nil {
			return done, err
		}
		if len(targets) == 0 {
			return done, nil
		}
		after = targets[len(targets)-1].id
		n, err := s.readSignals(ctx, pool, userID, targets)
		done += n
		if err != nil {
			return done, err
		}
	}
	return done, ctx.Err()
}

// signalTargets lists messages whose signals are not known, with the copy to ask about (the one in the inbox, else the newest).
func signalTargets(ctx context.Context, pool *pgxpool.Pool, after int64, limit int) ([]signalTarget, error) {
	rows, err := pool.Query(ctx, `
select c.id, loc.name, loc.uidvalidity, loc.uid
from contents c
join lateral (
  select m.name, l.uidvalidity, l.uid from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by m.name = 'INBOX' desc, l.internal_date desc limit 1
) loc on true
where c.hdr_signals is null and c.state <> 'removed' and c.id > $1
order by c.id limit $2`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []signalTarget
	for rows.Next() {
		var t signalTarget
		if err := rows.Scan(&t.id, &t.mailbox, &t.uidvalidity, &t.uid); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// readSignals asks the server about one chunk of messages, folder by folder, and stores what it says.
func (s *Syncer) readSignals(ctx context.Context, pool *pgxpool.Pool, userID int64, targets []signalTarget) (int, error) {
	byMailbox := map[string][]signalTarget{}
	var order []string
	for _, t := range targets {
		if _, ok := byMailbox[t.mailbox]; !ok {
			order = append(order, t.mailbox)
		}
		byMailbox[t.mailbox] = append(byMailbox[t.mailbox], t)
	}
	stored := 0
	err := s.conn.Do(ctx, userID, func(src Source) error {
		ss, ok := src.(signalSource)
		if !ok {
			return errNoSignals
		}
		for _, name := range order {
			group := byMailbox[name]
			st, err := src.Examine(ctx, name)
			if err != nil {
				return err
			}
			var rows []signalRow
			for i := 0; i < len(group); i += s.cfg.BatchSize {
				part := group[i:min(i+s.cfg.BatchSize, len(group))]
				var uids []uint32
				idOf := map[uint32]int64{}
				for _, t := range part {
					if t.uidvalidity != int64(st.UIDValidity) {
						continue // the folder was renumbered since the index looked: the next pass sorts that out
					}
					uids = append(uids, t.uid)
					idOf[t.uid] = t.id
				}
				sets, err := ss.Signals(ctx, uids)
				if err != nil {
					return err
				}
				for _, set := range sets {
					if id, ok := idOf[set.UID]; ok {
						rows = append(rows, signalRow{ID: id, Signals: nonNil(set.Signals)})
						delete(idOf, set.UID)
					}
				}
				for _, id := range idOf { // asked for, and not there: expunged since
					rows = append(rows, signalRow{ID: id, Signals: []string{bundles.SigUnknown}})
				}
			}
			n, err := storeSignals(ctx, pool, rows)
			if err != nil {
				return err
			}
			stored += n
		}
		return nil
	})
	return stored, err
}

type signalRow struct {
	ID      int64    `json:"id"`
	Signals []string `json:"signals"`
}

// storeSignals writes signals to the messages that still have none.
func storeSignals(ctx context.Context, pool *pgxpool.Pool, rows []signalRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	j, err := json.Marshal(rows)
	if err != nil {
		return 0, err
	}
	tag, err := pool.Exec(ctx, `
update contents c set hdr_signals = x.signals
from jsonb_to_recordset($1::jsonb) as x(id bigint, signals text[])
where c.id = x.id and c.hdr_signals is null`, j)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
