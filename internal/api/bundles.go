package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/bundles"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// BundleService is what the bundle endpoints need (docs/spec/06 §2).
type BundleService interface {
	ContentIDOf(ctx context.Context, userID int64, mailbox string, uidvalidity, uid uint32) (int64, error)
	BundleCounts(ctx context.Context, userID int64, query string) (search.BundleSummary, error)
	BundleOf(ctx context.Context, userID, contentID int64) (search.BundleInfo, error)
	ListBundleOverrides(ctx context.Context, userID int64) ([]search.Override, error)
	SetBundleOverride(ctx context.Context, userID int64, sender string, b bundles.Bundle) (search.OverrideResult, error)
	ClearBundleOverride(ctx context.Context, userID int64, sender string) (search.OverrideResult, error)
}

// BundleEntry is a bundle and how many messages it holds.
type BundleEntry struct {
	Name  string `json:"name" enum:"human,newsletters,receipts,notifications,outreach,security,calendar,personal" doc:"What bundle: takes in a search."`
	Label string `json:"label" example:"Receipts and invoices"`
	About string `json:"about" doc:"One sentence on what the bundle holds."`
	Count int    `json:"count" doc:"Messages in it among those the query matches, not counting hidden mail."`
	// Automatic is false for Personal: the scorer never puts mail there, only a correction does (06 §2, off by default).
	Automatic bool `json:"automatic"`
}

type bundlesInput struct {
	Query string `query:"q" maxLength:"500" doc:"The search so far. Empty means all mail. Its own bundle: terms are left out of the counts."`
}

type bundlesOutput struct {
	Body struct {
		Bundles []BundleEntry `json:"bundles" nullable:"false" doc:"Every bundle, in the order of the sidebar."`
		Pending int           `json:"pending" doc:"Messages that wait to be sorted (their text has been read, and the scorer has not looked at them yet)."`
	}
}

// MessageBundle is the bundle of one message and why.
type MessageBundle struct {
	Bundle     string    `json:"bundle" enum:"human,newsletters,receipts,notifications,outreach,security,calendar,personal"`
	Label      string    `json:"label"`
	Confidence float64   `json:"confidence" minimum:"0" maximum:"1" doc:"How sure the scorer is. Below 0.8 the rules are unsure. A correction is 1."`
	Why        []string  `json:"why" nullable:"false" doc:"The features that drove the result, strongest first, in words."`
	Source     string    `json:"source" enum:"rules,override" doc:"rules: the scorer decided. override: the person corrected the sender."`
	Sender     string    `json:"sender,omitempty" doc:"The address a correction would be for."`
	Overridden bool      `json:"overridden" doc:"The sender has a correction."`
	ScoredAt   time.Time `json:"scored_at"`
}

type messageBundleInput struct {
	ID string `path:"id" doc:"The id of the message, as the search results and the folder list give it."`
}

type messageBundleOutput struct{ Body MessageBundle }

// BundleOverride is a correction for a sender: all their mail is in this bundle.
type BundleOverride struct {
	Sender    string    `json:"sender"`
	Bundle    string    `json:"bundle" enum:"human,newsletters,receipts,notifications,outreach,security,calendar,personal"`
	CreatedAt time.Time `json:"created_at"`
}

type overridesOutput struct {
	Body struct {
		Overrides []BundleOverride `json:"overrides" nullable:"false"`
	}
}

type overrideSenderInput struct {
	Sender string `path:"sender" maxLength:"254" doc:"The sender's email address."`
}

type overridePutInput struct {
	Sender string `path:"sender" maxLength:"254" doc:"The sender's email address."`
	Body   struct {
		Bundle string `json:"bundle" enum:"human,newsletters,receipts,notifications,outreach,security,calendar,personal"`
	}
}

// BundleOverrideResult says what a correction did.
type BundleOverrideResult struct {
	Sender  string `json:"sender"`
	Bundle  string `json:"bundle,omitempty" enum:"human,newsletters,receipts,notifications,outreach,security,calendar,personal" doc:"The sender's bundle now. After clearing, what the scorer says of their newest message."`
	Matched int    `json:"matched" doc:"Messages from the sender that are shown (hidden mail is not counted)."`
	Changed int    `json:"changed" doc:"Of those, the messages that are in another bundle than before."`
}

type overrideResultOutput struct{ Body BundleOverrideResult }

func registerBundles(api huma.API, svc BundleService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	uid := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-bundles", Method: http.MethodGet, Path: "/bundles", Tags: []string{"bundles"}, Security: session,
		Summary:     "The bundles, with how many messages each holds",
		Description: "Every bundle of docs/spec/06 §2. The counts are planned like a search: hidden mail is never counted, and with q they follow the query, leaving out its own bundle: terms.",
	}, func(ctx context.Context, in *bundlesInput) (*bundlesOutput, error) {
		id, err := uid(ctx)
		if err != nil {
			return nil, err
		}
		sum, err := svc.BundleCounts(ctx, id, in.Query)
		if err != nil {
			if qerr := queryError(err); qerr != nil {
				return nil, qerr
			}
			return nil, mapError(log, err)
		}
		out := &bundlesOutput{}
		out.Body.Pending = sum.Pending
		out.Body.Bundles = make([]BundleEntry, 0, len(sum.Counts))
		for i, c := range sum.Counts {
			info := bundles.All[i]
			out.Body.Bundles = append(out.Body.Bundles, BundleEntry{Name: string(c.Bundle), Label: info.Label, About: info.About, Count: c.Count, Automatic: info.Scored})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-message-bundle", Method: http.MethodGet, Path: "/messages/{id}/bundle", Tags: []string{"bundles"}, Security: session,
		Summary:     "The bundle of a message and why",
		Description: "404 when the message is not in the index, has not been sorted yet, or is hidden.",
	}, func(ctx context.Context, in *messageBundleInput) (*messageBundleOutput, error) {
		id, err := uid(ctx)
		if err != nil {
			return nil, err
		}
		mb, validity, mid, err := mailbox.DecodeID(in.ID)
		if err != nil {
			return nil, mapError(log, err)
		}
		cid, err := svc.ContentIDOf(ctx, id, mb, validity, mid)
		if err != nil {
			return nil, bundleErr(log, err)
		}
		b, err := svc.BundleOf(ctx, id, cid)
		if err != nil {
			return nil, bundleErr(log, err)
		}
		out := &messageBundleOutput{}
		out.Body = MessageBundle{Bundle: string(b.Bundle), Label: b.Bundle.Label(), Confidence: b.Confidence, Why: b.Why, Source: b.Source,
			Sender: b.Sender, Overridden: b.Overridden, ScoredAt: b.ScoredAt}
		if out.Body.Why == nil {
			out.Body.Why = []string{}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-bundle-overrides", Method: http.MethodGet, Path: "/bundles/overrides", Tags: []string{"bundles"}, Security: session,
		Summary: "The person's corrections",
	}, func(ctx context.Context, _ *struct{}) (*overridesOutput, error) {
		id, err := uid(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ListBundleOverrides(ctx, id)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &overridesOutput{}
		out.Body.Overrides = make([]BundleOverride, 0, len(list))
		for _, o := range list {
			out.Body.Overrides = append(out.Body.Overrides, BundleOverride{Sender: o.Sender, Bundle: string(o.Bundle), CreatedAt: o.CreatedAt})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "put-bundle-override", Method: http.MethodPut, Path: "/bundles/overrides/{sender}", Tags: []string{"bundles"}, Security: session,
		Summary:     "Say which bundle a sender's mail is in (\"This is Human\")",
		Description: "The correction wins over the scorer for every message from the address, at once for the ones that are here and for the ones that come. The answer says how many messages changed bundle. It stays in the app: nothing is written to the mail server.",
	}, func(ctx context.Context, in *overridePutInput) (*overrideResultOutput, error) {
		id, err := uid(ctx)
		if err != nil {
			return nil, err
		}
		b, ok := bundles.Parse(in.Body.Bundle)
		if !ok {
			return nil, huma.Error400BadRequest("There is no such bundle. Use one of " + bundles.Names() + ".")
		}
		res, err := svc.SetBundleOverride(ctx, id, in.Sender, b)
		if err != nil {
			return nil, bundleErr(log, err)
		}
		return &overrideResultOutput{Body: BundleOverrideResult{Sender: res.Sender, Bundle: string(res.Bundle), Matched: res.Matched, Changed: res.Changed}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-bundle-override", Method: http.MethodDelete, Path: "/bundles/overrides/{sender}", Tags: []string{"bundles"}, Security: session,
		Summary:     "Take a correction away",
		Description: "The sender's mail is scored by the rules again, at once. The answer says how many messages changed bundle.",
	}, func(ctx context.Context, in *overrideSenderInput) (*overrideResultOutput, error) {
		id, err := uid(ctx)
		if err != nil {
			return nil, err
		}
		res, err := svc.ClearBundleOverride(ctx, id, in.Sender)
		if err != nil {
			return nil, bundleErr(log, err)
		}
		return &overrideResultOutput{Body: BundleOverrideResult{Sender: res.Sender, Bundle: string(res.Bundle), Matched: res.Matched, Changed: res.Changed}}, nil
	})
}

func bundleErr(log *slog.Logger, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, search.ErrNotIndexed):
		return huma.Error404NotFound("This message is not in the index yet.")
	case errors.Is(err, search.ErrNotScored):
		return huma.Error404NotFound("This message has not been sorted into a bundle yet.")
	case errors.Is(err, search.ErrBundleOverrideNotFound):
		return huma.Error404NotFound("There is no correction for this sender.")
	case errors.Is(err, search.ErrBundleSender):
		return huma.Error400BadRequest("Write one email address, such as name@example.org.")
	case errors.Is(err, search.ErrBundleName):
		return huma.Error400BadRequest("There is no such bundle. Use one of " + bundles.Names() + ".")
	}
	return mapError(log, err)
}
