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
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// IgnoreService is what the ignore endpoints need: rules, previews, and the hiding of single messages (docs/spec/06 §8).
type IgnoreService interface {
	ListRules(ctx context.Context, userID int64) ([]search.RuleInfo, error)
	PreviewRule(ctx context.Context, userID int64, text string) (search.RulePreview, error)
	CreateRule(ctx context.Context, userID int64, name, text string) (search.RuleInfo, error)
	DeleteRule(ctx context.Context, userID, id int64) (search.RuleDeleted, error)
	IgnoreMessage(ctx context.Context, userID int64, mailbox string, validity, uid uint32) error
	RestoreMessage(ctx context.Context, userID int64, mailbox string, validity, uid uint32) (bool, error)
}

// IgnoreRule is an ignore rule as the API shows it.
type IgnoreRule struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Query     string    `json:"query" doc:"The rule, in the search language. It is what the rule matches."`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
	Matches   int       `json:"matches" doc:"Live messages the rule matches, hidden or not."`
}

// PreviewPerson is a name and an address in a preview.
type PreviewPerson struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
}

// PreviewSample is one message a rule would hide.
type PreviewSample struct {
	Subject    string        `json:"subject"`
	From       PreviewPerson `json:"from"`
	ReceivedAt time.Time     `json:"received_at"`
}

func ruleOut(r search.RuleInfo) IgnoreRule {
	return IgnoreRule{ID: r.ID, Name: r.Name, Query: r.Query, Active: r.Active, CreatedAt: r.CreatedAt, Matches: r.Matches}
}

type rulesOutput struct {
	Body struct {
		Rules []IgnoreRule `json:"rules" nullable:"false"`
	}
}

type previewInput struct {
	Body struct {
		Query string `json:"query" minLength:"1" maxLength:"500" doc:"The rule to preview, in the search language."`
	}
}

type previewOutput struct {
	Body struct {
		Count     int             `json:"count" doc:"Shown messages this rule would hide, when it is made to apply."`
		Sample    []PreviewSample `json:"sample" nullable:"false" doc:"Up to 20 of them, newest first."`
		Mailboxes []string        `json:"mailboxes" nullable:"false" doc:"The folders they are in."`
	}
}

type createRuleInput struct {
	Body struct {
		Name  string `json:"name,omitempty" maxLength:"200" doc:"What to call the rule. The query is used when empty."`
		Query string `json:"query" minLength:"1" maxLength:"500" doc:"The rule, in the search language. Preview it first."`
	}
}

type ruleOutput struct {
	Body IgnoreRule
}

type ruleIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

type deletedOutput struct {
	Body struct {
		HiddenBefore int `json:"hidden_before" doc:"Messages in the Ignored view before the rule went."`
		HiddenAfter  int `json:"hidden_after" doc:"Messages in the Ignored view after."`
	}
}

type messageIDInput struct {
	ID string `path:"id" doc:"A message id, as the search and the list give it."`
}

type restoredOutput struct {
	Body struct {
		Exception bool `json:"exception" doc:"The message is shown because of an exception: a rule still matches it."`
	}
}

func registerIgnore(api huma.API, svc IgnoreService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	// ignoreErr turns the planner's refusals and the missing rows into answers a person can act on.
	ignoreErr := func(err error) error {
		if qerr := queryError(err); qerr != nil {
			return qerr
		}
		switch {
		case errors.Is(err, search.ErrEmptyQuery):
			return huma.Error400BadRequest("Write the rule first.")
		case errors.Is(err, search.ErrNotInIndex):
			return huma.Error404NotFound("That message is not in the index.")
		case errors.Is(err, pgx.ErrNoRows):
			return huma.Error404NotFound("There is no such rule.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-ignore-rules", Method: http.MethodGet, Path: "/ignore/rules", Tags: []string{"ignore"}, Security: session,
		Summary: "The ignore rules, and what each matches",
	}, func(ctx context.Context, _ *struct{}) (*rulesOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListRules(ctx, uid)
		if err != nil {
			return nil, ignoreErr(err)
		}
		out := &rulesOutput{}
		out.Body.Rules = make([]IgnoreRule, 0, len(list))
		for _, r := range list {
			out.Body.Rules = append(out.Body.Rules, ruleOut(r))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "preview-ignore-rule", Method: http.MethodPost, Path: "/ignore/rules/preview", Tags: []string{"ignore"}, Security: session,
		Summary:     "What a rule would hide, before it applies",
		Description: "Nothing is changed. Creating the rule is a separate request, which the person makes after seeing this.",
	}, func(ctx context.Context, in *previewInput) (*previewOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		p, err := svc.PreviewRule(ctx, uid, in.Body.Query)
		if err != nil {
			return nil, ignoreErr(err)
		}
		out := &previewOutput{}
		out.Body.Count = p.Count
		out.Body.Mailboxes = p.Mailboxes
		out.Body.Sample = make([]PreviewSample, 0, len(p.Sample))
		for _, m := range p.Sample {
			out.Body.Sample = append(out.Body.Sample, PreviewSample{Subject: m.Subject, From: PreviewPerson{Name: m.FromName, Address: m.FromAddr}, ReceivedAt: m.ReceivedAt})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-ignore-rule", Method: http.MethodPost, Path: "/ignore/rules", Tags: []string{"ignore"}, Security: session,
		Summary:       "Make a rule apply",
		Description:   "From now on the rule hides what it matches, the history included. Preview it first.",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createRuleInput) (*ruleOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		r, err := svc.CreateRule(ctx, uid, in.Body.Name, in.Body.Query)
		if err != nil {
			return nil, ignoreErr(err)
		}
		return &ruleOutput{Body: ruleOut(r)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-ignore-rule", Method: http.MethodDelete, Path: "/ignore/rules/{id}", Tags: []string{"ignore"}, Security: session,
		Summary:     "Delete a rule",
		Description: "What the rule hid comes back, except what is ignored by hand or was restored as an exception. The counts before and after are returned.",
	}, func(ctx context.Context, in *ruleIDInput) (*deletedOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		d, err := svc.DeleteRule(ctx, uid, in.ID)
		if err != nil {
			return nil, ignoreErr(err)
		}
		out := &deletedOutput{}
		out.Body.HiddenBefore, out.Body.HiddenAfter = d.HiddenBefore, d.HiddenAfter
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "ignore-message", Method: http.MethodPut, Path: "/ignore/messages/{id}", Tags: []string{"ignore"}, Security: session,
		Summary:       "Hide one message",
		Description:   "The message stays hidden until it is restored, whatever the rules do.",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *messageIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		box, validity, id, err := mailbox.DecodeID(in.ID)
		if err != nil {
			return nil, mapError(log, err)
		}
		return nil, ignoreErr(svc.IgnoreMessage(ctx, uid, box, validity, id))
	})

	huma.Register(api, huma.Operation{
		OperationID: "restore-message", Method: http.MethodDelete, Path: "/ignore/messages/{id}", Tags: []string{"ignore"}, Security: session,
		Summary:     "Show a hidden message again",
		Description: "Takes the message's manual ignore away. If a rule still matches it, the restore is an exception, which the rule does not undo.",
	}, func(ctx context.Context, in *messageIDInput) (*restoredOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		box, validity, id, err := mailbox.DecodeID(in.ID)
		if err != nil {
			return nil, mapError(log, err)
		}
		exc, err := svc.RestoreMessage(ctx, uid, box, validity, id)
		if err != nil {
			return nil, ignoreErr(err)
		}
		out := &restoredOutput{}
		out.Body.Exception = exc
		return out, nil
	})
}
