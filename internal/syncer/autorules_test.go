package syncer

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) autoRule(name, q string, acts ...search.RuleAction) search.AutoRule {
	f.t.Helper()
	r, err := f.service().CreateAutoRule(context.Background(), f.uid, name, q, acts)
	if err != nil {
		f.t.Fatalf("rule: %v", err)
	}
	return r
}

func (f *fixture) runRules() int {
	f.t.Helper()
	n, err := f.service().RunAutoRules(context.Background(), f.uid)
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

// A rule applies to mail that arrives after it was made. Mail that is here already is a choice, made with a preview.
func TestARuleTagsNewMailAndPreviewsTheBackfill(t *testing.T) {
	f := newFixture(t, 50)
	for i := 0; i < 5; i++ {
		f.srv.add("INBOX", fmt.Sprintf("old%d@example.test", i), fmt.Sprintf("Invoice old %d", i))
	}
	f.sync("INBOX")
	f.tag("Finance/Invoices")
	k := f.newCase("Bookkeeping")
	r := f.autoRule("Invoices", "invoice", search.RuleAction{Kind: "tag", Name: "Finance/Invoices"}, search.RuleAction{Kind: "case", Name: k.Name})

	if n := f.runRules(); n != 0 {
		t.Fatalf("a new rule is for new mail only: %d", n)
	}
	if got := f.shown("tag:Finance/*"); len(got) != 0 {
		t.Fatalf("%v", got)
	}

	f.srv.add("INBOX", "new1@example.test", "Invoice new 1")
	f.srv.add("INBOX", "new2@example.test", "Lunch plans")
	f.sync("INBOX")
	if n := f.runRules(); n != 1 {
		t.Fatalf("one new message matches: %d", n)
	}
	if got := f.shown("tag:Finance/*"); len(got) != 1 || got[0] != "Invoice new 1" {
		t.Fatalf("%v", got)
	}
	if got := f.shown("case:bookkeeping"); len(got) != 1 {
		t.Fatalf("the rule's case action: %v", got)
	}
	var source string
	if err := f.pool.QueryRow(context.Background(), `select source from content_tags limit 1`).Scan(&source); err != nil || source != "rule" {
		t.Fatalf("a rule says so: %q %v", source, err)
	}
	if n := f.runRules(); n != 0 {
		t.Fatalf("a message is looked at once: %d", n)
	}

	// The backfill: a preview for each action, applied and undone like any batch.
	batches, err := f.service().PreviewAutoRule(context.Background(), f.uid, r.ID)
	if err != nil || len(batches) != 2 {
		t.Fatalf("%+v %v", batches, err)
	}
	if batches[0].Matched != 6 || batches[0].WouldChange != 5 || batches[0].Source != "rule" {
		t.Fatalf("the preview: %+v", batches[0])
	}
	if got := f.shown("tag:Finance/*"); len(got) != 1 {
		t.Fatalf("previewing changes nothing: %v", got)
	}
	f.apply(batches[0].ID)
	if got := f.shown("tag:Finance/*"); len(got) != 6 {
		t.Fatalf("%v", got)
	}
	f.undo(batches[0].ID)
	if got := f.shown("tag:Finance/*"); len(got) != 1 {
		t.Fatalf("the rule's own tagging of new mail survives the undo: %v", got)
	}
}

func TestARuleHoldsBackUntilTheTextIsReadAndStopsWhenOff(t *testing.T) {
	f := newFixture(t, 50)
	f.srv.add("INBOX", "seed@example.test", "Seed")
	f.sync("INBOX")
	f.tag("Flag")
	r := f.autoRule("Budget", "budget", search.RuleAction{Kind: "tag", Name: "Flag"})

	f.srv.add("INBOX", "b1@example.test", "Budget one")
	f.sync("INBOX")
	// A message whose text has not been read holds the rule back at that message.
	if _, err := f.pool.Exec(context.Background(), `update contents set state = 'metadata' where subject = 'Budget one'`); err != nil {
		t.Fatal(err)
	}
	if n := f.runRules(); n != 0 {
		t.Fatalf("held back: %d", n)
	}
	if _, err := f.pool.Exec(context.Background(), `update contents set state = 'text' where subject = 'Budget one'`); err != nil {
		t.Fatal(err)
	}
	if n := f.runRules(); n != 1 {
		t.Fatalf("now it runs: %d", n)
	}

	off := false
	if _, err := f.service().UpdateAutoRule(context.Background(), f.uid, r.ID, search.AutoRulePatch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	f.srv.add("INBOX", "b2@example.test", "Budget two")
	f.sync("INBOX")
	if n := f.runRules(); n != 0 {
		t.Fatalf("a rule that is off does nothing: %d", n)
	}
	// Turning it on again does not tag what came while it was off.
	on := true
	if _, err := f.service().UpdateAutoRule(context.Background(), f.uid, r.ID, search.AutoRulePatch{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	if n := f.runRules(); n != 0 {
		t.Fatalf("%d", n)
	}
	if got := f.shown("tag:flag"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
}

func TestRulesAreChecked(t *testing.T) {
	f := newFixture(t, 10)
	f.tag("T")
	svc := f.service()
	ctx := context.Background()
	act := []search.RuleAction{{Kind: "tag", Name: "T"}}
	if _, err := svc.CreateAutoRule(ctx, f.uid, "bad", "from:", act); err == nil {
		t.Error("a query that cannot be parsed must be refused")
	}
	if _, err := svc.CreateAutoRule(ctx, f.uid, "bad", "invoice", nil); !errors.Is(err, search.ErrRuleActions) {
		t.Errorf("a rule does something: %v", err)
	}
	if _, err := svc.CreateAutoRule(ctx, f.uid, "bad", "invoice", []search.RuleAction{{Kind: "tag", Name: "nope"}}); !errors.Is(err, search.ErrTagNotFound) {
		t.Errorf("%v", err)
	}
	if _, err := svc.CreateAutoRule(ctx, f.uid, "bad", "invoice", []search.RuleAction{{Kind: "imap.delete", Name: "T"}}); !errors.Is(err, search.ErrRuleActions) {
		t.Errorf("there are no mailbox actions: %v", err)
	}
	if _, err := svc.CreateAutoRule(ctx, f.uid, " ", "invoice", act); !errors.Is(err, search.ErrRuleName) {
		t.Errorf("%v", err)
	}
	f.autoRule("One", "invoice", act...)
	if _, err := svc.CreateAutoRule(ctx, f.uid, "one", "receipt", act); !errors.Is(err, search.ErrRuleExists) {
		t.Errorf("%v", err)
	}
	// Deleting the tag takes it out of the rule, which is then left with no actions and does nothing.
	tg, _ := svc.ListTags(ctx, f.uid)
	if err := svc.DeleteTag(ctx, f.uid, tg[0].ID); err != nil {
		t.Fatal(err)
	}
	rs, err := svc.ListAutoRules(ctx, f.uid)
	if err != nil || len(rs) != 1 || len(rs[0].Actions) != 0 {
		t.Fatalf("%+v %v", rs, err)
	}
}
