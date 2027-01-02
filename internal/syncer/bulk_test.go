package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) tag(name string) search.TagInfo {
	f.t.Helper()
	tg, err := f.service().CreateTag(context.Background(), f.uid, name, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return tg
}

func (f *fixture) stage(sel search.Selection, kind, tag string) search.Batch {
	f.t.Helper()
	b, err := f.service().StageBulk(context.Background(), f.uid, sel, search.BulkAction{Kind: kind, Tag: tag})
	if err != nil {
		f.t.Fatalf("stage: %v", err)
	}
	return b
}

func (f *fixture) apply(id int64) search.Batch {
	f.t.Helper()
	b, err := f.service().ApplyBulk(context.Background(), f.uid, id)
	if err != nil {
		f.t.Fatalf("apply: %v", err)
	}
	return b
}

func (f *fixture) undo(id int64) search.Batch {
	f.t.Helper()
	b, err := f.service().UndoBulk(context.Background(), f.uid, id)
	if err != nil {
		f.t.Fatalf("undo: %v", err)
	}
	return b
}

func (f *fixture) idOf(subject string) int64 {
	f.t.Helper()
	var id int64
	if err := f.pool.QueryRow(context.Background(), "select id from contents where subject = $1", subject).Scan(&id); err != nil {
		f.t.Fatalf("%q: %v", subject, err)
	}
	return id
}

func TestTagNamesAreCheckedAndUnique(t *testing.T) {
	f := newFixture(t, 10)
	svc := f.service()
	ctx := context.Background()
	f.tag("2026 Taxes")
	if _, err := svc.CreateTag(ctx, f.uid, "2026 taxes", ""); !errors.Is(err, search.ErrTagExists) {
		t.Errorf("names are not case-sensitive: %v", err)
	}
	for _, bad := range []string{"", "   ", "tab\there", "x" + fmt.Sprintf("%0*d", 130, 0), strings.Repeat("a", 41), "a/b/c/d/e/f/g", "a//b", "a/ /b"} {
		if _, err := svc.CreateTag(ctx, f.uid, bad, ""); !errors.Is(err, search.ErrTagName) {
			t.Errorf("%q must be refused: %v", bad, err)
		}
	}
	if _, err := svc.CreateTag(ctx, f.uid, "Clients/Acme/Invoices/2026/Q1/March", ""); err != nil {
		t.Errorf("six levels deep is allowed: %v", err)
	}
	got, err := svc.UpdateTag(ctx, f.uid, f.tag("Old").ID, strp("New name"), strp("hue-2"))
	if err != nil || got.Name != "New name" || got.Color != "hue-2" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := svc.UpdateTag(ctx, f.uid, got.ID, strp("2026 TAXES"), nil); !errors.Is(err, search.ErrTagExists) {
		t.Errorf("renaming onto another tag: %v", err)
	}
	if err := svc.DeleteTag(ctx, f.uid, 9999); !errors.Is(err, search.ErrTagNotFound) {
		t.Errorf("%v", err)
	}
}

func strp(s string) *string { return &s }

// A query is staged with a preview, applied, found by tag:, and undone to exactly what it was.
func TestTagManyMessagesFromAQueryAndUndoIt(t *testing.T) {
	f := newFixture(t, 50)
	for i := 0; i < 30; i++ {
		f.srv.add("INBOX", fmt.Sprintf("t%d@example.test", i), fmt.Sprintf("Invoice %d", i))
	}
	for i := 0; i < 10; i++ {
		f.srv.add("INBOX", fmt.Sprintf("o%d@example.test", i), fmt.Sprintf("Lunch %d", i))
	}
	f.sync("INBOX")
	f.tag("2026 Taxes")

	// Three invoices carry the tag already: they are matched, and are not changed.
	for i := 0; i < 3; i++ {
		b := f.stage(search.Selection{IDs: []int64{f.idOf(fmt.Sprintf("Invoice %d", i))}}, search.TagAdd, "2026 Taxes")
		f.apply(b.ID)
	}
	staged := f.stage(search.Selection{Query: "invoice"}, search.TagAdd, "2026 Taxes")
	if staged.Matched != 30 || staged.WouldChange != 27 || len(staged.Samples) != 5 || staged.State != "staged" {
		t.Fatalf("the preview: %+v", staged)
	}
	if len(staged.ByMailbox) != 1 || staged.ByMailbox[0].Name != "INBOX" || staged.ByMailbox[0].Count != 30 {
		t.Fatalf("by folder: %+v", staged.ByMailbox)
	}
	if got := f.shown("tag:\"2026 taxes\""); len(got) != 3 {
		t.Fatalf("staging changes nothing: %v", got)
	}

	// One more invoice arrives between the preview and the apply: it is tagged too, and the drift says so.
	f.srv.add("INBOX", "late@example.test", "Invoice late")
	f.sync("INBOX")
	done := f.apply(staged.ID)
	if done.Changed != 28 || done.Matched != 31 || done.Drift != 1 || done.State != "applied" || done.AppliedAt == nil {
		t.Fatalf("applied: %+v", done)
	}
	if got := f.shown(`tag:"2026 taxes"`); len(got) != 31 {
		t.Fatalf("tagged: %d", len(got))
	}
	if got := f.shown(`tag:"2026 taxes" lunch`); len(got) != 0 {
		t.Fatalf("an unrelated mail was tagged: %v", got)
	}
	hits := f.search(`invoice 7`)
	if len(hits) == 0 || !slices.Equal(hits[0].Tags, []string{"2026 Taxes"}) {
		t.Fatalf("a hit says its tags: %+v", hits)
	}

	// Undo takes the tag off the 28 that got it from this batch, and leaves the 3 that had it before.
	back := f.undo(staged.ID)
	if back.State != "undone" || back.UndoneAt == nil {
		t.Fatalf("%+v", back)
	}
	if got := f.shown(`tag:"2026 taxes"`); len(got) != 3 {
		t.Fatalf("after undo: %v", got)
	}
	if _, err := f.service().UndoBulk(context.Background(), f.uid, staged.ID); !errors.Is(err, search.ErrBatchState) {
		t.Fatalf("a batch is undone once: %v", err)
	}
	if _, err := f.service().ApplyBulk(context.Background(), f.uid, staged.ID); !errors.Is(err, search.ErrBatchState) {
		t.Fatalf("an undone batch is not applied again: %v", err)
	}
}

// Removing a tag and undoing it puts back what was there, with the source and the time it had.
func TestUndoingARemovalRestoresTheExactState(t *testing.T) {
	f := newFixture(t, 10)
	for i := 0; i < 4; i++ {
		f.srv.add("INBOX", fmt.Sprintf("r%d@example.test", i), fmt.Sprintf("Report %d", i))
	}
	f.sync("INBOX")
	f.tag("Keep")
	f.apply(f.stage(search.Selection{Query: "report"}, search.TagAdd, "Keep").ID)
	// Make the state distinctive: one by a rule, long ago.
	if _, err := f.pool.Exec(context.Background(), `update content_tags set source = 'rule', created_at = '2025-01-02 03:04:05+00' where content_id = $1`, f.idOf("Report 2")); err != nil {
		t.Fatal(err)
	}
	snap := func() string {
		var s string
		if err := f.pool.QueryRow(context.Background(), `select coalesce(string_agg(content_id || ':' || source || ':' || created_at::text, ',' order by content_id), '') from content_tags`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snap()
	b := f.stage(search.Selection{Query: "report"}, search.TagRemove, "keep")
	if b.WouldChange != 4 {
		t.Fatalf("%+v", b)
	}
	if done := f.apply(b.ID); done.Changed != 4 {
		t.Fatalf("%+v", done)
	}
	if got := f.shown(`tag:keep`); len(got) != 0 {
		t.Fatalf("removed: %v", got)
	}
	f.undo(b.ID)
	if after := snap(); after != before {
		t.Fatalf("undo must restore the exact state:\nbefore %s\nafter  %s", before, after)
	}
}

func TestASelectionIsAQueryOrIdsAndIgnoredMailIsNotSelected(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "a@example.test", "Alpha budget")
	f.srv.add("INBOX", "b@example.test", "Beta budget")
	f.sync("INBOX")
	f.tag("T")
	svc := f.service()
	ctx := context.Background()
	for _, sel := range []search.Selection{{}, {Query: "budget", IDs: []int64{1}}, {Query: "  "}} {
		if _, err := svc.StageBulk(ctx, f.uid, sel, search.BulkAction{Kind: search.TagAdd, Tag: "T"}); !errors.Is(err, search.ErrSelection) {
			t.Errorf("%+v must be refused: %v", sel, err)
		}
	}
	if _, err := svc.StageBulk(ctx, f.uid, search.Selection{Query: "budget"}, search.BulkAction{Kind: "tag.add", Tag: "nope"}); !errors.Is(err, search.ErrTagNotFound) {
		t.Errorf("%v", err)
	}
	if _, err := svc.StageBulk(ctx, f.uid, search.Selection{Query: "budget"}, search.BulkAction{Kind: "mail.delete", Tag: "T"}); !errors.Is(err, search.ErrBulkAction) {
		t.Errorf("there is no action that touches mail: %v", err)
	}
	if _, err := svc.StageBulk(ctx, f.uid, search.Selection{Query: "budget from:"}, search.BulkAction{Kind: search.TagAdd, Tag: "T"}); err == nil {
		t.Error("a query that does not parse must be refused with its place")
	}
	// Excluded ids, and hidden mail: a rule that ignores Beta keeps it out of every selection.
	b := f.stage(search.Selection{Query: "budget", ExcludeIDs: []int64{f.idOf("Alpha budget")}}, search.TagAdd, "T")
	if b.Matched != 1 {
		t.Fatalf("exclude: %+v", b)
	}
	f.createRule("beta", "subject:beta")
	b = f.stage(search.Selection{Query: "budget"}, search.TagAdd, "T")
	if b.Matched != 1 || f.apply(b.ID).Changed != 1 {
		t.Fatalf("ignored mail must not be selected: %+v", b)
	}
	if got := f.shown("tag:t"); !slices.Equal(got, []string{"Alpha budget"}) {
		t.Fatalf("%v", got)
	}
}

func TestABatchExpires(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "a@example.test", "Alpha")
	f.sync("INBOX")
	f.tag("T")
	b := f.stage(search.Selection{Query: "alpha"}, search.TagAdd, "T")
	if _, err := f.pool.Exec(context.Background(), "update bulk_batches set expires_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service().ApplyBulk(context.Background(), f.uid, b.ID); !errors.Is(err, search.ErrBatchExpired) {
		t.Fatalf("%v", err)
	}
	b2 := f.stage(search.Selection{Query: "alpha"}, search.TagAdd, "T")
	f.apply(b2.ID)
	if _, err := f.pool.Exec(context.Background(), "update bulk_batches set expires_at = now() - interval '1 minute' where id = $1", b2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service().UndoBulk(context.Background(), f.uid, b2.ID); !errors.Is(err, search.ErrBatchExpired) {
		t.Fatalf("an applied batch can be undone for 24 hours only: %v", err)
	}
}

func TestTagSearchAndNestedTags(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "a@example.test", "Acme contract")
	f.srv.add("INBOX", "b@example.test", "Beta contract")
	f.srv.add("INBOX", "c@example.test", "Gamma contract")
	f.sync("INBOX")
	for name, subject := range map[string]string{"Clients/Acme": "Acme contract", "Clients/Beta": "Beta contract", "Clients": "Gamma contract"} {
		f.tag(name)
		f.apply(f.stage(search.Selection{IDs: []int64{f.idOf(subject)}}, search.TagAdd, name).ID)
	}
	if got := f.shown("tag:clients/acme"); !slices.Equal(got, []string{"Acme contract"}) {
		t.Errorf("a tag by name: %v", got)
	}
	if got := f.shown("tag:Clients/*"); len(got) != 3 {
		t.Errorf("the whole branch, including the tag itself: %v", got)
	}
	if got := f.shown("contract -tag:Clients/Acme"); len(got) != 2 {
		t.Errorf("without a tag: %v", got)
	}
	if _, err := f.run("tag:"); err == nil {
		t.Error("tag: with no name must be refused with its place")
	}
}
