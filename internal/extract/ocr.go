package extract

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"  // the formats whose size can be read without decoding the picture
	_ "image/jpeg" //
	_ "image/png"  //
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// OCR reads text out of pictures and out of PDFs that have none of their own (docs/spec/04 §3, G-18), with tesseract and,
// for PDFs, pdftoppm to turn each page into a picture. It is slow, so it runs in a job of its own at a low rate (see
// the syncer's OCR job), and it is as careful with its tools as the rest of this package is: no shell, fixed arguments,
// a directory of its own, a timeout, capped output, and the names of the files are ours, never the sender's.
type OCR struct {
	Tesseract string // path of the tesseract program
	PDFToPPM  string // path of poppler's pdftoppm; without it, PDFs are not read
	Lang      string // tesseract's language. Default "eng".
	Timeout   time.Duration
	// MaxPages is how many pages of a PDF are read. Default 5.
	MaxPages int
}

// NewOCR finds the tools on the PATH when the paths are empty. It returns nil when there is no tesseract: OCR is then off.
func NewOCR(tesseract, pdftoppm string) *OCR {
	if tesseract == "" {
		if p, err := exec.LookPath("tesseract"); err == nil {
			tesseract = p
		}
	}
	if tesseract == "" {
		return nil
	}
	if pdftoppm == "" {
		if p, err := exec.LookPath("pdftoppm"); err == nil {
			pdftoppm = p
		}
	}
	return &OCR{Tesseract: tesseract, PDFToPPM: pdftoppm}
}

// pictureExt is the extension a picture is written under: decided from its type, never from the sender's file name.
func pictureExt(contentType, filename string) string {
	switch strings.ToLower(contentType) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/tiff":
		return ".tif"
	case "image/gif":
		return ".gif"
	case "image/bmp":
		return ".bmp"
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".png", ".gif", ".bmp":
		return strings.ToLower(filepath.Ext(filename))
	case ".jpg", ".jpeg":
		return ".jpg"
	case ".tif", ".tiff":
		return ".tif"
	}
	return ""
}

// Text reads the text of a picture, or of the first pages of a PDF.
func (o *OCR) Text(ctx context.Context, filename, contentType string, data []byte) Result {
	if o == nil || o.Tesseract == "" {
		return Result{Note: NoteNoExtractor}
	}
	if len(data) > MaxInput {
		return Result{Note: NoteTooLarge}
	}
	dir, err := os.MkdirTemp("", "frk-ocr-")
	if err != nil {
		return Result{Note: NoteOCRFailed}
	}
	defer os.RemoveAll(dir)

	var pictures []string
	switch KindOf(filename, contentType) {
	case KindImage:
		ext := pictureExt(contentType, filename)
		if ext == "" {
			return Result{Note: NoteNoExtractor}
		}
		if tooSmallToRead(data) {
			return Result{Note: NoteTooSmall}
		}
		path := filepath.Join(dir, "in"+ext)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return Result{Note: NoteOCRFailed}
		}
		pictures = []string{path}
	case KindPDF:
		if o.PDFToPPM == "" {
			return Result{Note: NoteNoExtractor}
		}
		in := filepath.Join(dir, "in.pdf")
		if err := os.WriteFile(in, data, 0o600); err != nil {
			return Result{Note: NoteOCRFailed}
		}
		pages := o.MaxPages
		if pages <= 0 {
			pages = 5
		}
		if r := o.run(ctx, dir, o.PDFToPPM, "-r", "150", "-f", "1", "-l", itoa(pages), "-png", in, filepath.Join(dir, "page")); r.err != nil {
			return failure(r)
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "page*.png"))
		sort.Strings(matches)
		pictures = matches
	default:
		return Result{Note: NoteNoExtractor}
	}

	var all strings.Builder
	for _, p := range pictures {
		lang := o.Lang
		if lang == "" {
			lang = "eng"
		}
		r := o.run(ctx, dir, o.Tesseract, p, "stdout", "-l", lang, "--psm", "3")
		if r.err != nil {
			return failure(r)
		}
		all.Write(r.out)
		all.WriteByte('\n')
		if all.Len() > MaxText*4 {
			break
		}
	}
	res := finish(all.String())
	if res.Note == NoteEmpty {
		res.Note = NoteOCRNothing
	}
	return res
}

// MinPixels and MinSide say how small a picture is when it cannot hold text worth reading: a signature's logo, a social icon,
// a banner strip. A page scanned at 150 dpi is over two million pixels and a photo of a receipt over a million; these are
// measured on the picture itself, which a file's size or name cannot say.
const (
	MinPixels = 60_000
	MinSide   = 80
)

// tooSmallToRead reports whether the picture's size is known and below the limits. A picture whose size cannot be read here
// (TIFF, BMP, or a damaged file) is left to the OCR to judge.
func tooSmallToRead(data []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return false
	}
	return cfg.Width*cfg.Height < MinPixels || min(cfg.Width, cfg.Height) < MinSide
}

// failure is the result of a tool that did not finish: it ran out of time, or failed.
func failure(r toolRun) Result {
	if r.timedOut {
		return Result{Note: NoteTimedOut}
	}
	return Result{Note: NoteOCRFailed}
}

type toolRun struct {
	out      []byte
	err      error
	timedOut bool
}

// run runs one tool under the limits. It reports a timeout as an error with the context left expired.
func (o *OCR) run(ctx context.Context, dir, tool string, args ...string) toolRun {
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx2, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx2, tool, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin", "LANG=C.UTF-8", "OMP_THREAD_LIMIT=1"}
	cmd.WaitDelay = 500 * time.Millisecond
	var out limitedBuffer
	out.max = MaxText * 4
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx2.Err() != nil {
		return toolRun{err: ctx2.Err(), timedOut: true}
	}
	return toolRun{out: bytes.Clone(out.Bytes()), err: err}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
