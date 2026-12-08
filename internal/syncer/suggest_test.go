package syncer

import (
	"context"
	"errors"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) suggest(field, prefix string) []search.Suggestion {
	f.t.Helper()
	got, err := f.service().Suggest(context.Background(), f.uid, field, prefix, 8)
	if err != nil {
		f.t.Fatalf("%s:%s: %v", field, prefix, err)
	}
	return got
}

func TestPeopleAreSuggestedByAddressOrNameWithTheirCounts(t *testing.T) {
	f := seedArchive(t)
	got := f.suggest("from", "ali")
	if len(got) != 1 || got[0].Value != "alice@acme.test" || got[0].Label != "Alice Smith <alice@acme.test>" || got[0].Count != 1 {
		t.Fatalf("from:ali: %+v", got)
	}
	// A name matches as well as an address, and the most frequent come first.
	if got := f.suggest("from", "acme"); len(got) != 1 || got[0].Value != "billing@acme.test" {
		t.Fatalf("a name: %+v", got) // "Acme Billing" starts with it; alice@acme.test does not start with it
	}
	if got := f.suggest("to", "bo"); len(got) != 1 || got[0].Value != "bob@example.test" {
		t.Fatalf("to:bo: %+v", got)
	}
	if got := f.suggest("cc", "d"); len(got) != 1 || got[0].Value != "dave@example.test" {
		t.Fatalf("cc:d: %+v", got)
	}
	if got := f.suggest("from", ""); len(got) < 3 {
		t.Fatalf("with nothing typed, the people who write most come first: %+v", got)
	}
}

func TestFoldersAreSuggestedWithTheirCounts(t *testing.T) {
	f := seedArchive(t)
	got := f.suggest("in", "i")
	if len(got) != 1 || got[0].Value != "INBOX" || got[0].Count != 3 {
		t.Fatalf("in:i: %+v", got)
	}
	if got := f.suggest("in", "arch"); len(got) != 1 || got[0].Value != "Archive" || got[0].Count != 1 {
		t.Fatalf("in:arch: %+v", got)
	}
}

// Ignored mail is not suggested and not counted: a person hidden by a rule leaves the suggestions.
func TestIgnoredMailIsNotSuggested(t *testing.T) {
	f := seedArchive(t)
	f.createRule("Acme", "from:acme")
	if got := f.suggest("from", "ali"); len(got) != 0 {
		t.Fatalf("a hidden sender is still suggested: %+v", got)
	}
	if got := f.suggest("in", "arch"); len(got) != 0 {
		t.Fatalf("a folder whose mail is all hidden is still suggested: %+v", got)
	}
	if got := f.suggest("in", "i"); len(got) != 1 || got[0].Count != 2 {
		t.Fatalf("the inbox counts what is shown: %+v", got)
	}
}

// The prefix is text, not a pattern: % and _ match themselves, and nothing else is a field.
func TestTheTypedPrefixIsLiteral(t *testing.T) {
	f := seedArchive(t)
	if got := f.suggest("from", "%"); len(got) != 0 {
		t.Fatalf("a percent sign matched everything: %+v", got)
	}
	if got := f.suggest("from", "_lice"); len(got) != 0 {
		t.Fatalf("an underscore matched a letter: %+v", got)
	}
	_, err := f.service().Suggest(context.Background(), f.uid, "subject", "x", 8)
	if !errors.Is(err, search.ErrSuggestField) {
		t.Fatalf("a field with nothing to suggest: %v", err)
	}
}
