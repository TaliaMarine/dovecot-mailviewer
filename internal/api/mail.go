package api

import (
	"context"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
)

// Address is a name and an address.
type Address struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

func addrs(in []mail.Address) []Address {
	out := make([]Address, len(in))
	for i, a := range in {
		out[i] = Address{Name: a.Name, Address: a.Addr}
	}
	return out
}

// Connection is the state of the user's mailbox connection. It never carries the password.
type Connection struct {
	Connected    bool       `json:"connected"`
	Login        string     `json:"login,omitempty" doc:"The Dovecot login."`
	VerifiedAt   *time.Time `json:"verified_at,omitempty"`
	FailingSince *time.Time `json:"failing_since,omitempty" doc:"Set when the server refused the stored password. Nothing retries until the user enters it again."`
}

// MailboxInfo is a folder.
type MailboxInfo struct {
	Name       string `json:"name" doc:"The folder name as the server has it. Use it as the mailbox parameter."`
	Delimiter  string `json:"delimiter,omitempty"`
	SpecialUse string `json:"special_use,omitempty" enum:"archive,sent,trash,junk,drafts,flagged,all"`
	Selectable bool   `json:"selectable"`
	Messages   uint32 `json:"messages"`
	Unseen     uint32 `json:"unseen" doc:"Unseen on the server. This app's own read state is separate."`
}

// MessageRow is one line of the message list.
type MessageRow struct {
	ID             string    `json:"id" example:"msg_MTc2NjUxMjQ0NzoxMjM6SU5CT1g"`
	Subject        string    `json:"subject"`
	From           []Address `json:"from" nullable:"false"`
	Date           time.Time `json:"date" doc:"The Date header."`
	Arrived        time.Time `json:"arrived" doc:"INTERNALDATE: when the server received it."`
	Seen           bool      `json:"seen" doc:"The server's \\Seen flag, which this app never changes."`
	Flagged        bool      `json:"flagged"`
	Answered       bool      `json:"answered"`
	HasAttachments bool      `json:"has_attachments"`
	Size           int64     `json:"size"`
}

// MessageList is a page of a mailbox.
type MessageList struct {
	Items      []MessageRow `json:"items" nullable:"false"`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Pass it back to get the next page. Absent on the last page."`
	Total      int          `json:"total"`
}

// AttachmentInfo describes an attachment.
type AttachmentInfo struct {
	Index       int    `json:"index" doc:"Use it in the download path."`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Inline      bool   `json:"inline"`
}

// MessageDetail is a message ready for the reader.
type MessageDetail struct {
	ID                  string           `json:"id"`
	Mailbox             string           `json:"mailbox"`
	Subject             string           `json:"subject"`
	From                []Address        `json:"from" nullable:"false"`
	To                  []Address        `json:"to" nullable:"false"`
	Cc                  []Address        `json:"cc" nullable:"false"`
	ReplyTo             []Address        `json:"reply_to" nullable:"false"`
	Date                time.Time        `json:"date"`
	Text                string           `json:"text" doc:"The plain-text part. Show it as text, never as HTML."`
	HTML                string           `json:"html,omitempty" doc:"Sanitised HTML: no scripts, no remote loading. Put it only in the sandboxed frame."`
	RemoteImagesBlocked int              `json:"remote_images_blocked" doc:"Remote images that were not loaded."`
	RemoteImagesProxied int              `json:"remote_images_proxied" doc:"Remote images that load through Franking's image proxy because they were allowed."`
	Sender              string           `json:"sender,omitempty" doc:"The address whose images the user can choose to trust."`
	SenderImagesAllowed bool             `json:"sender_images_allowed" doc:"The user trusts this sender: remote images load automatically."`
	Attachments         []AttachmentInfo `json:"attachments" nullable:"false"`
	Size                int              `json:"size"`
}

type connectInput struct {
	// Optional in the schema on purpose: validation errors repeat the offending value, and this body holds a
	// password. The handler validates by hand and never echoes anything back.
	Body struct {
		Login    string `json:"login,omitempty" doc:"The Dovecot login, usually the mail address."`
		Password string `json:"password,omitempty" doc:"The IMAP password. Verified over TLS, then stored encrypted."`
	}
}

type connectionOutput struct{ Body Connection }

type mailboxesOutput struct {
	Body struct {
		Items []MailboxInfo `json:"items" nullable:"false"`
	}
}

type listInput struct {
	Mailbox string `query:"mailbox" required:"true" minLength:"1" maxLength:"500" doc:"The folder name from /mailboxes."`
	Cursor  string `query:"cursor" maxLength:"200"`
	Limit   int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOutput struct{ Body MessageList }

type idInput struct {
	ID string `path:"id" maxLength:"700"`
}

type messageInput struct {
	ID           string `path:"id" maxLength:"700"`
	RemoteImages bool   `query:"remote_images" doc:"Load this message's remote images through the image proxy, this once."`
}

type senderInput struct {
	Address string `path:"address" maxLength:"254" doc:"A sender's address, e.g. news@example.com."`
}

type sendersOutput struct {
	Body struct {
		Items []string `json:"items" nullable:"false"`
	}
}

type proxyInput struct {
	Token string `query:"t" required:"true" maxLength:"4096" doc:"A link made by the server for a message's image. It expires and is only valid for the user it was made for."`
}

type messageOutput struct{ Body MessageDetail }

type attachmentInput struct {
	ID    string `path:"id" maxLength:"700"`
	Index int    `path:"index" minimum:"0" maximum:"1000"`
}

func registerMail(api huma.API, svc *mailbox.Service, log *slog.Logger) {
	registerImages(api, svc, log)
	session := []map[string][]string{{"session": {}}}
	userID := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "get-connection", Method: http.MethodGet, Path: "/connection", Tags: []string{"mailbox"}, Security: session,
		Summary: "Is a mailbox connected, and does it still work?",
	}, func(ctx context.Context, _ *struct{}) (*connectionOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		c, err := svc.Status(ctx, uid)
		if err != nil {
			return nil, mapError(log, err)
		}
		return &connectionOutput{Body: Connection{Connected: c.Connected, Login: c.Login, VerifiedAt: c.VerifiedAt, FailingSince: c.FailingSince}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "connect-mailbox", Method: http.MethodPost, Path: "/connection", Tags: []string{"mailbox"}, Security: session,
		Summary:     "Connect (or reconnect) the Dovecot mailbox",
		Description: "Checks the login and password against Dovecot over TLS. Only if that works is the password stored, encrypted. The same call changes the password of a connected mailbox. A refusal carries the server's own message (422).",
		Errors:      []int{http.StatusUnprocessableEntity, http.StatusConflict, http.StatusTooManyRequests, http.StatusBadGateway},
	}, func(ctx context.Context, in *connectInput) (*connectionOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		c, err := svc.Connect(ctx, uid, in.Body.Login, in.Body.Password)
		if err != nil {
			return nil, mapError(log, err)
		}
		return &connectionOutput{Body: Connection{Connected: true, Login: c.Login, VerifiedAt: c.VerifiedAt}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "disconnect-mailbox", Method: http.MethodDelete, Path: "/connection", Tags: []string{"mailbox"}, Security: session,
		Summary: "Forget the stored password and login", Description: "The mailbox on the server is not touched.", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		return nil, mapError(log, svc.Disconnect(ctx, uid))
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-mailboxes", Method: http.MethodGet, Path: "/mailboxes", Tags: []string{"mailbox"}, Security: session,
		Summary: "The folders, with counts", Errors: []int{http.StatusConflict, http.StatusBadGateway},
	}, func(ctx context.Context, _ *struct{}) (*mailboxesOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.Mailboxes(ctx, uid)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &mailboxesOutput{}
		out.Body.Items = make([]MailboxInfo, 0, len(list))
		for _, m := range list {
			out.Body.Items = append(out.Body.Items, MailboxInfo{Name: m.Name, Delimiter: m.Delimiter, SpecialUse: m.SpecialUse, Selectable: m.Selectable, Messages: m.Messages, Unseen: m.Unseen})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-messages", Method: http.MethodGet, Path: "/messages", Tags: []string{"mailbox"}, Security: session,
		Summary:     "A page of a folder, newest first",
		Description: "Read live from the mail server. Opening a folder never changes it.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict, http.StatusBadGateway},
	}, func(ctx context.Context, in *listInput) (*listOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		page, err := svc.List(ctx, uid, in.Mailbox, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &listOutput{Body: MessageList{Items: make([]MessageRow, 0, len(page.Items)), NextCursor: page.NextCursor, Total: page.Total}}
		for _, r := range page.Items {
			out.Body.Items = append(out.Body.Items, MessageRow{
				ID: r.ID, Subject: r.Subject, From: addrs(r.From), Date: r.Date, Arrived: r.Arrived, Seen: r.Seen,
				Flagged: r.Flagged, Answered: r.Answered, HasAttachments: r.HasAttachments, Size: r.Size,
			})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-message", Method: http.MethodGet, Path: "/messages/{id}", Tags: []string{"mailbox"}, Security: session,
		Summary:     "One message, ready to read",
		Description: "Fetched with BODY.PEEK: reading a message here does not mark it read on the server.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusBadGateway},
	}, func(ctx context.Context, in *messageInput) (*messageOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		v, err := svc.Message(ctx, uid, in.ID, mailbox.MessageOptions{LoadImages: in.RemoteImages})
		if err != nil {
			return nil, mapError(log, err)
		}
		d := MessageDetail{
			ID: v.ID, Mailbox: v.Mailbox, Subject: v.Subject, From: addrs(v.From), To: addrs(v.To), Cc: addrs(v.Cc), ReplyTo: addrs(v.ReplyTo),
			Date: v.Date, Text: v.Text, HTML: v.HTML, RemoteImagesBlocked: v.RemoteImagesBlocked, RemoteImagesProxied: v.RemoteImagesProxied,
			Sender: v.Sender, SenderImagesAllowed: v.SenderImagesAllowed, Size: v.Size,
			Attachments: make([]AttachmentInfo, 0, len(v.Attachments)),
		}
		for _, a := range v.Attachments {
			d.Attachments = append(d.Attachments, AttachmentInfo{Index: a.Index, Filename: a.Filename, ContentType: a.ContentType, Size: a.Size, Inline: a.Inline})
		}
		return &messageOutput{Body: d}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-message-raw", Method: http.MethodGet, Path: "/messages/{id}/raw", Tags: []string{"mailbox"}, Security: session,
		Summary:   "The message source, as an .eml download",
		Responses: map[string]*huma.Response{"200": {Description: "RFC 5322 message", Content: map[string]*huma.MediaType{"message/rfc822": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}},
		Errors:    []int{http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusBadGateway},
	}, func(ctx context.Context, in *idInput) (*huma.StreamResponse, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		raw, err := svc.Raw(ctx, uid, in.ID)
		if err != nil {
			return nil, mapError(log, err)
		}
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			hc.SetHeader("Content-Type", "message/rfc822")
			hc.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "message.eml"}))
			hardenDownload(hc)
			_, _ = hc.BodyWriter().Write(raw)
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-attachment", Method: http.MethodGet, Path: "/messages/{id}/attachments/{index}", Tags: []string{"mailbox"}, Security: session,
		Summary:     "Download one attachment",
		Description: "Always sent as a download, never rendered, with a content type that cannot run in the browser.",
		Responses:   map[string]*huma.Response{"200": {Description: "The attachment", Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}},
		Errors:      []int{http.StatusNotFound, http.StatusConflict, http.StatusBadGateway},
	}, func(ctx context.Context, in *attachmentInput) (*huma.StreamResponse, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		a, data, err := svc.Attachment(ctx, uid, in.ID, in.Index)
		if err != nil {
			return nil, mapError(log, err)
		}
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			hc.SetHeader("Content-Type", downloadType(a.ContentType))
			hc.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename}))
			hardenDownload(hc)
			_, _ = hc.BodyWriter().Write(data)
		}}, nil
	})
}

// imageService is what the image endpoints need of the mailbox service (a narrow seam so the handlers can be tested).
type imageService interface {
	ImageSenders(ctx context.Context, userID int64) ([]string, error)
	AllowImageSender(ctx context.Context, userID int64, address string) error
	ForgetImageSender(ctx context.Context, userID int64, address string) error
	FetchImage(ctx context.Context, userID int64, token string) (imgproxy.Image, error)
}

func registerImages(api huma.API, svc imageService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	userID := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-image-senders", Method: http.MethodGet, Path: "/image-senders", Tags: []string{"images"}, Security: session,
		Summary: "Senders whose remote images load automatically",
	}, func(ctx context.Context, _ *struct{}) (*sendersOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ImageSenders(ctx, uid)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &sendersOutput{}
		out.Body.Items = append([]string{}, list...) // an empty list is [], never null
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "allow-image-sender", Method: http.MethodPut, Path: "/image-senders/{address}", Tags: []string{"images"}, Security: session,
		Summary: "Load remote images automatically for mail from this sender", DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusBadRequest, http.StatusConflict},
	}, func(ctx context.Context, in *senderInput) (*struct{}, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		return nil, mapError(log, svc.AllowImageSender(ctx, uid, in.Address))
	})

	huma.Register(api, huma.Operation{
		OperationID: "forget-image-sender", Method: http.MethodDelete, Path: "/image-senders/{address}", Tags: []string{"images"}, Security: session,
		Summary: "Stop loading remote images automatically for this sender", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *senderInput) (*struct{}, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		return nil, mapError(log, svc.ForgetImageSender(ctx, uid, in.Address))
	})

	huma.Register(api, huma.Operation{
		OperationID: "proxy-image", Method: http.MethodGet, Path: "/proxy/image", Tags: []string{"images"}, Security: session,
		Summary:     "A remote image of a message, fetched on the reader's behalf",
		Description: "Only for links the server put in a message the user allowed images for. The image's server sees this server, never the reader. Only PNG, JPEG, GIF and WebP are returned, judged by their bytes.",
		Responses:   map[string]*huma.Response{"200": {Description: "The image", Content: map[string]*huma.MediaType{"image/*": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}},
		Errors:      []int{http.StatusBadRequest, http.StatusForbidden, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusBadGateway},
	}, func(ctx context.Context, in *proxyInput) (*huma.StreamResponse, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		img, err := svc.FetchImage(ctx, uid, in.Token)
		if err != nil {
			return nil, mapError(log, err)
		}
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			hc.SetHeader("Content-Type", img.Type)
			hc.SetHeader("X-Content-Type-Options", "nosniff")
			hc.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'")
			hc.SetHeader("Cross-Origin-Resource-Policy", "same-origin")
			hc.SetHeader("Cache-Control", "private, max-age=600") // the same image in the same message is not fetched twice
			hc.SetHeader("Referrer-Policy", "no-referrer")
			_, _ = hc.BodyWriter().Write(img.Data)
		}}, nil
	})
}

// hardenDownload makes a downloaded file inert if the browser ever tried to show it.
func hardenDownload(hc huma.Context) {
	hc.SetHeader("X-Content-Type-Options", "nosniff")
	hc.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'")
	hc.SetHeader("Cache-Control", "private, no-store")
}

// downloadType keeps the declared type of harmless files and turns anything a browser could execute or render as
// a document (HTML, SVG, XML, scripts) into an opaque download.
func downloadType(declared string) string {
	t := strings.ToLower(strings.TrimSpace(strings.SplitN(declared, ";", 2)[0]))
	switch {
	case t == "", strings.Contains(t, "html"), strings.Contains(t, "xml"), strings.Contains(t, "svg"), strings.Contains(t, "javascript"),
		strings.Contains(t, "ecmascript"), t == "text/css", strings.HasPrefix(t, "multipart/"), strings.Contains(t, "x-shockwave"):
		return "application/octet-stream"
	}
	if _, _, err := mime.ParseMediaType(t); err != nil {
		return "application/octet-stream"
	}
	return t
}
