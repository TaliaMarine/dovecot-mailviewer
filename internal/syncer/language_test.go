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
