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

// AutoRuleService is what the rule endpoints need (docs/spec/06 §3, 13).
type AutoRuleService interface {
	ListAutoRules(ctx context.Context, userID int64) ([]search.AutoRule, error)
	GetAutoRule(ctx context.Context, userID, id int64) (search.AutoRule, error)
	CreateAutoRule(ctx context.Context, userID int64, name, query string, acts []search.RuleAction) (search.AutoRule, error)
	UpdateAutoRule(ctx context.Context, userID, id int64, p search.AutoRulePatch) (search.AutoRule, error)
	DeleteAutoRule(ctx context.Context, userID, id int64) error
	PreviewAutoRule(ctx context.Context, userID, id int64) ([]search.Batch, error)
}

// RuleActionBody is one thing a rule does.
type RuleActionBody struct {
	Kind string `json:"kind" enum:"tag,case" doc:"Add a tag, or put the message in a case."`
	Name string `json:"name" minLength:"1" maxLength:"80" doc:"The name of an existing tag or case."`
}

// AutoRule is a rule: when a new message matches the query, do the actions.
type AutoRule struct {
	ID           int64            `json:"id"`
	Name         string           `json:"name"`
	Query        string           `json:"query" doc:"In the search language. It is looked at for each new message once its text has been read."`
	Enabled      bool             `json:"enabled"`
	Actions      []RuleActionBody `json:"actions" nullable:"false"`
	MatchedTotal int64            `json:"matched_total" doc:"Messages the rule has acted on."`
	LastRunAt    *time.Time       `json:"last_run_at,omitempty"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
}

func autoRuleOut(r search.AutoRule) AutoRule {
	out := AutoRule{ID: r.ID, Name: r.Name, Query: r.Query, Enabled: r.Enabled, Actions: make([]RuleActionBody, 0, len(r.Actions)), MatchedTotal: r.MatchedTotal,
		LastRunAt: r.LastRunAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	for _, a := range r.Actions {
		out.Actions = append(out.Actions, RuleActionBody{Kind: a.Kind, Name: a.Name})
	}
	return out
}

type autoRulesOutput struct {
	Body struct {
		Rules []AutoRule `json:"rules" nullable:"false"`
	}
}

type autoRuleOutput struct{ Body AutoRule }

type autoRuleCreateInput struct {
	Body struct {
		Name    string           `json:"name" minLength:"1" maxLength:"80"`
		Query   string           `json:"query" minLength:"1" maxLength:"500"`
		Actions []RuleActionBody `json:"actions" minItems:"1" maxItems:"8"`
	}
}

type autoRulePatchInput struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Name    *string           `json:"name,omitempty" minLength:"1" maxLength:"80"`
		Query   *string           `json:"query,omitempty" minLength:"1" maxLength:"500"`
		Enabled *bool             `json:"enabled,omitempty" doc:"Turning a rule on starts it at the newest message: mail that came while it was off is not touched."`
		Actions *[]RuleActionBody `json:"actions,omitempty" minItems:"1" maxItems:"8"`
	}
}

type autoRuleBackfillOutput struct {
	Body struct {
		Batches []BulkBatch `json:"batches" nullable:"false" doc:"One staged batch for each action. Apply each with POST /bulk/{id}/apply, and undo it with POST /bulk/{id}/undo."`
	}
}

func actionsIn(in []RuleActionBody) []search.RuleAction {
	out := make([]search.RuleAction, len(in))
	for i, a := range in {
		out[i] = search.RuleAction{Kind: a.Kind, Name: a.Name}
	}
	return out
}

func registerAutoRules(api huma.API, svc AutoRuleService, log *slog.Logger) {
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
		case errors.Is(err, search.ErrRuleName):
			return huma.Error400BadRequest("Give the rule a name of 1 to 80 characters, without control characters.")
		case errors.Is(err, search.ErrRuleActions):
			return huma.Error400BadRequest("A rule needs one to eight actions: add a tag, or put the message in a case.")
		case errors.Is(err, search.ErrTooManyRules):
			return huma.Error409Conflict("There are too many rules. Delete one first.")
		case errors.Is(err, search.ErrRuleExists):
			return huma.Error409Conflict("A rule with that name exists already.")
		case errors.Is(err, search.ErrRuleNotFound):
			return huma.Error404NotFound("There is no such rule.")
		case errors.Is(err, search.ErrTagNotFound):
			return huma.Error404NotFound("A tag that the rule names does not exist.")
		case errors.Is(err, search.ErrTagColor), errors.Is(err, search.ErrCaseName), errors.Is(err, search.ErrCaseNotFound):
			return caseErr(log, err)
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-rules", Method: http.MethodGet, Path: "/rules", Tags: []string{"rules"}, Security: session, Summary: "The person's rules",
	}, func(ctx context.Context, _ *struct{}) (*autoRulesOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListAutoRules(ctx, uid)
		if err != nil {
			return nil, fail(err)
		}
		out := &autoRulesOutput{}
		out.Body.Rules = make([]AutoRule, 0, len(list))
		for _, r := range list {
			out.Body.Rules = append(out.Body.Rules, autoRuleOut(r))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-rule", Method: http.MethodPost, Path: "/rules", Tags: []string{"rules"}, Security: session,
		Summary: "Make a rule", DefaultStatus: http.StatusCreated,
		Description: "A rule adds tags and puts messages in cases. It applies to mail that arrives after it is made. To apply it to mail that is here already, stage a backfill with POST /rules/{id}/backfill. Nothing here changes the mail server.",
	}, func(ctx context.Context, in *autoRuleCreateInput) (*autoRuleOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		r, err := svc.CreateAutoRule(ctx, uid, in.Body.Name, in.Body.Query, actionsIn(in.Body.Actions))
		if err != nil {
			return nil, fail(err)
		}
		return &autoRuleOutput{Body: autoRuleOut(r)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-rule", Method: http.MethodPatch, Path: "/rules/{id}", Tags: []string{"rules"}, Security: session, Summary: "Change a rule",
	}, func(ctx context.Context, in *autoRulePatchInput) (*autoRuleOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		p := search.AutoRulePatch{Name: in.Body.Name, Query: in.Body.Query, Enabled: in.Body.Enabled}
		if in.Body.Actions != nil {
			a := actionsIn(*in.Body.Actions)
			p.Actions = &a
		}
		r, err := svc.UpdateAutoRule(ctx, uid, in.ID, p)
		if err != nil {
			return nil, fail(err)
		}
		return &autoRuleOutput{Body: autoRuleOut(r)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-rule", Method: http.MethodDelete, Path: "/rules/{id}", Tags: []string{"rules"}, Security: session,
		Summary: "Delete a rule", Description: "What the rule has tagged stays tagged.", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *caseIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fail(svc.DeleteAutoRule(ctx, uid, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "backfill-rule", Method: http.MethodPost, Path: "/rules/{id}/backfill", Tags: []string{"rules"}, Security: session,
		Summary:       "Stage what a rule would do to the mail that is here already",
		Description:   "Stages one bulk batch for each of the rule's actions, with the usual preview. Nothing changes until a batch is applied, and an applied batch can be undone for 24 hours.",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *caseIDInput) (*autoRuleBackfillOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		bs, err := svc.PreviewAutoRule(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		out := &autoRuleBackfillOutput{}
		out.Body.Batches = make([]BulkBatch, 0, len(bs))
		for _, b := range bs {
			out.Body.Batches = append(out.Body.Batches, batchOut(b))
		}
		return out, nil
	})
}
