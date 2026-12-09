package syncer

import (
	"slices"
	"testing"
)

// The archive is mostly Dutch, with French and English: a word matches in the stemmer of its own language (LANG-1).
func TestWordsMatchTheirOtherFormsInDutchAndFrench(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "l1@example.test", "Offerte voor twee deurpompen")
	f.srv.add("INBOX", "l2@example.test", "Wijzigingen algemene voorwaarden vanaf 15/5/2023")
	f.srv.add("INBOX", "l3@example.test", "Les pièces signées avant vendredi")
	f.srv.add("INBOX", "l4@example.test", "Quarterly numbers")
	f.sync("INBOX")

	for q, want := range map[string]string{
		"deurpomp":         "Offerte voor twee deurpompen",                     // Dutch: the singular of a plural
		"wijziging":        "Wijzigingen algemene voorwaarden vanaf 15/5/2023", // Dutch again
		"signé":            "Les pièces signées avant vendredi",                // French: another form, with its accent
		"signe":            "Les pièces signées avant vendredi",                // the same, typed without it
		"quarter":          "Quarterly numbers",                                // English still works
		"deurpomp offerte": "Offerte voor twee deurpompen",                     // several words, each matched in its own way
	} {
		if got := f.shown(q); !slices.Equal(got, []string{want}) {
			t.Errorf("%q found %v, want [%s]", q, got, want)
		}
	}
	if got := f.shown("nonexistentword"); len(got) != 0 {
		t.Errorf("a word that is nowhere found %v", got)
	}
}

// The text search parser reads "a/b" as one file name. Both words of a subject written that way must be found, and a path in a
// body must not hide its parts.
func TestWordsJoinedBySlashesAreFoundIndividually(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "s1@example.test", "RE: Vreemde/Verveelende geur")
	f.srv.add("INBOX", "s2@example.test", "Plans")
	f.srv.setBody("s2@example.test", rawMsg("s2@example.test", "Plans", "text/plain", "see the file reports/quarterly/summary for details"))
	f.sync("INBOX")
	for _, q := range []string{"vreemde", "verveelende", "vreemde verveelende", "vreemde/verveelende", `"vreemde/verveelende"`} {
		if got := f.shown(q); !slices.Equal(got, []string{"RE: Vreemde/Verveelende geur"}) {
			t.Errorf("%q found %v", q, got)
		}
	}
	for _, q := range []string{"reports", "quarterly", "summary"} {
		if got := f.shown(q); !slices.Equal(got, []string{"Plans"}) {
			t.Errorf("%q found %v in the body's path", q, got)
		}
	}
}

// Highlighting follows the stemmer that matched.
func TestAHitIsMarkedInTheLanguageThatMatched(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "h1@example.test", "Offerte voor twee deurpompen")
	f.sync("INBOX")
	hits := f.search("deurpomp")
	if len(hits) != 1 || !slices.Contains(matched(hits[0].SubjectParts), "deurpompen") {
		t.Fatalf("%+v", hits)
	}
}

// A word of five letters or more also matches the longer words that begin with it, where no stemmer joins them: Dutch Snowball
// reads "plaats" as `plat` and "plaatsen" as `plaats`. Those matches follow the ones the stemmers find.
func TestAWordAlsoMatchesWordsThatBeginWithIt(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "p1@example.test", "Plaatsen van een deurpomp")
	f.srv.add("INBOX", "p2@example.test", "Plaats van afspraak")
	f.srv.add("INBOX", "p3@example.test", "Signature of the manager")
	f.srv.add("INBOX", "p4@example.test", "Reference 44710")
	f.sync("INBOX")

	got := f.shown("plaats")
	if len(got) != 2 || got[0] != "Plaats van afspraak" || got[1] != "Plaatsen van een deurpomp" {
		t.Errorf("the exact word first, the longer word after it: %v", got)
	}
	if got := f.shown("plaats deurpomp"); !slices.Equal(got, []string{"Plaatsen van een deurpomp"}) {
		t.Errorf("a longer form with a second word: %v", got)
	}
	if got := f.shown("sign"); len(got) != 0 {
		t.Errorf("a word of four letters is not a beginning: %v", got)
	}
	if got := f.shown("4471"); len(got) != 0 {
		t.Errorf("a number is not a beginning of a longer number: %v", got)
	}
}
