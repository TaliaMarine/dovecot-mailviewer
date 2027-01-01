package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/signintech/gopdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
)

// PDF (docs/spec/09 §2, EXP-9). This is a text rendering, not a faithful rendering of the message's HTML: each message is a header
// block (subject, from, to, cc, date, folder, tags, Message-ID), its text (the text/plain part, or the text of the HTML part,
// as the search index reads it), and the list of its attachments with their type, size and SHA-256. Images, colours, layout and
// remote content are not shown. The fonts are the Go fonts (Bigelow & Holmes, BSD-3-Clause licence), embedded in the binary: they
// cover Latin with accents and its extensions, Greek and Cyrillic. Other scripts and emoji are printed as "?".
//
// A selection of several messages is a bundle: a cover page, a table of contents whose lines link to the messages and say on
// which page each one starts, then the messages, each starting on a new page and each with an entry in the PDF's outline
// (bookmarks; the cover and contents have none, so the outline has one entry for each message). Every page has a footer with the page number and the total. One message is printed without cover or contents.
//
// The PDF library builds the document in memory, so the messages are kept (their text cut at pdfMaxRunes characters) until
// the end, and a PDF holds at most ExportPDFMax messages.

// ExportPDFMax is the most messages one PDF holds. The document is built in memory.
const ExportPDFMax = 500

// ErrExportFormatLimit means the selection is larger than the format allows.
var ErrExportFormatLimit = fmt.Errorf("syncer: the selection is larger than a PDF may hold (%d messages)", ExportPDFMax)

const (
	pdfMaxRunes    = 20_000 // of one message's text
	pdfPageW       = 595.28 // A4 in points
	pdfPageH       = 841.89
	pdfMargin      = 50.0
	pdfTop         = 50.0
	pdfBottom      = 62.0 // where the text stops, above the footer
	pdfBodySize    = 9.5
	pdfBodyLead    = 12.5
	pdfLabelIndent = 64.0
)

type pdfAtt struct {
	Name, Type, SHA string
	Size            int64
	Note            string // why there is no hash
}

type pdfMsg struct {
	row        exportRow
	subject    string
	from, date string
	to, cc     string
	body       string
	truncated  bool
	atts       []pdfAtt
	inline     int
}

type pdfExport struct {
	w    io.Writer
	env  writerEnv
	msgs []pdfMsg
}

func newPDF(w io.Writer, env writerEnv) (*pdfExport, error) { return &pdfExport{w: w, env: env}, nil }

func addrList(as []mail.Address) string {
	var out []string
	for _, a := range as {
		if a.Name != "" && a.Addr != "" {
			out = append(out, a.Name+" <"+a.Addr+">")
		} else {
			out = append(out, a.Name+a.Addr)
		}
	}
	return strings.Join(out, ", ")
}

func (p *pdfExport) add(r exportRow, raw []byte) error {
	m := pdfMsg{row: r, subject: r.Subject}
	from := r.FromAddr
	if r.FromName != "" {
		from = r.FromName + " <" + r.FromAddr + ">"
	}
	m.from, m.to, m.date = from, strings.Join(r.To, ", "), dateOf(r)
	if parsed, err := mail.Parse(raw); err == nil {
		// The message's own headers are the better source; the index is what is left when it cannot be read.
		if len(parsed.From) > 0 {
			m.from = addrList(parsed.From)
		}
		if len(parsed.To) > 0 {
			m.to = addrList(parsed.To)
		}
		m.cc = addrList(parsed.Cc)
		if !parsed.Date.IsZero() {
			m.date = parsed.Date.UTC().Format(time.RFC3339)
		}
		if parsed.Subject != "" {
			m.subject = parsed.Subject
		}
	}
	if text, err := mail.PlainText(raw); err == nil {
		if utf8.RuneCountInString(text) > pdfMaxRunes {
			text = string([]rune(text)[:pdfMaxRunes])
			m.truncated = true
		}
		m.body = text
	}
	if atts, err := mail.Attachments(raw, extract.MaxInput, func(string, string) bool { return true }); err == nil {
		for _, a := range atts {
			switch {
			case a.Inline:
				m.inline++
			case a.TooLarge:
				m.atts = append(m.atts, pdfAtt{Name: a.Filename, Type: a.ContentType, Size: a.Size, Note: fmt.Sprintf("not read: larger than %d MB", extract.MaxInput>>20)})
			default:
				sum := sha256.Sum256(a.Data)
				m.atts = append(m.atts, pdfAtt{Name: a.Filename, Type: a.ContentType, Size: a.Size, SHA: hex.EncodeToString(sum[:])})
			}
		}
	}
	p.msgs = append(p.msgs, m)
	return nil
}

func (p *pdfExport) close() error {
	// The first pass finds on which page each message starts, and how many pages there are; the second writes the table of
	// contents and the footers with those numbers. The layout is the same in both, so the numbers hold.
	first, err := p.render(nil, 0)
	if err != nil {
		return err
	}
	final, err := p.render(first.starts, first.pages)
	if err != nil {
		return err
	}
	_, err = final.gp.WriteTo(p.w)
	return err
}

// ---- rendering -----------------------------------------------------------------------------------------------------------

type pdfRender struct {
	gp     *gopdf.GoPdf
	p      *pdfExport
	starts []int // the page each message starts on
	pages  int
	total  int // pages in all, known in the second pass
	y      float64
	cont   string // the running head of the pages after the first of a message
	family string
	size   float64
	widths map[string]map[rune]float64 // by font and size: the width of a character, or -1 when the font lacks it
}

func (p *pdfExport) render(starts []int, total int) (*pdfRender, error) {
	r := &pdfRender{gp: &gopdf.GoPdf{}, p: p, total: total, widths: map[string]map[rune]float64{}}
	r.gp.Start(gopdf.Config{PageSize: gopdf.Rect{W: pdfPageW, H: pdfPageH}})
	r.gp.SetInfo(gopdf.PdfInfo{Title: "Franking export", Creator: "Franking", Producer: "Franking", CreationDate: p.env.Now})
	for _, f := range []struct {
		name string
		data []byte
	}{{"reg", goregular.TTF}, {"bold", gobold.TTF}, {"mono", gomono.TTF}} {
		if err := r.gp.AddTTFFontData(f.name, f.data); err != nil {
			return nil, err
		}
	}
	r.starts = make([]int, len(p.msgs))
	bundle := len(p.msgs) > 1
	if bundle {
		if err := r.cover(); err != nil {
			return nil, err
		}
		if err := r.contents(starts); err != nil {
			return nil, err
		}
	}
	for i := range p.msgs {
		if err := r.message(i); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *pdfRender) font(family string, size float64) error {
	r.family, r.size = family, size
	return r.gp.SetFont(family, "", size)
}

// width is how wide a character is in the current font, or -1 if the font does not have it.
func (r *pdfRender) width(c rune) float64 {
	key := fmt.Sprintf("%s/%g", r.family, r.size)
	m := r.widths[key]
	if m == nil {
		m = map[rune]float64{}
		r.widths[key] = m
	}
	if w, ok := m[c]; ok {
		return w
	}
	w := -1.0
	if ok, _ := r.gp.IsCurrFontContainGlyph(c); ok {
		w, _ = r.gp.MeasureTextWidth(string(c))
	}
	m[c] = w
	return w
}

// clean makes text the current font can print: no control characters, tabs as spaces, and "?" for what the font lacks.
func (r *pdfRender) clean(s string) string {
	var b strings.Builder
	for _, c := range strings.ToValidUTF8(s, "\uFFFD") {
		switch {
		case c == '\t':
			b.WriteString("    ")
		case c == '\n':
			b.WriteRune(c)
		case c < ' ' || c == 0x7f || (c >= 0x80 && c < 0xa0) || c == 0x2028 || c == 0x2029 || c == 0xfeff || (c >= 0x200b && c <= 0x200f) || (c >= 0x202a && c <= 0x202e):
		case r.width(c) < 0:
			b.WriteByte('?')
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// wrap breaks text into lines no wider than max, at spaces where it can and anywhere when a word is too long.
func (r *pdfRender) wrap(text string, max float64) []string {
	var lines []string
	for para := range strings.SplitSeq(r.clean(text), "\n") {
		var line []rune
		lineW, lastSpace, lastSpaceW := 0.0, -1, 0.0
		for _, c := range para {
			w := r.width(c)
			if lineW+w > max && len(line) > 0 {
				if lastSpace >= 0 {
					lines = append(lines, strings.TrimRight(string(line[:lastSpace]), " "))
					line = append([]rune(nil), line[lastSpace+1:]...)
					lineW -= lastSpaceW
				} else {
					lines = append(lines, string(line))
					line, lineW = line[:0], 0
				}
				lastSpace = -1
			}
			if c == ' ' {
				lastSpace, lastSpaceW = len(line), lineW+w
			}
			line = append(line, c)
			lineW += w
		}
		lines = append(lines, string(line))
	}
	return lines
}

// fit cuts a line to max, ending it with an ellipsis when it was longer.
func (r *pdfRender) fit(s string, max float64) string {
	s = strings.ReplaceAll(r.clean(s), "\n", " ")
	ell := r.width('…')
	if ell < 0 {
		ell = 0
	}
	total := 0.0
	for _, c := range s {
		total += r.width(c)
	}
	if total <= max {
		return s
	}
	var out []rune
	w := 0.0
	for _, c := range s {
		cw := r.width(c)
		if w+cw+ell > max {
			break
		}
		out = append(out, c)
		w += cw
	}
	return strings.TrimRight(string(out), " ") + "…"
}

func (r *pdfRender) newPage() error {
	r.gp.AddPage()
	r.pages++
	r.y = pdfTop
	// The footer: what this is, and where we are.
	if err := r.font("reg", 8); err != nil {
		return err
	}
	r.gp.SetTextColor(110, 110, 110)
	r.gp.SetXY(pdfMargin, pdfPageH-38)
	if err := r.gp.Cell(&gopdf.Rect{W: 300, H: 10}, "Franking export · "+r.p.env.Now.UTC().Format("2006-01-02")); err != nil {
		return err
	}
	label := fmt.Sprintf("Page %d", r.pages)
	if r.total > 0 {
		label = fmt.Sprintf("Page %d of %d", r.pages, r.total)
	}
	r.gp.SetXY(pdfPageW-pdfMargin-150, pdfPageH-38)
	if err := r.gp.CellWithOption(&gopdf.Rect{W: 150, H: 10}, label, gopdf.CellOption{Align: gopdf.Right | gopdf.Top}); err != nil {
		return err
	}
	r.gp.SetTextColor(0, 0, 0)
	if r.cont != "" {
		r.gp.SetTextColor(110, 110, 110)
		if err := r.font("reg", 8); err != nil {
			return err
		}
		r.gp.SetXY(pdfMargin, r.y)
		if err := r.gp.Cell(&gopdf.Rect{W: pdfPageW - 2*pdfMargin, H: 10}, r.fit("(continued) "+r.cont, pdfPageW-2*pdfMargin)); err != nil {
			return err
		}
		r.gp.SetTextColor(0, 0, 0)
		r.y += 18
	}
	return nil
}

// line writes one line of text at x, moving down by lead; it starts a page if there is no room.
func (r *pdfRender) line(text string, x, lead float64) error {
	if r.y+lead > pdfPageH-pdfBottom {
		if err := r.newPage(); err != nil {
			return err
		}
	}
	r.gp.SetXY(x, r.y)
	if text != "" {
		if err := r.gp.Cell(&gopdf.Rect{W: pdfPageW - x - pdfMargin, H: lead}, text); err != nil {
			return err
		}
	}
	r.y += lead
	return nil
}

func (r *pdfRender) para(text string, x, lead float64) error {
	for _, l := range r.wrap(text, pdfPageW-pdfMargin-x) {
		if err := r.line(l, x, lead); err != nil {
			return err
		}
	}
	return nil
}

func (r *pdfRender) cover() error {
	if err := r.newPage(); err != nil {
		return err
	}
	r.y = 200
	if err := r.font("bold", 26); err != nil {
		return err
	}
	if err := r.line("Franking export", pdfMargin, 34); err != nil {
		return err
	}
	if err := r.font("reg", 11); err != nil {
		return err
	}
	first, last := r.p.msgs[0].row.ReceivedAt, r.p.msgs[0].row.ReceivedAt
	for _, m := range r.p.msgs {
		if m.row.ReceivedAt.Before(first) {
			first = m.row.ReceivedAt
		}
		if m.row.ReceivedAt.After(last) {
			last = m.row.ReceivedAt
		}
	}
	facts := []string{
		fmt.Sprintf("%d messages", len(r.p.msgs)),
		"Received " + first.UTC().Format("2006-01-02") + " to " + last.UTC().Format("2006-01-02"),
		"Made on " + r.p.env.Now.UTC().Format("2006-01-02 15:04 UTC"),
	}
	if q := r.p.env.Sel.Query; q != "" {
		facts = append(facts, "Selection: search \""+q+"\"")
	} else {
		facts = append(facts, fmt.Sprintf("Selection: %d messages chosen by hand", len(r.p.env.Sel.IDs)))
	}
	for _, f := range facts {
		if err := r.para(f, pdfMargin, 17); err != nil {
			return err
		}
	}
	r.y += 24
	if err := r.font("reg", 9); err != nil {
		return err
	}
	r.gp.SetTextColor(110, 110, 110)
	defer r.gp.SetTextColor(0, 0, 0)
	return r.para("This is a text rendering of the messages: their headers, their text and the list of their attachments with a SHA-256 of each. "+
		"Pictures, colours and layout of the original are not shown, and the attachments themselves are not included. "+
		"Use the .eml export for the messages as the mail server holds them.", pdfMargin, 12.5)
}

const tocLead = 14.0

func (r *pdfRender) contents(starts []int) error {
	if err := r.newPage(); err != nil {
		return err
	}
	if err := r.font("bold", 15); err != nil {
		return err
	}
	if err := r.line("Contents", pdfMargin, 26); err != nil {
		return err
	}
	for i, m := range r.p.msgs {
		if r.y+tocLead > pdfPageH-pdfBottom {
			if err := r.newPage(); err != nil {
				return err
			}
			if err := r.font("reg", 9); err != nil {
				return err
			}
		}
		if err := r.font("reg", 9); err != nil {
			return err
		}
		pageNo := ""
		if starts != nil {
			pageNo = fmt.Sprint(starts[i])
		}
		text := fmt.Sprintf("%d.  %s  %s  -  %s", i+1, m.row.ReceivedAt.UTC().Format("2006-01-02"), firstNonBlank(m.row.FromName, m.row.FromAddr), firstNonBlank(m.subject, "(no subject)"))
		textW := pdfPageW - 2*pdfMargin - 34
		y := r.y
		if err := r.line(r.fit(text, textW), pdfMargin, tocLead); err != nil {
			return err
		}
		r.gp.SetXY(pdfPageW-pdfMargin-30, y)
		if err := r.gp.CellWithOption(&gopdf.Rect{W: 30, H: tocLead}, pageNo, gopdf.CellOption{Align: gopdf.Right | gopdf.Top}); err != nil {
			return err
		}
		r.gp.AddInternalLink(fmt.Sprintf("m%d", i), pdfMargin, y, pdfPageW-2*pdfMargin, tocLead)
	}
	return nil
}

func firstNonBlank(xs ...string) string {
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

func (r *pdfRender) message(i int) error {
	m := r.p.msgs[i]
	r.cont = ""
	if err := r.newPage(); err != nil {
		return err
	}
	r.starts[i] = r.pages
	r.gp.SetAnchor(fmt.Sprintf("m%d", i))
	title := fmt.Sprintf("%d. %s", i+1, firstNonBlank(m.subject, "(no subject)"))
	r.gp.AddOutlineWithPosition(outlineTitle(title))
	r.cont = r.fit(firstNonBlank(m.subject, "(no subject)"), 400)

	if err := r.font("bold", 13); err != nil {
		return err
	}
	if err := r.para(firstNonBlank(m.subject, "(no subject)"), pdfMargin, 17); err != nil {
		return err
	}
	r.y += 4
	fields := [][2]string{{"From", m.from}, {"To", m.to}, {"Cc", m.cc}, {"Date", m.date}, {"Folder", m.row.Mailbox}, {"Tags", strings.Join(m.row.Tags, ", ")}, {"Message-ID", m.row.MessageID}}
	for _, f := range fields {
		if strings.TrimSpace(f[1]) == "" {
			continue
		}
		if err := r.font("reg", pdfBodySize); err != nil {
			return err
		}
		lines := r.wrap(f[1], pdfPageW-pdfMargin-pdfMargin-pdfLabelIndent)
		if r.y+pdfBodyLead > pdfPageH-pdfBottom {
			if err := r.newPage(); err != nil {
				return err
			}
		}
		// The label goes where the first line of the value will be.
		if err := r.font("bold", pdfBodySize); err != nil {
			return err
		}
		r.gp.SetXY(pdfMargin, r.y)
		if err := r.gp.Cell(&gopdf.Rect{W: pdfLabelIndent, H: pdfBodyLead}, f[0]+":"); err != nil {
			return err
		}
		if err := r.font("reg", pdfBodySize); err != nil {
			return err
		}
		for _, l := range lines {
			if err := r.line(l, pdfMargin+pdfLabelIndent, pdfBodyLead); err != nil {
				return err
			}
		}
	}
	r.y += 4
	r.gp.SetLineWidth(0.5)
	r.gp.SetStrokeColor(170, 170, 170)
	r.gp.Line(pdfMargin, r.y, pdfPageW-pdfMargin, r.y)
	r.y += 10

	if err := r.font("reg", pdfBodySize); err != nil {
		return err
	}
	if strings.TrimSpace(m.body) == "" {
		if err := r.line("(this message has no text)", pdfMargin, pdfBodyLead); err != nil {
			return err
		}
	} else if err := r.para(m.body, pdfMargin, pdfBodyLead); err != nil {
		return err
	}
	if m.truncated {
		r.y += 4
		if err := r.font("reg", pdfBodySize); err != nil {
			return err
		}
		if err := r.para(fmt.Sprintf("[The text is cut here at %d characters. The .eml export has the whole message.]", pdfMaxRunes), pdfMargin, pdfBodyLead); err != nil {
			return err
		}
	}
	if len(m.atts) > 0 || m.inline > 0 {
		r.y += 10
		if err := r.font("bold", 10); err != nil {
			return err
		}
		if err := r.line(fmt.Sprintf("Attachments (%d)", len(m.atts)), pdfMargin, 16); err != nil {
			return err
		}
		for _, a := range m.atts {
			if err := r.font("reg", pdfBodySize); err != nil {
				return err
			}
			if err := r.para(fmt.Sprintf("%s  (%s, %s)", a.Name, firstNonBlank(a.Type, "unknown type"), humanSize(a.Size)), pdfMargin+10, pdfBodyLead); err != nil {
				return err
			}
			if err := r.font("mono", 7); err != nil {
				return err
			}
			detail := "SHA-256 " + a.SHA
			if a.SHA == "" {
				detail = a.Note
			}
			if err := r.line(r.fit(detail, pdfPageW-2*pdfMargin-10), pdfMargin+10, 10); err != nil {
				return err
			}
		}
		if m.inline > 0 {
			if err := r.font("reg", pdfBodySize); err != nil {
				return err
			}
			if err := r.line(fmt.Sprintf("%d picture(s) shown inside the message are not listed.", m.inline), pdfMargin+10, pdfBodyLead); err != nil {
				return err
			}
		}
	}
	return nil
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// outlineTitle is a bookmark's text: one line, short, and only characters the PDF's outline can carry.
func outlineTitle(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || c == 0x7f || c > 0xffff {
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > 120 {
		s = string(r[:119]) + "…"
	}
	return s
}
