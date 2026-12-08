package syncer

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
)

// The watch (docs/spec/04 §3): one connection per user that waits for the server to say INBOX changed, so new mail
// reaches the index in seconds. The periodic poll (PollEvery) still covers every folder and anything the watch misses.
//
// A change does not queue a pass by itself: a burst of notices (a delivery of many messages, a mail client moving
// things) is settled first, then one pass is queued. The pass itself is the same unique job the poll uses, so a
// queued pass that is already waiting absorbs the next one.

// WatchedFolder is the mailbox the watch waits on. Other folders are covered by the poll.
const WatchedFolder = "INBOX"

// Idler is a connection that waits for changes to a mailbox (imap.Session is one).
type Idler interface {
	Idle(ctx context.Context, mailbox string) error
	Close()
}

// WatchDialer opens the connection of a user's watch. onChange is called for each notice that a change happened.
type WatchDialer interface {
	Watch(ctx context.Context, userID int64, onChange func()) (Idler, error)
}

// EnqueueFunc queues a pass over one folder of a user. Passes are unique while they wait, so calling it often is cheap.
type EnqueueFunc func(ctx context.Context, userID int64, mailbox string) error

// Watcher keeps a watch open for every user whose mailbox is connected. It is started on the worker role only.
type Watcher struct {
	// Folder is the folder watched. Empty turns the watch off: Run returns at once and the poll covers everything.
	Folder  string
	Dial    WatchDialer
	Users   func(ctx context.Context) ([]int64, error) // the users with a connected mailbox
	Queue   EnqueueFunc
	Log     *slog.Logger
	Every   time.Duration // how often the list of users is read. Default 30 s.
	Settle  time.Duration // how long a burst of changes must be quiet before a pass is queued. Default 500 ms.
	MaxWait time.Duration // the longest pause between attempts. Default 5 min.
	Retry   time.Duration // the first pause after a failed connection, doubling up to MaxWait. Default 1 s.

	mu      sync.Mutex
	running map[int64]*watchRun
}

type watchRun struct {
	cancel context.CancelFunc
}

// Run keeps the watches in step with the connected users until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	if w.Folder == "" {
		return
	}
	if w.Every <= 0 {
		w.Every = 30 * time.Second
	}
	if w.Settle <= 0 {
		w.Settle = 500 * time.Millisecond
	}
	if w.MaxWait <= 0 {
		w.MaxWait = 5 * time.Minute
	}
	if w.Retry <= 0 {
		w.Retry = time.Second
	}
	if w.Log == nil {
		w.Log = slog.Default()
	}
	w.running = map[int64]*watchRun{}
	for {
		w.reconcile(ctx)
		select {
		case <-ctx.Done():
			w.stopAll()
			return
		case <-time.After(w.Every):
		}
	}
}

// reconcile starts a watch for each connected user that has none, and stops the ones whose user is no longer connected.
func (w *Watcher) reconcile(ctx context.Context) {
	ids, err := w.Users(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.Log.Warn("watch: reading the connected users failed", "error", err)
		}
		return
	}
	want := make(map[int64]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, run := range w.running {
		if !want[id] {
			run.cancel()
			delete(w.running, id)
		}
	}
	for _, id := range ids {
		if _, ok := w.running[id]; ok {
			continue
		}
		wctx, cancel := context.WithCancel(ctx)
		run := &watchRun{cancel: cancel}
		w.running[id] = run
		go func(id int64) {
			w.watch(wctx, id)
			// It ended: a later reconcile starts it again if the user is still connected.
			w.mu.Lock()
			if w.running[id] == run {
				delete(w.running, id)
			}
			w.mu.Unlock()
			cancel()
		}(id)
	}
}

func (w *Watcher) stopAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, run := range w.running {
		run.cancel()
		delete(w.running, id)
	}
}

// watch keeps one user's connection open: it waits, reports changes, and reconnects after failures. A user whose
// password is known to be failing, or who is not connected, is not contacted: the check happens from the database, and
// it is repeated only every MaxWait, so that re-entering the password takes effect without a restart.
func (w *Watcher) watch(ctx context.Context, userID int64) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	signal := make(chan struct{}, 1)
	go w.settle(ctx, userID, signal)

	pause := w.Retry
	for ctx.Err() == nil {
		idler, err := w.Dial.Watch(ctx, userID, func() {
			select {
			case signal <- struct{}{}:
			default: // a change is already waiting to be settled
			}
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			wait := pause
			if permanentWatchErr(err) {
				wait = w.MaxWait // nothing to try until the user acts; looking again costs one database read
			} else {
				w.Log.Warn("watch: connecting failed; trying again", "user", userID, "error", err, "in", wait)
				pause = min(2*pause, w.MaxWait)
			}
			if !sleep(ctx, wait) {
				return
			}
			continue
		}
		// Connected: whatever changed while nothing was watching is picked up by one pass now.
		select {
		case signal <- struct{}{}:
		default:
		}
		started := time.Now()
		err = idler.Idle(ctx, w.Folder)
		idler.Close()
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			pause = w.Retry // a connection that lasted was healthy: reconnect at once
		}
		w.Log.Info("watch: connection ended; reconnecting", "user", userID, "error", err, "in", pause)
		if !sleep(ctx, pause) {
			return
		}
		pause = min(2*pause, w.MaxWait)
	}
}

// settle queues one pass for each burst of changes, once the burst has been quiet for Settle.
func (w *Watcher) settle(ctx context.Context, userID int64, signal <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-signal:
		}
		if !sleep(ctx, w.Settle) {
			return
		}
		select { // the changes that came during the quiet period are part of this pass
		case <-signal:
		default:
		}
		if err := w.Queue(ctx, userID, w.Folder); err != nil && ctx.Err() == nil {
			w.Log.Warn("watch: queueing a pass failed", "user", userID, "error", err)
		}
	}
}

// permanent reports whether an attempt would change nothing until the user acts: the password is failing, or the mailbox
// is not connected. Neither reaches the mail server.
func permanentWatchErr(err error) bool {
	return errors.Is(err, mailbox.ErrLoginFailing) || errors.Is(err, mailbox.ErrNotConnected)
}

// sleep waits for d, or for ctx to end. It reports whether the wait finished.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// EnqueueMailbox queues a pass over one folder of a user on the sync queue (the same job the poll queues).
func EnqueueMailbox(ctx context.Context, c *river.Client[pgx.Tx], userID int64, mailbox string) error {
	_, err := c.Insert(ctx, MailboxArgs{UserID: userID, Mailbox: mailbox}, nil)
	return err
}
