package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
)

// TokenService is what the token endpoints need (docs/spec/10 §3, 13).
type TokenService interface {
	Config() tokens.Config
	Create(ctx context.Context, userID int64, p tokens.CreateParams) (tokens.Token, string, error)
	List(ctx context.Context, userID int64) ([]tokens.Token, error)
	Get(ctx context.Context, userID, id int64) (tokens.Token, error)
	Update(ctx context.Context, userID, id int64, name *string, scopes []string, restr *tokens.Restrictions) (tokens.Token, error)
	Rotate(ctx context.Context, userID, id int64) (tokens.Token, string, error)
	Revoke(ctx context.Context, userID, id int64) error
	RevokeAll(ctx context.Context, userID int64) (int, error)
	ActivityOf(ctx context.Context, userID, tokenID int64, limit int) ([]tokens.Activity, error)
}

// TokenRestrictions say what a token may see (10 §3). Every field narrows it.
type TokenRestrictions struct {
	Lenses         []string `json:"lenses,omitempty" maxItems:"20" doc:"Only what one of these lenses shows."`
	Mailboxes      []string `json:"mailboxes,omitempty" maxItems:"20" doc:"Only what is in one of these folders."`
	Cases          []string `json:"cases,omitempty" maxItems:"20" doc:"Only what is in one of these cases."`
	ExcludeBundles []string `json:"exclude_bundles,omitempty" maxItems:"20" doc:"Nothing that is in one of these bundles, such as security."`
	NotBefore      string   `json:"not_before,omitempty" pattern:"^(\\d{4}-\\d{2}-\\d{2})?$" doc:"Nothing older than this date, as YYYY-MM-DD."`
}

// Token is one of the person's access tokens. The secret is never in it after it was made.
type Token struct {
	ID           int64             `json:"id"`
	Name         string            `json:"name"`
	Prefix       string            `json:"prefix" doc:"The start of the secret, to tell tokens apart in a list."`
	Scopes       []string          `json:"scopes" nullable:"false"`
	Restrictions TokenRestrictions `json:"restrictions"`
	Query        string            `json:"restriction_query,omitempty" doc:"The restrictions as one search, which is added to everything the token asks for."`
	CreatedAt    time.Time         `json:"created_at"`
	RotatedAt    *time.Time        `json:"rotated_at,omitempty"`
	ExpiresAt    *time.Time        `json:"expires_at,omitempty"`
	RevokedAt    *time.Time        `json:"revoked_at,omitempty"`
	LastUsedAt   *time.Time        `json:"last_used_at,omitempty"`
	LastUsedIP   string            `json:"last_used_ip,omitempty"`
	LastClient   string            `json:"last_client,omitempty" doc:"The client name and version the client gave."`
}

func tokenOut(t tokens.Token) Token {
	out := Token{ID: t.ID, Name: t.Name, Prefix: t.Prefix, Scopes: t.Scopes, Query: t.Restrictions.Query(), CreatedAt: t.CreatedAt, RotatedAt: t.RotatedAt,
		ExpiresAt: t.ExpiresAt, RevokedAt: t.RevokedAt, LastUsedAt: t.LastUsedAt, LastClient: t.LastClient,
		Restrictions: TokenRestrictions{Lenses: t.Restrictions.Lenses, Mailboxes: t.Restrictions.Mailboxes, Cases: t.Restrictions.Cases,
			ExcludeBundles: t.Restrictions.ExcludeBundles, NotBefore: t.Restrictions.NotBefore}}
	if t.LastUsedIP != nil {
		out.LastUsedIP = t.LastUsedIP.String()
	}
	if out.Scopes == nil {
		out.Scopes = []string{}
	}
	return out
}

// TokenScope describes a scope for the form.
type TokenScope struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Default     bool   `json:"default" doc:"May be ticked from the start. organize:write never is."`
}

// TokenOptions is what the form for a new token offers.
type TokenOptions struct {
	Enabled        bool         `json:"enabled" doc:"False when the administrator has turned tokens off."`
	Scopes         []TokenScope `json:"scopes" nullable:"false"`
	MaxLifetimeDay int          `json:"max_lifetime_days"`
	AllowNoExpiry  bool         `json:"allow_no_expiry"`
	// URL is the address of the MCP endpoint, to put in a client's configuration. Empty: the web address plus /mcp.
	URL string `json:"url,omitempty"`
}

type tokensOutput struct {
	Body struct {
		Tokens  []Token      `json:"tokens" nullable:"false"`
		Options TokenOptions `json:"options"`
	}
}

// TokenCreated is a token with its secret, shown this once.
type TokenCreated struct {
	Token
	Secret string `json:"secret" doc:"The secret. It is shown this once and cannot be read again; rotate the token for a new one."`
}

type tokenCreatedOutput struct{ Body TokenCreated }
type tokenOutput struct{ Body Token }

type tokenCreateInput struct {
	Body struct {
		Name         string            `json:"name" minLength:"1" maxLength:"80"`
		Scopes       []string          `json:"scopes" minItems:"1" maxItems:"10"`
		Restrictions TokenRestrictions `json:"restrictions,omitempty"`
		ExpiresInDay int               `json:"expires_in_days" minimum:"0" maximum:"3650" doc:"How long the token lives. 0 is no end, when the administrator allows it."`
	}
}

type tokenIDInput struct {
	ID int64 `path:"id" minimum:"1"`
}

type tokenPatchInput struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Name         *string            `json:"name,omitempty" minLength:"1" maxLength:"80"`
		Scopes       []string           `json:"scopes,omitempty" maxItems:"10" doc:"A subset of the token's scopes. Scopes can be taken away, not added."`
		Restrictions *TokenRestrictions `json:"restrictions,omitempty"`
	}
}

type tokenActivityInput struct {
	ID    int64 `path:"id" minimum:"1"`
	Limit int   `query:"limit" default:"100" minimum:"1" maximum:"500"`
}

// TokenActivity is one call a token made.
type TokenActivity struct {
	At        time.Time `json:"at"`
	Tool      string    `json:"tool"`
	Summary   string    `json:"summary" doc:"The arguments, shortened. Never a message's content."`
	Results   *int      `json:"results,omitempty"`
	LatencyMS int       `json:"latency_ms"`
	OK        bool      `json:"ok"`
	Error     string    `json:"error,omitempty"`
}

type tokenActivityOutput struct {
	Body struct {
		Calls []TokenActivity `json:"calls" nullable:"false" doc:"The last calls, newest first (at most 500 are kept)."`
	}
}

type tokenRevokeAllOutput struct {
	Body struct {
		Revoked int `json:"revoked"`
	}
}

func restrictionsIn(r TokenRestrictions) tokens.Restrictions {
	return tokens.Restrictions{Lenses: r.Lenses, Mailboxes: r.Mailboxes, Cases: r.Cases, ExcludeBundles: r.ExcludeBundles, NotBefore: r.NotBefore}
}

func registerTokens(api huma.API, svc TokenService, a *auth.Service, mcpURL string, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	audit := func(ctx context.Context, uid int64, action, object string, ok bool) {
		if a == nil {
			return
		}
		res := "ok"
		if !ok {
			res = "failed"
		}
		a.Audit(ctx, auth.AuditEvent{Actor: &uid, Kind: "user", Action: action, Object: object, Result: res})
	}
	fail := func(err error) error {
		switch {
		case errors.Is(err, tokens.ErrName):
			return huma.Error400BadRequest("Give the token a name of 1 to 80 characters, without control characters.")
		case errors.Is(err, tokens.ErrScopes):
			return huma.Error400BadRequest("Choose at least one of the scopes the form offers.")
		case errors.Is(err, tokens.ErrScopeGrow):
			return huma.Error400BadRequest("A token's scopes can only be taken away. Make a new token for more.")
		case errors.Is(err, tokens.ErrRestriction):
			return huma.Error400BadRequest("A restriction is a list of up to 20 names without control characters, and a date as YYYY-MM-DD.")
		case errors.Is(err, tokens.ErrExpiry):
			return huma.Error400BadRequest("That lifetime is not allowed here: choose a shorter one, or one with an end.")
		case errors.Is(err, tokens.ErrTooMany):
			return huma.Error409Conflict("There are too many tokens. Revoke one you do not use.")
		case errors.Is(err, tokens.ErrDisabled):
			return huma.Error403Forbidden("Access tokens are turned off by the administrator.")
		case errors.Is(err, tokens.ErrNotFound):
			return huma.Error404NotFound("There is no such token.")
		}
		return mapError(log, err)
	}
	options := func() TokenOptions {
		c := svc.Config()
		o := TokenOptions{URL: mcpURL, Enabled: !c.Disabled, AllowNoExpiry: c.AllowNoExpiry, MaxLifetimeDay: int(c.MaxLifetime / (24 * time.Hour)), Scopes: make([]TokenScope, 0, len(tokens.AllScopes))}
		if o.MaxLifetimeDay == 0 {
			o.MaxLifetimeDay = 365
		}
		for _, s := range tokens.AllScopes {
			o.Scopes = append(o.Scopes, TokenScope{Name: s.Name, Description: s.Description, Default: s.Default})
		}
		return o
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-tokens", Method: http.MethodGet, Path: "/tokens", Tags: []string{"tokens"}, Security: session,
		Summary: "The person's access tokens, and what the form for a new one offers",
	}, func(ctx context.Context, _ *struct{}) (*tokensOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.List(ctx, uid)
		if err != nil {
			return nil, fail(err)
		}
		out := &tokensOutput{}
		out.Body.Tokens = make([]Token, 0, len(list))
		for _, t := range list {
			out.Body.Tokens = append(out.Body.Tokens, tokenOut(t))
		}
		out.Body.Options = options()
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-token", Method: http.MethodPost, Path: "/tokens", Tags: []string{"tokens"}, Security: session,
		Summary: "Make an access token", DefaultStatus: http.StatusCreated,
		Description: "For an MCP client. The secret is in this answer and nowhere else: it is kept only as a hash. organize:write is never implied.",
	}, func(ctx context.Context, in *tokenCreateInput) (*tokenCreatedOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		t, secret, err := svc.Create(ctx, uid, tokens.CreateParams{Name: in.Body.Name, Scopes: in.Body.Scopes, Restrictions: restrictionsIn(in.Body.Restrictions),
			ExpiresIn: time.Duration(in.Body.ExpiresInDay) * 24 * time.Hour})
		if err != nil {
			audit(ctx, uid, "token.create", "", false)
			return nil, fail(err)
		}
		audit(ctx, uid, "token.create", "token:"+t.Prefix, true)
		out := &tokenCreatedOutput{}
		out.Body = TokenCreated{Token: tokenOut(t), Secret: secret}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-token", Method: http.MethodPatch, Path: "/tokens/{id}", Tags: []string{"tokens"}, Security: session,
		Summary: "Rename a token, narrow its scopes, or change its restrictions",
	}, func(ctx context.Context, in *tokenPatchInput) (*tokenOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		var r *tokens.Restrictions
		if in.Body.Restrictions != nil {
			x := restrictionsIn(*in.Body.Restrictions)
			r = &x
		}
		t, err := svc.Update(ctx, uid, in.ID, in.Body.Name, in.Body.Scopes, r)
		if err != nil {
			return nil, fail(err)
		}
		audit(ctx, uid, "token.update", "token:"+t.Prefix, true)
		return &tokenOutput{Body: tokenOut(t)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "rotate-token", Method: http.MethodPost, Path: "/tokens/{id}/rotate", Tags: []string{"tokens"}, Security: session,
		Summary: "Give a token a new secret", Description: "The settings stay. The old secret stops working at once.",
	}, func(ctx context.Context, in *tokenIDInput) (*tokenCreatedOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		t, secret, err := svc.Rotate(ctx, uid, in.ID)
		if err != nil {
			return nil, fail(err)
		}
		audit(ctx, uid, "token.rotate", "token:"+t.Prefix, true)
		out := &tokenCreatedOutput{}
		out.Body = TokenCreated{Token: tokenOut(t), Secret: secret}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "revoke-token", Method: http.MethodDelete, Path: "/tokens/{id}", Tags: []string{"tokens"}, Security: session,
		Summary: "Revoke a token", Description: "Takes effect with the next call the token makes.", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *tokenIDInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		t, _ := svc.Get(ctx, uid, in.ID)
		if err := svc.Revoke(ctx, uid, in.ID); err != nil {
			return nil, fail(err)
		}
		audit(ctx, uid, "token.revoke", "token:"+t.Prefix, true)
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "revoke-all-tokens", Method: http.MethodPost, Path: "/tokens/revoke-all", Tags: []string{"tokens"}, Security: session,
		Summary: "Revoke every token of the person",
	}, func(ctx context.Context, _ *struct{}) (*tokenRevokeAllOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		n, err := svc.RevokeAll(ctx, uid)
		if err != nil {
			return nil, fail(err)
		}
		audit(ctx, uid, "token.revoke_all", "", true)
		out := &tokenRevokeAllOutput{}
		out.Body.Revoked = n
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-token-activity", Method: http.MethodGet, Path: "/tokens/{id}/activity", Tags: []string{"tokens"}, Security: session,
		Summary: "What a token has done: its last calls",
	}, func(ctx context.Context, in *tokenActivityInput) (*tokenActivityOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.ActivityOf(ctx, uid, in.ID, in.Limit)
		if err != nil {
			return nil, fail(err)
		}
		out := &tokenActivityOutput{}
		out.Body.Calls = make([]TokenActivity, 0, len(list))
		for _, a := range list {
			out.Body.Calls = append(out.Body.Calls, TokenActivity{At: a.At, Tool: a.Tool, Summary: a.Summary, Results: a.Results, LatencyMS: a.LatencyMS, OK: a.OK, Error: a.Error})
		}
		return out, nil
	})
}
