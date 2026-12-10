package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

func (f *fixture) lens(name, text string) search.LensInfo {
	f.t.Helper()
	l, err := f.service().CreateLens(context.Background(), f.uid, name, text)
	if err != nil {
		f.t.Fatalf("lens %q %q: %v", name, text, err)
	}
	return l
}

func (f *fixture) lenses() map[string]search.LensInfo {
	f.t.Helper()
	list, err := f.service().ListLenses(context.Background(), f.uid)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]search.LensInfo{}
	for _, l := range list {
		out[l.Name] = l
	}
	return out
}

func sum(w [search.SparkWeeks]int) int {
	n := 0
	for _, x := range w {
		n += x
	}
	return n
}

func TestALensCountsWhatItMatchesWithItsWeeks(t *testing.T) {
	f := seedArchive(t)
	l := f.lens("Acme", "from:acme")
	if l.Count != 2 || l.Problem != "" {
		t.Fatalf("%+v", l)
	}
	// The clock is 10 March 2025; the two messages arrived on 1 March: the second week back, so the eleventh bar of twelve.
	if sum(l.Weeks) != 2 || l.Weeks[search.SparkWeeks-2] != 2 {
		t.Fatalf("the weekly counts are %v, want both in the second week back", l.Weeks)
	}
	// What a lens shows is what searching for it shows.
	if got := f.shown("lens:acme"); !slices.Equal(got, []string{"Budget review", "Invoice 4471"}) {
		t.Fatalf("searching for the lens: %v", got)
	}
}

func TestLensesNestAndANestedLensIsNamedWithoutCase(t *testing.T) {
	f := seedArchive(t)
	f.lens("Acme", "from:acme")
	f.lens("Acme with files", "lens:ACME has:attachment")
	if got := f.shown(`lens:"acme with files"`); !slices.Equal(got, []string{"Budget review"}) {
		t.Fatalf("a lens inside a lens: %v", got)
	}
	if n := f.lenses()["Acme with files"].Count; n != 1 {
		t.Fatalf("the nested lens counts %d, want 1", n)
	}
	fc := mustFacets(t, f, "lens:Acme")
	if fc.Total != 2 {
		t.Fatalf("the facets of a lens query count %d, want 2", fc.Total)
	}
}

func TestALensThatRefersBackToItselfIsRefusedWithTheChain(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()

	if _, err := svc.CreateLens(ctx, f.uid, "Self", "lens:Self"); err == nil || !strings.Contains(err.Error(), "refers back to itself") {
		t.Fatalf("a lens that is its own lens: %v", err)
	}
	a := f.lens("A", "from:acme")
	f.lens("B", "lens:A")
	text := "lens:B"
	_, err := svc.UpdateLens(ctx, f.uid, a.ID, nil, &text)
	var qe *query.Error
	if !errors.As(err, &qe) || !strings.Contains(qe.Msg, "refers back to itself") || !strings.Contains(qe.Msg, "a → b → a") {
		t.Fatalf("a cycle through another lens must name the chain: %v", err)
	}
	// Nothing was changed by the refused edit.
	if got := f.lenses()["A"].Query; got != "from:acme" {
		t.Fatalf("the refused edit changed the lens: %q", got)
	}
}

func TestAnUnknownLensIsRefusedWhereItIsWritten(t *testing.T) {
	f := seedArchive(t)
	_, err := f.run("budget lens:nothing")
	var qe *query.Error
	if !errors.As(err, &qe) || qe.At.Start != 7 || !strings.Contains(qe.Msg, "no lens is called that") {
		t.Fatalf("%v", err)
	}
}

func TestIgnoredMailIsNotInALens(t *testing.T) {
	f := seedArchive(t)
	f.lens("Acme", "from:acme")
	f.ignoreHit(f.hitOf("budget"))
	if n := f.lenses()["Acme"].Count; n != 1 {
		t.Fatalf("a message ignored by hand is still in the lens: %d", n)
	}
	f.createRule("Archive stuff", "in:archive")
	l := f.lenses()["Acme"]
	if l.Count != 0 || sum(l.Weeks) != 0 {
		t.Fatalf("a rule's matches are still in the lens or its sparkline: %+v", l)
	}
	if got := f.shown("lens:Acme"); len(got) != 0 {
		t.Fatalf("searching for the lens shows hidden mail: %v", got)
	}
}

func TestWhatIsNewIsCountedFromTheLastLook(t *testing.T) {
	f := seedArchive(t)
	l := f.lens("Everything", "in:any")
	if l.New != 0 || l.Count != 4 {
		t.Fatalf("a lens just made has nothing new: %+v", l)
	}
	// It was last looked at between the first and the second of the three recent messages.
	if _, err := f.pool.Exec(context.Background(), "update lenses set last_viewed_at = '2025-03-01 09:01:30+00' where id = $1", l.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.lenses()["Everything"]; got.New != 2 {
		t.Fatalf("%d new, want the two that arrived after the look", got.New)
	}
	viewed, err := f.service().ViewLens(context.Background(), f.uid, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	if viewed.New != 0 {
		t.Fatalf("looking at a lens leaves nothing new: %+v", viewed)
	}
	if n := f.count("select last_count from lenses where id = $1", l.ID); n != 4 {
		t.Fatalf("the count at the look is %d, want 4", n)
	}
}

func TestOneBrokenLensDoesNotBreakTheList(t *testing.T) {
	f := seedArchive(t)
	a := f.lens("A", "from:acme")
	f.lens("B", "lens:A")
	f.lens("C", "pizza")
	if err := f.service().DeleteLens(context.Background(), f.uid, a.ID); err != nil {
		t.Fatal(err)
	}
	got := f.lenses()
	if got["B"].Problem == "" || got["B"].Count != 0 {
		t.Fatalf("a lens whose lens is gone must say so: %+v", got["B"])
	}
	if got["C"].Problem != "" || got["C"].Count != 1 {
		t.Fatalf("the others are untouched: %+v", got["C"])
	}
}

func TestLensNamesAndWhatTheyMayHold(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()
	f.lens("Acme", "from:acme")
	if _, err := svc.CreateLens(ctx, f.uid, "acme", "pizza"); !errors.Is(err, search.ErrLensExists) {
		t.Errorf("a name differing only in case: %v", err)
	}
	if _, err := svc.CreateLens(ctx, f.uid, "   ", "pizza"); !errors.Is(err, search.ErrLensName) {
		t.Errorf("a blank name: %v", err)
	}
	if _, err := svc.CreateLens(ctx, f.uid, "Empty", "  "); !errors.Is(err, search.ErrEmptyQuery) {
		t.Errorf("a blank query: %v", err)
	}
	for _, q := range []string{"in:ignored", "-is:ignored budget"} {
		if _, err := svc.CreateLens(ctx, f.uid, "Hidden", q); err == nil || !strings.Contains(err.Error(), "does not show hidden mail") {
			t.Errorf("%q: a lens of hidden mail was accepted: %v", q, err)
		}
	}
	if _, err := svc.CreateLens(ctx, f.uid, "Typo", "cat:x"); err == nil {
		t.Error("a lens the planner cannot answer was accepted")
	}
	// A rule must not depend on a lens that can be edited somewhere else.
	if _, err := svc.CreateRule(ctx, f.uid, "x", "lens:Acme"); err == nil || !strings.Contains(err.Error(), "cannot refer to a lens") {
		t.Errorf("a rule that refers to a lens: %v", err)
	}
	if n := f.count("select count(*) from lenses"); n != 1 {
		t.Errorf("%d lenses stored, want only the first", n)
	}
}

func TestALensIsRenamedChangedAndDeleted(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()
	l := f.lens("Acme", "from:acme")
	name, text := "Acme mail", "from:acme has:attachment"
	u, err := svc.UpdateLens(ctx, f.uid, l.ID, &name, &text)
	if err != nil || u.Name != "Acme mail" || u.Count != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	if err := svc.DeleteLens(ctx, f.uid, l.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteLens(ctx, f.uid, l.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("deleting it again: %v", err)
	}
}

// Every ready-made lens is offered only because it works: this makes each one and counts it.
func TestEveryTemplateWorks(t *testing.T) {
	f := seedArchive(t)
	for _, tpl := range search.Templates() {
		l := f.lens(tpl.Name, tpl.Query)
		if l.Problem != "" {
			t.Errorf("template %q: %s", tpl.Name, l.Problem)
		}
	}
	// "Large mail" is over 5 MB, and the one big message here is exactly 5 MB: the template works and matches nothing.
	if got := f.lenses()["Large mail"].Count; got != 0 {
		t.Errorf("Large mail counts %d, want 0", got)
	}
	if got := f.lenses()["Flagged"].Count; got != 1 {
		t.Errorf("Flagged counts %d, want the one flagged message", got)
	}
}
