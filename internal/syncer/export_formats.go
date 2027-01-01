package syncer

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// exportRow is what a message contributes to an export: its metadata, and, for the formats that carry the message, its source.
type exportRow struct {
	ID         int64
	SentAt     *time.Time
	ReceivedAt time.Time
	Subject    string
	FromName   string
	FromAddr   string
	To         []string // "Name <addr>"
	MessageID  string
	SizeBytes  int64
	Mailbox    string
	Tags       []string
	Flags      []string // the IMAP flags of the copy that is exported: \Seen, \Flagged ...
	Delimiter  string   // the folder's hierarchy delimiter

	uidvalidity uint32
	uid         uint32
}

// ExportFormats are the formats an export can be written in.
var ExportFormats = map[string]struct{ Ext, Type string }{
	"eml-zip": {".zip", "application/zip"},
	"mbox":    {".mbox", "application/mbox"},
	"csv":     {".csv", "text/csv; charset=utf-8"},
	"json":    {".json", "application/json"},
	// EXP-6 to EXP-9
	"xlsx":            {".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	"maildir-zip":     {".zip", "application/zip"},
	"attachments-zip": {".zip", "application/zip"},
	"pdf":             {".pdf", "application/pdf"},
}

// needsRaw says whether a format carries the messages themselves, or something read from them, so that they have to be
// fetched from the mail server.
func needsRaw(format string) bool {
	switch format {
	case "eml-zip", "mbox", "maildir-zip", "attachments-zip", "pdf":
		return true
	}
	return false
}

// ExportOptions is what a format lets the person choose.
type ExportOptions struct {
	// Layout is for the attachments zip: "flat" (the default) or "by-message".
	Layout string `json:"layout,omitempty"`
}

// Layouts of the attachments zip.
const (
	LayoutFlat      = "flat"
	LayoutByMessage = "by-message"
)

// ErrExportOptions means an option is not one the format has.
var ErrExportOptions = errors.New("syncer: that option does not belong to this format")

// checkOptions accepts the options of a format, and fills in the defaults.
func checkOptions(format string, o ExportOptions) (ExportOptions, error) {
	if format == "attachments-zip" {
		switch o.Layout {
		case "":
			o.Layout = LayoutFlat
		case LayoutFlat, LayoutByMessage:
		default:
			return o, ErrExportOptions
		}
		return o, nil
	}
	if o.Layout != "" {
		return o, ErrExportOptions
	}
	return o, nil
}

// writerEnv is what a writer may need besides the messages.
type writerEnv struct {
	Opts ExportOptions
	Sel  search.Selection
	Now  time.Time
	// Spool opens a scratch file for a writer that cannot hold something in memory. close removes it.
	Spool func() (*spoolFile, error)
}

// exportWriter writes the messages of an export one at a time, so that the whole is never held in memory.
type exportWriter interface {
	add(r exportRow, raw []byte) error
	close() error
}

func newExportWriter(format string, w io.Writer, env writerEnv) (exportWriter, error) {
	switch format {
	case "eml-zip":
		return &zipExport{zw: zip.NewWriter(w), used: map[string]bool{}}, nil
	case "mbox":
		return &mboxExport{w: bufio.NewWriterSize(w, 256<<10)}, nil
	case "csv":
		c := &csvExport{w: csv.NewWriter(w)}
		return c, c.w.Write(metaHeader)
	case "json":
		return &jsonExport{w: bufio.NewWriter(w)}, nil
	case "xlsx":
		return newXLSX(w)
	case "maildir-zip":
		return newMaildir(w), nil
	case "attachments-zip":
		return newAttachmentsZip(w, env)
	case "pdf":
		return newPDF(w, env)
	}
	return nil, ErrExportFormat
}

// ---- ZIP of EML ----------------------------------------------------------------------------------------------------------

type zipExport struct {
	zw   *zip.Writer
	used map[string]bool
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// emlName is "YYYY-MM-DD_from_subject.eml": made of safe characters only, at most 100 long, and not used before in this file.
func (z *zipExport) emlName(r exportRow) string {
	date := r.ReceivedAt
	if r.SentAt != nil {
		date = *r.SentAt
	}
	from := r.FromAddr
	if from == "" {
		from = r.FromName
	}
	part := func(s string, n int) string {
		s = strings.Trim(unsafeName.ReplaceAllString(s, "_"), "_.-")
		if len(s) > n {
			s = strings.TrimRight(s[:n], "_.-")
		}
		return s
	}
	base := date.UTC().Format("2006-01-02") + "_" + part(from, 30) + "_" + part(r.Subject, 50)
	base = strings.TrimRight(base, "_")
	name := base + ".eml"
	for i := 2; z.used[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s-%d.eml", base, i)
	}
	z.used[strings.ToLower(name)] = true
	return name
}

func (z *zipExport) add(r exportRow, raw []byte) error {
	h := &zip.FileHeader{Name: z.emlName(r), Method: zip.Deflate, Modified: r.ReceivedAt}
	w, err := z.zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = w.Write(raw) // byte for byte what the server holds (BODY.PEEK[]), never re-serialized
	return err
}

func (z *zipExport) close() error { return z.zw.Close() }

// ---- MBOX (mboxrd) -------------------------------------------------------------------------------------------------------

type mboxExport struct{ w *bufio.Writer }

// fromLine matches the lines mboxrd quotes: any run of > followed by "From ".
var fromLine = regexp.MustCompile(`(?m)^(>*From )`)

func (m *mboxExport) add(r exportRow, raw []byte) error {
	sender := r.FromAddr
	if sender == "" {
		sender = "MAILER-DAEMON"
	}
	sender = strings.Map(func(c rune) rune {
		if c <= ' ' || c == 0x7f {
			return '_'
		}
		return c
	}, sender)
	if _, err := fmt.Fprintf(m.w, "From %s %s\n", sender, r.ReceivedAt.UTC().Format("Mon Jan _2 15:04:05 2006")); err != nil {
		return err
	}
	// mboxrd: a line that starts with From, or with > and then From, gets one more >, so that reading takes exactly one off.
	body := fromLine.ReplaceAll(raw, []byte(">$1"))
	if _, err := m.w.Write(body); err != nil {
		return err
	}
	if !bytes.HasSuffix(body, []byte("\n")) {
		if _, err := m.w.WriteString("\n"); err != nil {
			return err
		}
	}
	_, err := m.w.WriteString("\n") // a blank line ends each message
	return err
}

func (m *mboxExport) close() error { return m.w.Flush() }

// ---- CSV -----------------------------------------------------------------------------------------------------------------

type csvExport struct{ w *csv.Writer }

// safeCell stops a spreadsheet from running a message's text as a formula: a cell that starts with = + - or @ (or a tab or a
// carriage return, which some programs strip first) gets a quote in front of it.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func dateOf(r exportRow) string {
	if r.SentAt != nil {
		return r.SentAt.UTC().Format(time.RFC3339)
	}
	return r.ReceivedAt.UTC().Format(time.RFC3339)
}

func (c *csvExport) add(r exportRow, _ []byte) error {
	return c.w.Write(metaCells(r))
}

func (c *csvExport) close() error {
	c.w.Flush()
	return c.w.Error()
}

// ---- JSON ----------------------------------------------------------------------------------------------------------------

type jsonExport struct {
	w     *bufio.Writer
	count int
}

func (j *jsonExport) add(r exportRow, _ []byte) error {
	if j.count == 0 {
		if _, err := j.w.WriteString("[\n"); err != nil {
			return err
		}
	} else if _, err := j.w.WriteString(",\n"); err != nil {
		return err
	}
	j.count++
	tags, to := r.Tags, r.To
	if tags == nil {
		tags = []string{}
	}
	if to == nil {
		to = []string{}
	}
	b, err := json.Marshal(map[string]any{
		"id": r.ID, "date": dateOf(r), "received": r.ReceivedAt.UTC().Format(time.RFC3339), "from_name": strings.ToValidUTF8(r.FromName, ""),
		"from_address": r.FromAddr, "to": to, "subject": strings.ToValidUTF8(r.Subject, ""), "folder": r.Mailbox, "size_bytes": r.SizeBytes,
		"message_id": r.MessageID, "tags": tags,
	})
	if err != nil {
		return err
	}
	_, err = j.w.Write(b)
	return err
}

func (j *jsonExport) close() error {
	if j.count == 0 {
		if _, err := j.w.WriteString("[]"); err != nil {
			return err
		}
	} else if _, err := j.w.WriteString("\n]"); err != nil {
		return err
	}
	_, err := j.w.WriteString("\n")
	if err != nil {
		return err
	}
	return j.w.Flush()
}
