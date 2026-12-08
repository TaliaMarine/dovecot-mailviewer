package syncer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
)

// fakeWatch is a server that answers watch connections: each one waits until the test drops it. Failures are scripted,
// one per attempt, before a connection is granted.
type fakeWatch struct {
	mu      sync.Mutex
	dials   int
	script  []error // returned by the next attempts, in order, before a connection is granted
	onNote  func()  // the change notice of the current connection
	current *fakeConn
}

type fakeConn struct{ drop chan error }

func (f *fakeWatch) Watch(_ context.Context, _ int64, onChange func()) (Idler, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dials++
	if len(f.script) > 0 {
		err := f.script[0]
		f.script = f.script[1:]
		return nil, err
	}
	c := &fakeConn{drop: make(chan error, 1)}
	f.current, f.onNote = c, onChange
	return c, nil
}

func (f *fakeWatch) dialCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials
}

// change is the server telling the watch that INBOX changed.
func (f *fakeWatch) change() {
	f.mu.Lock()
	n := f.onNote
	f.mu.Unlock()
	if n != nil {
		n()
	}
}

// drop ends the current connection, as a network failure would.
func (f *fakeWatch) drop(err error) {
	f.mu.Lock()
	c := f.current
	f.mu.Unlock()
	c.drop <- err
}

func (c *fakeConn) Idle(ctx context.Context, _ string) error {
	select {
	case <-ctx.Done():
		return nil
	case err := <-c.drop:
		return err
	}
}

func (c *fakeConn) Close() {}

type queued struct {
	mu sync.Mutex
	n  int
}

func (q *queued) add(context.Context, int64, string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.n++
	return nil
}

func (q *queued) count() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n
}

func fastWatcher(d WatchDialer, q *queued, users func(context.Context) ([]int64, error)) *Watcher {
	return &Watcher{
		Folder: WatchedFolder, Dial: d, Users: users, Queue: q.add, Every: 5 * time.Millisecond, Settle: 30 * time.Millisecond,
		Retry: 5 * time.Millisecond, MaxWait: 50 * time.Millisecond, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func startWatcher(t *testing.T, w *Watcher) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return cancel
}

// A burst of changes is one pass, once it has settled; the pass queued for the first connection covers what came
// before the watch started.
func TestABurstOfChangesIsOnePass(t *testing.T) {
	f := &fakeWatch{}
	q := &queued{}
	startWatcher(t, fastWatcher(f, q, func(context.Context) ([]int64, error) { return []int64{7}, nil }))
	eventually(t, "the first connection", func() bool { return f.dialCount() == 1 })
	eventually(t, "the catch-up pass", func() bool { return q.count() == 1 })

	for i := 0; i < 25; i++ {
		f.change()
	}
	eventually(t, "one pass for the burst", func() bool { return q.count() == 2 })
	time.Sleep(150 * time.Millisecond)
	if n := q.count(); n != 2 {
		t.Fatalf("a burst queued %d passes, want one", n-1)
	}
}

// A dropped connection is reconnected, and the changes after it are still seen.
func TestADroppedConnectionIsReconnected(t *testing.T) {
	f := &fakeWatch{}
	q := &queued{}
	startWatcher(t, fastWatcher(f, q, func(context.Context) ([]int64, error) { return []int64{7}, nil }))
	eventually(t, "the first connection", func() bool { return f.dialCount() == 1 })
	f.drop(errors.New("the network went away"))
	eventually(t, "a second connection", func() bool { return f.dialCount() == 2 })
	base := q.count()
	f.change()
	eventually(t, "a pass for the change after reconnecting", func() bool { return q.count() > base })
}

// A connection that fails at first is tried again.
func TestAConnectionThatFailsIsTriedAgain(t *testing.T) {
	f := &fakeWatch{script: []error{errors.New("unreachable")}}
	q := &queued{}
	startWatcher(t, fastWatcher(f, q, func(context.Context) ([]int64, error) { return []int64{7}, nil }))
	eventually(t, "a second attempt that connects", func() bool { return f.dialCount() == 2 && q.count() == 1 })
}

// A user whose password is known to be failing is not contacted again soon: the check is a database read that comes
// round once every MaxWait, and nothing is logged in with the password meanwhile.
func TestAFailingPasswordIsNotTriedAgainSoon(t *testing.T) {
	f := &fakeWatch{script: []error{mailbox.ErrLoginFailing}}
	q := &queued{}
	w := fastWatcher(f, q, func(context.Context) ([]int64, error) { return []int64{7}, nil })
	w.MaxWait = time.Hour
	startWatcher(t, w)
	eventually(t, "the first attempt", func() bool { return f.dialCount() == 1 })
	time.Sleep(100 * time.Millisecond)
	if n := f.dialCount(); n != 1 {
		t.Fatalf("a failing password was tried %d times", n)
	}
	if q.count() != 0 {
		t.Fatalf("a user who is not connected got %d passes", q.count())
	}
}

// A user who leaves the connected set is no longer watched: nothing is queued for them after that.
func TestAUserWhoLeavesIsNoLongerWatched(t *testing.T) {
	f := &fakeWatch{}
	q := &queued{}
	var mu sync.Mutex
	users := []int64{7}
	list := func(context.Context) ([]int64, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]int64(nil), users...), nil
	}
	startWatcher(t, fastWatcher(f, q, list))
	eventually(t, "the watch is up", func() bool { return f.dialCount() == 1 && q.count() == 1 })

	mu.Lock()
	users = nil
	mu.Unlock()
	time.Sleep(60 * time.Millisecond) // the next reconcile stops the watch
	before := q.count()
	f.change()
	time.Sleep(120 * time.Millisecond)
	if q.count() != before {
		t.Fatalf("a user who left was still queued: %d -> %d", before, q.count())
	}
}

// With no folder configured the watch is off: it never connects, and nothing is queued for it.
func TestAWatchWithNoFolderDoesNothing(t *testing.T) {
	f := &fakeWatch{}
	q := &queued{}
	w := fastWatcher(f, q, func(context.Context) ([]int64, error) { return []int64{7}, nil })
	w.Folder = ""
	done := make(chan struct{})
	go func() { w.Run(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return with the watch off")
	}
	if f.dialCount() != 0 || q.count() != 0 {
		t.Fatalf("the watch is off, yet it dialled %d times and queued %d passes", f.dialCount(), q.count())
	}
}
