package syncer

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) attachmentText(subject string, idx int) (search.AttachmentTextInfo, error) {
	f.t.Helper()
	return f.service().AttachmentText(context.Background(), f.uid, f.idOf(subject), idx)
}

// The text of each attachment is kept on its own, read back whole, and searched on its own with attachment:word, apart from the
// message's own subject, people and body.
func TestTheTextOfAnAttachmentIsKeptOnItsOwnAndSearchedOnItsOwn(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
	f := newFixture(t, 10)
	doc := zipBytes(t, map[string]string{"word/document.xml": wordXML})
	f.addWithAttachments("t1@example.test", "Quote from the plumber", "Hello, the Marmalade project is attached.",
		att{"receipt.pdf", "application/pdf", testPDF("Plumber Marmalade payment 7734")}, att{"quote.docx", "application/octet-stream", doc})
	f.addWithAttachments("t2@example.test", "Marmalade lunch", "Nothing attached about it, only the word Marmalade in the body.", att{"menu.pdf", "application/pdf", testPDF("Sandwiches and soup")})
	f.sync("INBOX")

	// A bare word finds both messages (body and attachment text together); attachment: only the one whose attachment says it.
	if got := f.shown("marmalade"); len(got) != 2 {
		t.Fatalf("a bare word: %v", got)
	}
	if got := f.shown("attachment:marmalade"); !slices.Equal(got, []string{"Quote from the plumber"}) {
		t.Fatalf("attachment: finds only what is inside an attachment: %v", got)
	}
	if got := f.shown("attachment:zebrafish"); !slices.Equal(got, []string{"Quote from the plumber"}) {
		t.Fatalf("the second attachment of the message, a Word file: %v", got)
	}
	if got := f.shown("attachment:7734"); len(got) != 1 {
		t.Fatalf("a number: %v", got)
	}
	if got := f.shown("attachment:plumb*"); len(got) != 1 {
		t.Fatalf("a prefix: %v", got)
	}
	if got := f.shown(`attachment:"payment 7734"`); len(got) != 1 {
		t.Fatalf("a phrase: %v", got)
	}
	if got := f.shown(`attachment:"7734 payment"`); len(got) != 0 {
		t.Fatalf("a phrase is in order: %v", got)
	}
	if got := f.shown("attachment:receipt"); len(got) != 1 {
		t.Fatalf("a file name counts: %v", got)
	}
	if got := f.shown("attachment:sandwiches -attachment:marmalade"); !slices.Equal(got, []string{"Marmalade lunch"}) {
		t.Fatalf("it combines and negates like any term: %v", got)
	}
	if got := f.shown("attachment:lunch"); len(got) != 0 {
		t.Fatalf("a word only in the subject is not in an attachment: %v", got)
	}
	if _, err := f.run("attachment:"); err == nil {
		t.Fatal("an empty attachment: term is refused")
	}

	// The text is read back per attachment.
	pdf, err := f.attachmentText("Quote from the plumber", 0)
	if err != nil {
		t.Fatal(err)
	}
	if pdf.Filename != "receipt.pdf" || pdf.Source != "extract" || !strings.Contains(pdf.Text, "Marmalade payment 7734") || pdf.Note != "" {
		t.Fatalf("the PDF: %+v", pdf)
	}
	word, err := f.attachmentText("Quote from the plumber", 1)
	if err != nil || !strings.Contains(word.Text, "Zebrafish") {
		t.Fatalf("the Word file: %+v %v", word, err)
	}
	if _, err := f.attachmentText("Quote from the plumber", 9); !errors.Is(err, search.ErrNoAttachment) {
		t.Fatalf("no such attachment: %v", err)
	}

	// The shelf lists the attachment that matches, not its sibling from the same message.
	page, err := f.service().Shelf(context.Background(), f.uid, search.ShelfParams{Query: "attachment:marmalade"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Filename != "receipt.pdf" {
		t.Fatalf("the shelf lists only the matching file: %+v %v", page.Items, err)
	}
}

// Ignored mail is never found through an attachment either, and an agent's restrictions apply to attachment: like to anything.
func TestAttachmentSearchKeepsToWhatMayBeSeen(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
	f := newFixture(t, 10)
	f.addWithAttachments("h1@example.test", "Hidden papers", "x", att{"a.pdf", "application/pdf", testPDF("Quince secret")})
	f.addWithAttachments("h2@example.test", "Open papers", "x", att{"b.pdf", "application/pdf", testPDF("Quince open")})
	f.sync("INBOX")
	f.ignoreHit(f.hitOf("Hidden"))
	if got := f.shown("attachment:quince"); !slices.Equal(got, []string{"Open papers"}) {
		t.Fatalf("%v", got)
	}
	ctx := search.WithAgent(context.Background(), `subject:open`)
	hits, err := f.service().Search(ctx, f.uid, "attachment:quince", 10)
	if err != nil || len(hits) != 1 || hits[0].Subject != "Open papers" {
		t.Fatalf("%v %v", hits, err)
	}
}

// A scan that OCR has read keeps its text on its own, and reading the message again neither loses the text nor reads the scan twice.
func TestOCRTextIsKeptOnItsOwnAndSurvivesAReread(t *testing.T) {
	f := ocrFixture(t)
	f.addWithAttachments("o1@example.test", "Scan to keep", "see the picture", att{"scan1.png", "image/png", pictureOf(t, "Invoice 6631 total 880.00 EUR")})
	f.sync("INBOX")
	if got := f.shown("attachment:6631"); len(got) != 0 {
		t.Fatalf("before OCR the picture says nothing: %v", got)
	}
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 1 {
		t.Fatalf("%d %v", done, err)
	}
	if got := f.shown("attachment:6631"); !slices.Equal(got, []string{"Scan to keep"}) {
		t.Fatalf("OCR text is searchable inside the attachment: %v", got)
	}
	a, err := f.attachmentText("Scan to keep", 0)
	if err != nil || a.Source != "ocr" || !strings.Contains(a.Text, "6631") {
		t.Fatalf("%+v %v", a, err)
	}
	// Read again: the text stays, and OCR has nothing to do.
	if _, err := f.pool.Exec(context.Background(), `update contents set attachments_read = false where has_attachments`); err != nil {
		t.Fatal(err)
	}
	f.sync("INBOX")
	a, err = f.attachmentText("Scan to keep", 0)
	if err != nil || a.Source != "ocr" || !strings.Contains(a.Text, "6631") {
		t.Fatalf("after a re-read: %+v %v", a, err)
	}
	if got := f.shown("6631"); len(got) != 1 {
		t.Fatalf("and the message still finds it: %v", got)
	}
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 0 {
		t.Fatalf("OCR has nothing to do: %d %v", done, err)
	}

	// A scan read by OCR before texts were kept (no note, no text row) waits for OCR again, so that its text comes to be kept.
	if _, err := f.pool.Exec(context.Background(), `delete from attachment_texts`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(context.Background(), `update contents set attachments_read = false where has_attachments`); err != nil {
		t.Fatal(err)
	}
	f.sync("INBOX")
	if n := f.note("scan1.png"); n != extract.NoteNeedsOCR {
		t.Fatalf("a legacy scan is read again: %q", n)
	}
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 1 {
		t.Fatalf("%d %v", done, err)
	}
	if a, err := f.attachmentText("Scan to keep", 0); err != nil || !strings.Contains(a.Text, "6631") {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestAnAttachmentWithNoTextSaysWhy(t *testing.T) {
	f := newFixture(t, 10)
	f.addWithAttachments("n1@example.test", "Broken", "x", att{"bad.docx", "application/octet-stream", []byte("not a zip")})
	f.sync("INBOX")
	a, err := f.attachmentText("Broken", 0)
	if err != nil || a.Text != "" || a.Note == "" {
		t.Fatalf("a reason, not an empty answer: %+v %v", a, err)
	}
}
