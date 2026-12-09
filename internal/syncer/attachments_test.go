package syncer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
)

type att struct {
	name, ctype string
	data        []byte
}

// rawWithAttachments is a message with a text body and attachments, as a mail client would write it.
func rawWithAttachments(id, subject, body string, atts ...att) string {
	var b strings.Builder
	fmt.Fprintf(&b, "From: Sender <sender@example.test>\r\nTo: alice@example.test\r\nSubject: %s\r\nMessage-ID: <%s>\r\n"+
		"Content-Type: multipart/mixed; boundary=BND\r\n\r\n--BND\r\nContent-Type: text/plain\r\n\r\n%s\r\n", subject, id, body)
	for _, a := range atts {
		enc := base64.StdEncoding.EncodeToString(a.data)
		var wrapped strings.Builder
		for len(enc) > 76 {
			wrapped.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		wrapped.WriteString(enc)
		fmt.Fprintf(&b, "--BND\r\nContent-Type: %s; name=%q\r\nContent-Disposition: attachment; filename=%q\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n",
			a.ctype, a.name, a.name, wrapped.String())
	}
	b.WriteString("--BND--\r\n")
	return b.String()
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, _ := w.Create(name)
		_, _ = f.Write([]byte(body))
	}
	_ = w.Close()
	return b.Bytes()
}

func (f *fixture) addWithAttachments(id, subject, body string, atts ...att) {
	f.t.Helper()
	uid := f.srv.add("INBOX", id, subject)
	f.srv.edit("INBOX", uid, func(m *imap.Meta) { m.HasAttachments = true })
	f.srv.setBody(id, rawWithAttachments(id, subject, body, atts...))
}

const wordXML = `<w:document xmlns:w="x"><w:body><w:p><w:r><w:t>Contractor Zebrafish invoice INV-2024-0042 total 1234</w:t></w:r></w:p></w:body></w:document>`

func TestTheTextOfAnAttachmentFindsTheMessage(t *testing.T) {
	f := newFixture(t, 10)
	doc := zipBytes(t, map[string]string{"word/document.xml": wordXML})
	f.addWithAttachments("a1@example.test", "Papers", "see attached", att{"quote.docx", "application/octet-stream", doc})
	f.addWithAttachments("a2@example.test", "Nothing attached in words", "plain mail")
	f.sync("INBOX")

	if got := f.shown("zebrafish"); !slices.Equal(got, []string{"Papers"}) {
		t.Fatalf("a word inside the document: %v", got)
	}
	if got := f.shown("INV-2024-0042"); !slices.Equal(got, []string{"Papers"}) {
		t.Fatalf("an invoice number inside the document: %v", got)
	}
	if got := f.shown("filename:quote.docx"); !slices.Equal(got, []string{"Papers"}) {
		t.Fatalf("by file name: %v", got)
	}
	if got := f.shown("filename:*.docx"); !slices.Equal(got, []string{"Papers"}) {
		t.Fatalf("by file name pattern: %v", got)
	}
	if got := f.shown("has:docx"); !slices.Equal(got, []string{"Papers"}) {
		t.Fatalf("has:docx: %v", got)
	}
	if got := f.shown("has:pdf"); len(got) != 0 {
		t.Fatalf("has:pdf found a document that is not a PDF: %v", got)
	}
	if n := f.count("select count(*) from attachments"); n != 1 {
		t.Fatalf("%d attachment rows, want 1", n)
	}
}

func TestSpreadsheetNumbersAndTextAreFound(t *testing.T) {
	f := newFixture(t, 10)
	book := zipBytes(t, map[string]string{
		"xl/workbook.xml":          `<workbook xmlns="x"/>`,
		"xl/sharedStrings.xml":     `<sst xmlns="x"><si><t>Gardener</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet xmlns="x"><sheetData><row><c t="s"><v>0</v></c><c><v>8812.50</v></c></row></sheetData></worksheet>`,
	})
	f.addWithAttachments("s1@example.test", "Costs", "numbers", att{"costs.xlsx", "application/octet-stream", book})
	f.sync("INBOX")
	if got := f.shown("gardener"); !slices.Equal(got, []string{"Costs"}) {
		t.Fatalf("a string of the sheet: %v", got)
	}
	if got := f.shown("8812.50"); !slices.Equal(got, []string{"Costs"}) {
		t.Fatalf("an amount of the sheet: %v", got)
	}
	if got := f.shown("has:xlsx"); len(got) != 1 {
		t.Fatalf("has:xlsx: %v", got)
	}
}

func TestAPDFAttachmentIsReadWhenThereIsAReader(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
	f := newFixture(t, 10)
	f.addWithAttachments("p1@example.test", "Receipt", "paid", att{"receipt.pdf", "application/pdf", testPDF("Plumber Marmalade payment 7734")})
	f.sync("INBOX")
	if got := f.shown("marmalade"); !slices.Equal(got, []string{"Receipt"}) {
		t.Fatalf("a word inside the PDF: %v", got)
	}
	if got := f.shown("has:pdf"); len(got) != 1 {
		t.Fatalf("has:pdf: %v", got)
	}
}

// An attachment that cannot be read is listed with the reason, the message is still indexed, and it is still found by its
// file name: one bad file never costs the message.
func TestAnUnreadableAttachmentCostsTheMessageNothing(t *testing.T) {
	f := newFixture(t, 10)
	f.addWithAttachments("b1@example.test", "Broken file", "see the quote", att{"bad.docx", "application/octet-stream", []byte("not a zip")}, att{"photo.jpg", "image/jpeg", []byte{1, 2, 3}})
	f.sync("INBOX")
	if got := f.shown("quote"); !slices.Equal(got, []string{"Broken file"}) {
		t.Fatalf("the body: %v", got)
	}
	if got := f.shown("filename:bad.docx"); len(got) != 1 {
		t.Fatalf("by name: %v", got)
	}
	if got := f.shown("has:image"); len(got) != 1 {
		t.Fatalf("has:image: %v", got)
	}
	var notes []string
	rows, err := f.pool.Query(context.Background(), "select filename || ': ' || coalesce(text_note, '') from attachments order by idx")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		notes = append(notes, n)
	}
	rows.Close()
	if !slices.Equal(notes, []string{"bad.docx: unreadable", "photo.jpg: too small to hold text"}) {
		t.Fatalf("notes: %v", notes)
	}
}

// An index made before attachments were read has messages with attachments and nothing read from them: the next pass reads
// them once.
func TestMessagesIndexedBeforeAreReadAgainOnce(t *testing.T) {
	f := newFixture(t, 10)
	doc := zipBytes(t, map[string]string{"word/document.xml": wordXML})
	f.addWithAttachments("o1@example.test", "Old index", "see attached", att{"quote.docx", "application/octet-stream", doc})
	f.sync("INBOX")
	// Make it as it was before: read, but with no attachment read.
	if _, err := f.pool.Exec(context.Background(), "update contents set attachments_read = false, attachment_text = null"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(context.Background(), "delete from attachments"); err != nil {
		t.Fatal(err)
	}
	if got := f.shown("zebrafish"); len(got) != 0 {
		t.Fatalf("setup: %v", got)
	}
	if n := f.textPending("INBOX"); n != 1 {
		t.Fatalf("the status must say one message waits to be read again: %d", n)
	}
	res := f.sync("INBOX")
	if res.Read != 1 {
		t.Fatalf("the pass read %d messages, want the one", res.Read)
	}
	if got := f.shown("zebrafish"); !slices.Equal(got, []string{"Old index"}) {
		t.Fatalf("after reading again: %v", got)
	}
	calls := f.srv.bodyCalls
	if res := f.sync("INBOX"); res.Read != 0 || f.srv.bodyCalls != calls {
		t.Fatalf("a message read again is not read a third time: %+v", res)
	}
}

func testPDF(line string) []byte {
	var b bytes.Buffer
	offsets := []int{}
	obj := func(body string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	b.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 100] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>")
	stream := fmt.Sprintf("BT /F1 12 Tf 10 50 Td (%s) Tj ET", line)
	obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

// Outlook gives the attachments it sends a Content-ID. They are attachments all the same: their text is read and they are
// listed. (The first real archive had every one of them skipped.)
func TestAnAttachmentWithAContentIDIsStillRead(t *testing.T) {
	f := newFixture(t, 10)
	doc := zipBytes(t, map[string]string{"word/document.xml": wordXML})
	raw := rawWithAttachments("cid1@example.test", "From Outlook", "see attached", att{"quote.docx", "application/octet-stream", doc})
	raw = strings.Replace(raw, "Content-Transfer-Encoding: base64", "Content-ID: <abc-123@outlook.test>\r\nContent-Transfer-Encoding: base64", 1)
	uid := f.srv.add("INBOX", "cid1@example.test", "From Outlook")
	f.srv.edit("INBOX", uid, func(m *imap.Meta) { m.HasAttachments = true })
	f.srv.setBody("cid1@example.test", raw)
	f.sync("INBOX")
	if got := f.shown("zebrafish"); !slices.Equal(got, []string{"From Outlook"}) {
		t.Fatalf("the text of the document: %v", got)
	}
	if n := f.count("select count(*) from attachments where filename = 'quote.docx'"); n != 1 {
		t.Fatalf("the attachment is recorded: %d", n)
	}
}
