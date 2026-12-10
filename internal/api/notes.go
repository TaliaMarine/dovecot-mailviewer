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

// NoteService is what the note endpoints need (docs/spec/06 §1, 13).
type NoteService interface {
	ContentIDOf(ctx context.Context, userID int64, mailbox string, uidvalidity, uid uint32) (int64, error)
	GetNote(ctx context.Context, userID, contentID int64) (search.NoteInfo, error)
	SetNote(ctx context.Context, userID, contentID int64, text string) (search.NoteInfo, error)
	DeleteNote(ctx context.Context, userID, contentID int64) error
}

// Note is the person's private note on a message.
type Note struct {
	Text      string    `json:"text"`
	UpdatedAt time.Time `json:"updated_at"`
}

type noteOutput struct{ Body Note }

type noteIDInput struct {
	ID string `path:"id" doc:"The id of the message, as the search results and the folder list give it."`
}

type notePutInput struct {
	ID   string `path:"id"`
	Body struct {
		Text string `json:"text" minLength:"1" maxLength:"20000" doc:"The note. It stays in the app: nothing is written to the mail server."`
	}
}

func registerNotes(api huma.API, svc NoteService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	// contentOf finds the message in the index that an id names.
	contentOf := func(ctx context.Context, id string) (int64, int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		mb, validity, uid, err := mailbox.DecodeID(id)
		if err != nil {
			return 0, 0, mapError(log, err)
		}
		cid, err := svc.ContentIDOf(ctx, s.User.ID, mb, validity, uid)
		if err != nil {
			return 0, 0, noteErr(log, err)
		}
		return s.User.ID, cid, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "get-note", Method: http.MethodGet, Path: "/messages/{id}/note", Tags: []string{"tags"}, Security: session,
		Summary: "The note on a message", Description: "404 when the message has none, or is not in the index yet.",
	}, func(ctx context.Context, in *noteIDInput) (*noteOutput, error) {
		uid, cid, err := contentOf(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		n, err := svc.GetNote(ctx, uid, cid)
		if err != nil {
			return nil, noteErr(log, err)
		}
		return &noteOutput{Body: Note{Text: n.Text, UpdatedAt: n.UpdatedAt}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "put-note", Method: http.MethodPut, Path: "/messages/{id}/note", Tags: []string{"tags"}, Security: session,
		Summary: "Write the note on a message", Description: "Makes the note or replaces it. Notes are private to the person and never written to the mail server.",
	}, func(ctx context.Context, in *notePutInput) (*noteOutput, error) {
		uid, cid, err := contentOf(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		n, err := svc.SetNote(ctx, uid, cid, in.Body.Text)
		if err != nil {
			return nil, noteErr(log, err)
		}
		return &noteOutput{Body: Note{Text: n.Text, UpdatedAt: n.UpdatedAt}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-note", Method: http.MethodDelete, Path: "/messages/{id}/note", Tags: []string{"tags"}, Security: session,
		Summary: "Delete the note on a message", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *noteIDInput) (*struct{}, error) {
		uid, cid, err := contentOf(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		return nil, noteErr(log, svc.DeleteNote(ctx, uid, cid))
	})
}

func noteErr(log *slog.Logger, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, search.ErrNoteNotFound):
		return huma.Error404NotFound("This message has no note.")
	case errors.Is(err, search.ErrNotIndexed):
		return huma.Error404NotFound("This message is not in the index yet, so it cannot have a note.")
	case errors.Is(err, search.ErrNoteText):
		return huma.Error400BadRequest("Write something, up to 20,000 characters.")
	}
	return mapError(log, err)
}
