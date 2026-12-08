// Package extract reads the text of an attachment so that it can be searched (docs/spec/04 §3, decision G-18).
//
// The input is hostile: it is whatever a stranger attached to a message. So every reader here has a hard limit on what it
// will read and produce, nothing is ever executed, and the one external tool (pdftotext) is run without a shell, with a
// fixed argument list, in a directory of its own, under a timeout, and its output is capped. A file that cannot be read
// is not an error for the caller: it comes back with a note that says why, and the message is indexed without it.
package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits. They are generous for real documents and small for attacks.
const (
	// MaxText is the most text kept from one attachment, in bytes.
	MaxText = 128 << 10
	// MaxInput is the largest attachment that is read at all.
	MaxInput = 20 << 20
	// maxZipPart bounds one file inside a DOCX or XLSX once uncompressed, which is what stops a zip bomb.
	maxZipPart = 32 << 20
	// maxSheets bounds how many worksheets of a workbook are read.
	maxSheets = 20
)

// Notes say why an attachment gave no text. They are stored with the attachment and never include anything from it.
const (
	NoteNoExtractor = "no text reader for this type"
	NoteUnreadable  = "unreadable"
	NoteTooLarge    = "too large"
	NoteEmpty       = "no text in it"
	NoteNoPDFTool   = "no PDF text reader is installed"
	NoteTimedOut    = "took too long"
	// NoteNeedsOCR marks an attachment whose text can only come from OCR: a picture, or a PDF with no text in it. The OCR
	// job looks for exactly these.
	NoteNeedsOCR = "waiting for OCR"
	// NoteTooSmall marks a picture too small to hold text: an icon, a logo, a tracking pixel.
	NoteTooSmall = "too small to hold text"
	// NoteOCRFound is not a note: it is what the OCR job writes when it read nothing.
	NoteOCRNothing = "OCR found no text"
	NoteOCRFailed  = "OCR failed"
)

// MinPicture is the smallest picture, in bytes, that is worth reading for text.
const MinPicture = 4 << 10

// Result is what was read from one attachment: its text, or the reason there is none.
type Result struct {
	Text string
	Note string
}

// Extractor reads attachments. The zero value reads everything but PDFs.
type Extractor struct {
	// PDFToText is the path of poppler's pdftotext, or empty when there is none: PDFs then give no text.
	PDFToText string
	// Timeout bounds one PDF. Default 20 s.
	Timeout time.Duration
}

// New returns an Extractor. pdftotext is looked for on the PATH when path is empty; not finding it is not an error.
func New(pdftotext string) *Extractor {
	if pdftotext == "" {
		if p, err := exec.LookPath("pdftotext"); err == nil {
			pdftotext = p
		}
	}
	return &Extractor{PDFToText: pdftotext}
}

// Kind is how an attachment is read.
type Kind int

const (
	KindOther Kind = iota
	KindText
	KindPDF
	KindDOCX
	KindXLSX
	KindImage
)

// KindOf decides how to read an attachment from its declared type and its name. Neither is trusted for anything else:
// the content is checked by the reader.
func KindOf(filename, contentType string) Kind {
	ext := strings.ToLower(filepath.Ext(filename))
	ct := strings.ToLower(contentType)
	switch {
	case ct == "application/pdf" || ext == ".pdf":
		return KindPDF
	case ct == "application/vnd.openxmlformats-officedocument.wordprocessingml.document" || ext == ".docx":
		return KindDOCX
	case ct == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || ext == ".xlsx":
		return KindXLSX
	case isPicture(ct, ext):
		return KindImage
	case strings.HasPrefix(ct, "text/") && ct != "text/html" && ct != "text/calendar", ext == ".txt", ext == ".csv", ext == ".md", ext == ".log":
		return KindText
	}
	return KindOther
}

// Text reads the text of one attachment.
func (e *Extractor) Text(ctx context.Context, filename, contentType string, data []byte) Result {
	if len(data) > MaxInput {
		return Result{Note: NoteTooLarge}
	}
	var text string
	var err error
	switch KindOf(filename, contentType) {
	case KindText:
		text = plain(data)
	case KindDOCX:
		text, err = docx(data)
	case KindXLSX:
		text, err = xlsx(data)
	case KindPDF:
		if e == nil || e.PDFToText == "" {
			return Result{Note: NoteNoPDFTool}
		}
		r := e.pdf(ctx, data)
		if r.Note == NoteEmpty {
			r.Note = NoteNeedsOCR // no text layer: a scan
		}
		return r
	case KindImage:
		if len(data) < MinPicture {
			return Result{Note: NoteTooSmall}
		}
		return Result{Note: NeedsOCRNote()}
	default:
		return Result{Note: NoteNoExtractor}
	}
	if err != nil {
		return Result{Note: NoteUnreadable}
	}
	return finish(text)
}

// finish tidies text and caps it. Nothing is a result when there is nothing in it.
func finish(text string) Result {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "�")
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > MaxText {
		cut := MaxText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	if text == "" {
		return Result{Note: NoteEmpty}
	}
	return Result{Text: text}
}

// plain reads a text file. Bytes that are not UTF-8 are replaced, not guessed at.
func plain(data []byte) string {
	if len(data) > MaxText*4 {
		data = data[:MaxText*4]
	}
	return string(data)
}

// pdf runs pdftotext on the document: no shell, fixed arguments, a directory of its own, a timeout, capped output.
func (x *Extractor) pdf(ctx context.Context, data []byte) Result {
	dir, err := os.MkdirTemp("", "frk-pdf-")
	if err != nil {
		return Result{Note: NoteUnreadable}
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return Result{Note: NoteUnreadable}
	}
	timeout := x.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// -q: quiet. -nopgbrk: no form feeds. "-": the text goes to the output. The file name is ours, never the sender's.
	cmd := exec.CommandContext(ctx, x.PDFToText, "-q", "-nopgbrk", "-enc", "UTF-8", in, "-")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	// When the timeout kills the tool, a child it started may still hold the output open. Waiting for that would
	// outlast the timeout, so after a short grace the pipes are closed and the wait ends regardless.
	cmd.WaitDelay = 500 * time.Millisecond
	var out limitedBuffer
	out.max = MaxText * 4
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Result{Note: NoteTimedOut}
		}
		if out.Len() == 0 {
			return Result{Note: NoteUnreadable}
		}
	}
	return finish(out.String())
}

// limitedBuffer keeps at most max bytes and discards the rest, so a tool that writes without end costs nothing.
type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// ---- Office documents -----------------------------------------------------------------------------------------------

// openZip reads a document container. The data is already in memory and bounded by MaxInput.
func openZip(data []byte) (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(data), int64(len(data)))
}

// readPart reads one file of the container, never more than maxZipPart once uncompressed.
func readPart(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxZipPart+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxZipPart {
		return nil, errors.New("extract: a part of the document is larger than allowed once uncompressed")
	}
	return b, nil
}

// docx reads the text of a Word document: the text of every w:t, with a break at each paragraph.
func docx(data []byte) (string, error) {
	zr, err := openZip(data)
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		b, err := readPart(f)
		if err != nil {
			return "", err
		}
		return xmlText(b, "t", "p"), nil
	}
	return "", errors.New("extract: not a Word document")
}

// xmlText collects the character data of the elements named textTag, putting a space at the end of each breakTag.
func xmlText(b []byte, textTag, breakTag string) string {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	var out strings.Builder
	in := false
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == textTag {
				in = true
			}
		case xml.EndElement:
			if t.Name.Local == textTag {
				in = false
			}
			if t.Name.Local == breakTag {
				out.WriteByte(' ')
			}
		case xml.CharData:
			if in {
				out.Write(t)
			}
		}
		if out.Len() > MaxText*2 {
			break
		}
	}
	return out.String()
}

// xlsx reads the text of a workbook: its shared strings, and the numbers in its cells, which is where amounts live.
func xlsx(data []byte) (string, error) {
	zr, err := openZip(data)
	if err != nil {
		return "", err
	}
	var shared []string
	var sheets []*zip.File
	isWorkbook := false
	for _, f := range zr.File {
		switch {
		case f.Name == "xl/workbook.xml":
			isWorkbook = true
		case f.Name == "xl/sharedStrings.xml":
			b, err := readPart(f)
			if err != nil {
				return "", err
			}
			shared = sharedStrings(b)
		case strings.HasPrefix(f.Name, "xl/worksheets/") && strings.HasSuffix(f.Name, ".xml"):
			if len(sheets) < maxSheets {
				sheets = append(sheets, f)
			}
		}
	}
	if !isWorkbook {
		return "", errors.New("extract: not a workbook")
	}
	var out strings.Builder
	for _, f := range sheets {
		b, err := readPart(f)
		if err != nil {
			return "", err
		}
		sheetText(&out, b, shared)
		if out.Len() > MaxText*2 {
			break
		}
	}
	return out.String(), nil
}

// sharedStrings reads the table of strings that cells refer to by number.
func sharedStrings(b []byte) []string {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	var out []string
	var cur strings.Builder
	inSI, inT := false, false
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				inT = inSI
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				inSI = false
				out = append(out, cur.String())
			}
		case xml.CharData:
			if inT {
				cur.Write(t)
			}
		}
		if len(out) > 200_000 {
			break
		}
	}
	return out
}

// sheetText writes the cells of one worksheet: strings (by their number in the shared table, or inline) and numbers.
func sheetText(out *strings.Builder, b []byte, shared []string) {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	var cellType, value string
	inV, inInline := false, false
	for {
		tok, err := d.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "c":
				cellType, value = "", ""
				for _, a := range t.Attr {
					if a.Name.Local == "t" {
						cellType = a.Value
					}
				}
			case "v":
				inV = true
			case "is":
				inInline = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "is":
				inInline = false
			case "c":
				if cellType == "s" {
					if i := atoi(value); i >= 0 && i < len(shared) {
						out.WriteString(shared[i])
						out.WriteByte(' ')
					}
				} else if value != "" {
					out.WriteString(value)
					out.WriteByte(' ')
				}
			case "row":
				out.WriteByte('\n')
			}
		case xml.CharData:
			if inV || inInline {
				value += string(t)
			}
		}
		if out.Len() > MaxText*2 {
			return
		}
	}
}

func atoi(s string) int {
	n := 0
	if s == "" {
		return -1
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
		if n > 1<<24 {
			return -1
		}
	}
	return n
}

// NeedsOCRNote is the note of an attachment that only OCR can read.
func NeedsOCRNote() string { return NoteNeedsOCR }

// isPicture reports whether the type or the extension is a picture the OCR can read.
func isPicture(ct, ext string) bool {
	switch ct {
	case "image/png", "image/jpeg", "image/jpg", "image/tiff", "image/gif", "image/bmp":
		return true
	}
	switch ext {
	case ".png", ".jpg", ".jpeg", ".tif", ".tiff", ".gif", ".bmp":
		return ct == "" || ct == "application/octet-stream" || strings.HasPrefix(ct, "image/")
	}
	return false
}
