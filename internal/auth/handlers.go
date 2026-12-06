package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

// Routes registers the browser-facing auth endpoints (13). They are redirect flows, not JSON API calls, so
// they are plain handlers and not part of the OpenAPI document.
func (s *Service) Routes(mux *http.ServeMux, wrap func(http.Handler) http.Handler) {
	if wrap == nil {
		wrap = func(h http.Handler) http.Handler { return h }
	}
	mux.Handle("GET /auth/login", wrap(http.HandlerFunc(s.Login)))
	mux.Handle("GET /auth/callback", wrap(http.HandlerFunc(s.Callback)))
	mux.Handle("POST /auth/logout", wrap(http.HandlerFunc(s.Logout)))
	mux.Handle("POST /auth/backchannel-logout", wrap(http.HandlerFunc(s.BackchannelLogout)))
}

// Login starts the authorization code flow with PKCE (S256), a state and a nonce. Their values travel in a
// sealed, short-lived cookie, so nothing is kept on the server and any replica can finish the flow.
func (s *Service) Login(w http.ResponseWriter, r *http.Request) {
	st, err := s.idp.get(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "sign-in unavailable", "error", err)
		problem(w, http.StatusServiceUnavailable, "idp-unavailable", "The sign-in service is not reachable. Try again in a moment.")
		return
	}
	ls := loginState{
		State: b64(randomBytes(24)), Nonce: b64(randomBytes(24)), Verifier: oauth2.GenerateVerifier(),
		Return: safeReturn(r.URL.Query().Get("return")), Expires: s.opt.Now().Add(10 * time.Minute).Unix(),
	}
	sealed, err := s.sealLogin(ls)
	if err != nil {
		problem(w, http.StatusInternalServerError, "internal", "Could not start sign-in.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cfg.LoginCookie(), Value: sealed, Path: "/", HttpOnly: true, Secure: s.cfg.Secure(),
		SameSite: http.SameSiteLaxMode, // Lax: the IdP's redirect back is a top-level GET and must carry it
		MaxAge:   600,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, st.oauth.AuthCodeURL(ls.State, oauth2.S256ChallengeOption(ls.Verifier), oidc.Nonce(ls.Nonce)), http.StatusFound)
}

// Callback finishes sign-in. Every failure ends at the same generic page: the reason goes to the log and the
// audit trail, never to the browser.
func (s *Service) Callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	ls, lerr := s.openLogin(r)
	s.clearCookie(w, s.cfg.LoginCookie()) // single use, whatever happens next

	fail := func(reason string, err error) {
		s.log.WarnContext(ctx, "sign-in failed", "reason", reason, "error", err)
		s.audit(ctx, r, AuditEvent{Kind: "user", Action: "login.failure", Result: "failed", Details: map[string]any{"reason": reason}})
		http.Redirect(w, r, "/signin-failed", http.StatusFound)
	}
	q := r.URL.Query()
	if lerr != nil {
		fail("login_state", lerr)
		return
	}
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(ls.State)) != 1 {
		fail("state_mismatch", nil)
		return
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			s.audit(ctx, r, AuditEvent{Kind: "user", Action: "login.denied", Result: "denied", Details: map[string]any{"reason": "idp_access_denied"}})
			http.Redirect(w, r, "/denied", http.StatusFound)
			return
		}
		fail("idp_error_"+e, nil)
		return
	}
	st, err := s.idp.get(ctx)
	if err != nil {
		fail("idp_unavailable", err)
		return
	}
	tok, err := st.oauth.Exchange(s.idp.ctx(ctx), q.Get("code"), oauth2.VerifierOption(ls.Verifier))
	if err != nil {
		fail("code_exchange", err)
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		fail("no_id_token", nil)
		return
	}
	idt, err := st.verifier.Verify(s.idp.ctx(ctx), rawID)
	if err != nil {
		fail("id_token_invalid", err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(ls.Nonce)) != 1 {
		fail("nonce_mismatch", nil)
		return
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		fail("claims", err)
		return
	}
	str := func(k string) string { v, _ := claims[k].(string); return v }

	role, ok := s.cfg.MapRole(groupsFrom(claims[s.cfg.RoleClaim]))
	if !ok {
		s.audit(ctx, r, AuditEvent{Kind: "user", Action: "login.denied", Result: "denied", Object: idt.Subject, Details: map[string]any{"reason": "no_group"}})
		s.keepDeniedHint(w, rawID)
		http.Redirect(w, r, "/denied", http.StatusFound)
		return
	}

	// A new session on every sign-in, and the previous one ends: no session fixation.
	if old, err := r.Cookie(s.cfg.SessionCookie()); err == nil && old.Value != "" {
		_ = s.q.DeleteSession(ctx, hashToken(old.Value))
	}
	cookie, user, err := s.startSession(ctx, r, identity{
		Subject: idt.Subject, Email: str("email"), Name: firstNonEmpty(str("name"), str("preferred_username")),
		SID: str("sid"), RawIDToken: rawID, RefreshToken: tok.RefreshToken,
	}, role)
	if errors.Is(err, ErrNotAllowed) {
		s.audit(ctx, r, AuditEvent{Actor: &user.ID, Kind: "user", Action: "login.denied", Result: "denied", Details: map[string]any{"reason": "account_" + user.Status}})
		http.Redirect(w, r, "/denied", http.StatusFound)
		return
	}
	if err != nil {
		fail("session", err)
		return
	}
	s.setSessionCookie(w, cookie)
	s.audit(ctx, r, AuditEvent{Actor: &user.ID, Kind: kindOf(role), Action: "login.success", Details: map[string]any{"role": role}})
	http.Redirect(w, r, ls.Return, http.StatusFound)
}

// Logout ends the session here and returns the IdP's end-session URL, so the SPA can end the IdP session too
// (RP-initiated logout). A request without a session still succeeds and still returns the URL: that is how
// someone who was denied (signed in at the IdP, but in no allowed group) switches account. Their token hint
// comes from the short-lived denied cookie instead of a session.
// There is nothing to protect with a CSRF token then, but a foreign Origin is still refused.
func (s *Service) Logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	sess, err := s.Authenticate(r)
	if err != nil {
		if o := r.Header.Get("Origin"); o != "" && o != s.cfg.Origin() {
			problem(w, http.StatusForbidden, "csrf", "The request was not accepted.")
			return
		}
		s.clearCookie(w, s.cfg.SessionCookie())
		writeJSON(w, http.StatusOK, map[string]string{"end_session_url": s.endSessionURL(ctx, s.takeDeniedHint(w, r))})
		return
	}
	if err := s.CheckCSRF(r, sess); err != nil {
		problem(w, http.StatusForbidden, "csrf", "The request was not accepted.")
		return
	}
	hint := s.idTokenHint(r, sess)
	_ = s.q.DeleteSession(ctx, sess.hash)
	s.clearCookie(w, s.cfg.SessionCookie())
	s.audit(ctx, r, AuditEvent{Actor: &sess.User.ID, Kind: kindOf(sess.User.Role), Action: "logout"})

	writeJSON(w, http.StatusOK, map[string]string{"end_session_url": s.endSessionURL(ctx, hint)})
}

// endSessionURL builds the RP-initiated logout URL, or "" when the IdP has none.
func (s *Service) endSessionURL(ctx context.Context, idTokenHint string) string {
	st, err := s.idp.get(ctx)
	if err != nil || st.endSession == "" {
		return ""
	}
	v := url.Values{"post_logout_redirect_uri": {s.cfg.PostLogoutURL()}, "client_id": {s.cfg.ClientID}}
	if idTokenHint != "" {
		v.Set("id_token_hint", idTokenHint)
	}
	return st.endSession + "?" + v.Encode()
}

func (s *Service) idTokenHint(r *http.Request, sess *Session) string {
	row, err := s.q.GetSession(r.Context(), sess.hash)
	if err != nil || len(row.Session.IDTokenEnc) == 0 {
		return ""
	}
	sec, err := s.q.GetUserSecret(r.Context(), sess.User.ID)
	if err != nil {
		return ""
	}
	dek, err := s.keys.UnwrapDEK(sess.User.ID, sec.WrappedDek)
	if err != nil {
		return ""
	}
	b, err := s.keys.Open(dek, sess.User.ID, "id-token", row.Session.IDTokenEnc)
	if err != nil {
		return ""
	}
	return string(b)
}

const backchannelEvent = "http://schemas.openid.net/event/backchannel-logout"

// BackchannelLogout receives the IdP's logout token (OpenID Back-Channel Logout 1.0) and ends the matching
// sessions, so signing out of Authentik signs the user out here without waiting for a timeout.
func (s *Service) BackchannelLogout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		problem(w, http.StatusBadRequest, "bad-request", "Malformed request.")
		return
	}
	st, err := s.idp.get(ctx)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "idp-unavailable", "Cannot verify the logout token right now.")
		return
	}
	// Signature, issuer and audience are checked by the verifier. Expiry is checked below, since logout tokens
	// may omit "exp" and then must be recent instead.
	v := st.provider.Verifier(&oidc.Config{ClientID: s.cfg.ClientID, SkipExpiryCheck: true})
	idt, err := v.Verify(s.idp.ctx(ctx), r.PostForm.Get("logout_token"))
	if err != nil {
		s.audit(ctx, r, AuditEvent{Kind: "system", Action: "backchannel_logout", Result: "failed", Details: map[string]any{"reason": "invalid_token"}})
		problem(w, http.StatusBadRequest, "invalid-logout-token", "The logout token is not valid.")
		return
	}
	var c struct {
		Events map[string]json.RawMessage `json:"events"`
		Nonce  *string                    `json:"nonce"`
		SID    string                     `json:"sid"`
		Exp    int64                      `json:"exp"`
		Iat    int64                      `json:"iat"`
	}
	if err := idt.Claims(&c); err != nil {
		problem(w, http.StatusBadRequest, "invalid-logout-token", "The logout token is not valid.")
		return
	}
	now := s.opt.Now()
	_, hasEvent := c.Events[backchannelEvent]
	fresh := (c.Exp != 0 && now.Unix() <= c.Exp) || (c.Exp == 0 && c.Iat != 0 && now.Sub(time.Unix(c.Iat, 0)) < 5*time.Minute && time.Unix(c.Iat, 0).Sub(now) < time.Minute)
	if !hasEvent || c.Nonce != nil || (c.SID == "" && idt.Subject == "") || !fresh {
		s.audit(ctx, r, AuditEvent{Kind: "system", Action: "backchannel_logout", Result: "failed", Details: map[string]any{"reason": "claims"}})
		problem(w, http.StatusBadRequest, "invalid-logout-token", "The logout token is not valid.")
		return
	}
	var ended int64
	matchedBy := "sid"
	if c.SID != "" {
		ended, _ = s.q.DeleteSessionsByOIDCSid(ctx, &c.SID)
	} else {
		matchedBy = "sub"
		ended, _ = s.q.DeleteSessionsBySubject(ctx, db.DeleteSessionsBySubjectParams{OidcIssuer: s.cfg.IssuerURL, OidcSub: idt.Subject})
	}
	s.audit(ctx, r, AuditEvent{Kind: "system", Action: "backchannel_logout", Details: map[string]any{
		"sessions_ended": ended, "matched_by": matchedBy, "has_sub": idt.Subject != "", "token_age_s": now.Unix() - c.Iat,
	}})
	w.WriteHeader(http.StatusOK)
}

// ActorKind is the audit actor kind for a role.
func ActorKind(role string) string { return kindOf(role) }

func kindOf(role string) string {
	if role == RoleAdmin {
		return "admin"
	}
	return "user"
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, slug, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "about:blank#" + slug, "title": http.StatusText(status), "status": status, "detail": detail,
	})
}
