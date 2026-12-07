package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// LensService is what the lens endpoints need (docs/spec/05 §6).
type LensService interface {
	ListLenses(ctx context.Context, userID int64) ([]search.LensInfo, error)
	CreateLens(ctx context.Context, userID int64, name, text string) (search.LensInfo, error)
	UpdateLens(ctx context.Context, userID, id int64, name, text *string) (search.LensInfo, error)
	DeleteLens(ctx context.Context, userID, id int64) error
	ViewLens(ctx context.Context, userID, id int64) (search.LensInfo, error)
}

// Lens is a saved query with what it matches now.
type Lens struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Query        string     `json:"query" doc:"The lens, in the search language. Opening the lens runs it."`
	Count        int        `json:"count" doc:"Messages the lens shows now. Ignored mail is never counted."`
	New          int        `json:"new" doc:"Of those, the ones that arrived since the lens was last looked at."`
	Weeks        []int      `json:"weeks" nullable:"false" doc:"Arrivals per week over the last 12 weeks, the oldest week first."`
	CreatedAt    time.Time  `json:"created_at"`
	LastViewedAt *time.Time `json:"last_viewed_at,omitempty"`
	Problem      string     `json:"problem,omitempty" doc:"Why the lens cannot be counted, when it cannot: it refers to a lens that is gone, say."`
}

// LensTemplate is a lens to start from.
type LensTemplate struct {
	Name  string `json:"name"`
	Query string `json:"query"`
}

func lensOut(l search.LensInfo) Lens {
	return Lens{
		ID: l.ID, Name: l.Name, Query: l.Query, Count: l.Count, New: l.New, Weeks: l.Weeks[:], CreatedAt: l.CreatedAt,
		LastViewedAt: l.LastViewedAt, Problem: l.Problem,
	}
}

type lensesOutput struct {
	Body struct {
		Lenses []Lens `json:"lenses" nullable:"false"`
	}
}

type lensOutput struct {
	Body Lens
}

type lensCreateInput struct {
	Body struct {
		Name  string `json:"name" minLength:"1" maxLength:"100" doc:"What the lens is called. Other lenses refer to it by this name, without regard to case."`
		Query string `json:"query" minLength:"1" maxLength:"500" doc:"What the lens shows, in the search language."`
	}
}

type lensPatchInput struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Name  *string `json:"name,omitempty" minLength:"1" maxLength:"100"`
		Query *string `json:"query,omitempty" minLength:"1" maxLength:"500"`
	}
}

type lensIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

type templatesOutput struct {
	Body struct {
		Templates []LensTemplate `json:"templates" nullable:"false"`
	}
}

func registerLenses(api huma.API, svc LensService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	lensErr := func(err error) error {
		if qerr := queryError(err); qerr != nil {
			return qerr
		}
		switch {
		case errors.Is(err, search.ErrLensExists):
			return huma.Error409Conflict("A lens with that name exists already.")
		case errors.Is(err, search.ErrLensName):
			return huma.Error400BadRequest("Give the lens a name of up to 100 characters.")
		case errors.Is(err, search.ErrEmptyQuery):
			return huma.Error400BadRequest("Write what the lens should show.")
		case errors.Is(err, pgx.ErrNoRows):
			return huma.Error404NotFound("There is no such lens.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-lenses", Method: http.MethodGet, Path: "/lenses", Tags: []string{"lenses"}, Security: session,
		Summary:     "The lenses, each with what it shows now",
		Description: "Counts are worked out when asked for, through the same planner as a search, so they never include ignored mail.",
	}, func(ctx context.Context, _ *struct{}) (*lensesOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListLenses(ctx, uid)
		if err != nil {
			return nil, lensErr(err)
		}
		out := &lensesOutput{}
		out.Body.Lenses = make([]Lens, 0, len(list))
		for _, l := range list {
			out.Body.Lenses = append(out.Body.Lenses, lensOut(l))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-lens-templates", Method: http.MethodGet, Path: "/lenses/templates", Tags: []string{"lenses"}, Security: session,
		Summary: "Lenses to start from",
	}, func(ctx context.Context, _ *struct{}) (*templatesOutput, error) {
		if _, err := signedIn(ctx); err != nil {
			return nil, err
		}
		out := &templatesOutput{}
		for _, t := range search.Templates() {
			out.Body.Templates = append(out.Body.Templates, LensTemplate{Name: t.Name, Query: t.Query})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-lens", Method: http.MethodPost, Path: "/lenses", Tags: []string{"lenses"}, Security: session,
		Summary:       "Save a query as a lens",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *lensCreateInput) (*lensOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		l, err := svc.CreateLens(ctx, uid, in.Body.Name, in.Body.Query)
		if err != nil {
			return nil, lensErr(err)
		}
		return &lensOutput{Body: lensOut(l)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-lens", Method: http.MethodPatch, Path: "/lenses/{id}", Tags: []string{"lenses"}, Security: session,
		Summary:     "Rename a lens or change its query",
		Description: "A lens that refers to this one by its old name shows a problem until it is changed.",
	}, func(ctx context.Context, in *lensPatchInput) (*lensOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		l, err := svc.UpdateLens(ctx, uid, in.ID, in.Body.Name, in.Body.Query)
		if err != nil {
			return nil, lensErr(err)
		}
		return &lensOutput{Body: lensOut(l)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-lens", Method: http.MethodDelete, Path: "/lenses/{id}", Tags: []string{"lenses"}, Security: session,
		Summary:       "Delete a lens",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *lensIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		return nil, lensErr(svc.DeleteLens(ctx, uid, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "view-lens", Method: http.MethodPost, Path: "/lenses/{id}/viewed", Tags: []string{"lenses"}, Security: session,
		Summary:     "Note that the lens has been looked at",
		Description: "What is new in the lens is counted from now on. Returns the lens as it is after that.",
	}, func(ctx context.Context, in *lensIDInput) (*lensOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		l, err := svc.ViewLens(ctx, uid, in.ID)
		if err != nil {
			return nil, lensErr(err)
		}
		return &lensOutput{Body: lensOut(l)}, nil
	})
}
