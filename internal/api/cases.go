package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// CaseService is what the case endpoints need (docs/spec/06 §4, 13).
type CaseService interface {
	ListCases(ctx context.Context, userID int64) ([]search.CaseInfo, error)
	GetCase(ctx context.Context, userID, id int64) (search.CaseInfo, error)
	CreateCase(ctx context.Context, userID int64, name, description string) (search.CaseInfo, error)
	UpdateCase(ctx context.Context, userID, id int64, name, description, status *string) (search.CaseInfo, error)
	DeleteCase(ctx context.Context, userID, id int64) error
	CaseTimeline(ctx context.Context, userID, id int64, gapDays int) (search.CaseTimeline, error)
	SetCaseItemNote(ctx context.Context, userID, caseID, contentID int64, note string) error
}

// Case is one of the person's cases.
type Case struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name" doc:"Up to 80 characters. Search with case:name."`
	Description string     `json:"description"`
	Status      string     `json:"status" enum:"open,closed"`
	Count       int        `json:"count" doc:"Messages in the case, those that have left the server included."`
	FirstAt     *time.Time `json:"first_at,omitempty" doc:"When the oldest message of the case arrived."`
	LastAt      *time.Time `json:"last_at,omitempty" doc:"When the newest message of the case arrived."`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func caseOut(k search.CaseInfo) Case {
	return Case{ID: k.ID, Name: k.Name, Description: k.Description, Status: k.Status, Count: k.Count, FirstAt: k.FirstAt, LastAt: k.LastAt, CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt}
}

// CaseItem is one message of a case.
type CaseItem struct {
	ID             int64        `json:"id" doc:"The id of the search results: open the message with it, or select it in a bulk action."`
	Subject        string       `json:"subject"`
	From           SearchPerson `json:"from"`
	ReceivedAt     time.Time    `json:"received_at"`
	HasAttachments bool         `json:"has_attachments,omitempty"`
	Mailbox        string       `json:"mailbox,omitempty" doc:"The folder the message is in now. Empty for a message that has left the server."`
	Removed        bool         `json:"removed,omitempty" doc:"The message is gone from the server. What is shown is what the index remembers of it."`
	Note           string       `json:"note,omitempty"`
	Source         string       `json:"source" enum:"user,rule,ai,mcp" doc:"Who put it in the case."`
	AddedAt        time.Time    `json:"added_at"`
}

// CaseGap is a stretch of time with no message in the case.
type CaseGap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	Days int       `json:"days"`
}

// CaseTimeline is a case laid out in time.
type CaseTimeline struct {
	Case      Case       `json:"case"`
	Items     []CaseItem `json:"items" nullable:"false" doc:"Oldest first."`
	Gaps      []CaseGap  `json:"gaps" nullable:"false" doc:"Silences of at least gap_days days between two messages."`
	Hidden    int        `json:"hidden" doc:"Messages of the case that are not shown because they are ignored."`
	Truncated bool       `json:"truncated,omitempty" doc:"The case holds more messages than are shown."`
}

type casesOutput struct {
	Body struct {
		Cases []Case `json:"cases" nullable:"false"`
	}
}

type caseOutput struct{ Body Case }

type caseCreateInput struct {
	Body struct {
		Name        string `json:"name" minLength:"1" maxLength:"80"`
		Description string `json:"description,omitempty" maxLength:"5000"`
	}
}

type caseIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

type casePatchInput struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Name        *string `json:"name,omitempty" minLength:"1" maxLength:"80"`
		Description *string `json:"description,omitempty" maxLength:"5000"`
		Status      *string `json:"status,omitempty" enum:"open,closed"`
	}
}

type caseTimelineInput struct {
	ID      int64 `path:"id" minimum:"1"`
	GapDays int   `query:"gap_days" default:"14" minimum:"1" maximum:"3650" doc:"How long a silence must be to be listed as a gap."`
}

type caseTimelineOutput struct{ Body CaseTimeline }

type caseItemNoteInput struct {
	ID        int64 `path:"id" minimum:"1"`
	MessageID int64 `path:"message" minimum:"1" doc:"The id of the message in the search results."`
	Body      struct {
		Note string `json:"note" maxLength:"5000" doc:"The note on this message in this case. Empty takes it away."`
	}
}

func caseErr(log *slog.Logger, err error) error {
	switch {
	case errors.Is(err, search.ErrCaseName):
		return huma.Error400BadRequest("Give the case a name of 1 to 80 characters, without control characters.")
	case errors.Is(err, search.ErrCaseText):
		return huma.Error400BadRequest("That text is too long: at most 5,000 characters.")
	case errors.Is(err, search.ErrCaseStatus):
		return huma.Error400BadRequest("A case is open or closed.")
	case errors.Is(err, search.ErrCaseExists):
		return huma.Error409Conflict("A case with that name exists already.")
	case errors.Is(err, search.ErrCaseNotFound):
		return huma.Error404NotFound("There is no such case.")
	case errors.Is(err, search.ErrCaseItem):
		return huma.Error404NotFound("That message is not in the case.")
	}
	return mapError(log, err)
}

func registerCases(api huma.API, svc CaseService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-cases", Method: http.MethodGet, Path: "/cases", Tags: []string{"cases"}, Security: session,
		Summary: "The person's cases, open ones first",
	}, func(ctx context.Context, _ *struct{}) (*casesOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListCases(ctx, uid)
		if err != nil {
			return nil, caseErr(log, err)
		}
		out := &casesOutput{}
		out.Body.Cases = make([]Case, 0, len(list))
		for _, k := range list {
			out.Body.Cases = append(out.Body.Cases, caseOut(k))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-case", Method: http.MethodPost, Path: "/cases", Tags: []string{"cases"}, Security: session,
		Summary: "Make a case", Description: "Cases live in the app and are never written to the mail server. Fill one with a bulk action (case.add).", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *caseCreateInput) (*caseOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		k, err := svc.CreateCase(ctx, uid, in.Body.Name, in.Body.Description)
		if err != nil {
			return nil, caseErr(log, err)
		}
		return &caseOutput{Body: caseOut(k)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-case", Method: http.MethodGet, Path: "/cases/{id}", Tags: []string{"cases"}, Security: session, Summary: "One case",
	}, func(ctx context.Context, in *caseIDInput) (*caseOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		k, err := svc.GetCase(ctx, uid, in.ID)
		if err != nil {
			return nil, caseErr(log, err)
		}
		return &caseOutput{Body: caseOut(k)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-case", Method: http.MethodPatch, Path: "/cases/{id}", Tags: []string{"cases"}, Security: session,
		Summary: "Rename a case, change its description, or open or close it",
	}, func(ctx context.Context, in *casePatchInput) (*caseOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		k, err := svc.UpdateCase(ctx, uid, in.ID, in.Body.Name, in.Body.Description, in.Body.Status)
		if err != nil {
			return nil, caseErr(log, err)
		}
		return &caseOutput{Body: caseOut(k)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-case", Method: http.MethodDelete, Path: "/cases/{id}", Tags: []string{"cases"}, Security: session,
		Summary: "Delete a case", Description: "Takes away the case and the notes on its messages. The messages are not touched.", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *caseIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		if err := svc.DeleteCase(ctx, uid, in.ID); err != nil {
			return nil, caseErr(log, err)
		}
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-case-timeline", Method: http.MethodGet, Path: "/cases/{id}/timeline", Tags: []string{"cases"}, Security: session,
		Summary: "A case as a timeline", Description: "The messages of the case, oldest first, with the silences between them. Ignored messages are left out and counted; a message that has left the server is shown as what the index remembers of it.",
	}, func(ctx context.Context, in *caseTimelineInput) (*caseTimelineOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		tl, err := svc.CaseTimeline(ctx, uid, in.ID, in.GapDays)
		if err != nil {
			return nil, caseErr(log, err)
		}
		out := &caseTimelineOutput{}
		out.Body = CaseTimeline{Case: caseOut(tl.Case), Items: make([]CaseItem, 0, len(tl.Items)), Gaps: make([]CaseGap, 0, len(tl.Gaps)), Hidden: tl.Hidden, Truncated: tl.Truncated}
		for _, it := range tl.Items {
			out.Body.Items = append(out.Body.Items, CaseItem{ID: it.ID, Subject: it.Subject, From: SearchPerson{Name: it.FromName, Address: it.FromAddr}, ReceivedAt: it.ReceivedAt,
				HasAttachments: it.HasAttachments, Mailbox: it.Mailbox, Removed: it.Removed, Note: it.Note, Source: it.Source, AddedAt: it.AddedAt})
		}
		for _, g := range tl.Gaps {
			out.Body.Gaps = append(out.Body.Gaps, CaseGap{From: g.From, To: g.To, Days: g.Days})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "put-case-item-note", Method: http.MethodPut, Path: "/cases/{id}/items/{message}/note", Tags: []string{"cases"}, Security: session,
		Summary: "Write the note on one message of a case", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *caseItemNoteInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		if err := svc.SetCaseItemNote(ctx, uid, in.ID, in.MessageID, in.Body.Note); err != nil {
			return nil, caseErr(log, err)
		}
		return nil, nil
	})
}
