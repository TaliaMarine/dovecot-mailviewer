package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) newCase(name string) search.CaseInfo {
	f.t.Helper()
	k, err := f.service().CreateCase(context.Background(), f.uid, name, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return k
}

func (f *fixture) stageCase(sel search.Selection, kind, name string) search.Batch {
	f.t.Helper()
	b, err := f.service().StageBulk(context.Background(), f.uid, sel, search.BulkAction{Kind: kind, Case: name})
	if err != nil {
		f.t.Fatalf("stage: %v", err)
	}
	return b
}

func TestACaseIsFilledWithAPreviewFoundByCaseAndUndoneExactly(t *testing.T) {
	f := newFixture(t, 50)
	for i := 0; i < 6; i++ {
		f.srv.add("INBOX", fmt.Sprintf("d%d@example.test", i), fmt.Sprintf("Dispute %d", i))
	}
	f.srv.add("INBOX", "x@example.test", "Lunch")
	f.sync("INBOX")
	k := f.newCase("Dispute with the landlord")
	if _, err := f.service().CreateCase(context.Background(), f.uid, "dispute WITH the landlord", ""); !errors.Is(err, search.ErrCaseExists) {
		t.Fatalf("names are not case-sensitive: %v", err)
	}

	b := f.stageCase(search.Selection{Query: "dispute"}, search.CaseAdd, k.Name)
	if b.Matched != 6 || b.WouldChange != 6 || b.Case != k.Name || b.Tag != "" {
		t.Fatalf("the preview: %+v", b)
	}
	if got := f.shown(`case:"dispute with the landlord"`); len(got) != 0 {
		t.Fatalf("staging changes nothing: %v", got)
	}
	if done := f.apply(b.ID); done.Changed != 6 {
		t.Fatalf("%+v", done)
	}
	if got := f.shown(`case:"Dispute with the landlord"`); len(got) != 6 {
		t.Fatalf("in the case: %v", got)
	}
	if got := f.shown(`has:case`); len(got) != 6 {
		t.Fatalf("has:case: %v", got)
	}
	hits := f.search("dispute 3")
	if len(hits) == 0 || !slices.Equal(hits[0].Cases, []string{"Dispute with the landlord"}) {
		t.Fatalf("a hit says its cases: %+v", hits)
	}
	got, err := f.service().GetCase(context.Background(), f.uid, k.ID)
	if err != nil || got.Count != 6 {
		t.Fatalf("%+v %v", got, err)
	}

	// A note on one message, and taking the others out and undoing it puts the note back.
	id := f.idOf("Dispute 2")
	if err := f.service().SetCaseItemNote(context.Background(), f.uid, k.ID, id, "Sent the notice on the 3rd"); err != nil {
		t.Fatal(err)
	}
	if err := f.service().SetCaseItemNote(context.Background(), f.uid, k.ID, f.idOf("Lunch"), "x"); !errors.Is(err, search.ErrCaseItem) {
		t.Fatalf("a message outside the case has no note: %v", err)
	}
	rm := f.stageCase(search.Selection{Query: "case:\"dispute with the landlord\""}, search.CaseRemove, k.Name)
	f.apply(rm.ID)
	if got := f.shown(`has:case`); len(got) != 0 {
		t.Fatalf("taken out: %v", got)
	}
	f.undo(rm.ID)
	tl, err := f.service().CaseTimeline(context.Background(), f.uid, k.ID, 0)
	if err != nil || len(tl.Items) != 6 {
		t.Fatalf("%+v %v", tl, err)
	}
	var noted string
	for _, it := range tl.Items {
		if it.ID == id {
			noted = it.Note
		}
	}
	if noted != "Sent the notice on the 3rd" {
		t.Fatalf("undo puts the note back: %q", noted)
	}

	// Undoing the first batch empties the case again.
	f.undo(b.ID)
	if got := f.shown(`has:case`); len(got) != 0 {
		t.Fatalf("after undo: %v", got)
	}
}

func TestACaseTimelineShowsGapsTombstonesAndNeverIgnoredMail(t *testing.T) {
	f := newFixture(t, 50)
	f.srv.add("INBOX", "a@example.test", "First letter")
	second := f.srv.add("INBOX", "b@example.test", "Second letter")
	f.srv.add("INBOX", "c@example.test", "Third letter")
	f.srv.add("INBOX", "d@example.test", "Secret letter")
	f.sync("INBOX")
	dates := map[string]string{"First letter": "2026-01-01", "Second letter": "2026-01-03", "Third letter": "2026-03-01", "Secret letter": "2026-03-02"}
	for subject, d := range dates {
		if _, err := f.pool.Exec(context.Background(), `update contents set received_at = $2::timestamptz where subject = $1`, subject, d+" 10:00+00"); err != nil {
			t.Fatal(err)
		}
	}
	k := f.newCase("Letters")
	f.apply(f.stageCase(search.Selection{Query: "letter"}, search.CaseAdd, k.Name).ID)

	// The person ignores one, and the server loses another.
	f.ignoreHit(f.hitOf("Secret"))
	f.srv.expunge("INBOX", second)
	f.sync("INBOX")

	tl, err := f.service().CaseTimeline(context.Background(), f.uid, k.ID, 14)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	removed := 0
	for _, it := range tl.Items {
		subjects = append(subjects, it.Subject)
		if it.Removed {
			removed++
			if it.Mailbox != "" {
				t.Errorf("a tombstone has no folder: %+v", it)
			}
		}
	}
	if !slices.Equal(subjects, []string{"First letter", "Second letter", "Third letter"}) || removed != 1 {
		t.Fatalf("the timeline: %v removed=%d", subjects, removed)
	}
	if tl.Hidden != 1 {
		t.Fatalf("hidden (ignored) must be counted and not shown: %d", tl.Hidden)
	}
	if len(tl.Gaps) != 1 || tl.Gaps[0].Days < 55 {
		t.Fatalf("one gap, between the second and third letters: %+v", tl.Gaps)
	}
}

func TestDeletingACaseKeepsTheMessages(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "a@example.test", "Keep me")
	f.sync("INBOX")
	k := f.newCase("Temp")
	f.apply(f.stageCase(search.Selection{Query: "keep"}, search.CaseAdd, k.Name).ID)
	if err := f.service().DeleteCase(context.Background(), f.uid, k.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.shown("keep"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if err := f.service().DeleteCase(context.Background(), f.uid, k.ID); !errors.Is(err, search.ErrCaseNotFound) {
		t.Fatal(err)
	}
	if _, err := f.service().StageBulk(context.Background(), f.uid, search.Selection{Query: "keep"}, search.BulkAction{Kind: search.CaseAdd, Case: "Temp"}); !errors.Is(err, search.ErrCaseNotFound) {
		t.Fatal(err)
	}
}
