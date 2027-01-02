package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
)

// agentCtx is a call made on behalf of an access token with these restrictions.
func agentCtx(r tokens.Restrictions) context.Context {
	return search.WithAgent(context.Background(), r.Query())
}

func (f *fixture) agentSubjects(ctx context.Context, q string) []string {
	f.t.Helper()
	hits, err := f.service().Search(ctx, f.uid, q, 100)
	if err != nil {
		f.t.Fatalf("%q: %v", q, err)
	}
	var out []string
	for _, h := range hits {
		out = append(out, h.Subject)
	}
	slices.Sort(out)
	return out
}

func (f *fixture) idsOfAll(subjects ...string) []int64 {
	var ids []int64
	for _, s := range subjects {
		ids = append(ids, f.idOf(s))
	}
	return ids
}

// A token sees what the person sees, less the Ignored view: the Ignored view is closed to it, whatever it asks, and ids it names
// are checked like a query is.
func TestAnAgentNeverSeesIgnoredMailOrTheIgnoredView(t *testing.T) {
	f := newFixture(t, 20)
	f.srv.add("INBOX", "a@example.test", "Budget plan")
	f.srv.add("INBOX", "b@example.test", "Budget secret")
	f.sync("INBOX")
	f.ignoreHit(f.hitOf("secret"))
	ctx := agentCtx(tokens.Restrictions{})

	if got := f.agentSubjects(ctx, "budget"); !slices.Equal(got, []string{"Budget plan"}) {
		t.Fatalf("an ignored message is hidden from an agent: %v", got)
	}
	for _, q := range []string{"is:ignored", "in:ignored", "is:ignored budget", "budget in:ignored"} {
		if got := f.agentSubjects(ctx, q); len(got) != 0 {
			t.Errorf("the Ignored view is closed to an agent: %q found %v", q, got)
		}
	}
	// The person's own call still sees it in the Ignored view.
	if got := f.agentSubjects(context.Background(), "is:ignored"); !slices.Equal(got, []string{"Budget secret"}) {
		t.Fatalf("the person's Ignored view: %v", got)
	}
	ids := f.idsOfAll("Budget plan", "Budget secret")
	vis, err := f.service().VisibleIDs(ctx, f.uid, ids)
	if err != nil || len(vis) != 1 || vis[0] != ids[0] {
		t.Fatalf("an id that names an ignored message is not visible: %v %v", vis, err)
	}
	// And a bulk action by ids reaches nothing it may not see.
	f.tag("Mine")
	b, err := f.service().StageBulk(ctx, f.uid, search.Selection{IDs: ids}, search.BulkAction{Kind: search.TagAdd, Tag: "Mine"})
	if err != nil || b.Matched != 1 {
		t.Fatalf("an agent's ids are checked: %+v %v", b, err)
	}
	p := f.stage(search.Selection{IDs: ids}, search.TagAdd, "Mine")
	if p.Matched != 2 {
		t.Fatalf("the person's own ids are not filtered: %d", p.Matched)
	}
}

// What a token may see is narrowed by its restrictions, in every path: search, facets, the histogram, tag counts, ids.
func TestRestrictionsNarrowEverythingAnAgentCanAsk(t *testing.T) {
	f := newFixture(t, 20)
	f.srv.add("INBOX", "v1@example.test", "Budget from the VIP")
	f.srv.add("INBOX", "v2@example.test", "Budget from anyone")
	f.srv.add("Projects", "p1@example.test", "Budget in projects")
	f.sync("INBOX")
	f.sync("Projects")
	f.lens("VIP", `subject:vip`)
	f.tag("Finance")
	f.apply(f.stage(search.Selection{Query: "budget"}, search.TagAdd, "Finance").ID)

	all := context.Background()
	lensOnly := agentCtx(tokens.Restrictions{Lenses: []string{"VIP"}})
	if got := f.agentSubjects(all, "budget"); len(got) != 3 {
		t.Fatalf("the person: %v", got)
	}
	if got := f.agentSubjects(lensOnly, "budget"); !slices.Equal(got, []string{"Budget from the VIP"}) {
		t.Fatalf("restricted to the VIP lens: %v", got)
	}
	// Whatever the agent asks, it stays inside: a query that would reach outside finds nothing more.
	for _, q := range []string{"subject:anyone", "in:Projects", "budget OR from", "-subject:vip", "lens:VIP OR in:Projects"} {
		for _, s := range f.agentSubjects(lensOnly, q) {
			if !strings.Contains(s, "VIP") {
				t.Errorf("%q escaped its restriction: %q", q, s)
			}
		}
	}
	fc, err := f.service().Facets(lensOnly, f.uid, "budget")
	if err != nil {
		t.Fatal(err)
	}
	if fc.Total != 1 {
		t.Fatalf("facet counts are inside the restriction: %d", fc.Total)
	}
	tc, err := f.service().TagCounts(lensOnly, f.uid)
	if err != nil || len(tc) != 1 || tc[0].Name != "Finance" || tc[0].Count != 1 {
		t.Fatalf("tag counts are inside the restriction: %+v %v", tc, err)
	}
	if n, _ := f.service().TagCounts(all, f.uid); n[0].Count != 3 {
		t.Fatalf("the person counts all: %+v", n)
	}
	ids := f.idsOfAll("Budget from the VIP", "Budget from anyone", "Budget in projects")
	if vis, _ := f.service().VisibleIDs(lensOnly, f.uid, ids); len(vis) != 1 || vis[0] != ids[0] {
		t.Fatalf("ids outside the restriction are not visible: %v", vis)
	}

	folder := agentCtx(tokens.Restrictions{Mailboxes: []string{"Projects"}})
	if got := f.agentSubjects(folder, "budget"); !slices.Equal(got, []string{"Budget in projects"}) {
		t.Fatalf("restricted to a folder: %v", got)
	}
	both := agentCtx(tokens.Restrictions{Mailboxes: []string{"INBOX"}, Lenses: []string{"VIP"}})
	if got := f.agentSubjects(both, "budget"); !slices.Equal(got, []string{"Budget from the VIP"}) {
		t.Fatalf("restrictions are ANDed: %v", got)
	}
}

func TestRestrictionsByCaseBundleAndDate(t *testing.T) {
	f := newFixture(t, 20)
	f.srv.add("INBOX", "o1@example.test", "Old letter")
	f.srv.add("INBOX", "n1@example.test", "New letter")
	f.srv.add("INBOX", "n2@example.test", "New notice")
	f.sync("INBOX")
	for s, d := range map[string]string{"Old letter": "2020-05-01", "New letter": "2026-05-01", "New notice": "2026-06-01"} {
		if _, err := f.pool.Exec(context.Background(), `update contents set received_at = $2::timestamptz where subject = $1`, s, d+" 10:00+00"); err != nil {
			t.Fatal(err)
		}
	}
	k := f.newCase("Evidence")
	f.apply(f.stageCase(search.Selection{Query: "letter"}, search.CaseAdd, k.Name).ID)

	if got := f.agentSubjects(agentCtx(tokens.Restrictions{Cases: []string{"Evidence"}}), "letter OR notice"); !slices.Equal(got, []string{"New letter", "Old letter"}) {
		t.Fatalf("a case: %v", got)
	}
	if got := f.agentSubjects(agentCtx(tokens.Restrictions{NotBefore: "2024-01-01"}), "letter OR notice"); !slices.Equal(got, []string{"New letter", "New notice"}) {
		t.Fatalf("nothing older than a date: %v", got)
	}
	if got := f.agentSubjects(agentCtx(tokens.Restrictions{NotBefore: "2024-01-01", Cases: []string{"Evidence"}}), "letter OR notice"); !slices.Equal(got, []string{"New letter"}) {
		t.Fatalf("a date and a case: %v", got)
	}
}

// A restriction that can no longer be worked out (its lens was deleted) shows the agent nothing and says why: it never falls back to
// showing everything.
func TestARestrictionThatCannotBeWorkedOutFailsClosed(t *testing.T) {
	f := newFixture(t, 20)
	f.srv.add("INBOX", "a@example.test", "Budget")
	f.sync("INBOX")
	l := f.lens("Gone soon", "budget")
	ctx := agentCtx(tokens.Restrictions{Lenses: []string{"Gone soon"}})
	if got := f.agentSubjects(ctx, "budget"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if err := f.service().DeleteLens(context.Background(), f.uid, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service().Search(ctx, f.uid, "budget", 10); err == nil {
		t.Fatal("a deleted lens must not turn the restriction off")
	}
	if _, err := f.service().VisibleIDs(ctx, f.uid, []int64{f.idOf("Budget")}); err == nil {
		t.Fatal("ids too")
	}
	bad := search.WithAgent(context.Background(), `subject:(`)
	if _, err := f.service().Search(bad, f.uid, "budget", 10); err == nil {
		t.Fatal("a restriction that does not parse shows nothing")
	}
	if _, err := f.service().Search(search.WithAgent(context.Background(), "is:ignored"), f.uid, "budget", 10); err == nil {
		t.Fatal("a restriction cannot ask for the Ignored view")
	}
	_ = errors.Is
}

// The facets' total of the person is not changed by any of this.
func TestThePersonsOwnCallsAreUnchanged(t *testing.T) {
	f := newFixture(t, 20)
	f.srv.add("INBOX", "a@example.test", "Budget")
	f.sync("INBOX")
	if got := f.agentSubjects(context.Background(), "budget"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
}
