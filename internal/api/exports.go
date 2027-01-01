package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/syncer"
)

// ExportService is what the export endpoints need (docs/spec/09).
type ExportService interface {
	CreateWith(ctx context.Context, userID int64, sel search.Selection, format string, opts syncer.ExportOptions) (syncer.ExportInfo, error)
	Get(ctx context.Context, userID, id int64) (syncer.ExportInfo, error)
	List(ctx context.Context, userID int64, limit int) ([]syncer.ExportInfo, error)
	Delete(ctx context.Context, userID, id int64) error
	// Download streams a finished export to w and says how it is called and what it is.
	Download(ctx context.Context, userID, id int64) (io.ReadCloser, syncer.ExportInfo, error)
}

// ExportOptions is what a format lets the person choose.
type ExportOptions struct {
	Layout string `json:"layout,omitempty" enum:"flat,by-message" doc:"Attachments zip only. flat (the default): every file at the top of the zip. by-message: each file in a folder named after the first message that carried it."`
}

// Export is a selection written to a file by a job.
type Export struct {
	ID         int64         `json:"id"`
	Format     string        `json:"format" enum:"eml-zip,mbox,csv,json,xlsx,maildir-zip,attachments-zip,pdf"`
	Selection  BulkSelection `json:"selection"`
	Options    ExportOptions `json:"options"`
	State      string        `json:"state" enum:"queued,running,done,failed"`
	Total      int           `json:"total" doc:"Messages in the selection when the job started."`
	Done       int           `json:"done" doc:"Messages written so far."`
	Missing    int           `json:"missing" doc:"Messages that could not be fetched, because the mail server no longer has them. They are not in the file."`
	Filename   string        `json:"filename,omitempty" doc:"What the file is called when downloaded. Set once it is done."`
	Size       int64         `json:"size_bytes,omitempty"`
	Error      string        `json:"error,omitempty" doc:"Why it failed, when it did."`
	CreatedAt  time.Time     `json:"created_at"`
	FinishedAt *time.Time    `json:"finished_at,omitempty"`
	ExpiresAt  time.Time     `json:"expires_at" doc:"After this the file is gone."`
}

func exportOut(x syncer.ExportInfo) Export {
	return Export{
		ID: x.ID, Format: x.Format, Selection: BulkSelection{Query: x.Selection.Query, IDs: x.Selection.IDs, ExcludeIDs: x.Selection.ExcludeIDs},
		Options: ExportOptions{Layout: x.Options.Layout},
		State:   x.State, Total: x.Total, Done: x.Done, Missing: x.Missing, Filename: x.Filename, Size: x.Size, Error: x.Error,
		CreatedAt: x.CreatedAt, FinishedAt: x.FinishedAt, ExpiresAt: x.ExpiresAt,
	}
}

type exportCreateInput struct {
	Body struct {
		Selection BulkSelection `json:"selection"`
		Format    string        `json:"format" enum:"eml-zip,mbox,csv,json,xlsx,maildir-zip,attachments-zip,pdf" doc:"eml-zip: one .eml per message in a zip, byte for byte what the server holds. mbox: one mboxrd file. maildir-zip: the messages byte for byte in Maildir folders (cur, new, tmp) in a zip, with their flags in the file names. csv, xlsx and json: the metadata only. attachments-zip: the attachments of the messages, one file for each distinct content, with an _index.csv. pdf: the messages as text, with a cover page, contents, bookmarks and page numbers (at most 500 messages)."`
		Options   ExportOptions `json:"options,omitempty" doc:"What the format lets the person choose. Only the attachments zip has any: layout."`
	}
}

type exportIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

type exportListInput struct {
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"100"`
}

type exportOutput struct{ Body Export }

type exportListOutput struct {
	Body struct {
		Exports []Export `json:"exports" nullable:"false"`
	}
}

type exportDownloadOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	ContentLength      string `header:"Content-Length"`
	NoSniff            string `header:"X-Content-Type-Options"`
	CacheControl       string `header:"Cache-Control"`
	Body               func(ctx huma.Context)
}

func registerExports(api huma.API, svc ExportService, log *slog.Logger) {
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
		case errors.Is(err, syncer.ExportErrFormat()):
			return huma.Error400BadRequest("That is not a format an export can be written in.")
		case errors.Is(err, syncer.ErrExportOptions):
			return huma.Error400BadRequest("That option does not belong to this format.")
		case errors.Is(err, syncer.ErrExportFormatLimit):
			return huma.Error413RequestEntityTooLarge("A PDF holds at most 500 messages. Narrow the search, or use another format.")
		case errors.Is(err, search.ErrSelection):
			return huma.Error400BadRequest("Select messages with a search, or with a list of up to 10,000 ids, and not both.")
		case errors.Is(err, syncer.ErrExportEmpty):
			return huma.Error400BadRequest("The selection matches no messages.")
		case errors.Is(err, syncer.ErrExportTooLarge):
			return huma.Error413RequestEntityTooLarge("The selection holds more messages than one export may. Narrow the search.")
		case errors.Is(err, syncer.ErrExportNotFound):
			return huma.Error404NotFound("There is no such export.")
		case errors.Is(err, syncer.ErrExportNotReady):
			return huma.Error409Conflict("The export is not finished.")
		case errors.Is(err, syncer.ErrExportExpired):
			return huma.Error410Gone("The export has expired.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "create-export", Method: http.MethodPost, Path: "/exports", Tags: []string{"export"}, Security: session,
		Summary: "Write a selection of messages to a file",
		Description: "Queues a job. Poll GET /exports/{id} until it is done, then download it. A selection is a search, a tag, a lens or a list of messages: " +
			"there is no whole-mailbox export. The file is kept for a few days.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *exportCreateInput) (*exportOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		sel := search.Selection{Query: in.Body.Selection.Query, IDs: in.Body.Selection.IDs, ExcludeIDs: in.Body.Selection.ExcludeIDs}
		x, err := svc.CreateWith(ctx, uid, sel, in.Body.Format, syncer.ExportOptions{Layout: in.Body.Options.Layout})
		if err != nil {
			return nil, fail(err)
		}
		return &exportOutput{Body: exportOut(x)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-exports", Method: http.MethodGet, Path: "/exports", Tags: []string{"export"}, Security: session,
		Summary: "The most recent exports, newest first",
	}, func(ctx context.Context, in *exportListInput) (*exportListOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.List(ctx, uid, in.Limit)
		if err != nil {
			return nil, fail(err)
		}
		out := &exportListOutput{}
		out.Body.Exports = make([]Export, 0, len(list))
		for _, x := range list {
			out.Body.Exports = append(out.Body.Exports, exportOut(x))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-export", Method: http.MethodGet, Path: "/exports/{id}", Tags: []string{"export"}, Security: session,
		Summary: "One export, with how far it has got",
	}, func(ctx context.Context, in *exportIDInput) (*exportOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		x, err := svc.Get(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		return &exportOutput{Body: exportOut(x)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-export", Method: http.MethodDelete, Path: "/exports/{id}", Tags: []string{"export"}, Security: session,
		Summary: "Delete an export and its file", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *exportIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fail(svc.Delete(ctx, uid, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "download-export", Method: http.MethodGet, Path: "/exports/{id}/download", Tags: []string{"export"}, Security: session,
		Summary:     "Download a finished export",
		Description: "Always an attachment, never displayed by the browser, and never sniffed.",
		Responses:   map[string]*huma.Response{"200": {Description: "The file", Content: map[string]*huma.MediaType{"application/octet-stream": {}}}},
	}, func(ctx context.Context, in *exportIDInput) (*exportDownloadOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		f, x, err := svc.Download(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		return &exportDownloadOutput{
			ContentType: syncer.ExportContentType(x.Format), ContentDisposition: `attachment; filename="` + x.Filename + `"`,
			ContentLength: strconv.FormatInt(x.Size, 10), NoSniff: "nosniff", CacheControl: "private, no-store",
			Body: func(hc huma.Context) {
				defer f.Close()
				_, _ = io.Copy(hc.BodyWriter(), f)
			},
		}, nil
	})
}
