package extract

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ocrTools skips the test when the tools OCR needs are not installed.
func ocrTools(t *testing.T) *OCR {
	t.Helper()
	for _, tool := range []string{"tesseract", "pdftoppm", "pdftotext"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	return NewOCR("", "")
}

// pictureOfText is a PNG of a line of text: a page rendered from a PDF.
func pictureOfText(t *testing.T, line string) []byte {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, minimalPDF(line), 0o600); err != nil {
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

// ScannedPDF is a PDF that holds a picture of a page and no text at all, as a scanner makes.
func scannedPDF(t *testing.T, picture []byte) []byte {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	var rgb bytes.Buffer
	zw := zlib.NewWriter(&rgb)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			zw.Write([]byte{byte(r >> 8), byte(g >> 8), byte(bl >> 8)})
		}
	}
	zw.Close()
	w, h := b.Dx(), b.Dy()

	var out bytes.Buffer
	var offsets []int
	obj := func(body string, stream []byte) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\n", len(offsets), body)
		if stream != nil {
			out.WriteString("stream\n")
			out.Write(stream)
			out.WriteString("\nendstream\n")
		}
		out.WriteString("endobj\n")
	}
	out.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>", nil)
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>", nil)
	obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Contents 4 0 R /Resources << /XObject << /Im0 5 0 R >> >> >>", w, h), nil)
	content := fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im0 Do Q", w, h)
	obj(fmt.Sprintf("<< /Length %d >>", len(content)), []byte(content))
	obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>", w, h, rgb.Len()), rgb.Bytes())
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

func TestAPictureOfTextIsRead(t *testing.T) {
	o := ocrTools(t)
	pic := pictureOfText(t, "Invoice 4471 total 1250.00 EUR")
	if k := KindOf("scan.png", "image/png"); k != KindImage {
		t.Fatalf("kind %v", k)
	}
	got := o.Text(context.Background(), "scan.png", "image/png", pic)
	if got.Note != "" || !strings.Contains(got.Text, "4471") || !strings.Contains(got.Text, "1250.00") {
		t.Fatalf("%+v", got)
	}
}

func TestAScannedPDFIsOnlyReadByOCR(t *testing.T) {
	o := ocrTools(t)
	scan := scannedPDF(t, pictureOfText(t, "Receipt 90210 for the contractor"))

	// The text reader finds nothing, and says the document waits for OCR.
	got := New("").Text(context.Background(), "scan.pdf", "application/pdf", scan)
	if got.Text != "" || got.Note != NoteNeedsOCR {
		t.Fatalf("the plain reader: %+v", got)
	}
	got = o.Text(context.Background(), "scan.pdf", "application/pdf", scan)
	if got.Note != "" || !strings.Contains(got.Text, "90210") {
		t.Fatalf("OCR: %+v", got)
	}
}

func TestAPictureWithNoTextSaysSo(t *testing.T) {
	o := ocrTools(t)
	var blank bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 400, 300))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	if err := png.Encode(&blank, img); err != nil {
		t.Fatal(err)
	}
	data := append(blank.Bytes(), make([]byte, MinPicture)...) // trailing bytes do not change the picture
	got := o.Text(context.Background(), "blank.png", "image/png", data)
	if got.Text != "" || got.Note != NoteOCRNothing {
		t.Fatalf("%+v", got)
	}
}

func TestOCROfSomethingBrokenFailsWithANote(t *testing.T) {
	o := ocrTools(t)
	got := o.Text(context.Background(), "x.png", "image/png", []byte("this is not a picture"))
	if got.Text != "" || got.Note == "" {
		t.Fatalf("%+v", got)
	}
}

// The name the sender gives a file never reaches the file system: a name with a path in it is only a name.
func TestOCRNeverUsesTheSendersFileName(t *testing.T) {
	if got := pictureExt("image/png", "../../etc/passwd"); got != ".png" {
		t.Fatalf("got %q", got)
	}
	if got := pictureExt("application/octet-stream", "../../x.sh"); got != "" {
		t.Fatalf("got %q", got)
	}
}

// A tool that never ends is stopped by the timeout, and the pass goes on.
func TestOCRThatHangsIsStopped(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "tesseract")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nsleep 30 &\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	o := &OCR{Tesseract: tool, Timeout: 300 * time.Millisecond}
	start := time.Now()
	got := o.Text(context.Background(), "x.png", "image/png", make([]byte, MinPicture))
	if got.Note != NoteTimedOut || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v after %v", got, time.Since(start))
	}
}

func TestWithoutTesseractThereIsNoOCR(t *testing.T) {
	var o *OCR
	if got := o.Text(context.Background(), "x.png", "image/png", make([]byte, MinPicture)); got.Note != NoteNoExtractor {
		t.Fatalf("%+v", got)
	}
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return append(b.Bytes(), make([]byte, MinPicture)...)
}

// A signature's logo or an icon cannot hold text worth reading, and reading it costs seconds: it is skipped, by its real size,
// without starting the reader.
func TestAPictureTooSmallToHoldTextIsNotRead(t *testing.T) {
	o := &OCR{Tesseract: "/nonexistent/tesseract"} // starting it would fail with "OCR failed"
	for name, wh := range map[string][2]int{"a logo": {200, 60}, "an icon": {32, 32}, "a thin banner": {900, 40}} {
		if got := o.Text(context.Background(), "x.png", "image/png", pngOf(t, wh[0], wh[1])); got.Note != NoteTooSmall {
			t.Errorf("%s (%dx%d): %+v", name, wh[0], wh[1], got)
		}
	}
	// A page is read: the reader is started, which here cannot work and says so.
	if got := o.Text(context.Background(), "scan.png", "image/png", pngOf(t, 900, 1200)); got.Note == NoteTooSmall {
		t.Errorf("a full page was skipped: %+v", got)
	}
}
