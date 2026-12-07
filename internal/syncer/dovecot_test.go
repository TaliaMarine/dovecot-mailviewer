package syncer

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
)

// These run the real thing: the real IMAP client against the seeded dev Dovecot (task dev:up, task seed), into a real
// per-user database. They only read from Dovecot.

func devPool(t *testing.T, who string) *imap.Pool {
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
	var pw string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && k == "DEV_IMAP_"+strings.ToUpper(who) {
			pw = v
		}
	}
	cfg := imap.Config{Addr: "localhost:1993", CAFile: filepath.Join(root, "deploy/dev/certs/tls.crt")}
	c, err := net.DialTimeout("tcp", cfg.Addr, 2*time.Second)
	if err != nil {
		t.Skip("Dovecot is not reachable: run `task dev:up`")
	}
	c.Close()
	p := imap.NewPool(cfg, func(context.Context, int64) (imap.Credentials, error) {
		return imap.Credentials{Login: who + "@franking.test", Password: pw}, nil
	}, time.Minute)
	t.Cleanup(p.DropAll)
	return p
}

func realFixture(t *testing.T, who string) (*Syncer, *fixture, *imap.Pool) {
	t.Helper()
	pool := devPool(t, who)
	u, control := storetest.Migrated(t, "sync")
	kr := storetest.NewKeyring(t)
	f := &fixture{t: t, users: storetest.UserDBs(t, u, control, kr)}
	f.uid = storetest.NewUser(t, control, kr, who)
	sy := New(f.users, FromPool(pool), Config{})
	f.sy = sy
	p, err := f.users.For(context.Background(), f.uid)
	if err != nil {
		t.Fatal(err)
	}
	f.pool = p
	return sy, f, pool
}

func unseenOnServer(t *testing.T, p *imap.Pool, uid int64) map[string][2]uint32 {
	t.Helper()
	out := map[string][2]uint32{}
	err := p.Do(context.Background(), uid, func(s *imap.Session) error {
		list, err := s.Mailboxes(context.Background())
		for _, m := range list {
			out[m.Name] = [2]uint32{m.Messages, m.Unseen}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBobsWholeMailboxIsIndexedAsTheServerHoldsIt(t *testing.T) {
	sy, f, pool := realFixture(t, "bob")
	ctx := context.Background()
	before := unseenOnServer(t, pool, f.uid)

	refs, err := sy.Discover(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) < 3 {
		t.Fatalf("only %d folders discovered", len(refs))
	}
	var total int
	for _, r := range refs {
		res, err := sy.SyncMailbox(ctx, f.uid, r.Name)
		if err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
		total += res.Added
		mb := f.mailbox(r.Name)
		want := before[r.Name]
		if mb.SyncState != "ready" || uint32(mb.Messages) != want[0] || uint32(mb.Unseen) != want[1] {
			t.Errorf("%s: indexed %d messages (%d unseen) in state %s; the server holds %d (%d unseen)", r.Name, mb.Messages, mb.Unseen, mb.SyncState, want[0], want[1])
		}
	}
	if total == 0 {
		t.Fatal("nothing was indexed")
	}
	if n := f.count("select count(*) from contents where subject = '' and from_addr is null"); n != 0 {
		t.Errorf("%d messages with neither subject nor sender", n)
	}
	if n := f.count("select count(*) from contents where received_at < '1990-01-01'"); n != 0 {
		t.Errorf("%d messages with an impossible arrival date", n)
	}
	if n := f.count("select count(*) from contents where array_length(references_ids,1) > 0"); n == 0 {
		t.Error("no message kept its References: threading has nothing to work with")
	}

	// A second pass over everything changes nothing, and reading did not change Dovecot either.
	for _, r := range refs {
		if res, err := sy.SyncMailbox(ctx, f.uid, r.Name); err != nil || res != (Result{}) {
			t.Errorf("%s: second pass %+v %v", r.Name, res, err)
		}
	}
	after := unseenOnServer(t, pool, f.uid)
	for name, b := range before {
		if after[name] != b {
			t.Errorf("%s: the server's counts went from %v to %v", name, b, after[name])
		}
	}
	t.Logf("%d folders, %d messages indexed, %d distinct", len(refs), total, f.count("select count(*) from contents"))
}

func TestAlicesTenThousandMessagesMeetTheSyncSpeedBar(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds")
	}
	sy, f, pool := realFixture(t, "alice")
	ctx := context.Background()
	onServer := 0
	for _, c := range unseenOnServer(t, pool, f.uid) {
		onServer += int(c[0])
	}
	if onServer < 9000 {
		t.Fatalf("the server holds %d messages: is alice seeded (task seed)?", onServer)
	}
	refs, err := sy.Discover(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	added := 0
	for _, r := range refs {
		res, err := sy.SyncMailbox(ctx, f.uid, r.Name)
		if err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
		added += res.Added
	}
	took := time.Since(start)
	rate := float64(added) / took.Seconds()
	t.Logf("%d messages in %d folders in %s: %.0f messages/s (the bar is 300/s)", added, len(refs), took.Round(time.Millisecond), rate)
	if added != onServer {
		t.Errorf("indexed %d of the %d messages the server holds", added, onServer)
	}
	if rate < 300 {
		t.Errorf("initial sync runs at %.0f messages/s, below the bar of 300", rate)
	}
	// A pass with nothing new is cheap, however much is already indexed.
	start = time.Now()
	for _, r := range refs {
		if res, err := sy.SyncMailbox(ctx, f.uid, r.Name); err != nil || res != (Result{}) {
			t.Fatalf("%s: %+v %v", r.Name, res, err)
		}
	}
	t.Logf("a pass over all %d folders with nothing new takes %s", len(refs), time.Since(start).Round(time.Millisecond))
}
