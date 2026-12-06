// Package mail turns the raw source of a message into what the reader shows: headers, text, HTML, and a list of
// attachments. It never trusts the message. HTML leaves this package only through SanitizeHTML.
package mail

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"path"
	"strings"
	"time"

	gomsg "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // ISO-8859-x, Windows-125x, GBK, Shift-JIS … in headers and bodies
	gomail "github.com/emersion/go-message/mail"
)

// Address is a name and an address.
type Address struct{ Name, Addr string }

// Attachment describes one non-body part. Index is stable for a given raw message and is what the download
// endpoint takes.
type Attachment struct {
	Index       int
	Filename    string
	ContentType string
	Size        int64
	Inline      bool // referenced from the HTML (Content-ID) or marked inline
	ContentID   string
}

// InlineImage is a small image part that the HTML can refer to as cid:… .
type InlineImage struct {
	ContentType string
	Data        []byte
}

// Message is a parsed message.
type Message struct {
	Subject     string
	From        []Address
	To, Cc      []Address
	ReplyTo     []Address
	Date        time.Time
	MessageID   string
	InReplyTo   string
	Text, HTML  string // as sent: HTML is NOT safe to show until sanitised
	Attachments []Attachment
	CID         map[string]InlineImage
}

// Limits that keep a hostile message from costing more than it is worth.
const (
	maxPartBytes  = 32 << 20 // one part
	maxInlineCID  = 2 << 20  // an inline image we are willing to embed
	maxCIDImages  = 40
	maxAttachment = 500
)

var inlineImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// Parse reads a message. A damaged message yields what could be read, with an error only if nothing could.
func Parse(raw []byte) (*Message, error) {
	mr, err := gomail.CreateReader(strings.NewReader(string(raw)))
	if err != nil && !gomsg.IsUnknownCharset(err) && !gomsg.IsUnknownEncoding(err) {
		return nil, fmt.Errorf("mail: %w", err)
	}
	if mr == nil {
		return nil, errors.New("mail: unreadable message")
	}
	defer mr.Close()

	m := &Message{CID: map[string]InlineImage{}}
	h := &mr.Header
	m.Subject, _ = h.Subject()
	m.From = addrList(h, "From")
	m.To = addrList(h, "To")
	m.Cc = addrList(h, "Cc")
	m.ReplyTo = addrList(h, "Reply-To")
	if d, err := h.Date(); err == nil {
		m.Date = d
	}
	m.MessageID, _ = h.MessageID()
	if ids, err := h.MsgIDList("In-Reply-To"); err == nil && len(ids) > 0 {
		m.InReplyTo = ids[0]
	}

	index := 0
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if gomsg.IsUnknownCharset(err) || gomsg.IsUnknownEncoding(err) {
				continue // that part is skipped; the rest is still worth showing
			}
			break // a truncated or corrupt tail: keep what we have
		}
		if err := m.addPart(p, &index); err != nil {
			break
		}
	}
	return m, nil
}

func addrList(h *gomail.Header, key string) []Address {
	list, err := h.AddressList(key)
	if err != nil && len(list) == 0 {
		return nil
	}
	out := make([]Address, 0, len(list))
	for _, a := range list {
		out = append(out, Address{Name: a.Name, Addr: a.Address})
	}
	return out
}

// partInfo is what both Parse and ExtractAttachment need to know about a part. Having one function decide
// "body or attachment, and what is its name" is what keeps attachment numbers the same in the list and in the
// download.
type partInfo struct {
	ctype, disp, filename, cid string
	isBody                     bool
}

func classify(p *gomail.Part) partInfo {
	var h *gomsg.Header
	switch ph := p.Header.(type) {
	case *gomail.InlineHeader:
		h = &ph.Header
	case *gomail.AttachmentHeader:
		h = &ph.Header
	default:
		return partInfo{ctype: "application/octet-stream"}
	}
	ctype, params, _ := h.ContentType()
	disp, dparams, _ := h.ContentDisposition()
	info := partInfo{
		ctype:    strings.ToLower(ctype),
		disp:     strings.ToLower(disp),
		filename: firstNonEmpty(dparams["filename"], params["name"]),
		cid:      strings.Trim(h.Get("Content-ID"), "<> \t"),
	}
	info.isBody = (info.ctype == "text/plain" || info.ctype == "text/html" || info.ctype == "") && info.disp != "attachment" && info.filename == ""
	return info
}

func (m *Message) addPart(p *gomail.Part, index *int) error {
	info := classify(p)
	if info.isBody {
		b, err := io.ReadAll(io.LimitReader(p.Body, maxPartBytes))
		if err != nil && len(b) == 0 {
			return err
		}
		if info.ctype == "text/html" {
			if m.HTML == "" {
				m.HTML = string(b)
			}
		} else if m.Text == "" {
			m.Text = string(b)
		}
		return nil
	}

	if len(m.Attachments) >= maxAttachment {
		io.Copy(io.Discard, p.Body) //nolint:errcheck
		return nil
	}
	var size int64
	if info.cid != "" && inlineImageTypes[info.ctype] && len(m.CID) < maxCIDImages {
		b, _ := io.ReadAll(io.LimitReader(p.Body, maxInlineCID+1))
		size = int64(len(b))
		if size <= maxInlineCID {
			m.CID[info.cid] = InlineImage{ContentType: info.ctype, Data: b}
		} else { // too big to embed: still listed, with its size counted as far as we read
			rest, _ := io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
			size += rest
		}
	} else {
		size, _ = io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
	}
	name := info.filename
	if name == "" {
		name = defaultName(info.ctype, *index)
	}
	m.Attachments = append(m.Attachments, Attachment{
		Index: *index, Filename: SafeFilename(name), ContentType: info.ctype, Size: size,
		Inline: info.disp == "inline" || info.cid != "", ContentID: info.cid,
	})
	*index++
	return nil
}

// ExtractAttachment returns the content of attachment number index of the raw message.
func ExtractAttachment(raw []byte, index int) (Attachment, []byte, error) {
	mr, err := gomail.CreateReader(strings.NewReader(string(raw)))
	if err != nil && !gomsg.IsUnknownCharset(err) && !gomsg.IsUnknownEncoding(err) {
		return Attachment{}, nil, err
	}
	if mr == nil {
		return Attachment{}, nil, errors.New("mail: unreadable message")
	}
	defer mr.Close()
	idx := 0
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if gomsg.IsUnknownCharset(err) || gomsg.IsUnknownEncoding(err) {
				continue
			}
			break
		}
		info := classify(p)
		if info.isBody || idx >= maxAttachment {
			continue
		}
		if idx == index {
			b, err := io.ReadAll(io.LimitReader(p.Body, maxPartBytes))
			if err != nil && len(b) == 0 {
				return Attachment{}, nil, err
			}
			name := info.filename
			if name == "" {
				name = defaultName(info.ctype, index)
			}
			return Attachment{Index: index, Filename: SafeFilename(name), ContentType: info.ctype, Size: int64(len(b)), ContentID: info.cid}, b, nil
		}
		idx++
	}
	return Attachment{}, nil, errors.New("mail: no such attachment")
}

func defaultName(ctype string, i int) string {
	ext := ""
	if exts, _ := mime.ExtensionsByType(ctype); len(exts) > 0 {
		ext = exts[0]
	}
	return fmt.Sprintf("attachment-%d%s", i+1, ext)
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// SafeFilename makes a name from a message safe to use in a header or on disk: no path, no control characters,
// no quotes, bounded length. The extension is kept.
func SafeFilename(name string) string {
	// The last path element first (a Windows path too), then the character clean-up.
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == '/' || r == ':' || r == '*' || r == '?' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.Trim(name, "."))
	if name == "" || name == "." || name == "/" {
		return "attachment"
	}
	if r := []rune(name); len(r) > 120 {
		ext := path.Ext(name)
		if len([]rune(ext)) > 12 {
			ext = ""
		}
		name = string(r[:120-len([]rune(ext))]) + ext
	}
	return name
}

// ParseAddress reads one address for places that only have a string.
func ParseAddress(s string) (Address, bool) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return Address{}, false
	}
	return Address{Name: a.Name, Addr: a.Address}, true
}
