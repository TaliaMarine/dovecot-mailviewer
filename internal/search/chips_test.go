package search

import (
	"errors"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

func TestChipsCutAQueryIntoItsClauses(t *testing.T) {
	text := `from:alice "budget review" -tag:done (invoice OR receipt) café`
	chips, err := Chips(text)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		text, kind, field, value string
		negated                  bool
	}
	wants := []want{
		{"from:alice", "field", "from", "alice", false},
		{`"budget review"`, "phrase", "", "budget review", false},
		{"-tag:done", "field", "tag", "done", true},
		{"(invoice OR receipt)", "group", "", "", false},
		{"café", "word", "", "café", false},
	}
	if len(chips) != len(wants) {
		t.Fatalf("%d chips: %+v", len(chips), chips)
	}
	for i, w := range wants {
		c := chips[i]
		if c.Text != w.text || c.Kind != w.kind || c.Field != w.field || c.Value != w.value || c.Negated != w.negated {
			t.Errorf("chip %d: %+v, want %+v", i, c, w)
		}
	}
}

func TestChipsSayWhereTheyAreInUTF16(t *testing.T) {
	// "é" is two bytes and one UTF-16 unit; "😀" is four bytes and two units.
	text := "é 😀 from:bob"
	chips, err := Chips(text)
	if err != nil {
		t.Fatal(err)
	}
	last := chips[len(chips)-1]
	units := []rune(text)
	_ = units
	if last.Text != "from:bob" || last.From != 5 || last.To != 13 {
		t.Fatalf("%+v", last)
	}
}

func TestEditedQueriesAreWrittenAsTheyWere(t *testing.T) {
	text := `from:alice "two  spaces kept" budget`
	chips, _ := Chips(text)
	if got := chips[0].Without; got != `"two  spaces kept" budget` {
		t.Errorf("without the first: %q", got)
	}
	if got := chips[1].Without; got != `from:alice budget` {
		t.Errorf("without the phrase: %q", got)
	}
	if got := chips[2].Without; got != `from:alice "two  spaces kept"` {
		t.Errorf("without the last: %q", got)
	}
	if got := chips[2].Flipped; got != `from:alice "two  spaces kept" -budget` {
		t.Errorf("negated: %q", got)
	}
	neg, _ := Chips(`a -b c`)
	if got := neg[1].Flipped; got != `a b c` {
		t.Errorf("with its minus off: %q", got)
	}
	// Both give back a query that parses.
	for _, c := range append(chips, neg...) {
		for _, q := range []string{c.Without, c.Flipped} {
			if q == "" {
				continue
			}
			if _, err := query.Parse(q); err != nil {
				t.Errorf("%q does not parse: %v", q, err)
			}
		}
	}
}

func TestAnOrCannotBeNegatedAsAChip(t *testing.T) {
	chips, _ := Chips(`a b OR c`)
	if len(chips) != 2 || chips[1].Kind != "or" || chips[1].Flipped != "" {
		t.Fatalf("%+v", chips)
	}
}

func TestChipsOfNothingAndOfNonsense(t *testing.T) {
	if chips, err := Chips("  "); err != nil || len(chips) != 0 {
		t.Fatalf("%v %v", chips, err)
	}
	_, err := Chips(`from:"unterminated`)
	var qe *query.Error
	if !errors.As(err, &qe) {
		t.Fatalf("a query that cannot be read is refused with its place: %v", err)
	}
}
