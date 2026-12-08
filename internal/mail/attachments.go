package mail

import (
	"errors"
	"io"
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
	Inline      bool
	// Data is the content. It is nil when the attachment is larger than the limit given, or when it was not wanted.
	Data []byte
	// TooLarge says the attachment was over the limit, so its Data is not here.
	TooLarge bool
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
			_, _ = io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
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
		a := AttachmentData{Index: index, Filename: SafeFilename(name), ContentType: info.ctype, Inline: info.disp == "inline" || info.cid != ""}
		if wanted != nil && wanted(a.Filename, a.ContentType) {
			b, _ := io.ReadAll(io.LimitReader(p.Body, maxBytes+1))
			a.Size = int64(len(b))
			if a.Size > maxBytes {
				a.TooLarge = true
				rest, _ := io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
				a.Size += rest
			} else {
				a.Data = b
			}
		} else {
			a.Size, _ = io.Copy(io.Discard, io.LimitReader(p.Body, maxPartBytes))
		}
		out = append(out, a)
		index++
	}
	return out, nil
}
