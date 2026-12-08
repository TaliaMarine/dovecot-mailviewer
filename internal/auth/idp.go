package auth

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// scopes requested at sign-in. Authentik puts the groups claim in "profile", and offline_access lets the
// backend re-read groups without asking the user to sign in again (02 §1).
var scopes = []string{oidc.ScopeOpenID, "profile", "email", oidc.ScopeOfflineAccess}

// idp is the identity provider. Discovery happens on first use and is retried until it works, so the app
// can start before Authentik does (Kubernetes gives no start order).
type idp struct {
	cfg  Config
	http *http.Client

	mu sync.Mutex
	st *idpState
}

type idpState struct {
	provider   *oidc.Provider
	oauth      oauth2.Config
	verifier   *oidc.IDTokenVerifier
	endSession string
}

func newIDP(cfg Config, client *http.Client) *idp {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &idp{cfg: cfg, http: client}
}

func (i *idp) ctx(ctx context.Context) context.Context { return oidc.ClientContext(ctx, i.http) }

func (i *idp) get(ctx context.Context) (*idpState, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.st != nil {
		return i.st, nil
	}
	ctx = i.ctx(ctx)
	p, err := oidc.NewProvider(ctx, i.cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("auth: OIDC discovery for %s: %w", i.cfg.IssuerURL, err)
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	_ = p.Claims(&extra)
	endpoint := p.Endpoint()
	if i.cfg.ClientSecret == "" {
		// A public client sends its id in the request body: there is no secret to put in a header.
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	i.st = &idpState{
		provider: p,
		oauth: oauth2.Config{
			ClientID: i.cfg.ClientID, ClientSecret: i.cfg.ClientSecret,
			Endpoint: endpoint, RedirectURL: i.cfg.RedirectURL(), Scopes: scopes,
		},
		verifier:   p.Verifier(&oidc.Config{ClientID: i.cfg.ClientID}),
		endSession: extra.EndSession,
	}
	return i.st, nil
}
