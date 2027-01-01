package syncer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/bundles"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/seed"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
)

// mailFrom puts a message in a folder of the fake server: who it is from, what the headers said (signals; none given means
// they were read and said nothing), the list it came through, and its text. It returns the UID.
func (f *fixture) mailFrom(folder, msgID, subject, from, name, body string, sigs ...string) uint32 {
	f.t.Helper()
	uid := f.srv.add(folder, msgID, subject)
	if sigs == nil {
		sigs = []string{}
	}
	f.srv.edit(folder, uid, func(m *imap.Meta) {
		m.From = []imap.Address{{Name: name, Addr: from}}
		m.To = []imap.Address{{Name: "Alice", Addr: "alice@example.test"}}
		m.HdrSignals = sigs
	})
	f.srv.setBody(msgID, "From: "+name+" <"+from+">\r\nTo: alice@example.test\r\nSubject: "+subject+"\r\nMessage-ID: <"+msgID+">\r\nContent-Type: text/plain\r\n\r\n"+body+"\r\n")
	return uid
}

// sentTo puts a message the person wrote in the Sent folder.
func (f *fixture) sentTo(msgID, subject string, to ...string) {
	f.t.Helper()
	f.srv.folder("Sent").special = "sent"
	uid := f.srv.add("Sent", msgID, subject)
	f.srv.edit("Sent", uid, func(m *imap.Meta) {
		m.From = []imap.Address{{Name: "Alice", Addr: "alice@example.test"}}
		m.To = nil
		for _, a := range to {
			m.To = append(m.To, imap.Address{Addr: a})
		}
		m.HdrSignals = []string{}
	})
}

func (f *fixture) score() search.BundleRun {
	f.t.Helper()
	run, err := f.service().ScoreBundles(context.Background(), f.uid)
	if err != nil {
		f.t.Fatal(err)
	}
	return run
}

// bundleOf is the bundle a message has in the table, by subject ("" when it has none).
func (f *fixture) bundleOf(subject string) string {
	f.t.Helper()
	var b string
	err := f.pool.QueryRow(context.Background(), `select coalesce((select cb.bundle from content_bundles cb where cb.content_id = c.id), '') from contents c where c.subject = $1`, subject).Scan(&b)
	if err != nil {
		f.t.Fatalf("%s: %v", subject, err)
	}
	return b
}

func (f *fixture) syncAll(folders ...string) {
	f.t.Helper()
	for _, n := range folders {
		f.sync(n)
	}
}

// mixedInbox is the mail of a typical week, and what each is.
func (f *fixture) mixedInbox() map[string]string {
	f.sentTo("s1@example.test", "Dinner on Friday", "friend@example.org")
	f.mailFrom("INBOX", "b1@example.test", "Re: Dinner on Friday", "friend@example.org", "Fien Maes", "Friday is fine for me.")
	f.mailFrom("INBOX", "b2@example.test", "Our weekly digest", "news@shop.example", "The Shop", "Top stories. Unsubscribe here.", bundles.SigUnsub, bundles.SigBulk)
	f.srv.edit("INBOX", 2, func(m *imap.Meta) { m.ListID = "shop.example" })
	f.mailFrom("INBOX", "b3@example.test", "Your invoice #0412 from Acme", "billing@acme.example", "Acme Billing", "Amount due: €120.00")
	f.mailFrom("INBOX", "b4@example.test", "Re: [org/repo] Fix the build (PR #12)", "notifications@github.com", "Some User", "Merged.", bundles.SigUnsub)
	f.mailFrom("INBOX", "b5@example.test", "Your verification code", "no-reply@accounts.example", "Accounts", "Your code is 482913.", bundles.SigAuto)
	f.mailFrom("INBOX", "b6@example.test", "Invitation: Sprint planning", "dave@example.org", "Dave Smit", "Join us.", bundles.SigCalendar)
	return map[string]string{
		"Re: Dinner on Friday": "human", "Our weekly digest": "newsletters", "Your invoice #0412 from Acme": "receipts",
		"Re: [org/repo] Fix the build (PR #12)": "notifications", "Your verification code": "security", "Invitation: Sprint planning": "calendar",
	}
}

func TestMailIsSortedIntoBundlesFoundByTheBundleTermAndCounted(t *testing.T) {
	f := newFixture(t, 10)
	want := f.mixedInbox()
	f.syncAll("Sent", "INBOX")
	if n := f.count("select count(*) from contents where hdr_signals is null"); n != 0 {
		t.Fatalf("the metadata pass stores the signals with the message: %d without", n)
	}
	run := f.score()
	if run.Scored != 7 || run.Changed != 7 {
		t.Fatalf("the six inbox messages are scored, and the sent one, which is the person's own mail: %+v", run)
	}
	for subject, b := range want {
		if got := f.bundleOf(subject); got != b {
			t.Errorf("%q: got %s, want %s", subject, got, b)
		}
	}
	if got := f.bundleOf("Dinner on Friday"); got != "human" {
		t.Errorf("mail the person sent is Human: %q", got)
	}
	if run := f.score(); run.Scored != 0 {
		t.Fatalf("a message is scored once: %+v", run)
	}

	// The search term, its aliases, and negation.
	for q, subjects := range map[string][]string{
		"bundle:newsletters":                 {"Our weekly digest"},
		"bundle:newsletter":                  {"Our weekly digest"},
		"bundle:receipts":                    {"Your invoice #0412 from Acme"},
		"bundle:Receipt":                     {"Your invoice #0412 from Acme"},
		"bundle:security OR bundle:calendar": {"Invitation: Sprint planning", "Your verification code"},
		"bundle:human from:friend":           {"Re: Dinner on Friday"},
		"bundle:notifications from:github":   {"Re: [org/repo] Fix the build (PR #12)"},
	} {
		got := f.shown(q)
		slices.Sort(got)
		if !slices.Equal(got, subjects) {
			t.Errorf("%q: %v, want %v", q, got, subjects)
		}
	}
	if _, err := f.run("bundle:spam"); err == nil || !strings.Contains(err.Error(), "bundle: write one of human") {
		t.Errorf("an unknown bundle says which ones there are: %v", err)
	} else if qe := (*query.Error)(nil); !errors.As(err, &qe) {
		t.Errorf("and it is a query error with a place: %T", err)
	}

	// Counts per bundle, with the query's own bundle left out (a facet), and the bundles that are empty listed too.
	sum, err := f.service().BundleCounts(context.Background(), f.uid, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[bundles.Bundle]int{}
	for _, c := range sum.Counts {
		got[c.Bundle] = c.Count
	}
	if len(sum.Counts) != 8 || got[bundles.Human] != 2 || got[bundles.Newsletters] != 1 || got[bundles.Receipts] != 1 || got[bundles.Personal] != 0 || sum.Pending != 0 {
		t.Fatalf("%+v", sum)
	}
	sum, _ = f.service().BundleCounts(context.Background(), f.uid, "bundle:receipts")
	if sum.Counts[1].Count != 1 || sum.Counts[2].Count != 1 {
		t.Fatalf("choosing a bundle leaves the others' counts alone: %+v", sum)
	}
	sum, _ = f.service().BundleCounts(context.Background(), f.uid, "digest")
	if sum.Counts[1].Count != 1 || sum.Counts[0].Count != 0 {
		t.Fatalf("counts follow the query: %+v", sum)
	}

	// The reasons are said in words.
	info, err := f.service().BundleOf(context.Background(), f.uid, f.idOf("Our weekly digest"))
	if err != nil || info.Bundle != bundles.Newsletters || info.Source != "rules" || info.Confidence < 0.9 || info.Sender != "news@shop.example" || info.Overridden ||
		!slices.Contains(info.Why, "List-Unsubscribe header") {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestScoringWaitsForTheSentFolderBeforeCallingFriendsStrangers(t *testing.T) {
	f := newFixture(t, 10)
	f.mailFrom("INBOX", "w1@example.test", "Photos", "bram@example.org", "Bram Peeters", "Here they are.")
	f.syncAll("INBOX")
	f.sentTo("ws1@example.test", "Hello Bram", "bram@example.org")
	if _, err := f.sy.Discover(context.Background(), f.uid); err != nil { // the Sent folder exists, and is not read yet
		t.Fatal(err)
	}
	if run := f.score(); !run.Waiting || run.Scored != 0 {
		t.Fatalf("the Sent folder is not read yet, so reply history is missing: %+v", run)
	}
	f.syncAll("Sent")
	if run := f.score(); run.Waiting || run.Scored != 2 {
		t.Fatalf("%+v", run)
	}
	info, err := f.service().BundleOf(context.Background(), f.uid, f.idOf("Photos"))
	if err != nil || info.Bundle != bundles.Human || !slices.Contains(info.Why, "you wrote to this sender once") {
		t.Fatalf("%+v %v", info, err)
	}
}

// A message scored before the person first wrote to the sender is scored again after it.
func TestAFirstReplyChangesEarlierMailFromThatSender(t *testing.T) {
	f := newFixture(t, 10)
	f.sentTo("r0@example.test", "Something else", "other@example.org")
	f.mailFrom("INBOX", "r1@example.test", "Quick question about your website", "jake@growthco.example", "Jake Miller", "Hi, I came across your company and wanted to talk.")
	f.syncAll("Sent", "INBOX")
	f.score()
	if got := f.bundleOf("Quick question about your website"); got != "outreach" {
		t.Fatalf("first contact: %s", got)
	}
	f.sentTo("r2@example.test", "Re: Quick question", "jake@growthco.example")
	f.syncAll("Sent")
	if run := f.score(); run.Scored != 2 || run.Changed < 1 {
		t.Fatalf("the sender has a reply from you now: %+v", run)
	}
	if got := f.bundleOf("Quick question about your website"); got == "outreach" {
		t.Fatalf("someone you wrote to is not outreach: %s", got)
	}
}

func TestACorrectionWinsAtOnceAndSaysHowManyMessagesChanged(t *testing.T) {
	f := newFixture(t, 10)
	for i := range 3 {
		f.mailFrom("INBOX", fmt.Sprintf("c%d@example.test", i), fmt.Sprintf("Issue %d of the letter", i), "writer@letters.example", "A Writer", "This week.", bundles.SigUnsub)
	}
	f.mailFrom("INBOX", "c9@example.test", "Something else", "other@letters.example", "Other Person", "Hello.", bundles.SigUnsub)
	f.syncAll("INBOX")
	f.score()
	ctx, svc := context.Background(), f.service()
	for i := range 3 {
		if got := f.bundleOf(fmt.Sprintf("Issue %d of the letter", i)); got != "newsletters" {
			t.Fatalf("before the correction: %s", got)
		}
	}

	res, err := svc.SetBundleOverride(ctx, f.uid, "  Writer@Letters.example ", bundles.Human)
	if err != nil || res.Matched != 3 || res.Changed != 3 || res.Bundle != bundles.Human || res.Sender != "writer@letters.example" {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.shown("bundle:human"); len(got) != 3 {
		t.Fatalf("it wins at once, with no job run: %v", got)
	}
	if got := f.bundleOf("Something else"); got != "newsletters" {
		t.Fatalf("another sender is left alone: %s", got)
	}
	info, _ := svc.BundleOf(ctx, f.uid, f.idOf("Issue 0 of the letter"))
	if info.Source != "override" || !info.Overridden || info.Confidence != 1 || !strings.Contains(info.Why[0], "Human") {
		t.Fatalf("%+v", info)
	}
	// The same correction again changes nothing; another one moves them again.
	if res, _ := svc.SetBundleOverride(ctx, f.uid, "writer@letters.example", bundles.Human); res.Matched != 3 || res.Changed != 0 {
		t.Fatalf("%+v", res)
	}
	if res, _ := svc.SetBundleOverride(ctx, f.uid, "writer@letters.example", bundles.Personal); res.Changed != 3 {
		t.Fatalf("a correction may put mail in Personal: %+v", res)
	}
	if _, err := svc.SetBundleOverride(ctx, f.uid, "writer@letters.example", bundles.Human); err != nil {
		t.Fatal(err)
	}
	// The job does not undo it, and mail that comes later follows it.
	f.mailFrom("INBOX", "c5@example.test", "Issue 5 of the letter", "writer@letters.example", "A Writer", "Next week.", bundles.SigUnsub)
	f.syncAll("INBOX")
	if run := f.score(); run.Scored != 1 {
		t.Fatalf("%+v", run)
	}
	if got := f.bundleOf("Issue 5 of the letter"); got != "human" {
		t.Fatalf("new mail from a corrected sender: %s", got)
	}
	if ov, _ := svc.ListBundleOverrides(ctx, f.uid); len(ov) != 1 || ov[0].Sender != "writer@letters.example" || ov[0].Bundle != bundles.Human {
		t.Fatalf("%+v", ov)
	}

	// Clearing goes back to the scorer.
	res, err = svc.ClearBundleOverride(ctx, f.uid, "writer@letters.example")
	if err != nil || res.Matched != 4 || res.Changed != 4 || res.Bundle != bundles.Newsletters {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.shown("bundle:newsletters"); len(got) != 5 {
		t.Fatalf("%v", got)
	}
	if _, err := svc.ClearBundleOverride(ctx, f.uid, "writer@letters.example"); !errors.Is(err, search.ErrBundleOverrideNotFound) {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{"", "nobody", "a b@c.example", `"x"@y.example`, "x@y", "a@b.example, c@d.example", "<a@b.example>"} {
		if _, err := svc.SetBundleOverride(ctx, f.uid, bad, bundles.Human); !errors.Is(err, search.ErrBundleSender) {
			t.Errorf("%q is not one address: %v", bad, err)
		}
	}
	if _, err := svc.SetBundleOverride(ctx, f.uid, "a@b.example", "spam"); !errors.Is(err, search.ErrBundleName) {
		t.Errorf("%v", err)
	}
}

// Every read of a bundle goes through the planner's visibility condition (06 §8).
func TestHiddenMailHasNoBundleInAnyCountOrReader(t *testing.T) {
	f := newFixture(t, 10)
	f.mailFrom("INBOX", "h1@example.test", "Secret letter", "letters@example.test", "Letters", "Hush.", bundles.SigUnsub)
	f.mailFrom("INBOX", "h2@example.test", "Public letter", "letters@example.test", "Letters", "Hello.", bundles.SigUnsub)
	f.syncAll("INBOX")
	ctx, svc := context.Background(), f.service()
	f.ignoreHit(f.hitOf("secret"))

	run := f.score()
	if run.Scored != 1 || f.bundleOf("Secret letter") != "" {
		t.Fatalf("ignored mail is not classified (06 §8): %+v %q", run, f.bundleOf("Secret letter"))
	}
	sum, _ := svc.BundleCounts(ctx, f.uid, "")
	if sum.Counts[1].Count != 1 || sum.Pending != 0 {
		t.Fatalf("%+v", sum)
	}
	if _, err := svc.BundleOf(ctx, f.uid, f.idOf("Secret letter")); !errors.Is(err, search.ErrNotScored) {
		t.Fatalf("a hidden message has no bundle to read: %v", err)
	}
	// A correction counts only what is shown, and leaves the hidden message for when it is shown again.
	res, err := svc.SetBundleOverride(ctx, f.uid, "letters@example.test", bundles.Human)
	if err != nil || res.Matched != 1 || res.Changed != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.shown("bundle:human"); !slices.Equal(got, []string{"Public letter"}) {
		t.Fatalf("%v", got)
	}
	f.restoreHit(f.mustRun("in:ignored")[0])
	if run := f.score(); run.Scored != 1 {
		t.Fatalf("restored mail is scored on the next run: %+v", run)
	}
	if got := f.bundleOf("Secret letter"); got != "human" {
		t.Fatalf("by the correction: %s", got)
	}

	// An ignore rule may be written with a bundle, and hides what the bundle holds.
	f.mailFrom("INBOX", "h3@example.test", "Your invoice from Acme", "billing@acme.example", "Acme", "Amount due: €12.00")
	f.syncAll("INBOX")
	f.score()
	if got := f.shown("invoice"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	f.createRule("Receipts out of my life", "bundle:receipts")
	if got := f.shown("invoice"); len(got) != 0 {
		t.Fatalf("a rule about a bundle hides it: %v", got)
	}
	sum, _ = svc.BundleCounts(ctx, f.uid, "")
	if sum.Counts[2].Count != 0 {
		t.Fatalf("and it is not counted: %+v", sum)
	}
}

func TestTwoUsersBundlesAndCorrectionsNeverMeet(t *testing.T) {
	u, control := storetest.Migrated(t, "bundles2")
	kr := storetest.NewKeyring(t)
	users := storetest.UserDBs(t, u, control, kr)
	alice, bob := storetest.NewUser(t, control, kr, "alice"), storetest.NewUser(t, control, kr, "bob")
	srvs := map[int64]*fakeServer{alice: newFakeServer(), bob: newFakeServer()}
	conn := connectorFunc(func(ctx context.Context, uid int64, fn func(Source) error) error { return srvs[uid].Do(ctx, uid, fn) })
	sy := New(users, conn, Config{})
	ctx := context.Background()
	for id, srv := range srvs {
		uid := srv.add("INBOX", "same@example.test", "The same letter")
		srv.edit("INBOX", uid, func(m *imap.Meta) {
			m.From = []imap.Address{{Name: "Writer", Addr: "writer@letters.example"}}
			m.HdrSignals = []string{bundles.SigUnsub}
		})
		if _, err := sy.Discover(ctx, id); err != nil {
			t.Fatal(err)
		}
		if _, err := sy.SyncMailbox(ctx, id, "INBOX"); err != nil {
			t.Fatal(err)
		}
	}
	svc := &search.Service{Users: users}
	if _, err := svc.SetBundleOverride(ctx, alice, "writer@letters.example", bundles.Human); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{alice, bob} {
		if _, err := svc.ScoreBundles(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	for who, want := range map[int64]bundles.Bundle{alice: bundles.Human, bob: bundles.Newsletters} {
		hits, err := svc.Search(ctx, who, "bundle:"+string(want), 10)
		if err != nil || len(hits) != 1 {
			t.Errorf("user %d: %v %v", who, hits, err)
		}
		ov, _ := svc.ListBundleOverrides(ctx, who)
		if (who == alice) != (len(ov) == 1) {
			t.Errorf("user %d has the corrections %v", who, ov)
		}
	}
}

// Mail indexed before the scorer had no signals. One job reads just the headers of those messages.
func (s *fakeServer) signalsFor(folder string) map[uint32][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uint32][]string{}
	for u, m := range s.folders[folder].msgs {
		out[u] = m.HdrSignals
	}
	return out
}

// Signals implements the optional part of a source that reads header signals, from what the fake message says.
func (f *fakeSource) Signals(_ context.Context, uids []uint32) ([]imap.SignalSet, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []imap.SignalSet
	for _, u := range uids {
		if m, ok := f.s.folders[f.sel].msgs[u]; ok {
			out = append(out, imap.SignalSet{UID: u, Signals: slices.Clone(m.HdrSignals)})
		}
	}
	return out, nil
}

func TestOldMailGetsItsSignalsFromJustTheHeadersAndIsThenScored(t *testing.T) {
	f := newFixture(t, 3)
	for i := range 7 {
		// An index built before signals existed: Meta carries none, so the column is NULL.
		uid := f.srv.add("INBOX", fmt.Sprintf("o%d@example.test", i), fmt.Sprintf("Old letter %d", i))
		f.srv.edit("INBOX", uid, func(m *imap.Meta) {
			m.From = []imap.Address{{Name: "Writer", Addr: "writer@letters.example"}}
		})
	}
	f.syncAll("INBOX")
	if n := f.count("select count(*) from contents where hdr_signals is null"); n != 7 {
		t.Fatalf("%d without signals", n)
	}
	if run := f.score(); run.Scored != 0 {
		t.Fatalf("a message whose headers are unknown is not scored on a guess: %+v", run)
	}
	// Now the server's messages say what their headers held (the fake's stand-in for the real fetch).
	for u := range f.srv.signalsFor("INBOX") {
		f.srv.edit("INBOX", u, func(m *imap.Meta) { m.HdrSignals = []string{bundles.SigBulk, bundles.SigUnsub} })
	}
	// One message is gone from the server before the job gets to it.
	f.srv.expunge("INBOX", 5)
	bodies := f.srv.bodyCalls
	n, err := f.sy.BackfillSignals(context.Background(), f.uid)
	if err != nil || n != 7 {
		t.Fatalf("%d %v", n, err)
	}
	if f.srv.bodyCalls != bodies {
		t.Fatalf("no body is read to learn a message's headers: %d body fetches", f.srv.bodyCalls-bodies)
	}
	if got := f.count("select count(*) from contents where hdr_signals = '{unknown}'"); got != 1 {
		t.Fatalf("the message the server no longer has is marked unknown, not asked for again: %d", got)
	}
	if got := f.count("select count(*) from contents where hdr_signals = '{bulk,unsub}'"); got != 6 {
		t.Fatalf("%d", got)
	}
	if n, _ := f.sy.BackfillSignals(context.Background(), f.uid); n != 0 {
		t.Fatalf("nothing is asked twice: %d", n)
	}
	run := f.score()
	if run.Scored != 7 {
		t.Fatalf("%+v", run)
	}
	if got := f.shown("bundle:newsletters"); len(got) != 6 {
		t.Fatalf("%v", got)
	}
}

// The measured speed of the first scoring of an archive (the bar is well above 1,000 messages a second).
func TestBackfillOfAnArchiveIsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("measures")
	}
	f := newFixture(t, 500)
	ctx := context.Background()
	const n = 50_000
	// Messages are put in the index directly: the speed of the scorer and its queries is what is measured, not the fake server's.
	if _, err := f.pool.Exec(ctx, `
insert into contents (stable_key, message_id, received_at, subject, subject_norm, from_addr, from_name, from_domain, to_addrs, snippet, body_text, state, hdr_signals, attachments_read)
select 'mid:g' || i, 'g' || i, now() - (i || ' minutes')::interval,
  case i % 6 when 0 then 'Your invoice #' || i || ' from Acme' when 1 then 'Weekly digest ' || i when 2 then 'Re: lunch ' || i
            when 3 then 'Your verification code' when 4 then '[org/repo] PR ' || i else 'Quick question about ' || i end,
  'x', 'sender' || (i % 500) || '@' || case i % 6 when 4 then 'github.com' else 'example' || (i % 40) || '.org' end,
  'Some Person ' || i, 'example.org', '[{"addr":"alice@example.test"}]', 'Amount due: €' || i || '.00 see the attached', 'body', 'text',
  case i % 6 when 1 then '{unsub,bulk}' when 3 then '{auto}' else '{}' end::text[], true
from generate_series(1, $1) i`, n); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `insert into mailboxes (name, sync_state, last_synced_at) values ('INBOX', 'ready', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `insert into message_locations (mailbox_id, uidvalidity, uid, content_id, internal_date)
select (select id from mailboxes where name = 'INBOX'), 1, id, id, received_at from contents`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	run := f.score()
	took := time.Since(start)
	t.Logf("BUNDLES scored %d messages in %s: %.0f messages a second (the bar is 1,000)", run.Scored, took.Round(time.Millisecond), run.PerSecond())
	if run.Scored != n || run.PerSecond() < 1000 {
		t.Fatalf("%+v", run)
	}
	// Steady state: nothing to do costs one cheap look.
	start = time.Now()
	if again := f.score(); again.Scored != 0 {
		t.Fatalf("%+v", again)
	}
	t.Logf("BUNDLES a run with nothing to do: %s", time.Since(start).Round(time.Millisecond))
	sum, err := f.service().BundleCounts(ctx, f.uid, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("BUNDLES counts: %+v", sum.Counts)
	// The planner's statistics are as a freshly loaded table has them until the database has looked: look, as it does in time.
	if _, err := f.pool.Exec(ctx, `analyze`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"bundle:receipts", "bundle:human from:sender7", "from:sender7", "tag:none"} {
		start = time.Now()
		hits, err := f.service().Search(ctx, f.uid, q, 50)
		t.Logf("BUNDLES %q over %d messages: %d hits in %s", q, n, len(hits), time.Since(start).Round(time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
	}
	start = time.Now()
	if _, err := f.service().BundleCounts(ctx, f.uid, ""); err != nil {
		t.Fatal(err)
	}
	t.Logf("BUNDLES the counts of the sidebar: %s", time.Since(start).Round(time.Millisecond))
}

// The same through a real Dovecot: messages with the headers and the parts that matter are put in bob's INBOX, indexed (the
// metadata pass carries their signals), their signals are forgotten and read again by the header job, and they are scored.
// Nothing is marked \Seen by reading them, and the messages are removed at the end.
func TestHeaderSignalsFromARealServerAreReadWithoutReadingTheMail(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the dev stack")
	}
	sy, f, _ := realFixture(t, "bob")
	ctx := context.Background()
	cfg := seed.Config{Addr: "localhost:1993", CAFile: filepath.Join(repoRootForTest(t), "deploy/dev/certs/tls.crt")}
	login, pw := "bob@franking.test", devPassword(t, "bob")
	stamp := time.Now().UnixNano()
	mk := func(name, headers, body string) string {
		id := fmt.Sprintf("%s-%d@bundles.example.test", name, stamp)
		raw := fmt.Sprintf("From: %s <%s@bundles.example.test>\r\nTo: bob@franking.test\r\nSubject: bundles test %s %d\r\nMessage-ID: <%s>\r\nDate: Mon, 07 Dec 2026 12:00:00 +0000\r\n%s%s",
			name, name, name, stamp, id, headers, body)
		uid, err := seed.Append(ctx, cfg, login, pw, "INBOX", []byte(raw), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := seed.Remove(context.Background(), cfg, login, pw, "INBOX", uid); err != nil {
				t.Errorf("removing %s: %v", name, err)
			}
		})
		return "mid:" + id
	}
	plain := "Content-Type: text/plain\r\n\r\nhello\r\n"
	letter := mk("letter", "List-Unsubscribe: <https://x.list-manage.com/u?1>, <mailto:u@letter.example>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\nPrecedence: bulk\r\nReturn-Path: <bounce@mcsv.net>\r\n", plain)
	robot := mk("robot", "Auto-Submitted: auto-generated\r\nX-Auto-Response-Suppress: All\r\n", plain)
	invite := mk("invite", "MIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=B\r\n\r\n",
		"--B\r\nContent-Type: text/plain\r\n\r\nJoin\r\n--B\r\nContent-Type: text/calendar; method=REQUEST\r\n\r\nBEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n--B--\r\n")
	human := mk("human", "", plain)

	if _, err := sy.Discover(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	if _, err := sy.SyncMailbox(ctx, f.uid, "INBOX"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{letter: "{bulk,esp:mailchimp,path-other,unsub,unsub-one-click}", robot: "{auto,suppress}", invite: "{calendar}", human: "{}"}
	read := func() map[string]string {
		got := map[string]string{}
		for key := range want {
			var s *string
			if err := f.pool.QueryRow(ctx, `select hdr_signals::text from contents where stable_key = $1`, key).Scan(&s); err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			if s == nil {
				got[key] = "NULL"
			} else {
				got[key] = *s
			}
		}
		return got
	}
	if got := read(); !maps.Equal(got, want) {
		t.Fatalf("from the metadata pass: %v, want %v", got, want)
	}

	// Mail indexed before signals existed: forget them, and read them again with just the headers.
	if _, err := f.pool.Exec(ctx, `update contents set hdr_signals = null`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	n, err := sy.BackfillSignals(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("SIGNALS %d messages got their signals from the headers alone in %s", n, time.Since(start).Round(time.Millisecond))
	if got := read(); !maps.Equal(got, want) {
		t.Fatalf("from the header job: %v, want %v", got, want)
	}
	if left := f.count("select count(*) from contents where hdr_signals is null"); left != 0 {
		t.Fatalf("%d left", left)
	}
	// Reading headers marks nothing seen: after another pass the four are still unseen on the server.
	if _, err := sy.SyncMailbox(ctx, f.uid, "INBOX"); err != nil {
		t.Fatal(err)
	}
	for key := range want {
		if f.count(`select count(*) from message_locations l join contents c on c.id = l.content_id where c.stable_key = $1 and '\Seen' = any(l.flags)`, key) != 0 {
			t.Errorf("%s was marked \\Seen on the server", key)
		}
	}
	if _, err := f.service().ScoreBundles(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	for key, b := range map[string]string{letter: "newsletters", robot: "notifications", invite: "calendar"} {
		var got string
		if err := f.pool.QueryRow(ctx, `select cb.bundle from content_bundles cb join contents c on c.id = cb.content_id where c.stable_key = $1`, key).Scan(&got); err != nil || got != b {
			t.Errorf("%s: %q %v, want %s", key, got, err, b)
		}
	}
}
