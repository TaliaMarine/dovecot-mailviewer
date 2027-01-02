package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// AttachmentTextService is what the attachment text endpoint needs (docs/spec/15 §5, the "text" view of a file).
type AttachmentTextService interface {
	ContentIDOf(ctx context.Context, userID int64, mailbox string, uidvalidity, uid uint32) (int64, error)
	AttachmentText(ctx context.Context, userID, contentID int64, idx int) (search.AttachmentTextInfo, error)
}

// MaxAttachmentTextShown is the most text the endpoint returns in one answer, in bytes.
const MaxAttachmentTextShown = 256 << 10

// AttachmentText is the text that was read from an attachment.
type AttachmentText struct {
	Filename  string `json:"filename"`
	MimeType  string `json:"mime_type"`
	Size      int64  `json:"size" doc:"The size of the attachment itself, in bytes."`
	Text      string `json:"text" doc:"What was read from it: the text layer of a PDF, the words of an Office file, or OCR of a picture. Empty when there is none."`
	Source    string `json:"source,omitempty" enum:"extract,ocr" doc:"How the text was read."`
	Truncated bool   `json:"truncated,omitempty" doc:"The text is longer than shown."`
	Note      string `json:"note,omitempty" doc:"Why there is no text, when there is none: waiting for OCR, no text in it, too large."`
}

type attachmentTextInput struct {
	ID    string `path:"id" doc:"The id of the message, as the search results give it."`
	Index int    `path:"index" minimum:"0" doc:"The attachment's number in the message."`
}

type attachmentTextOutput struct{ Body AttachmentText }

func registerAttachmentText(api huma.API, svc AttachmentTextService, log *slog.Logger) {
	huma.Register(api, huma.Operation{
		OperationID: "get-attachment-text", Method: http.MethodGet, Path: "/messages/{id}/attachments/{index}/text", Tags: []string{"mailbox"},
		Security:    []map[string][]string{{"session": {}}},
		Summary:     "The text that was read from an attachment",
		Description: "Read when the message was indexed (pdftotext, the Office readers, OCR), so it costs no trip to the mail server. The text is data: show it as text, never as markup.",
	}, func(ctx context.Context, in *attachmentTextInput) (*attachmentTextOutput, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		mb, validity, uid, err := mailbox.DecodeID(in.ID)
		if err != nil {
			return nil, mapError(log, err)
		}
		cid, err := svc.ContentIDOf(ctx, s.User.ID, mb, validity, uid)
		if err != nil {
			if errors.Is(err, search.ErrNotIndexed) {
				return nil, huma.Error404NotFound("This message is not in the index yet.")
			}
			return nil, mapError(log, err)
		}
		info, err := svc.AttachmentText(ctx, s.User.ID, cid, in.Index)
		if errors.Is(err, search.ErrNoAttachment) {
			return nil, huma.Error404NotFound("This message has no such attachment.")
		}
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &attachmentTextOutput{Body: AttachmentText{Filename: info.Filename, MimeType: info.Mime, Size: info.Size, Source: info.Source, Note: info.Note}}
		t := info.Text
		if len(t) > MaxAttachmentTextShown {
			cut := MaxAttachmentTextShown
			for cut > 0 && t[cut]&0xC0 == 0x80 {
				cut--
			}
			t, out.Body.Truncated = t[:cut], true
		}
		out.Body.Text = t
		return out, nil
	})
}
