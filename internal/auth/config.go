// Package auth implements sign-in with Authentik (OIDC code + PKCE), server-side sessions, CSRF protection
// and the group-to-role mapping (02 §1, §2). The browser never sees IdP tokens: the backend is a
// confidential client and the SPA only holds an opaque session cookie (the BFF pattern).
package auth

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Roles in the application. Admins are also users (G-08), and neither can read anyone else's mail (G-09).
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// Config is everything the auth service needs, already validated.
type Config struct {
	// BaseURL is where users reach the app, e.g. https://frk.example. It decides the redirect URI, the
	// allowed Origin for state-changing requests, and whether cookies are Secure.
	BaseURL   *url.URL
	IssuerURL string
	ClientID  string
	// ClientSecret is empty for a public client, which proves itself with PKCE alone. Authentik applications made with
	// `hlctl ak create app` are public clients, and nothing about them is stored in Git.
	ClientSecret string

	// RoleClaim names the ID token claim that carries group names. AdminGroups and UserGroups map them to roles.
	RoleClaim   string
	AdminGroups []string
	UserGroups  []string

	IdleTimeout     time.Duration // sliding, default 8h
	AbsoluteTimeout time.Duration // hard cap, default 7d
	GroupsRecheck   time.Duration // how often groups are re-read from the IdP, default 15m
}

// Validate reports every problem at once, so a bad deployment is fixed in one pass.
func (c Config) Validate() error {
	var errs []error
	if c.BaseURL == nil || (c.BaseURL.Scheme != "http" && c.BaseURL.Scheme != "https") || c.BaseURL.Host == "" {
		errs = append(errs, errors.New("FRK_BASE_URL must be an http(s) URL, e.g. https://frk.example"))
	}
	if c.IssuerURL == "" {
		errs = append(errs, errors.New("FRK_OIDC_ISSUER_URL is required"))
	}
	if c.ClientID == "" {
		errs = append(errs, errors.New("FRK_OIDC_CLIENT_ID is required"))
	}
	if c.RoleClaim == "" {
		errs = append(errs, errors.New("FRK_ROLE_CLAIM must not be empty"))
	}
	if len(c.AdminGroups) == 0 && len(c.UserGroups) == 0 {
		errs = append(errs, errors.New("FRK_ADMIN_GROUPS and FRK_USER_GROUPS are both empty: nobody could sign in"))
	}
	if c.IdleTimeout <= 0 || c.AbsoluteTimeout < c.IdleTimeout || c.GroupsRecheck <= 0 {
		errs = append(errs, errors.New("session timeouts must be positive, and the absolute timeout at least the idle timeout"))
	}
	return errors.Join(errs...)
}

// Secure reports whether cookies get the Secure attribute and the __Host- prefix. They do whenever the app
// is served over https. Plain http is only for local development (Safari rejects Secure cookies on localhost).
func (c Config) Secure() bool { return c.BaseURL.Scheme == "https" }

// SessionCookie is the name of the session cookie: __Host-frk_session in production.
func (c Config) SessionCookie() string { return c.cookieName("frk_session") }

// DeniedCookie carries, for a few minutes, the ID token of someone who signed in at the IdP but may not use the
// app, so that "use a different account" can end their IdP session (IdPs want an id_token_hint to do that).
func (c Config) DeniedCookie() string { return c.cookieName("frk_denied") }

// LoginCookie holds the short-lived state of a sign-in in progress.
func (c Config) LoginCookie() string { return c.cookieName("frk_login") }

func (c Config) cookieName(n string) string {
	if c.Secure() {
		return "__Host-" + n
	}
	return n
}

// RedirectURL is the OIDC redirect URI registered with the IdP.
func (c Config) RedirectURL() string {
	return strings.TrimRight(c.BaseURL.String(), "/") + "/auth/callback"
}

// PostLogoutURL is where the IdP sends the browser after ending its session: the site root. IdPs compare
// registered logout URIs strictly, so the form is fixed, with a trailing slash, and the IdP client must have
// exactly this registered.
func (c Config) PostLogoutURL() string { return strings.TrimRight(c.BaseURL.String(), "/") + "/" }

// Origin is the only Origin accepted on state-changing requests.
func (c Config) Origin() string { return c.BaseURL.Scheme + "://" + c.BaseURL.Host }

// MapRole turns IdP groups into a role. Membership of any admin group makes an admin, and admins are users
// too (admin_is_user, G-08). No matching group means no access (deny_if_no_match).
func (c Config) MapRole(groups []string) (role string, ok bool) {
	for _, g := range groups {
		if slices.Contains(c.AdminGroups, g) {
			return RoleAdmin, true
		}
	}
	for _, g := range groups {
		if slices.Contains(c.UserGroups, g) {
			return RoleUser, true
		}
	}
	return "", false
}

// ErrNotAllowed means the person signed in at the IdP but belongs to no group that may use the app.
var ErrNotAllowed = errors.New("auth: account is not in an allowed group")

// groupsFrom reads a groups claim. IdPs send an array of names; a single string is accepted too.
func groupsFrom(v any) []string {
	switch g := v.(type) {
	case []any:
		out := make([]string, 0, len(g))
		for _, x := range g {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{g}
	}
	return nil
}

// safeReturn accepts only a path on this site, so /auth/login?return=… cannot become an open redirect.
func safeReturn(p string) string {
	if p == "" || p[0] != '/' || strings.HasPrefix(p, "//") || strings.Contains(p, `\`) || strings.ContainsAny(p, "\r\n") {
		return "/"
	}
	if u, err := url.Parse(p); err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return p
}

func (c Config) String() string { // never print the client secret
	return fmt.Sprintf("auth.Config{issuer=%s client=%s base=%s}", c.IssuerURL, c.ClientID, c.BaseURL)
}
