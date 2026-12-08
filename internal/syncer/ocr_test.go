package syncer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
)

// ocrFixture is a fixture whose syncer has OCR, or skips the test when the tools are not installed.
func ocrFixture(t *testing.T) *fixture {
	t.Helper()
	for _, tool := range []string{"tesseract", "pdftoppm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	f := newFixture(t, 10)
	f.sy.cfg.OCR = extract.NewOCR("", "")
	return f
}

// pictureOf is a PNG of a line of text: a page rendered from a PDF.
func pictureOf(t *testing.T, line string) []byte {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, testPDF(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("pdftoppm", "-r", "200", "-png", "-singlefile", in, filepath.Join(dir, "out")).CombinedOutput(); err != nil {
		t.Fatalf("pdftoppm: %v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "out.png"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fixture) note(name string) string {
	f.t.Helper()
	var n *string
	if err := f.pool.QueryRow(context.Background(), "select text_note from attachments where filename = $1", name).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	if n == nil {
		return ""
	}
	return *n
}

// An invoice that came as a picture is found by its number and its amount once the OCR job has read it (P2 acceptance).
func TestAnOCRdInvoiceIsFoundByItsAmountAndNumber(t *testing.T) {
	f := ocrFixture(t)
	f.addWithAttachments("i1@example.test", "Scan from the printer", "here you go", att{"scan0042.png", "image/png", pictureOf(t, "Invoice 4471 total 1250.00 EUR")})
	f.addWithAttachments("i2@example.test", "Another", "no pictures")
	f.sync("INBOX")

	if got := f.shown("4471"); len(got) != 0 {
		t.Fatalf("before OCR the picture says nothing: %v", got)
	}
	if got := f.shown("has:image"); !slices.Equal(got, []string{"Scan from the printer"}) {
		t.Fatalf("has:image: %v", got)
	}
	if n := f.note("scan0042.png"); n != extract.NoteNeedsOCR {
		t.Fatalf("the picture must wait for OCR, not be set aside: %q", n)
	}

	done, err := f.sy.OCR(context.Background(), f.uid)
	if err != nil || done != 1 {
		t.Fatalf("OCR read %d, %v", done, err)
	}
	if got := f.shown("4471"); !slices.Equal(got, []string{"Scan from the printer"}) {
		t.Fatalf("the invoice number: %v", got)
	}
	if got := f.shown("1250.00"); !slices.Equal(got, []string{"Scan from the printer"}) {
		t.Fatalf("the amount: %v", got)
	}
	if n := f.note("scan0042.png"); n != "" {
		t.Fatalf("read text leaves no note: %q", n)
	}
	// Nothing is read twice.
	calls := f.srv.bodyCalls
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 0 || f.srv.bodyCalls != calls {
		t.Fatalf("second run: %d %v, %d fetches more", done, err, f.srv.bodyCalls-calls)
	}
}

// With OCR off the pictures keep waiting, and nothing is fetched.
func TestWithoutOCRThePicturesKeepWaiting(t *testing.T) {
	f := newFixture(t, 10)
	f.addWithAttachments("w1@example.test", "Scan", "x", att{"scan.png", "image/png", make([]byte, extract.MinPicture)})
	f.sync("INBOX")
	calls := f.srv.bodyCalls
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 0 || f.srv.bodyCalls != calls {
		t.Fatalf("%d %v", done, err)
	}
	if n := f.note("scan.png"); n != extract.NoteNeedsOCR {
		t.Fatalf("%q", n)
	}
}

// A message that is gone from the server stays waiting and does not stop the run, or make it loop.
func TestOCRSkipsAMessageThatIsGone(t *testing.T) {
	f := ocrFixture(t)
	uid := f.srv.add("INBOX", "g1@example.test", "Gone")
	f.srv.setBody("g1@example.test", rawWithAttachments("g1@example.test", "Gone", "b", att{"x.png", "image/png", pictureOf(t, "Invoice 5512")}))
	f.sync("INBOX")
	f.srv.expunge("INBOX", uid) // gone before OCR; the index has not noticed yet
	done, err := f.sy.OCR(context.Background(), f.uid)
	if err != nil || done != 0 {
		t.Fatalf("%d %v", done, err)
	}
	if n := f.note("x.png"); n != extract.NoteNeedsOCR {
		t.Fatalf("%q", n)
	}
}

// A picture with no text in it is marked, and is not read again.
func TestAPictureOCRFindsNothingInIsMarked(t *testing.T) {
	f := ocrFixture(t)
	f.addWithAttachments("n1@example.test", "Logo", "x", att{"logo.png", "image/png", append(pictureOf(t, " "), make([]byte, extract.MinPicture)...)})
	f.sync("INBOX")
	if _, err := f.sy.OCR(context.Background(), f.uid); err != nil {
		t.Fatal(err)
	}
	if n := f.note("logo.png"); n != extract.NoteOCRNothing {
		t.Fatalf("%q", n)
	}
}
