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

// ReadService is what the read-state endpoints need (docs/spec/03 §3, G-03a).
type ReadService interface {
	SetRead(ctx context.Context, userID int64, m search.MessageRef, read bool) error
	ReadIDs(ctx context.Context, userID int64, ids []string) ([]string, error)
}

type readIDInput struct {
	ID string `path:"id" doc:"A message id, as the search and the list give it."`
}

type readLookupInput struct {
	Body struct {
		IDs []string `json:"ids" maxItems:"200" doc:"Message ids to look up: a page of a folder list."`
	}
}

type readLookupOutput struct {
	Body struct {
		Read []string `json:"read" nullable:"false" doc:"Of those, the ids of the messages read in this app."`
	}
}

func registerRead(api huma.API, svc ReadService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	setRead := func(ctx context.Context, id string, read bool) error {
		uid, err := signedIn(ctx)
		if err != nil {
			return err
		}
		box, validity, u, err := mailbox.DecodeID(id)
		if err != nil {
			return mapError(log, err)
		}
		err = svc.SetRead(ctx, uid, search.MessageRef{Mailbox: box, Validity: validity, UID: u}, read)
		if errors.Is(err, search.ErrNotInIndex) {
			return huma.Error404NotFound("That message is not in the index.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "mark-read", Method: http.MethodPut, Path: "/messages/{id}/read", Tags: []string{"read"}, Security: session,
		Summary:       "Mark a message read, in this app",
		Description:   "The server's own \\Seen flag is never changed.",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *readIDInput) (*struct{}, error) {
		return nil, setRead(ctx, in.ID, true)
	})

	huma.Register(api, huma.Operation{
		OperationID: "mark-unread", Method: http.MethodDelete, Path: "/messages/{id}/read", Tags: []string{"read"}, Security: session,
		Summary:       "Mark a message unread, in this app",
		Description:   "The server's own \\Seen flag is never changed.",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *readIDInput) (*struct{}, error) {
		return nil, setRead(ctx, in.ID, false)
	})

	huma.Register(api, huma.Operation{
		OperationID: "read-state-lookup", Method: http.MethodPost, Path: "/read-state/lookup", Tags: []string{"read"}, Security: session,
		Summary:     "Which of these messages are read in this app",
		Description: "For a page of the folder list, whose rows come from the server. It only reads.",
	}, func(ctx context.Context, in *readLookupInput) (*readLookupOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		ids, err := svc.ReadIDs(ctx, uid, in.Body.IDs)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &readLookupOutput{}
		out.Body.Read = ids
		if out.Body.Read == nil {
			out.Body.Read = []string{} // an empty answer is a list, not null
		}
		return out, nil
	})
}
