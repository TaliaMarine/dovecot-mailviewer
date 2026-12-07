package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// hitOf finds the one message a query returns, for the folder and UID the ignore calls take.
func (f *fixture) hitOf(q string) search.Hit {
	f.t.Helper()
	hits, err := f.run(q)
	if err != nil {
		f.t.Fatalf("%q: %v", q, err)
	}
	if len(hits) != 1 {
		f.t.Fatalf("%q: %d hits, want one", q, len(hits))
	}
	return hits[0]
}

func (f *fixture) ignoreHit(h search.Hit) {
	f.t.Helper()
	if err := f.service().IgnoreMessage(context.Background(), f.uid, h.Mailbox, h.UIDValidity, h.UID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) restoreHit(h search.Hit) bool {
	f.t.Helper()
	exc, err := f.service().RestoreMessage(context.Background(), f.uid, h.Mailbox, h.UIDValidity, h.UID)
	if err != nil {
		f.t.Fatal(err)
	}
	return exc
}

func (f *fixture) createRule(name, text string) search.RuleInfo {
	f.t.Helper()
	r, err := f.service().CreateRule(context.Background(), f.uid, name, text)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) deleteRule(id int64) search.RuleDeleted {
	f.t.Helper()
	d, err := f.service().DeleteRule(context.Background(), f.uid, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

// shown is what a normal search returns for the query, by subject.
func (f *fixture) shown(q string) []string {
	f.t.Helper()
	return subjectsOf(f.mustRun(q))
}

func (f *fixture) mustRun(q string) []search.Hit {
	f.t.Helper()
	hits, err := f.run(q)
	if err != nil {
		f.t.Fatalf("%q: %v", q, err)
	}
	return hits
}

func (f *fixture) ignoredView() []string {
	f.t.Helper()
	return subjectsOf(f.mustRun("in:ignored"))
}

func TestAManualIgnoreHidesEverywhereAndRestoreShowsItAgain(t *testing.T) {
	f := seedArchive(t)
	lunch := f.hitOf("pizza")
	f.ignoreHit(lunch)

	if got := f.shown("pizza"); len(got) != 0 {
		t.Fatalf("an ignored message is still searched: %v", got)
	}
	all, err := f.service().Facets(context.Background(), f.uid, "")
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 3 || folderCounts(all)["INBOX"] != 2 {
		t.Fatalf("counts still include the ignored message: %+v", all)
	}
	if got := f.ignoredView(); !slices.Equal(got, []string{"Lunch?"}) {
		t.Fatalf("the Ignored view: %v", got)
	}
	why := f.mustRun("in:ignored")[0]
	if !why.IgnoredByHand || len(why.IgnoredBy) != 0 {
		t.Fatalf("the Ignored view must say it was ignored by hand: %+v", why)
	}

	if exc := f.restoreHit(lunch); exc {
		t.Fatal("restoring a manual ignore needs no exception: no rule matches it")
	}
	if got := f.shown("pizza"); !slices.Equal(got, []string{"Lunch?"}) {
		t.Fatalf("restored message not shown again: %v", got)
	}
	if got := f.ignoredView(); len(got) != 0 {
		t.Fatalf("the Ignored view should be empty: %v", got)
	}
	if n := f.count("select count(*) from activity where kind in ('ignore', 'restore')"); n != 2 {
		t.Fatalf("the activity log holds %d entries for the ignore and the restore, want 2", n)
	}
}

func TestARuleHidesWhatItMatchesHistoryIncluded(t *testing.T) {
	f := seedArchive(t)
	preview, err := f.service().PreviewRule(context.Background(), f.uid, "from:acme")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Count != 2 || len(preview.Sample) != 2 || !slices.Equal(preview.Mailboxes, []string{"Archive", "INBOX"}) {
		t.Fatalf("the preview must say what would be hidden before it is: %+v", preview)
	}
	if got := f.shown("from:acme"); len(got) != 2 {
		t.Fatalf("a preview hides nothing: %v", got)
	}

	rule := f.createRule("Acme", "from:acme")
	if rule.Matches != 2 {
		t.Fatalf("the rule matches %d, want 2", rule.Matches)
	}
	if got := f.shown("budget OR invoice"); len(got) != 0 {
		t.Fatalf("a rule's matches are still shown: %v", got)
	}
	if got := f.ignoredView(); !slices.Equal(got, []string{"Budget review", "Invoice 4471"}) {
		t.Fatalf("the Ignored view: %v", got)
	}
	for _, h := range f.mustRun("in:ignored") {
		if h.IgnoredByHand || !slices.Equal(h.IgnoredBy, []string{"Acme"}) {
			t.Errorf("%s: says it is hidden by %v by hand=%v, want the rule Acme", h.Subject, h.IgnoredBy, h.IgnoredByHand)
		}
	}
}

func TestAnExceptionKeepsOneMessageShownWhileTheRuleStands(t *testing.T) {
	f := seedArchive(t)
	rule := f.createRule("Acme", "from:acme")
	budget := f.hitOf("in:ignored budget")

	if exc := f.restoreHit(budget); !exc {
		t.Fatal("restoring a message a rule matches is an exception, and must say so")
	}
	if got := f.shown("budget"); !slices.Equal(got, []string{"Budget review"}) {
		t.Fatalf("the exception is not shown: %v", got)
	}
	if got := f.ignoredView(); !slices.Equal(got, []string{"Invoice 4471"}) {
		t.Fatalf("the rule still hides the other one: %v", got)
	}

	// Deleting the rule: the exception is not the rule's, so it stays shown; nothing else the rule hid is left.
	d := f.deleteRule(rule.ID)
	if d.HiddenBefore != 1 || d.HiddenAfter != 0 {
		t.Fatalf("deleting the rule: %+v, want 1 hidden before and 0 after", d)
	}
	f.createRule("Acme again", "from:acme")
	if got := f.shown("budget"); !slices.Equal(got, []string{"Budget review"}) {
		t.Fatalf("an exception outlives its rule, and must still hold when the rule is made again: %v", got)
	}
}

func TestDeletingARuleRestoresWhatItHidExceptManualIgnores(t *testing.T) {
	f := seedArchive(t)
	rule := f.createRule("Acme", "from:acme")
	f.ignoreHit(f.hitOf("in:ignored invoice"))

	d := f.deleteRule(rule.ID)
	if d.HiddenBefore != 2 || d.HiddenAfter != 1 {
		t.Fatalf("deleting: %+v, want 2 hidden before (the rule's two), 1 after (the one ignored by hand)", d)
	}
	if got := f.ignoredView(); !slices.Equal(got, []string{"Invoice 4471"}) {
		t.Fatalf("the Ignored view after deleting the rule: %v", got)
	}
	if got := f.shown("budget"); !slices.Equal(got, []string{"Budget review"}) {
		t.Fatalf("what the rule hid comes back: %v", got)
	}
}

func TestARuleCannotDependOnTheHiddenMessages(t *testing.T) {
	f := seedArchive(t)
	for _, text := range []string{"in:ignored", "is:ignored budget", "-in:ignored"} {
		if _, err := f.service().CreateRule(context.Background(), f.uid, "x", text); err == nil {
			t.Errorf("%q: a rule that refers to the hidden messages was accepted", text)
		}
		if _, err := f.service().PreviewRule(context.Background(), f.uid, text); err == nil {
			t.Errorf("%q: the preview of such a rule was accepted", text)
		}
	}
	var e *query.Error
	_, err := f.service().PreviewRule(context.Background(), f.uid, "in:ignored")
	if !errors.As(err, &e) || !strings.Contains(e.Msg, "is what hides mail") {
		t.Fatalf("the refusal must explain itself: %v", err)
	}
	if n := f.count("select count(*) from ignore_rules"); n != 0 {
		t.Fatalf("%d rules were stored", n)
	}
}

func TestAMessageNotInTheIndexCannotBeIgnored(t *testing.T) {
	f := seedArchive(t)
	err := f.service().IgnoreMessage(context.Background(), f.uid, "INBOX", 999999, 999999)
	if !errors.Is(err, search.ErrNotInIndex) {
		t.Fatalf("got %v", err)
	}
}

// Every read path agrees, and none of them shows hidden mail, whatever mix of manual ignores, rules and exceptions is
// in force. This is the one choke point of 06 §8, checked from the outside: each query is run through search, the
// facets and the timeline, and their counts must agree with each other and with the Ignored view.
func TestEveryReadPathHidesWhatIsIgnored(t *testing.T) {
	f := seedArchive(t)
	f.ignoreHit(f.hitOf("pizza"))
	f.createRule("Old", "date:2019")
	f.createRule("Acme", "from:acme")
	f.restoreHit(f.hitOf("in:ignored budget")) // an exception inside a rule

	hidden := map[string]bool{}
	for _, s := range f.ignoredView() {
		hidden[s] = true
	}
	const messages = 4 // everything the fixture holds
	shownTotal := mustFacets(t, f, "").Total
	if shownTotal+len(hidden) != messages {
		t.Fatalf("shown %d and hidden %d do not add up to %d", shownTotal, len(hidden), messages)
	}
	if hiddenTotal := mustFacets(t, f, "in:ignored").Total; hiddenTotal != len(hidden) {
		t.Fatalf("the Ignored view counts %d, the search finds %d", hiddenTotal, len(hidden))
	}

	queries := []string{"", "budget", "from:acme", "after:2019-01-01", "in:INBOX", "has:attachment", "pizza OR budget", "in:archive", "subject:review", "body:zebra"}
	for _, q := range queries {
		// Search refuses an empty query; "everything" is in:any there, and the empty query everywhere else.
		searchQ := q
		if q == "" {
			searchQ = "in:any"
		}
		hits := f.mustRun(searchQ)
		for _, h := range hits {
			if hidden[h.Subject] {
				t.Errorf("%q shows %q, which is hidden", q, h.Subject)
			}
		}
		fc := mustFacets(t, f, q)
		if fc.Total != len(hits) {
			t.Errorf("%q: the search finds %d but the facets count %d", q, len(hits), fc.Total)
		}
		sum := 0
		for _, m := range fc.Mailboxes {
			sum += m.Count
		}
		if fc.Total > 0 && sum < fc.Total {
			t.Errorf("%q: the folder counts (%d) do not cover the total (%d)", q, sum, fc.Total)
		}
		months := 0
		buckets, err := f.service().Histogram(context.Background(), f.uid, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range buckets {
			months += b.Count
		}
		if months != len(hits) {
			t.Errorf("%q: the timeline counts %d, the search finds %d", q, months, len(hits))
		}
	}
}

func mustFacets(t *testing.T, f *fixture, q string) search.Facets {
	t.Helper()
	fc, err := f.service().Facets(context.Background(), f.uid, q)
	if err != nil {
		t.Fatalf("facets %q: %v", q, err)
	}
	return fc
}

// A message held in two folders comes back as the copy in the folder the query names, so that the folder's own list
// can tell whether it is hidden.
func TestAMessageInTwoFoldersIsShownFromTheFolderAsked(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "dup@example.test", "Kept twice")
	f.srv.add("Archive", "dup@example.test", "Kept twice")
	f.srv.setBody("dup@example.test", rawMsg("dup@example.test", "Kept twice", "text/plain", "twiceword"))
	f.sync("INBOX")
	f.sync("Archive")
	ctx := context.Background()
	svc := f.service()
	for folder, want := range map[string]string{"Archive": "Archive", "INBOX": "INBOX"} {
		hits, err := svc.Search(ctx, f.uid, "in:"+folder+" twiceword", 10)
		if err != nil || len(hits) != 1 {
			t.Fatalf("%s: %v, %d hits", folder, err, len(hits))
		}
		if hits[0].Mailbox != want {
			t.Errorf("asked for %s, shown from %s", folder, hits[0].Mailbox)
		}
	}
}
