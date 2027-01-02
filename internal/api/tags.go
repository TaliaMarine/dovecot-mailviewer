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

// TagService is what the tag and bulk endpoints need (docs/spec/06, 12 §7, 13).
type TagService interface {
	ListTags(ctx context.Context, userID int64) ([]search.TagInfo, error)
	CreateTag(ctx context.Context, userID int64, name, color string) (search.TagInfo, error)
	UpdateTag(ctx context.Context, userID, id int64, name, color *string) (search.TagInfo, error)
	DeleteTag(ctx context.Context, userID, id int64) error
	StageBulk(ctx context.Context, userID int64, sel search.Selection, act search.BulkAction) (search.Batch, error)
	ApplyBulk(ctx context.Context, userID, id int64) (search.Batch, error)
	UndoBulk(ctx context.Context, userID, id int64) (search.Batch, error)
	GetBatch(ctx context.Context, userID, id int64) (search.Batch, error)
	ListBatches(ctx context.Context, userID int64, limit int) ([]search.Batch, error)
}

// Tag is one of the person's tags.
type Tag struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name" doc:"Up to 128 characters, in parts of at most 40 characters and at most 6 deep. A slash nests it: Clients/Acme. Search with tag:name, or tag:Clients/* for a whole branch."`
	Color     string    `json:"color,omitempty" doc:"One of the theme's ten hues, as hue-1 to hue-10, when the tag has one."`
	Count     int       `json:"count" doc:"Messages that carry it."`
	CreatedAt time.Time `json:"created_at"`
}

func tagOut(t search.TagInfo) Tag {
	return Tag{ID: t.ID, Name: t.Name, Color: t.Color, Count: t.Count, CreatedAt: t.CreatedAt}
}

type tagsOutput struct {
	Body struct {
		Tags []Tag `json:"tags" nullable:"false"`
	}
}

type tagOutput struct{ Body Tag }

type tagCreateInput struct {
	Body struct {
		Name  string `json:"name" minLength:"1" maxLength:"128"`
		Color string `json:"color,omitempty" maxLength:"16" doc:"hue-1 to hue-10, or none."`
	}
}

type tagPatchInput struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Name  *string `json:"name,omitempty" minLength:"1" maxLength:"128"`
		Color *string `json:"color,omitempty" maxLength:"16" doc:"hue-1 to hue-10. Empty takes the colour away."`
	}
}

type tagIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

// BulkSelection is the messages an action is about. Give a query, which is evaluated again when the action is applied, or a
// list of ids (the ids the search results carry).
type BulkSelection struct {
	Query      string  `json:"query,omitempty" maxLength:"500" doc:"Everything this search matches, in the search language. Re-evaluated when the batch is applied."`
	IDs        []int64 `json:"ids,omitempty" maxItems:"10000" doc:"Or these messages, by the id of the search results."`
	ExcludeIDs []int64 `json:"exclude_ids,omitempty" maxItems:"10000" doc:"Messages to leave out of a query's matches."`
}

// BulkActionIn is what to do to the selection.
type BulkActionIn struct {
	Kind string `json:"kind" enum:"tag.add,tag.remove,case.add,case.remove"`
	Tag  string `json:"tag,omitempty" maxLength:"128" doc:"The name of an existing tag, for the tag actions."`
	Case string `json:"case,omitempty" maxLength:"80" doc:"The name of an existing case, for the case actions."`
}

// BulkSample is one message of a preview.
type BulkSample struct {
	ID         int64        `json:"id"`
	Subject    string       `json:"subject"`
	From       SearchPerson `json:"from"`
	ReceivedAt time.Time    `json:"received_at"`
	Mailbox    string       `json:"mailbox"`
}

// BulkFolder is how many of a selection are in a folder.
type BulkFolder struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// BulkBatch is a staged, applied or undone action.
type BulkBatch struct {
	ID          int64         `json:"id"`
	Kind        string        `json:"kind" enum:"tag.add,tag.remove,case.add,case.remove"`
	Tag         string        `json:"tag,omitempty" doc:"The tag the action is about, for the tag actions."`
	Case        string        `json:"case,omitempty" doc:"The case the action is about, for the case actions."`
	Source      string        `json:"source" enum:"user,rule,mcp" doc:"Who asked: the person, the backfill of a rule, or an access token."`
	Actor       string        `json:"actor,omitempty" doc:"The name of the access token, when it was one."`
	Rationale   string        `json:"rationale,omitempty" doc:"Why, as the access token said."`
	State       string        `json:"state" enum:"staged,applied,undone"`
	Selection   BulkSelection `json:"selection"`
	Matched     int           `json:"matched" doc:"Messages the selection matched when it was last counted."`
	WouldChange int           `json:"would_change" doc:"Of those, the ones the action would change when it was staged."`
	Changed     int           `json:"changed" doc:"Messages the action changed, once applied."`
	Drift       int           `json:"drift" doc:"Once applied: how many more messages the selection matched than the preview said. Negative for fewer."`
	CreatedAt   time.Time     `json:"created_at"`
	AppliedAt   *time.Time    `json:"applied_at,omitempty"`
	UndoneAt    *time.Time    `json:"undone_at,omitempty"`
	ExpiresAt   time.Time     `json:"expires_at" doc:"Until when a staged batch can be applied, or an applied one undone (24 hours after applying)."`
	Samples     []BulkSample  `json:"samples" nullable:"false" doc:"Up to five of the newest messages of the selection, when staged."`
	ByFolder    []BulkFolder  `json:"by_folder" nullable:"false" doc:"Where the selection's messages are, when staged."`
}

func batchOut(b search.Batch) BulkBatch {
	out := BulkBatch{
		ID: b.ID, Kind: b.Kind, Tag: b.Tag, Case: b.Case, Source: b.Source, Actor: b.Actor, Rationale: b.Rationale, State: b.State, Matched: b.Matched, WouldChange: b.WouldChange, Changed: b.Changed, Drift: b.Drift,
		CreatedAt: b.CreatedAt, AppliedAt: b.AppliedAt, UndoneAt: b.UndoneAt, ExpiresAt: b.ExpiresAt,
		Selection: BulkSelection{Query: b.Selection.Query, IDs: b.Selection.IDs, ExcludeIDs: b.Selection.ExcludeIDs},
		Samples:   make([]BulkSample, 0, len(b.Samples)), ByFolder: make([]BulkFolder, 0, len(b.ByMailbox)),
	}
	for _, s := range b.Samples {
		out.Samples = append(out.Samples, BulkSample{ID: s.ID, Subject: s.Subject, From: SearchPerson{Name: s.FromName, Address: s.FromAddr}, ReceivedAt: s.ReceivedAt, Mailbox: s.Mailbox})
	}
	for _, m := range b.ByMailbox {
		out.ByFolder = append(out.ByFolder, BulkFolder{Name: m.Name, Count: m.Count})
	}
	return out
}

type bulkStageInput struct {
	Body struct {
		Selection BulkSelection `json:"selection"`
		Action    BulkActionIn  `json:"action"`
	}
}

type bulkIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

type bulkListInput struct {
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"100"`
}

type bulkOutput struct{ Body BulkBatch }

type bulkListOutput struct {
	Body struct {
		Batches []BulkBatch `json:"batches" nullable:"false"`
	}
}

func registerTags(api huma.API, svc TagService, log *slog.Logger) {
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
		case errors.Is(err, search.ErrTagColor):
			return huma.Error400BadRequest("A tag colour is one of the ten hues of the theme, hue-1 to hue-10.")
		case errors.Is(err, search.ErrTagName):
			return huma.Error400BadRequest("Give the tag a name of 1 to 128 characters, in parts of at most 40 characters separated by slashes, at most 6 deep, without control characters.")
		case errors.Is(err, search.ErrTagExists):
			return huma.Error409Conflict("A tag with that name exists already.")
		case errors.Is(err, search.ErrTagNotFound):
			return huma.Error404NotFound("There is no such tag.")
		case errors.Is(err, search.ErrCaseNotFound):
			return huma.Error404NotFound("There is no such case.")
		case errors.Is(err, search.ErrSelection):
			return huma.Error400BadRequest("Select messages with a search, or with a list of up to 10,000 ids, and not both.")
		case errors.Is(err, search.ErrBulkAction):
			return huma.Error400BadRequest("That is not an action this can do.")
		case errors.Is(err, search.ErrBatchNotFound):
			return huma.Error404NotFound("There is no such batch.")
		case errors.Is(err, search.ErrBatchState):
			return huma.Error409Conflict("The batch is not in a state for that: only a staged batch is applied, and only an applied one is undone.")
		case errors.Is(err, search.ErrBatchExpired):
			return huma.Error410Gone("The batch has expired.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-tags", Method: http.MethodGet, Path: "/tags", Tags: []string{"tags"}, Security: session,
		Summary: "The person's tags, with how many messages carry each",
	}, func(ctx context.Context, _ *struct{}) (*tagsOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListTags(ctx, uid)
		if err != nil {
			return nil, fail(err)
		}
		out := &tagsOutput{}
		out.Body.Tags = make([]Tag, 0, len(list))
		for _, t := range list {
			out.Body.Tags = append(out.Body.Tags, tagOut(t))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-tag", Method: http.MethodPost, Path: "/tags", Tags: []string{"tags"}, Security: session,
		Summary: "Make a tag", Description: "Tags live in the app and are never written to the mail server.", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *tagCreateInput) (*tagOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		t, err := svc.CreateTag(ctx, uid, in.Body.Name, in.Body.Color)
		if err != nil {
			return nil, fail(err)
		}
		return &tagOutput{Body: tagOut(t)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-tag", Method: http.MethodPatch, Path: "/tags/{id}", Tags: []string{"tags"}, Security: session,
		Summary: "Rename a tag or change its colour",
	}, func(ctx context.Context, in *tagPatchInput) (*tagOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		t, err := svc.UpdateTag(ctx, uid, in.ID, in.Body.Name, in.Body.Color)
		if err != nil {
			return nil, fail(err)
		}
		return &tagOutput{Body: tagOut(t)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-tag", Method: http.MethodDelete, Path: "/tags/{id}", Tags: []string{"tags"}, Security: session,
		Summary: "Delete a tag", Description: "Takes the tag off every message. It cannot be undone.", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *tagIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fail(svc.DeleteTag(ctx, uid, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "stage-bulk", Method: http.MethodPost, Path: "/bulk", Tags: []string{"tags"}, Security: session,
		Summary: "Stage an action on a selection of messages",
		Description: "Counts what the action would do and records it, without doing it. Apply it with POST /bulk/{id}/apply. Actions are about the app's own " +
			"tags: nothing here changes the mail server.",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *bulkStageInput) (*bulkOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		sel := search.Selection{Query: in.Body.Selection.Query, IDs: in.Body.Selection.IDs, ExcludeIDs: in.Body.Selection.ExcludeIDs}
		b, err := svc.StageBulk(ctx, uid, sel, search.BulkAction{Kind: in.Body.Action.Kind, Tag: in.Body.Action.Tag, Case: in.Body.Action.Case})
		if err != nil {
			return nil, fail(err)
		}
		return &bulkOutput{Body: batchOut(b)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "apply-bulk", Method: http.MethodPost, Path: "/bulk/{id}/apply", Tags: []string{"tags"}, Security: session,
		Summary:     "Apply a staged batch",
		Description: "The selection is evaluated again now; drift says how many more messages it matched than the preview did. All or nothing.",
	}, func(ctx context.Context, in *bulkIDInput) (*bulkOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		b, err := svc.ApplyBulk(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		return &bulkOutput{Body: batchOut(b)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "undo-bulk", Method: http.MethodPost, Path: "/bulk/{id}/undo", Tags: []string{"tags"}, Security: session,
		Summary:     "Undo an applied batch",
		Description: "Puts back exactly what the batch changed. Possible for 24 hours after it was applied.",
	}, func(ctx context.Context, in *bulkIDInput) (*bulkOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		b, err := svc.UndoBulk(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		return &bulkOutput{Body: batchOut(b)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-bulk", Method: http.MethodGet, Path: "/bulk/{id}", Tags: []string{"tags"}, Security: session,
		Summary: "One batch",
	}, func(ctx context.Context, in *bulkIDInput) (*bulkOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		b, err := svc.GetBatch(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		return &bulkOutput{Body: batchOut(b)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-bulk", Method: http.MethodGet, Path: "/bulk", Tags: []string{"tags"}, Security: session,
		Summary: "The most recent batches, newest first",
	}, func(ctx context.Context, in *bulkListInput) (*bulkListOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListBatches(ctx, uid, in.Limit)
		if err != nil {
			return nil, fail(err)
		}
		out := &bulkListOutput{}
		out.Body.Batches = make([]BulkBatch, 0, len(list))
		for _, b := range list {
			out.Body.Batches = append(out.Body.Batches, batchOut(b))
		}
		return out, nil
	})
}
