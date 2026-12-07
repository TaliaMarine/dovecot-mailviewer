package syncer

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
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

func TestAlicesTextIsReadAndSearchable(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds")
	}
	sy, f, pool := realFixture(t, "alice")
	ctx := context.Background()
	before := unseenOnServer(t, pool, f.uid)
	refs, err := sy.Discover(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		if _, err := sy.SyncMailbox(ctx, f.uid, r.Name); err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
	}

	if n := f.count("select count(*) from contents c where c.state = 'metadata' and exists (select 1 from message_locations l where l.content_id = c.id and l.expunged_at is null)"); n != 0 {
		t.Fatalf("%d messages still wait for their text after a full pass", n)
	}
	if n := f.count("select count(*) from contents where state = 'text' and body_text is null"); n != 0 {
		t.Errorf("%d messages were marked read with no text at all", n)
	}
	if n := f.count("select count(*) from contents where text_note is not null"); n != 0 {
		t.Errorf("%d messages were given a note (too large or unreadable) in the seeded mailbox", n)
	}

	// The hostile messages are found by what a person reads in them, not by what they run.
	hits, err := (&search.Service{Users: f.users}).Search(ctx, f.uid, "trackers forms", 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hits {
		found = found || strings.HasPrefix(h.Subject, "[test] Hostile HTML: scripts")
	}
	if !found {
		t.Errorf("the hostile test message is not found by its visible words (%d hits)", len(hits))
	}

	// A word from a stored body finds the message it came from.
	var id int64
	var body string
	up, err := f.users.For(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	if err := up.QueryRow(ctx, "select id, body_text from contents where state = 'text' and length(body_text) > 300 order by id limit 1").Scan(&id, &body); err != nil {
		t.Fatal(err)
	}
	var word string
	for _, w := range strings.Fields(body) {
		w = strings.Trim(w, `.,;:!?"'()[]`)
		if len(w) >= 9 && strings.IndexFunc(w, func(r rune) bool { return r < 'A' || r > 'z' }) < 0 {
			word = w
			break
		}
	}
	if word == "" {
		t.Skip("no plain word of nine letters in the sample body")
	}
	hits, err = (&search.Service{Users: f.users}).Search(ctx, f.uid, word, 200)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, h := range hits {
		ids = append(ids, h.ID)
	}
	if !slices.Contains(ids, id) {
		t.Errorf("the word %q from message %d does not find it (%d hits)", word, id, len(hits))
	}

	after := unseenOnServer(t, pool, f.uid)
	for name, b := range before {
		if after[name] != b {
			t.Errorf("%s: reading the text changed the server's counts from %v to %v", name, b, after[name])
		}
	}
}

// TestSearchTimesOnAlicesMailbox measures, and does not assert: the bar of docs/spec/20 is for 100,000 messages, and this
// is the 10,000 of the dev corpus. It records what the queries cost here, so the next change can be compared with it.
func TestSearchTimesOnAlicesMailbox(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds")
	}
	sy, f, _ := realFixture(t, "alice")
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
	// A database that was just filled has no statistics, and the planner guesses badly. Autovacuum would have run
	// by the time anyone searches; ANALYZE stands in for that, so the numbers are the ones people get.
	if _, err := f.pool.Exec(ctx, "analyze"); err != nil {
		t.Fatal(err)
	}
	svc := &search.Service{Users: f.users}
	for _, q := range []string{
		"budget", "from:alice", "in:INBOX has:attachment", "after:2025-01-01 subject:invoice",
		"pizza OR invoice -in:sent", "body:invoice", `"quarterly report"`,
	} {
		var worst, total time.Duration
		var hits int
		const runs = 5
		for i := 0; i < runs; i++ {
			start := time.Now()
			h, err := svc.Search(ctx, f.uid, q, 50)
			took := time.Since(start)
			if err != nil {
				t.Fatalf("%q: %v", q, err)
			}
			hits = len(h)
			total += took
			worst = max(worst, took)
		}
		t.Logf("%-34s %3d hits, mean %6s, worst %6s (10,000 messages)", q, hits, (total / runs).Round(time.Millisecond), worst.Round(time.Millisecond))
	}
}
