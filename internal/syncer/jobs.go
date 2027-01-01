package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/jobs"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

// Queue is the River queue of the sync jobs. It is separate from the default one so that a big first sync cannot
// delay anything else, and is kept small so that Dovecot is never overloaded (04 §1).
const Queue = "sync"

// PollEvery is how often every connected mailbox is looked at again: the fallback for mail that arrives without the
// watcher noticing (04 §3).
const PollEvery = 2 * time.Minute

// Jobs are "whole user" and "one mailbox" passes. A user pass lists the folders and queues a mailbox pass for each,
// the INBOX first, so that they run side by side up to the queue's limit and one failing folder retries alone.

// UserArgs queues a pass over every folder of one user.
type UserArgs struct {
	UserID int64 `json:"user_id"`
}

func (UserArgs) Kind() string { return "sync_user" }

func (UserArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 5, UniqueOpts: unique()}
}

// MailboxArgs is one pass over one folder.
type MailboxArgs struct {
	UserID  int64  `json:"user_id"`
	Mailbox string `json:"mailbox"`
}

func (MailboxArgs) Kind() string { return "sync_mailbox" }

func (MailboxArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 5, UniqueOpts: unique()}
}

// PollArgs queues a user pass for everybody whose mailbox is connected.
type PollArgs struct{}

func (PollArgs) Kind() string { return "sync_poll" }

func (PollArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 1, UniqueOpts: unique()}
}

// RulesArgs applies a user's rules to the mail that has come since they last ran (docs/spec/06 §3).
type RulesArgs struct {
	UserID int64 `json:"user_id"`
}

func (RulesArgs) Kind() string { return "apply_rules" }

func (RulesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 3, UniqueOpts: unique()}
}

type rulesWorker struct {
	river.WorkerDefaults[RulesArgs]
	sy  *Syncer
	log *slog.Logger
}

func (w *rulesWorker) Work(ctx context.Context, job *river.Job[RulesArgs]) error {
	n, err := w.sy.searchSvc().RunAutoRules(ctx, job.Args.UserID)
	if n > 0 {
		w.log.InfoContext(ctx, "rules applied", "user", job.Args.UserID, "messages", n)
	}
	return err
}

// BundlesArgs sorts a user's mail into bundles (docs/spec/06 §2).
type BundlesArgs struct {
	UserID int64 `json:"user_id"`
}

func (BundlesArgs) Kind() string { return "score_bundles" }

func (BundlesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 3, UniqueOpts: unique()}
}

type bundlesWorker struct {
	river.WorkerDefaults[BundlesArgs]
	sy  *Syncer
	log *slog.Logger
}

// The first scoring of a whole archive is long, and stops where it is when it is cut off.
func (w *bundlesWorker) Timeout(*river.Job[BundlesArgs]) time.Duration { return LongJob }

func (w *bundlesWorker) Work(ctx context.Context, job *river.Job[BundlesArgs]) error {
	run, err := w.sy.searchSvc().ScoreBundles(ctx, job.Args.UserID)
	if run.Scored > 0 {
		w.log.InfoContext(ctx, "bundles scored", "user", job.Args.UserID, "messages", run.Scored, "changed", run.Changed,
			"seconds", run.Elapsed.Seconds(), "per_second", int(run.PerSecond()))
	}
	return err
}

// EnqueueBundles queues the scoring of a user's mail. It does nothing if one is already waiting or running.
func EnqueueBundles(ctx context.Context, c *river.Client[pgx.Tx], userID int64) error {
	_, err := c.Insert(ctx, BundlesArgs{UserID: userID}, nil)
	return err
}

func (s *Syncer) searchSvc() *search.Service { return &search.Service{Users: s.users} }

// EnqueueRules queues the running of a user's rules. It does nothing if one is already waiting or running.
func EnqueueRules(ctx context.Context, c *river.Client[pgx.Tx], userID int64) error {
	_, err := c.Insert(ctx, RulesArgs{UserID: userID}, nil)
	return err
}

// unique keeps one job per set of arguments waiting or running. Finished jobs do not count, so the next poll can queue
// the same pass again (River's default would count them, and block it for as long as they are kept).
func unique() river.UniqueOpts {
	return river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled,
	}}
}

// priority: 1 is first. The INBOX and the Sent folder before the rest, Junk and Trash last.
func priority(special, name string) int {
	switch {
	case strings.EqualFold(name, "INBOX"):
		return 1
	case special == "sent":
		return 2
	case special == "junk" || special == "trash":
		return 4
	}
	return 3
}

// permanent reports whether retrying cannot help: the user has no mailbox connected, or the password is wrong. A
// wrong password in particular must never be retried in a loop (02 §4).
func permanent(err error) bool {
	var ae *imap.AuthError
	return errors.Is(err, mailbox.ErrNotConnected) || errors.Is(err, mailbox.ErrLoginFailing) || errors.As(err, &ae)
}

type userWorker struct {
	river.WorkerDefaults[UserArgs]
	sy *Syncer
}

func (w *userWorker) Work(ctx context.Context, job *river.Job[UserArgs]) error {
	refs, err := w.sy.Discover(ctx, job.Args.UserID)
	if err != nil {
		if permanent(err) {
			return river.JobCancel(err)
		}
		return err
	}
	c := river.ClientFromContext[pgx.Tx](ctx)
	for _, r := range refs {
		opts := MailboxArgs{}.InsertOpts()
		opts.Priority = priority(r.SpecialUse, r.Name)
		if _, err := c.Insert(ctx, MailboxArgs{UserID: job.Args.UserID, Mailbox: r.Name}, &opts); err != nil {
			return fmt.Errorf("queueing %s: %w", r.Name, err)
		}
	}
	return nil
}

type mailboxWorker struct {
	river.WorkerDefaults[MailboxArgs]
	sy  *Syncer
	log *slog.Logger
}

// LongJob is how long a pass over a folder, or the reading of a user's pictures, may run. River's default is one minute, which
// cuts off the first pass over a folder of thousands of messages and leaves it creeping forward one minute at a time.
// A pass keeps its progress as it goes, so a longer limit only decides when a stuck one is given up on.
const LongJob = 12 * time.Hour

func (w *mailboxWorker) Timeout(*river.Job[MailboxArgs]) time.Duration { return LongJob }

func (w *mailboxWorker) Work(ctx context.Context, job *river.Job[MailboxArgs]) error {
	res, err := w.sy.SyncMailbox(ctx, job.Args.UserID, job.Args.Mailbox)
	switch {
	case err == nil:
		if res.Read > 0 {
			if err := w.sy.EnqueueOCR(ctx, river.ClientFromContext[pgx.Tx](ctx), job.Args.UserID); err != nil {
				return err
			}
		}
		if res.Read > 0 {
			if err := EnqueueBundles(ctx, river.ClientFromContext[pgx.Tx](ctx), job.Args.UserID); err != nil {
				return err
			}
		}
		if res.Added > 0 || res.Read > 0 {
			if err := EnqueueRules(ctx, river.ClientFromContext[pgx.Tx](ctx), job.Args.UserID); err != nil {
				return err
			}
		}
		if res != (Result{}) {
			w.log.InfoContext(ctx, "mailbox synced", "user", job.Args.UserID, "mailbox", job.Args.Mailbox,
				"added", res.Added, "read", res.Read, "expunged", res.Expunged, "flags", res.FlagsChanged, "reset", res.Reset)
		}
		return nil
	case errors.Is(err, ErrBusy):
		return nil // another pass over this folder is running; it will see what this one would have
	case errors.Is(err, ErrUnknownMailbox):
		return river.JobCancel(err) // the folder disappeared between the listing and now
	case permanent(err):
		return river.JobCancel(err)
	}
	return err
}

type pollWorker struct {
	river.WorkerDefaults[PollArgs]
	q  *db.Queries
	sy *Syncer
}

func (w *pollWorker) Work(ctx context.Context, _ *river.Job[PollArgs]) error {
	ids, err := w.q.ListSyncableUsers(ctx)
	if err != nil {
		return err
	}
	c := river.ClientFromContext[pgx.Tx](ctx)
	for _, id := range ids {
		if _, err := c.Insert(ctx, UserArgs{UserID: id}, nil); err != nil {
			return err
		}
		// Anything still waiting for OCR (a tool installed since, or a run that was stopped) is picked up here.
		if err := w.sy.EnqueueOCR(ctx, c, id); err != nil {
			return err
		}
		if err := EnqueueRules(ctx, c, id); err != nil {
			return err
		}
		// Mail indexed before the scorer has no header signals yet; the scoring follows, for that and for whatever is new.
		if err := EnqueueSignals(ctx, c, id); err != nil {
			return err
		}
		if err := EnqueueBundles(ctx, c, id); err != nil {
			return err
		}
	}
	return nil
}

// Install adds the sync to a job client's options: its workers, its queue and the periodic poll. The poll runs only on
// instances that run the scheduler role; the workers only on instances that run workers.
func (s *Syncer) Install(o *jobs.Options, control *db.Queries, log *slog.Logger) {
	o.Workers = func(w *river.Workers) {
		river.AddWorker(w, &userWorker{sy: s})
		river.AddWorker(w, &mailboxWorker{sy: s, log: log})
		river.AddWorker(w, &pollWorker{q: control, sy: s})
		river.AddWorker(w, &ocrWorker{sy: s, log: log})
		river.AddWorker(w, &rulesWorker{sy: s, log: log})
		river.AddWorker(w, &signalsWorker{sy: s, log: log})
		river.AddWorker(w, &bundlesWorker{sy: s, log: log})
	}
	// A few passes at once, no more: Dovecot must never be overloaded (04 §1).
	o.Queues = map[string]river.QueueConfig{Queue: {MaxWorkers: 4}, OCRQueue: {MaxWorkers: 1}}
	o.Periodic = []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(PollEvery),
		func() (river.JobArgs, *river.InsertOpts) { return PollArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)}
}

// Enqueue queues a pass over one user's folders now, as when a mailbox was just connected or someone asks for a
// refresh. It does nothing if one is already waiting or running.
func Enqueue(ctx context.Context, c *river.Client[pgx.Tx], userID int64) error {
	_, err := c.Insert(ctx, UserArgs{UserID: userID}, nil)
	return err
}

// Control is what the API uses: the status of the index, and a way to ask for a refresh.
type Control struct {
	*Syncer
	Client *river.Client[pgx.Tx]
}

// Refresh queues a pass over every folder of the user.
func (c Control) Refresh(ctx context.Context, userID int64) error {
	return Enqueue(ctx, c.Client, userID)
}
