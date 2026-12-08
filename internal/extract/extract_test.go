package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const wordDoc = `<?xml version="1.0"?><w:document xmlns:w="x"><w:body>
<w:p><w:r><w:t>Invoice number INV-2024-0042</w:t></w:r></w:p>
<w:p><w:r><w:t xml:space="preserve">Total: </w:t></w:r><w:r><w:t>1.234,00 EUR</w:t></w:r></w:p>
</w:body></w:document>`

const workbook = `<?xml version="1.0"?><workbook xmlns="x"><sheets/></workbook>`
const strings1 = `<?xml version="1.0"?><sst xmlns="x"><si><t>Contractor</t></si><si><r><t>Ghent</t></r><r><t> renovation</t></r></si></sst>`
const sheet1 = `<?xml version="1.0"?><worksheet xmlns="x"><sheetData>
<row><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
<row><c r="A2"><v>4471.5</v></c><c r="B2" t="inlineStr"><is><t>paid</t></is></c></row>
</sheetData></worksheet>`

func TestWordTextIsRead(t *testing.T) {
	got := New("x").Text(context.Background(), "invoice.docx", "application/octet-stream", zipOf(t, map[string]string{"word/document.xml": wordDoc}))
	if got.Note != "" || !strings.Contains(got.Text, "INV-2024-0042") || !strings.Contains(got.Text, "1.234,00 EUR") {
		t.Fatalf("%+v", got)
	}
}

func TestWorkbookStringsAndNumbersAreRead(t *testing.T) {
	data := zipOf(t, map[string]string{"xl/workbook.xml": workbook, "xl/sharedStrings.xml": strings1, "xl/worksheets/sheet1.xml": sheet1})
	got := New("x").Text(context.Background(), "costs.xlsx", "", data)
	for _, want := range []string{"Contractor", "Ghent renovation", "4471.5", "paid"} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("missing %q in %q (%s)", want, got.Text, got.Note)
		}
	}
}

func TestPlainTextIsReadAndTidied(t *testing.T) {
	got := New("x").Text(context.Background(), "notes.txt", "text/plain", []byte("one\x00  two\n\n three \xff"))
	if got.Text != "one two three �" {
		t.Fatalf("%q", got.Text)
	}
	if got := New("x").Text(context.Background(), "page.html", "text/html", []byte("<p>x</p>")); got.Note != NoteNoExtractor {
		t.Errorf("html is not a text attachment here: %+v", got)
	}
}

func TestWhatCannotBeReadSaysWhy(t *testing.T) {
	x := New("x")
	cases := []struct {
		name, ct string
		data     []byte
		note     string
	}{
		{"a.docx", "", []byte("this is not a zip"), NoteUnreadable},
		{"b.xlsx", "", zipOf(t, map[string]string{"other.xml": "<a/>"}), NoteUnreadable},
		{"c.docx", "", zipOf(t, map[string]string{"word/document.xml": "<w:document/>"}), NoteEmpty},
		{"d.zip", "application/zip", []byte("PK"), NoteNoExtractor},
		{"e.txt", "text/plain", []byte("   \n  "), NoteEmpty},
		{"f.png", "image/png", []byte{1, 2, 3}, NoteTooSmall},
		{"g.png", "image/png", make([]byte, MinPicture), NoteNeedsOCR},
	}
	for _, c := range cases {
		if got := x.Text(context.Background(), c.name, c.ct, c.data); got.Note != c.note || got.Text != "" {
			t.Errorf("%s: %+v, want the note %q", c.name, got, c.note)
		}
	}
}

// A zip bomb: a document whose text part is tiny compressed and enormous once uncompressed.
func TestAZipBombIsRefusedNotInflated(t *testing.T) {
	huge := strings.Repeat("<w:t>x</w:t>", 1) + strings.Repeat(" ", maxZipPart+1024)
	data := zipOf(t, map[string]string{"word/document.xml": "<w:document><w:p>" + huge + "</w:p></w:document>"})
	if len(data) > 200_000 {
		t.Skipf("the test archive did not compress (%d bytes)", len(data))
	}
	got := New("x").Text(context.Background(), "bomb.docx", "", data)
	if got.Note != NoteUnreadable {
		t.Fatalf("a part larger than %d bytes uncompressed was read: %+v", maxZipPart, got)
	}
}

func TestTextIsCappedAndNeverCutInsideACharacter(t *testing.T) {
	data := []byte(strings.Repeat("é ", MaxText))
	got := New("x").Text(context.Background(), "big.txt", "text/plain", data)
	if len(got.Text) > MaxText || got.Text == "" {
		t.Fatalf("length %d", len(got.Text))
	}
	if strings.ContainsRune(got.Text, '�') {
		t.Fatal("the cap cut a character in two")
	}
}

func TestAnAttachmentOverTheLimitIsNotRead(t *testing.T) {
	got := New("x").Text(context.Background(), "huge.txt", "text/plain", make([]byte, MaxInput+1))
	if got.Note != NoteTooLarge {
		t.Fatalf("%+v", got)
	}
}

func TestWithoutAPDFToolAPDFSaysSo(t *testing.T) {
	x := &Extractor{}
	if got := x.Text(context.Background(), "a.pdf", "application/pdf", []byte("%PDF-1.4")); got.Note != NoteNoPDFTool {
		t.Fatalf("%+v", got)
	}
	var none *Extractor
	if got := none.Text(context.Background(), "a.pdf", "application/pdf", []byte("%PDF-1.4")); got.Note != NoteNoPDFTool {
		t.Fatalf("a nil extractor must say so too: %+v", got)
	}
}

// minimalPDF is a one-page document with one line of text, enough for pdftotext.
func minimalPDF(line string) []byte {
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

func TestAPDFIsReadThroughPdftotext(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
	x := New("")
	got := x.Text(context.Background(), "a.pdf", "application/pdf", minimalPDF("Receipt 4471 for the contractor"))
	if got.Note != "" || !strings.Contains(got.Text, "Receipt 4471 for the contractor") {
		t.Fatalf("%+v", got)
	}
	if got := x.Text(context.Background(), "b.pdf", "application/pdf", []byte("%PDF-1.4 garbage")); got.Text != "" || got.Note == "" {
		t.Fatalf("a broken PDF must give a note and no text: %+v", got)
	}
}

// A tool that never ends is stopped by the timeout, and says so.
func TestAHangingToolIsStopped(t *testing.T) {
	dir := t.TempDir()
	tool := dir + "/slow"
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	x := &Extractor{PDFToText: tool, Timeout: 200 * time.Millisecond}
	start := time.Now()
	got := x.Text(context.Background(), "a.pdf", "application/pdf", []byte("%PDF-1.4"))
	if got.Note != NoteTimedOut || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v after %s", got, time.Since(start))
	}
}

// A tool that writes without end is capped, not buffered.
func TestAToolThatWritesWithoutEndIsCapped(t *testing.T) {
	dir := t.TempDir()
	tool := dir + "/loud"
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nyes 'word' | head -c 50000000\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	x := &Extractor{PDFToText: tool, Timeout: 20 * time.Second}
	got := x.Text(context.Background(), "a.pdf", "application/pdf", []byte("%PDF-1.4"))
	if len(got.Text) > MaxText || got.Text == "" {
		t.Fatalf("%d bytes of text", len(got.Text))
	}
}
