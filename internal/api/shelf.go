package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// ShelfService is what the attachment shelf endpoints need (docs/spec/06 §7).
type ShelfService interface {
	Shelf(ctx context.Context, userID int64, p search.ShelfParams) (search.ShelfPage, error)
	ShelfMessages(ctx context.Context, userID int64, sha string, limit int, cursor string) ([]search.ShelfMessage, string, error)
}

// ShelfMessage is a message that carried a file.
type ShelfMessage struct {
	ID         int64        `json:"id" doc:"The message in the index."`
	MessageID  string       `json:"message_id,omitempty" doc:"The id that GET /messages/{id} takes, to open the message. Absent when no copy is left on the server."`
	Index      int          `json:"attachment_index" doc:"The attachment's number in the message: GET /messages/{message_id}/attachments/{attachment_index} downloads it."`
	Filename   string       `json:"filename" doc:"What this message called the file."`
	Subject    string       `json:"subject"`
	From       SearchPerson `json:"from"`
	ReceivedAt time.Time    `json:"received_at"`
	Mailbox    string       `json:"mailbox,omitempty"`
	ThreadID   int64        `json:"thread_id,omitempty" doc:"Search for thread:<id> to list the conversation."`
}

// ShelfItem is one file, however many times it was sent.
type ShelfItem struct {
	SHA256   string       `json:"sha256" doc:"The SHA-256 of the file's bytes, in hex. It names the file."`
	Filename string       `json:"filename" doc:"The name on the newest copy."`
	Names    []string     `json:"other_names" nullable:"false" doc:"Up to five other names the same file was sent under."`
	Mime     string       `json:"mime"`
	Kind     string       `json:"kind" enum:"image,pdf,document,spreadsheet,presentation,archive,media,other"`
	Ext      string       `json:"ext,omitempty" doc:"The extension, lower case, without the dot."`
	Size     int64        `json:"size_bytes"`
	Copies   int          `json:"copies" doc:"Messages that carried it."`
	Threads  int          `json:"threads" doc:"Conversations those messages are in."`
	FirstAt  time.Time    `json:"first_at"`
	LastAt   time.Time    `json:"last_at"`
	Latest   ShelfMessage `json:"latest" doc:"The newest message that carried it: jump to it, or download the file from it."`
	Previews bool         `json:"previewable" doc:"A picture that is safe to show in an <img>: PNG, JPEG, GIF or WebP. SVG is never shown, and PDFs are opened, not drawn."`
}

// ShelfFacet is a value of a facet and how many files have it.
type ShelfFacet struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type shelfInput struct {
	Query  string `query:"q" maxLength:"500" doc:"Which messages, in the search language. ext:pdf, mime:image/*, att:>3, has:pdf and filename: also choose which files are listed. Empty is all shown mail."`
	Kind   string `query:"kind" enum:"image,pdf,document,spreadsheet,presentation,archive,media,other"`
	Ext    string `query:"ext" maxLength:"10"`
	Size   string `query:"size" enum:"tiny,small,medium,large" doc:"tiny is under 100 KB, small under 1 MB, medium under 10 MB, large more."`
	Sender string `query:"sender" maxLength:"254"`
	Year   int    `query:"year" minimum:"1970" maximum:"2200"`
	Name   string `query:"name" maxLength:"100" doc:"Part of the file name."`
	Sort   string `query:"sort" default:"recent" enum:"recent,size,copies"`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor string `query:"cursor" maxLength:"200"`
}

type shelfOutput struct {
	Body struct {
		Items      []ShelfItem `json:"items" nullable:"false"`
		Total      int         `json:"total" doc:"Files (each counted once) that match, in all pages."`
		Pending    int         `json:"pending" doc:"Messages whose attachments are not read yet: their files are not on the shelf until they are."`
		NextCursor string      `json:"next_cursor,omitempty"`
		Facets     struct {
			Kinds   []ShelfFacet `json:"kinds" nullable:"false"`
			Exts    []ShelfFacet `json:"exts" nullable:"false"`
			Sizes   []ShelfFacet `json:"sizes" nullable:"false"`
			Senders []ShelfFacet `json:"senders" nullable:"false"`
			Years   []ShelfFacet `json:"years" nullable:"false"`
		} `json:"facets" doc:"Each facet counts files as if its own filter were off."`
	}
}

type shelfMessagesInput struct {
	SHA    string `path:"sha" minLength:"64" maxLength:"64" pattern:"^[0-9a-fA-F]{64}$"`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor string `query:"cursor" maxLength:"100"`
}

type shelfMessagesOutput struct {
	Body struct {
		Messages   []ShelfMessage `json:"messages" nullable:"false"`
		NextCursor string         `json:"next_cursor,omitempty"`
	}
}

func shelfMessageOut(m search.ShelfMessage) ShelfMessage {
	out := ShelfMessage{ID: m.ID, Index: m.Index, Filename: m.Filename, Subject: m.Subject, From: SearchPerson{Name: m.FromName, Address: m.FromAddr},
		ReceivedAt: m.ReceivedAt, Mailbox: m.Mailbox, ThreadID: m.ThreadID}
	if m.Mailbox != "" {
		out.MessageID = mailbox.EncodeID(m.Mailbox, m.UIDValidity, m.UID)
	}
	return out
}

// previewable reports whether a file is a picture that the page may draw in an <img>. The download endpoint turns anything that a browser
// could run (SVG, HTML) into an opaque download, so an SVG is never shown, and only these four types are drawn.
func previewable(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

func registerShelf(api huma.API, svc ShelfService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	fail := func(err error) error {
		if qerr := queryError(err); qerr != nil {
			return qerr
		}
		switch {
		case errors.Is(err, search.ErrShelfCursor):
			return huma.Error400BadRequest("That page cursor is not one the shelf gave. Start again from the first page.")
		case errors.Is(err, search.ErrShelfFilter):
			return huma.Error400BadRequest("That is not a filter the shelf has.")
		case errors.Is(err, search.ErrShelfSHA):
			return huma.Error400BadRequest("A file is named by its SHA-256, 64 hexadecimal characters.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-attachments", Method: http.MethodGet, Path: "/attachments", Tags: []string{"attachments"}, Security: session,
		Summary: "The attachment shelf: files of the selected messages, deduplicated by their hash",
		Description: "Selects messages with the search language, through the same planner as a search (ignored mail never shows), and lists their attachments. " +
			"The same file sent several times is one item with how many messages and conversations carried it. To download a file, use the latest message's " +
			"GET /messages/{message_id}/attachments/{attachment_index}.",
	}, func(ctx context.Context, in *shelfInput) (*shelfOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		page, err := svc.Shelf(ctx, uid, search.ShelfParams{
			Query: in.Query, Sort: in.Sort, Limit: in.Limit, Cursor: in.Cursor,
			Filter: search.ShelfFilter{Kind: in.Kind, Ext: in.Ext, Size: in.Size, Sender: in.Sender, Year: in.Year, Name: in.Name},
		})
		if err != nil {
			return nil, fail(err)
		}
		out := &shelfOutput{}
		out.Body.Total, out.Body.Pending, out.Body.NextCursor = page.Total, page.Pending, page.Next
		out.Body.Items = make([]ShelfItem, 0, len(page.Items))
		for _, it := range page.Items {
			names := it.Names
			if names == nil {
				names = []string{}
			}
			out.Body.Items = append(out.Body.Items, ShelfItem{SHA256: it.SHA256, Filename: it.Filename, Names: names, Mime: it.Mime, Kind: it.Kind, Ext: it.Ext,
				Size: it.Size, Copies: it.Copies, Threads: it.Threads, FirstAt: it.FirstAt, LastAt: it.LastAt, Latest: shelfMessageOut(it.Latest), Previews: previewable(it.Mime)})
		}
		facet := func(in []search.FacetValue) []ShelfFacet {
			out := make([]ShelfFacet, 0, len(in))
			for _, v := range in {
				out = append(out, ShelfFacet{Key: v.Key, Count: v.Count})
			}
			return out
		}
		out.Body.Facets.Kinds, out.Body.Facets.Exts, out.Body.Facets.Sizes = facet(page.Facets.Kinds), facet(page.Facets.Exts), facet(page.Facets.Sizes)
		out.Body.Facets.Senders, out.Body.Facets.Years = facet(page.Facets.Senders), facet(page.Facets.Years)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-attachment-messages", Method: http.MethodGet, Path: "/attachments/{sha}/messages", Tags: []string{"attachments"}, Security: session,
		Summary:     "Every message that carried a file",
		Description: "Newest first. Ignored mail is left out, as everywhere.",
	}, func(ctx context.Context, in *shelfMessagesInput) (*shelfMessagesOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		msgs, next, err := svc.ShelfMessages(ctx, uid, in.SHA, in.Limit, in.Cursor)
		if err != nil {
			return nil, fail(err)
		}
		out := &shelfMessagesOutput{}
		out.Body.NextCursor = next
		out.Body.Messages = make([]ShelfMessage, 0, len(msgs))
		for _, m := range msgs {
			out.Body.Messages = append(out.Body.Messages, shelfMessageOut(m))
		}
		return out, nil
	})
}
