package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

type fixture struct {
	t     *testing.T
	users *userdb.Manager
	srv   *fakeServer
	sy    *Syncer
	uid   int64
	pool  *pgxpool.Pool
	after func(done int)
}

func newFixture(t *testing.T, batch int) *fixture {
	t.Helper()
	u, control := storetest.Migrated(t, "sync")
	kr := storetest.NewKeyring(t)
	f := &fixture{t: t, srv: newFakeServer(), users: storetest.UserDBs(t, u, control, kr)}
	f.uid = storetest.NewUser(t, control, kr, "alice")
	f.sy = New(f.users, f.srv, Config{BatchSize: batch})
	f.sy.cfg.afterBatch = func(done int) {
		if f.after != nil {
			f.after(done)
		}
	}
	p, err := f.users.For(context.Background(), f.uid)
	if err != nil {
		t.Fatal(err)
	}
	f.pool = p
	return f
}

// sync discovers the folders and runs a pass over one of them.
func (f *fixture) sync(folder string) Result {
	f.t.Helper()
	if _, err := f.sy.Discover(context.Background(), f.uid); err != nil {
		f.t.Fatal(err)
	}
	res, err := f.sy.SyncMailbox(context.Background(), f.uid, folder)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) mailbox(name string) udb.Mailbox {
	f.t.Helper()
	m, err := udb.New(f.pool).GetMailbox(context.Background(), name)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fixture) contentState(msgID string) (id int64, state string) {
	f.t.Helper()
	if err := f.pool.QueryRow(context.Background(), "select id, state from contents where stable_key = $1", "mid:"+msgID).Scan(&id, &state); err != nil {
		f.t.Fatalf("content %s: %v", msgID, err)
	}
	return id, state
}

func (f *fixture) fill(folder string, n int) []uint32 {
	var uids []uint32
	for i := range n {
		var flags []string
		if i%2 == 0 {
			flags = []string{`\Seen`}
		}
		uids = append(uids, f.srv.add(folder, id(i), fmt.Sprintf("Message %d", i), flags...))
	}
	return uids
}

func TestTheFirstPassIndexesEverythingNewestFirst(t *testing.T) {
	f := newFixture(t, 10)
	f.fill("INBOX", 25)
	var firstBatch []int64
	f.after = func(done int) {
		if done == 10 {
			rows, _ := f.pool.Query(context.Background(), "select uid from message_locations order by uid")
			defer rows.Close()
			for rows.Next() {
				var u int64
				_ = rows.Scan(&u)
				firstBatch = append(firstBatch, u)
			}
		}
	}
	res := f.sync("INBOX")
	if res.Added != 25 || res.Expunged != 0 || res.Reset {
		t.Fatalf("%+v", res)
	}
	// The newest mail is searchable first: after the first batch the index held the ten newest.
	want := []int64{16, 17, 18, 19, 20, 21, 22, 23, 24, 25}
	if !slices.Equal(firstBatch, want) {
		t.Errorf("after the first batch the index held %v, want the ten newest %v", firstBatch, want)
	}
	if n := f.count("select count(*) from contents"); n != 25 {
		t.Errorf("%d contents", n)
	}
	if n := f.count("select count(*) from message_locations where expunged_at is null"); n != 25 {
		t.Errorf("%d locations", n)
	}
	mb := f.mailbox("INBOX")
	if mb.SyncState != "ready" || mb.Messages != 25 || mb.Unseen != 12 || mb.Pending != 0 || mb.Uidvalidity == nil || mb.HighestModseq == nil || mb.LastSyncedAt == nil || mb.LastError != nil {
		t.Errorf("mailbox row: %+v", mb)
	}
	// What was stored is what the message said.
	var subj, norm, from, domain string
	var size int64
	if err := f.pool.QueryRow(context.Background(), "select subject, subject_norm, from_addr, from_domain, size_bytes from contents where stable_key = 'mid:m3@example.test'").Scan(&subj, &norm, &from, &domain, &size); err != nil {
		t.Fatal(err)
	}
	if subj != "Message 3" || norm != "message 3" || from != "sender@example.test" || domain != "example.test" || size != 1004 {
		t.Errorf("%q %q %q %q %d", subj, norm, from, domain, size)
	}
}

func TestAPassWithNothingNewChangesNothing(t *testing.T) {
	f := newFixture(t, 10)
	f.fill("INBOX", 12)
	f.sync("INBOX")
	calls := f.srv.metaCalls
	before := f.count("select count(*) from contents") + f.count("select count(*) from message_locations")
	res := f.sync("INBOX")
	if res != (Result{}) {
		t.Errorf("a second pass did something: %+v", res)
	}
	if f.srv.metaCalls != calls {
		t.Error("a second pass fetched metadata again")
	}
	if after := f.count("select count(*) from contents") + f.count("select count(*) from message_locations"); after != before {
		t.Errorf("rows %d -> %d", before, after)
	}
	// It asked for the flags that changed since the last pass, not for all of them.
	if got := f.srv.flagsSince[len(f.srv.flagsSince)-1]; got == 0 {
		t.Error("the second pass asked for every flag, not for the changes since the last counter")
	}
}

func TestAnInterruptedPassResumesWhereItStopped(t *testing.T) {
	f := newFixture(t, 10)
	f.fill("INBOX", 25)
	ctx, cancel := context.WithCancel(context.Background())
	f.after = func(done int) {
		if done == 20 {
			cancel() // the process is told to stop
		}
	}
	if _, err := f.sy.Discover(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sy.SyncMailbox(ctx, f.uid, "INBOX"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if n := f.count("select count(*) from message_locations"); n != 20 {
		t.Fatalf("%d locations stored when stopped after two batches", n)
	}
	mb := f.mailbox("INBOX")
	if mb.SyncState == "ready" || mb.Pending != 5 {
		t.Errorf("an unfinished mailbox looks finished: state %s, pending %d", mb.SyncState, mb.Pending)
	}
	// The next pass fetches only what is missing, and does not duplicate anything.
	f.after = nil
	res := f.sync("INBOX")
	if res.Added != 5 {
		t.Errorf("the resumed pass fetched %d, want the 5 that were missing", res.Added)
	}
	if n := f.count("select count(*) from message_locations"); n != 25 {
		t.Errorf("%d locations", n)
	}
	if n := f.count("select count(*) from contents"); n != 25 {
		t.Errorf("%d contents", n)
	}
	if f.mailbox("INBOX").SyncState != "ready" {
		t.Error("the mailbox did not become ready")
	}
}

func TestNewMailIsPickedUp(t *testing.T) {
	f := newFixture(t, 10)
	f.fill("INBOX", 5)
	f.sync("INBOX")
	f.srv.add("INBOX", "late@example.test", "Arrived later")
	f.srv.add("INBOX", "later@example.test", "Arrived even later")
	res := f.sync("INBOX")
	if res.Added != 2 || f.count("select count(*) from message_locations") != 7 {
		t.Errorf("%+v", res)
	}
}

func TestAMessageBecomesATombstoneOnlyWhenItsLastCopyIsGone(t *testing.T) {
	f := newFixture(t, 10)
	a1 := f.srv.add("INBOX", "a@example.test", "Kept in two folders")
	a2 := f.srv.add("Archive", "a@example.test", "Kept in two folders")
	b := f.srv.add("INBOX", "b@example.test", "Only here")
	f.sync("INBOX")
	f.sync("Archive")
	if n := f.count("select count(*) from contents"); n != 2 {
		t.Fatalf("a message held in two folders must be one message: %d contents", n)
	}

	f.srv.expunge("INBOX", a1, b)
	res := f.sync("INBOX")
	if res.Expunged != 2 || res.Tombstoned != 1 {
		t.Fatalf("%+v", res)
	}
	if _, st := f.contentState("a@example.test"); st != "text" {
		t.Errorf("a message with a copy left became %q", st)
	}
	_, st := f.contentState("b@example.test")
	if st != "removed" {
		t.Errorf("a message with no copy left is %q, want a tombstone", st)
	}
	// The tombstone keeps what it was: this is what a note or a case will show.
	var subj string
	var removedAt *string
	if err := f.pool.QueryRow(context.Background(), "select subject, removed_at::text from contents where stable_key = 'mid:b@example.test'").Scan(&subj, &removedAt); err != nil || subj != "Only here" || removedAt == nil {
		t.Errorf("tombstone: %q %v %v", subj, removedAt, err)
	}
	if n := f.count("select count(*) from message_locations where expunged_at is null"); n != 1 {
		t.Errorf("%d live copies, want the one in Archive", n)
	}

	f.srv.expunge("Archive", a2)
	f.sync("Archive")
	if _, st := f.contentState("a@example.test"); st != "removed" {
		t.Errorf("after its last copy went: %q", st)
	}
}

func TestAMovedMessageKeepsItsIdentity(t *testing.T) {
	f := newFixture(t, 10)
	old := f.srv.add("INBOX", "move@example.test", "Please file me")
	f.sync("INBOX")
	idBefore, _ := f.contentState("move@example.test")

	// A move is a new copy in one folder and the old one gone from the other. The folder it lands in is synced first.
	f.srv.add("Archive", "move@example.test", "Please file me")
	f.sync("Archive")
	f.srv.expunge("INBOX", old)
	res := f.sync("INBOX")
	idAfter, st := f.contentState("move@example.test")
	if idAfter != idBefore || st != "text" {
		t.Errorf("the message changed identity or was lost: id %d -> %d, state %q", idBefore, idAfter, st)
	}
	if res.Tombstoned != 0 {
		t.Errorf("a moved message was tombstoned")
	}
	if n := f.count("select count(*) from contents"); n != 1 {
		t.Errorf("%d contents", n)
	}
}

func TestAMessageThatComesBackIsNoLongerATombstone(t *testing.T) {
	f := newFixture(t, 10)
	u := f.srv.add("INBOX", "back@example.test", "Gone, then restored")
	f.sync("INBOX")
	f.srv.expunge("INBOX", u)
	f.sync("INBOX")
	if _, st := f.contentState("back@example.test"); st != "removed" {
		t.Fatal(st)
	}
	f.srv.add("INBOX", "back@example.test", "Gone, then restored")
	f.sync("INBOX")
	if _, st := f.contentState("back@example.test"); st != "text" {
		t.Errorf("a message with a copy again is %q", st)
	}
	var removed *string
	_ = f.pool.QueryRow(context.Background(), "select removed_at::text from contents where stable_key = 'mid:back@example.test'").Scan(&removed)
	if removed != nil {
		t.Error("removed_at was not cleared")
	}
}

func TestFlagChangesFromOtherClientsAreReconciled(t *testing.T) {
	for _, condstore := range []bool{true, false} {
		t.Run(fmt.Sprintf("condstore=%v", condstore), func(t *testing.T) {
			f := newFixture(t, 10)
			f.srv.condstore = condstore
			u1 := f.srv.add("INBOX", "f1@example.test", "One")
			u2 := f.srv.add("INBOX", "f2@example.test", "Two", `\Seen`)
			f.srv.add("INBOX", "f3@example.test", "Three")
			f.sync("INBOX")
			if f.mailbox("INBOX").Unseen != 2 {
				t.Fatal("setup")
			}
			// Another client reads One, flags Two, and adds a keyword to One.
			f.srv.setFlags("INBOX", u1, `\Seen`, "$Important")
			f.srv.setFlags("INBOX", u2, `\Seen`, `\Flagged`)
			res := f.sync("INBOX")
			if res.FlagsChanged != 2 {
				t.Fatalf("%+v", res)
			}
			var flags, kw []string
			if err := f.pool.QueryRow(context.Background(), "select flags, keywords from message_locations where uid = $1", u1).Scan(&flags, &kw); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(flags, []string{`\Seen`}) || !slices.Equal(kw, []string{"$Important"}) {
				t.Errorf("flags %v, keywords %v", flags, kw)
			}
			if f.mailbox("INBOX").Unseen != 1 {
				t.Errorf("unseen = %d", f.mailbox("INBOX").Unseen)
			}
			// A pass with nothing changed reports nothing, whether or not the server can say what changed.
			if res := f.sync("INBOX"); res.FlagsChanged != 0 {
				t.Errorf("%+v", res)
			}
			if condstore {
				last := f.srv.flagsSince[len(f.srv.flagsSince)-1]
				if last == 0 {
					t.Error("with CONDSTORE the pass asked for all flags")
				}
			}
		})
	}
}

func TestAChangedUIDValidityStartsTheFolderOver(t *testing.T) {
	f := newFixture(t, 10)
	f.fill("INBOX", 6)
	f.sync("INBOX")
	ids := map[string]int64{}
	for i := range 6 {
		ids[id(i)], _ = f.contentState(id(i))
	}
	oldValidity := *f.mailbox("INBOX").Uidvalidity

	// The server rebuilt the mailbox: new UIDVALIDITY, new UIDs, and one message is gone in the process.
	f.srv.resetValidity("INBOX", 2)
	res := f.sync("INBOX")
	if !res.Reset || res.Added != 5 {
		t.Fatalf("%+v", res)
	}
	if *f.mailbox("INBOX").Uidvalidity == oldValidity {
		t.Error("the new UIDVALIDITY was not recorded")
	}
	if n := f.count("select count(*) from message_locations where uidvalidity = $1", oldValidity); n != 0 {
		t.Errorf("%d locations of the old numbering remain", n)
	}
	if n := f.count("select count(*) from message_locations where expunged_at is null"); n != 5 {
		t.Errorf("%d live copies, want 5", n)
	}
	// The messages are the same messages: nothing the user attached to them is lost. The one the server dropped is a
	// tombstone.
	removed := 0
	for key, old := range ids {
		now, st := f.contentState(key)
		if now != old {
			t.Errorf("%s changed identity", key)
		}
		if st == "removed" {
			removed++
		}
	}
	if removed != 1 {
		t.Errorf("%d tombstones, want 1", removed)
	}
	if n := f.count("select count(*) from contents"); n != 6 {
		t.Errorf("%d contents", n)
	}
}

func TestTwoPassesOverOneMailboxCannotRunAtOnce(t *testing.T) {
	f := newFixture(t, 5)
	f.fill("INBOX", 12)
	if _, err := f.sy.Discover(context.Background(), f.uid); err != nil {
		t.Fatal(err)
	}
	inside := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	f.after = func(int) {
		if once.CompareAndSwap(false, true) {
			close(inside)
			<-release
		}
	}
	done := make(chan error, 1)
	go func() { _, err := f.sy.SyncMailbox(context.Background(), f.uid, "INBOX"); done <- err }()
	<-inside
	if _, err := f.sy.SyncMailbox(context.Background(), f.uid, "INBOX"); !errors.Is(err, ErrBusy) {
		t.Errorf("a second pass over the same mailbox: %v", err)
	}
	// Other mailboxes are not held up.
	f.srv.add("Archive", "x@example.test", "Elsewhere")
	if _, err := f.sy.Discover(context.Background(), f.uid); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := f.count("select count(*) from message_locations"); n != 12 {
		t.Errorf("%d locations", n)
	}
}

func TestAFailureIsRecordedHonestlyAndTheNextPassFinishesTheJob(t *testing.T) {
	f := newFixture(t, 10)
	f.fill("INBOX", 25)
	if _, err := f.sy.Discover(context.Background(), f.uid); err != nil {
		t.Fatal(err)
	}
	f.after = func(done int) {
		if done == 10 {
			f.srv.failMeta = errBoom
		}
	}
	if _, err := f.sy.SyncMailbox(context.Background(), f.uid, "INBOX"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	mb := f.mailbox("INBOX")
	if mb.SyncState != "error" || mb.LastError == nil || strings.Contains(*mb.LastError, "\n") || !strings.Contains(*mb.LastError, "dropped the connection") {
		t.Errorf("state %q, error %v", mb.SyncState, mb.LastError)
	}
	if n := f.count("select count(*) from message_locations"); n != 10 {
		t.Errorf("%d locations kept from the batch that did succeed", n)
	}
	f.after = nil
	f.sync("INBOX")
	mb = f.mailbox("INBOX")
	if mb.SyncState != "ready" || mb.LastError != nil || f.count("select count(*) from message_locations") != 25 {
		t.Errorf("the next pass did not recover: %+v", mb)
	}
}

func TestMessagesWithoutAnIdAndDuplicatesInOneBatch(t *testing.T) {
	f := newFixture(t, 50)
	// Two copies of one message in a single folder (same Message-ID), and three messages with no Message-ID at all.
	f.srv.add("INBOX", "dup@example.test", "Delivered twice")
	f.srv.add("INBOX", "dup@example.test", "Delivered twice")
	f.srv.add("INBOX", "", "No id one")
	f.srv.add("INBOX", "", "No id two")
	f.srv.add("INBOX", "", "No id one") // same subject, but a different message: sender, date and size differ
	res := f.sync("INBOX")
	if res.Added != 5 {
		t.Fatalf("%+v", res)
	}
	if n := f.count("select count(*) from message_locations"); n != 5 {
		t.Errorf("%d locations: every copy is a location", n)
	}
	if n := f.count("select count(*) from contents where stable_key = 'mid:dup@example.test'"); n != 1 {
		t.Errorf("a message delivered twice is %d messages", n)
	}
	if n := f.count("select count(*) from contents where stable_key like 'h:%'"); n != 3 {
		t.Errorf("%d messages without an id, want 3", n)
	}
}

func TestFoldersAreDiscoveredAndGoneFoldersAreNoticed(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "a@example.test", "A")
	f.srv.folder("Sent").special = "sent"
	f.srv.folder("Weird").noselect = true // a folder that only holds other folders
	ctx := context.Background()
	refs, err := f.sy.Discover(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, r := range refs {
		names = append(names, r.Name)
	}
	if !slices.Equal(names, []string{"INBOX", "Sent"}) {
		t.Errorf("to sync: %v", names)
	}
	if refs[1].SpecialUse != "sent" {
		t.Errorf("%+v", refs[1])
	}
	// The folder vanishes from the server.
	delete(f.srv.folders, "Sent")
	f.srv.order = []string{"INBOX", "Weird"}
	if _, err := f.sy.Discover(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	if f.mailbox("Sent").GoneAt == nil || f.mailbox("INBOX").GoneAt != nil {
		t.Error("the vanished folder was not marked, or the other one was")
	}
	// Syncing a folder nobody discovered is refused, not guessed.
	if _, err := f.sy.SyncMailbox(ctx, f.uid, "Never/Heard/Of"); !errors.Is(err, ErrUnknownMailbox) {
		t.Errorf("%v", err)
	}
	// It comes back.
	f.srv.folder("Sent")
	if _, err := f.sy.Discover(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	if f.mailbox("Sent").GoneAt != nil {
		t.Error("a returned folder is still marked gone")
	}
}

func TestTwoUsersMailNeverMeets(t *testing.T) {
	u, control := storetest.Migrated(t, "sync2")
	kr := storetest.NewKeyring(t)
	users := storetest.UserDBs(t, u, control, kr)
	alice, bob := storetest.NewUser(t, control, kr, "alice"), storetest.NewUser(t, control, kr, "bob")
	srvA, srvB := newFakeServer(), newFakeServer()
	srvA.add("INBOX", "shared-id@example.test", "Alice's secret")
	srvB.add("INBOX", "shared-id@example.test", "Bob's own")
	srvB.add("INBOX", "bob-only@example.test", "Bob only")
	both := connectorFunc(func(ctx context.Context, uid int64, fn func(Source) error) error {
		if uid == alice {
			return srvA.Do(ctx, uid, fn)
		}
		return srvB.Do(ctx, uid, fn)
	})
	sy := New(users, both, Config{})
	ctx := context.Background()
	for _, id := range []int64{alice, bob} {
		if _, err := sy.Discover(ctx, id); err != nil {
			t.Fatal(err)
		}
		if _, err := sy.SyncMailbox(ctx, id, "INBOX"); err != nil {
			t.Fatal(err)
		}
	}
	for who, want := range map[int64][]string{alice: {"Alice's secret"}, bob: {"Bob only", "Bob's own"}} {
		pool, _ := users.For(ctx, who)
		rows, err := pool.Query(ctx, "select subject from contents order by subject")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			got = append(got, s)
		}
		rows.Close()
		if !slices.Equal(got, want) {
			t.Errorf("user %d holds %v, want %v", who, got, want)
		}
	}
}

type connectorFunc func(ctx context.Context, userID int64, fn func(Source) error) error

func (c connectorFunc) Do(ctx context.Context, userID int64, fn func(Source) error) error {
	return c(ctx, userID, fn)
}

func TestSubjectsAreNormalisedForThreading(t *testing.T) {
	for in, want := range map[string]string{
		"Plans":                         "plans",
		"Re: Plans":                     "plans",
		"RE: re: Plans":                 "plans",
		"Fwd: Plans":                    "plans",
		"AW: Plans":                     "plans",
		"Re[2]: Plans":                  "plans",
		"[dev-list] Plans":              "plans",
		"Re: [dev-list] Re: Plans":      "plans",
		"  Re:   Plans   for  Friday  ": "plans for friday",
		"Reply to everyone":             "reply to everyone", // not a prefix
		"[urgent]":                      "[urgent]",          // nothing left to strip it from
		"":                              "",
	} {
		if got := normalizeSubject(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
