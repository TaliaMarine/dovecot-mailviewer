package mail

import (
	"crypto/sha256"
	"errors"
	"io"
	"regexp"
	"strings"

	gomsg "github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
)

// AttachmentData is an attachment with its content, for reading its text (docs/spec/04 §3). Index is the same number
// Parse gives it, so the two agree about which attachment is which.
type AttachmentData struct {
	Index       int
	Filename    string
	ContentType string
	Size        int64
	// Inline is true for a picture that the message's HTML shows by its Content-ID (a logo, a signature, a banner). A part
	// that merely has a Content-ID, as Outlook gives to the PDFs it attaches, is not inline: it is an attachment.
	Inline bool
	cid    string
	// Data is the content. It is nil when the attachment is larger than the limit given, or when it was not wanted.
	Data []byte
	// TooLarge says the attachment was over the limit, so its Data is not here.
	TooLarge bool
	// SHA256 is the hash of the attachment's decoded bytes, for every attachment that was read to its end (the bytes
	// themselves are never kept unless they were wanted). Nil for a part that was longer than the parser reads.
	SHA256 []byte
}

// MaxAttachments is how many attachments of one message are looked at, the same cap Parse has.
const MaxAttachments = maxAttachment

// Attachments reads the attachments of a message with their content. wanted says which are worth keeping the bytes of
// (by name and type); the others are measured and dropped. An attachment over maxBytes is measured, not kept. A damaged
// message yields what could be read.
func Attachments(raw []byte, maxBytes int64, wanted func(filename, contentType string) bool) ([]AttachmentData, error) {
	mr, err := gomail.CreateReader(strings.NewReader(string(raw)))
	if err != nil && !gomsg.IsUnknownCharset(err) && !gomsg.IsUnknownEncoding(err) {
		return nil, err
	}
	if mr == nil {
		return nil, errors.New("mail: unreadable message")
	}
	defer mr.Close()

	var out []AttachmentData
	referenced := map[string]bool{} // the Content-IDs that the HTML of the message refers to
	index := 0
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
		if info.isBody {
			if info.ctype == "text/html" {
				html, _ := io.ReadAll(io.LimitReader(p.Body, maxPartBytes))
				for _, m := range cidReference.FindAllSubmatch(html, -1) {
					referenced[strings.ToLower(strings.Trim(string(m[1]), "<> \t"))] = true
				}
			} else {
				_, _ = io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
			}
			continue
		}
		if len(out) >= maxAttachment {
			_, _ = io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
			continue
		}
		name := info.filename
		if name == "" {
			name = defaultName(info.ctype, index)
		}
		a := AttachmentData{Index: index, Filename: SafeFilename(name), ContentType: info.ctype, cid: strings.ToLower(info.cid)}
		h := sha256.New()
		if wanted != nil && wanted(a.Filename, a.ContentType) {
			b, _ := io.ReadAll(io.LimitReader(p.Body, maxBytes+1))
			h.Write(b)
			a.Size = int64(len(b))
			if a.Size > maxBytes {
				a.TooLarge = true
				rest, _ := io.Copy(h, io.LimitReader(p.Body, maxPartBytes))
				a.Size += rest
			} else {
				a.Data = b
			}
		} else {
			a.Size, _ = io.Copy(h, io.LimitReader(p.Body, maxPartBytes))
		}
		if a.Size < maxPartBytes { // a part cut at the limit has no honest hash
			a.SHA256 = h.Sum(nil)
		}
		out = append(out, a)
		index++
	}
	// Which parts are embedded is known only once the whole message has been read: the HTML may come before or after them.
	for i := range out {
		out[i].Inline = out[i].cid != "" && referenced[out[i].cid]
	}
	return out, nil
}

// cidReference finds the Content-IDs an HTML body refers to: src="cid:logo@example", url(cid:logo@example).
var cidReference = regexp.MustCompile(`(?i)cid:([^"'\s>)]+)`)
