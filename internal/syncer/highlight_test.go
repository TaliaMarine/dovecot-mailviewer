package syncer

import (
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func matched(parts []search.Part) []string {
	var out []string
	for _, p := range parts {
		if p.Match {
			out = append(out, strings.ToLower(p.Text))
		}
	}
	return out
}

func joined(parts []search.Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// The list shows why a message matched: the words of the query, marked in the subject and in the text around them.
func TestHitsShowWhereTheWordsAre(t *testing.T) {
	f := newFixture(t, 10)
	long := strings.Repeat("Filler words about nothing in particular. ", 40)
	f.srv.add("INBOX", "h1@example.test", "Contractor invoice for March")
	f.srv.setBody("h1@example.test", rawMsg("h1@example.test", "Contractor invoice for March", "text/plain",
		long+"The invoice INV-7731 for the contractor is attached. "+long))
	f.sync("INBOX")

	hits := f.search("contractor invoice")
	if len(hits) != 1 {
		t.Fatalf("%d hits", len(hits))
	}
	h := hits[0]
	if got := matched(h.SubjectParts); !slices.Equal(got, []string{"contractor invoice"}) && !slices.Equal(got, []string{"contractor", "invoice"}) {
		t.Fatalf("the subject's matches: %q (%+v)", got, h.SubjectParts)
	}
	if joined(h.SubjectParts) != "Contractor invoice for March" {
		t.Fatalf("the parts must give the subject back: %q", joined(h.SubjectParts))
	}
	got := matched(h.SnippetParts)
	if !slices.Contains(got, "invoice") || !slices.Contains(got, "contractor") {
		t.Fatalf("the snippet's matches: %q (%+v)", got, h.SnippetParts)
	}
	if !strings.Contains(h.Snippet, "INV-7731") || strings.ContainsAny(h.Snippet, "\x01\x02") || strings.Contains(h.Snippet, "  ") {
		t.Fatalf("the snippet is the text round the match, plain: %q", h.Snippet)
	}
	if len(h.Snippet) > 400 {
		t.Fatalf("a snippet is a few words round the matches, not the message: %d bytes", len(h.Snippet))
	}
}

// Markup in a message is only text: it comes back as parts, never as something a browser could run.
func TestHighlightsNeverCarryMarkup(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "h2@example.test", "<b>plain</b> subject")
	f.srv.setBody("h2@example.test", rawMsg("h2@example.test", "<b>plain</b> subject", "text/plain", "text with <script>alert(1)</script> and zebrafish inside \x01 control"))
	f.sync("INBOX")
	hits := f.search("zebrafish")
	if len(hits) != 1 || len(hits[0].SnippetParts) == 0 {
		t.Fatalf("%+v", hits)
	}
	if got := matched(hits[0].SnippetParts); !slices.Equal(got, []string{"zebrafish"}) {
		t.Fatalf("%q", got)
	}
	if strings.ContainsAny(hits[0].Snippet, "\x01\x02") {
		t.Fatalf("control characters from the message must not survive: %q", hits[0].Snippet)
	}
}

// A message found by its people, or with no word of the query in its text, keeps its stored snippet and has no parts.
func TestAHitWithNoWordInItsTextKeepsItsSnippet(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "h3@example.test", "Hello")
	f.srv.setBody("h3@example.test", rawMsg("h3@example.test", "Hello", "text/plain", "the body says nothing relevant"))
	f.sync("INBOX")
	hits := f.search("sender@example.test")
	if len(hits) != 1 || len(hits[0].SnippetParts) != 0 || hits[0].Snippet == "" {
		t.Fatalf("%+v", hits)
	}
}

// Words found only in an attachment are marked too.
func TestWordsInAnAttachmentAreMarked(t *testing.T) {
	f := newFixture(t, 10)
	doc := zipBytes(t, map[string]string{"word/document.xml": wordXML})
	f.addWithAttachments("h4@example.test", "Papers", "see attached", att{"quote.docx", "application/octet-stream", doc})
	f.sync("INBOX")
	hits := f.search("zebrafish")
	if len(hits) != 1 || !slices.Contains(matched(hits[0].SnippetParts), "zebrafish") {
		t.Fatalf("%+v", hits)
	}
}
