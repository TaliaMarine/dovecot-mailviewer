package syncer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/seed"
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

// The same through a real Dovecot: a message with a picture is put in bob's INBOX, indexed, read by the OCR job over IMAP,
// and found by its amount. The message is removed afterwards.
func TestOCROverARealMailServer(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the dev stack")
	}
	for _, tool := range []string{"tesseract", "pdftoppm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	sy, f, _ := realFixture(t, "bob")
	sy.cfg.OCR = extract.NewOCR("", "")
	ctx := context.Background()
	cfg := seed.Config{Addr: "localhost:1993", CAFile: filepath.Join(repoRootForTest(t), "deploy/dev/certs/tls.crt")}
	login, pw := "bob@franking.test", devPassword(t, "bob")

	n := time.Now().UnixNano()
	subject := fmt.Sprintf("scan over imap %d", n)
	amount := fmt.Sprintf("%d.75", 3000+n%6000)
	raw := rawWithAttachments(fmt.Sprintf("%d@ocr.example.test", n), subject, "scanned receipt attached",
		att{"receipt.png", "image/png", pictureOf(t, "Receipt total "+amount+" EUR")})
	uid, err := seed.Append(ctx, cfg, login, pw, "INBOX", []byte(raw), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := seed.Remove(context.Background(), cfg, login, pw, "INBOX", uid); err != nil {
			t.Errorf("removing the test message: %v", err)
		}
	}()

	if _, err := sy.Discover(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	if _, err := sy.SyncMailbox(ctx, f.uid, "INBOX"); err != nil {
		t.Fatal(err)
	}
	if got := f.count("select count(*) from attachments where filename = 'receipt.png' and text_note = $1", extract.NoteNeedsOCR); got != 1 {
		t.Fatalf("the picture must wait for OCR: %d", got)
	}
	start := time.Now()
	done, err := sy.OCR(ctx, f.uid)
	if err != nil || done < 1 {
		t.Fatalf("OCR read %d, %v", done, err)
	}
	t.Logf("OCR read %d attachment(s) over IMAP in %s", done, time.Since(start).Round(time.Millisecond))
	if got := f.shown(amount); !slices.Equal(got, []string{subject}) {
		t.Fatalf("the amount %s: %v", amount, got)
	}
}

// serialConn is the real pool's behaviour: one operation at a time for a person.
type serialConn struct {
	mu    sync.Mutex
	inner Connector
}

func (c *serialConn) Do(ctx context.Context, uid int64, fn func(Source) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inner.Do(ctx, uid, fn)
}

// OCR takes minutes. It must not do it while holding the person's one connection to the mail server, or the folder passes
// and the folder list wait for it (the first deployment's sync crawled for exactly this reason).
func TestOCRDoesNotHoldTheMailConnectionWhileItReads(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "tesseract")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nsleep 1\necho 'slow words 4471'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, 10)
	for _, id := range []string{"s1@example.test", "s2@example.test"} {
		f.addWithAttachments(id, "Scan "+id, "x", att{id + ".png", "image/png", make([]byte, extract.MinPicture)})
	}
	f.sync("INBOX")
	f.sy.conn = &serialConn{inner: f.srv}
	f.sy.cfg.OCR = &extract.OCR{Tesseract: tool, Timeout: 10 * time.Second}

	done := make(chan int, 1)
	go func() {
		n, err := f.sy.OCR(context.Background(), f.uid)
		if err != nil {
			t.Error(err)
		}
		done <- n
	}()
	time.Sleep(400 * time.Millisecond) // the first picture is being read now
	start := time.Now()
	if err := f.sy.conn.Do(context.Background(), f.uid, func(Source) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > 500*time.Millisecond {
		t.Fatalf("somebody else needing the mail server waited %s for the OCR: it holds the connection while it reads", waited)
	}
	if n := <-done; n != 2 {
		t.Fatalf("OCR read %d pictures, want 2", n)
	}
	if got := f.shown("4471"); len(got) != 2 {
		t.Fatalf("both pictures are searchable: %v", got)
	}
}

// Each reader is one process on one thread, so the OCR job reads a few messages at a time: four slow pictures take about as long
// as two when two are read at once.
func TestOCRReadsSeveralMessagesAtOnce(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "tesseract")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nsleep 1\necho 'slow words 4471'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, 10)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("p%d@example.test", i)
		f.addWithAttachments(id, "Scan "+id, "x", att{id + ".png", "image/png", make([]byte, extract.MinPicture)})
	}
	f.sync("INBOX")
	f.sy.cfg.OCR = &extract.OCR{Tesseract: tool, Timeout: 10 * time.Second}
	f.sy.cfg.OCRParallel = 4
	start := time.Now()
	n, err := f.sy.OCR(context.Background(), f.uid)
	took := time.Since(start)
	if err != nil || n != 4 {
		t.Fatalf("OCR read %d, %v", n, err)
	}
	if took > 2500*time.Millisecond {
		t.Fatalf("four one-second readers took %s: they ran one after the other", took)
	}
}

// Reading a message again (as migration 00017 asks, to hash its attachments) keeps what OCR already read: the text is still found,
// the attachment gets its hash, and OCR has nothing to do. Without this, every scan of an archive goes through OCR again.
func TestReadingAgainKeepsWhatOCRRead(t *testing.T) {
	f := ocrFixture(t)
	f.addWithAttachments("k1@example.test", "Scan to keep", "see the picture", att{"scan0099.png", "image/png", pictureOf(t, "Invoice 5512 total 990.00 EUR")})
	f.sync("INBOX")
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 1 {
		t.Fatalf("OCR read %d, %v", done, err)
	}
	// What 00017 does: the message is to be read again, and its attachment has no hash yet.
	if _, err := f.pool.Exec(context.Background(), `update attachments set sha256 = null; update contents set attachments_read = false where has_attachments`); err != nil {
		t.Fatal(err)
	}
	f.sync("INBOX")
	if n := f.count(`select count(*) from attachments where sha256 is not null`); n != 1 {
		t.Fatalf("the attachment is hashed when read again: %d", n)
	}
	if n := f.note("scan0099.png"); n != "" {
		t.Fatalf("the attachment keeps what OCR made of it, not wait again: %q", n)
	}
	if got := f.shown("5512"); !slices.Equal(got, []string{"Scan to keep"}) {
		t.Fatalf("the OCR text is still found: %v", got)
	}
	if done, err := f.sy.OCR(context.Background(), f.uid); err != nil || done != 0 {
		t.Fatalf("OCR has nothing to do: %d %v", done, err)
	}
}

// A picture OCR set aside as too small (a logo) stays set aside when its message is read again: OCR does not fetch it once more.
func TestReadingAgainKeepsALogoSetAside(t *testing.T) {
	f := ocrFixture(t)
	f.addWithAttachments("k2@example.test", "Newsletter with a logo", "hello", att{"logo.png", "image/png", pictureOf(t, "ACME")})
	f.sync("INBOX")
	// As the OCR job records a picture too small to hold text.
	if _, err := f.pool.Exec(context.Background(), `update attachments set text_note = $1`, extract.NoteTooSmall); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(context.Background(), `update attachments set sha256 = null; update contents set attachments_read = false where has_attachments`); err != nil {
		t.Fatal(err)
	}
	f.sync("INBOX")
	if n := f.note("logo.png"); n != extract.NoteTooSmall {
		t.Fatalf("the logo keeps what OCR decided: %q", n)
	}
	if n := f.count(`select count(*) from attachments where sha256 is not null`); n != 1 {
		t.Fatalf("and gets its hash: %d", n)
	}
}
