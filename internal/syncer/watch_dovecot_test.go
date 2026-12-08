package syncer

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/seed"
)

// devPassword reads a dev user's IMAP password from deploy/dev/.env (generated per checkout, gitignored).
func devPassword(t *testing.T, who string) string {
	t.Helper()
	root, _ := os.Getwd()
	for range 5 {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		root = filepath.Dir(root)
	}
	f, err := os.Open(filepath.Join(root, "deploy/dev/.env"))
	if err != nil {
		t.Skip("deploy/dev/.env not found: run `task dev:up && task seed`")
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && k == "DEV_IMAP_"+strings.ToUpper(who) {
			return v
		}
	}
	t.Skipf("no DEV_IMAP_%s in deploy/dev/.env", strings.ToUpper(who))
	return ""
}

// watchDial is the watch of a real dev mailbox: a connection that IDLEs on INBOX.
type watchDial struct {
	cfg      imap.Config
	login    string
	password string
	up       atomic.Bool // set once a watch connection is granted
}

type watchConn struct{ s *imap.Session }

func (c watchConn) Idle(ctx context.Context, mailbox string) error { return c.s.Idle(ctx, mailbox) }
func (c watchConn) Close()                                         { c.s.Close() }

func (d *watchDial) Watch(ctx context.Context, _ int64, onChange func()) (Idler, error) {
	s, err := imap.DialWatching(ctx, d.cfg, d.login, d.password, onChange)
	if err != nil {
		return nil, err
	}
	d.up.Store(true)
	return watchConn{s}, nil
}

// TestWatchSeesNewMailWithinSeconds is the bar of docs/spec/20 P2: a message that arrives while the watch is waiting is
// in the index within five seconds. It uses bob's mailbox, puts one message in with an APPEND, and removes it again.
func TestWatchSeesNewMailWithinSeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the dev stack")
	}
	sy, f, _ := realFixture(t, "bob")
	ctx := context.Background()
	refs, err := sy.Discover(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		if _, err := sy.SyncMailbox(ctx, f.uid, r.Name); err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
	}

	cfg := seed.Config{Addr: "localhost:1993", CAFile: filepath.Join(repoRootForTest(t), "deploy/dev/certs/tls.crt")}
	login, pw := "bob@franking.test", devPassword(t, "bob")
	dial := &watchDial{cfg: imap.Config{Addr: cfg.Addr, CAFile: cfg.CAFile}, login: login, password: pw}
	queue := func(ctx context.Context, uid int64, mailbox string) error {
		_, err := sy.SyncMailbox(ctx, uid, mailbox)
		if err == ErrBusy {
			return nil
		}
		return err
	}
	w := &Watcher{Folder: WatchedFolder, Dial: dial, Users: func(context.Context) ([]int64, error) { return []int64{f.uid}, nil }, Queue: queue, Every: 200 * time.Millisecond, Settle: 100 * time.Millisecond}
	wctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { w.Run(wctx); close(done) }()
	defer func() { stop(); <-done }()

	deadline := time.Now().Add(15 * time.Second)
	for !dial.up.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the watch never connected to Dovecot")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond) // let the watch reach IDLE after its connection

	subject := fmt.Sprintf("watch bar %d", time.Now().UnixNano())
	raw := []byte(fmt.Sprintf("From: Watch <watch@example.test>\r\nTo: bob@franking.test\r\nSubject: %s\r\n"+
		"Message-ID: <%d@watch.example.test>\r\nDate: Mon, 07 Dec 2026 12:00:00 +0000\r\n\r\nhello from the watch test\r\n",
		subject, time.Now().UnixNano()))
	uid, err := seed.Append(ctx, cfg, login, pw, "INBOX", raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := seed.Remove(context.Background(), cfg, login, pw, "INBOX", uid); err != nil {
			t.Errorf("removing the test message: %v", err)
		}
	}()

	start := time.Now()
	deadline = start.Add(15 * time.Second)
	for f.count("select count(*) from contents where subject = $1", subject) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the message never reached the index")
		}
		time.Sleep(50 * time.Millisecond)
	}
	took := time.Since(start)
	t.Logf("WATCH a message that arrived while waiting was indexed in %s (the bar is 5 s)", took.Round(time.Millisecond))
	if took > 5*time.Second {
		t.Errorf("the message took %s to reach the index: the bar is 5 s", took)
	}
}

// repoRootForTest finds the repository from the test's directory.
func repoRootForTest(t *testing.T) string {
	t.Helper()
	root, _ := os.Getwd()
	for range 5 {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		root = filepath.Dir(root)
	}
	t.Fatal("repository root not found")
	return ""
}
