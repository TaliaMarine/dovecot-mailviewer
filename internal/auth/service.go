package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

// Options carries what the auth service borrows from the rest of the process. Everything is optional.
type Options struct {
	// ClientIP resolves the caller's address (it knows about trusted proxies). Defaults to RemoteAddr.
	ClientIP func(*http.Request) string
	// RequestID returns the id of the current request for audit rows.
	RequestID func(context.Context) string
	// HTTPClient talks to the IdP. Tests inject one.
	HTTPClient *http.Client
	// Now is the clock. Tests inject one.
	Now func() time.Time
}

// Service is the auth subsystem: sign-in, sessions, CSRF, logout.
type Service struct {
	cfg  Config
	pool *pgxpool.Pool
	q    *db.Queries
	keys *crypto.Keyring
	idp  *idp
	log  *slog.Logger
	opt  Options
}

// NewService validates the configuration and builds the service. It does not contact the IdP.
func NewService(cfg Config, pool *pgxpool.Pool, keys *crypto.Keyring, log *slog.Logger, opt Options) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.ClientIP == nil {
		opt.ClientIP = func(r *http.Request) string { return r.RemoteAddr }
	}
	if opt.RequestID == nil {
		opt.RequestID = func(context.Context) string { return "" }
	}
	return &Service{cfg: cfg, pool: pool, q: db.New(pool), keys: keys, idp: newIDP(cfg, opt.HTTPClient), log: log, opt: opt}, nil
}

// Config returns the validated configuration.
func (s *Service) Config() Config { return s.cfg }

// CheckIdP reports whether the IdP can be reached and discovered. /readyz uses it.
func (s *Service) CheckIdP(ctx context.Context) error {
	_, err := s.idp.get(ctx)
	return err
}

// Session is an authenticated browser session.
type Session struct {
	hash      []byte
	User      db.User
	CSRF      string // the token the SPA echoes in X-CSRF-Token
	ExpiresAt time.Time
	lastSeen  time.Time
	checkedAt time.Time
}

type ctxKey struct{}

// WithSession stores a session in a context, and FromContext reads it back.
func WithSession(ctx context.Context, sess *Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, sess)
}

// FromContext returns the session of an authenticated request.
func FromContext(ctx context.Context) (*Session, bool) {
	s, ok := ctx.Value(ctxKey{}).(*Session)
	return s, ok && s != nil
}

// Errors returned by Authenticate. Callers answer 401 for all of them and say nothing more.
var (
	ErrNoSession = errors.New("auth: no valid session")
	ErrCSRF      = errors.New("auth: csrf check failed")
)

// ---- tokens ---------------------------------------------------------------------------------

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system random source failing is not recoverable
	}
	return b
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func hashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

// ---- creating sessions ------------------------------------------------------------------------

type identity struct {
	Subject, Email, Name, SID string
	Groups                    []string
	RawIDToken, RefreshToken  string
}

// startSession creates or updates the user, makes sure they have a data key, and opens a session. The cookie
// value is returned once and never stored: only its SHA-256 is.
func (s *Service) startSession(ctx context.Context, r *http.Request, id identity, role string) (cookie string, user db.User, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", db.User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := s.q.WithTx(tx)

	name := id.Name
	if name == "" {
		name = id.Email
	}
	user, err = q.UpsertUser(ctx, db.UpsertUserParams{
		OidcIssuer: s.cfg.IssuerURL, OidcSub: id.Subject, Email: nullable(id.Email), DisplayName: nullable(name), Role: role,
	})
	if err != nil {
		return "", db.User{}, fmt.Errorf("upsert user: %w", err)
	}
	if user.Status != "active" {
		return "", user, ErrNotAllowed
	}

	sec, err := q.GetUserSecret(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		_, wrapped, kerr := s.keys.NewDEK(user.ID)
		if kerr != nil {
			return "", user, kerr
		}
		if err = q.CreateUserSecret(ctx, db.CreateUserSecretParams{UserID: user.ID, WrappedDek: wrapped}); err != nil {
			return "", user, err
		}
		sec, err = q.GetUserSecret(ctx, user.ID) // the winner's key, if two first sign-ins raced
	}
	if err != nil {
		return "", user, err
	}
	dek, err := s.keys.UnwrapDEK(user.ID, sec.WrappedDek)
	if err != nil {
		return "", user, fmt.Errorf("unwrap data key: %w", err)
	}

	var idEnc, refEnc []byte
	if id.RawIDToken != "" {
		if idEnc, err = s.keys.Seal(dek, user.ID, "id-token", []byte(id.RawIDToken)); err != nil {
			return "", user, err
		}
	}
	if id.RefreshToken != "" {
		if refEnc, err = s.keys.Seal(dek, user.ID, "refresh-token", []byte(id.RefreshToken)); err != nil {
			return "", user, err
		}
	}

	token := b64(randomBytes(32))
	var ip *netip.Addr
	if a, perr := netip.ParseAddr(s.opt.ClientIP(r)); perr == nil {
		ip = &a
	}
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	err = q.CreateSession(ctx, db.CreateSessionParams{
		IDHash: hashToken(token), UserID: user.ID, OidcSid: nullable(id.SID), CsrfSecret: randomBytes(32),
		IDTokenEnc: idEnc, RefreshTokenEnc: refEnc,
		ExpiresAt: s.opt.Now().Add(s.cfg.AbsoluteTimeout), Ip: ip, UserAgent: nullable(ua), Now: s.opt.Now(),
	})
	if err != nil {
		return "", user, fmt.Errorf("create session: %w", err)
	}
	return token, user, tx.Commit(ctx)
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Service) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cfg.SessionCookie(), Value: token, Path: "/", HttpOnly: true, Secure: s.cfg.Secure(),
		SameSite: http.SameSiteLaxMode, MaxAge: int(s.cfg.AbsoluteTimeout.Seconds()),
	})
}

func (s *Service) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// ---- authenticating requests ------------------------------------------------------------------

// Authenticate resolves the session cookie of a request. It enforces idle and absolute timeouts, the user's
// status, and re-reads the user's groups from the IdP when they are stale.
func (s *Service) Authenticate(r *http.Request) (*Session, error) {
	c, err := r.Cookie(s.cfg.SessionCookie())
	if err != nil || c.Value == "" {
		return nil, ErrNoSession
	}
	ctx := r.Context()
	hash := hashToken(c.Value)
	row, err := s.q.GetSession(ctx, hash)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.ErrorContext(ctx, "load session", "error", err)
		}
		return nil, ErrNoSession
	}
	now := s.opt.Now()
	sess := &Session{
		hash: hash, User: row.User, ExpiresAt: row.Session.ExpiresAt,
		CSRF: b64(row.Session.CsrfSecret), lastSeen: row.Session.LastSeenAt, checkedAt: row.Session.GroupsCheckedAt,
	}
	if now.After(row.Session.ExpiresAt) || now.Sub(row.Session.LastSeenAt) > s.cfg.IdleTimeout {
		_ = s.q.DeleteSession(ctx, hash)
		return nil, ErrNoSession
	}
	if row.User.Status != "active" {
		_ = s.q.DeleteSession(ctx, hash)
		return nil, ErrNoSession
	}
	if now.Sub(sess.checkedAt) > s.cfg.GroupsRecheck {
		if err := s.revalidate(ctx, r, sess); err != nil {
			return nil, err
		}
	}
	if now.Sub(sess.lastSeen) > time.Minute { // not on every request: it is a write
		_ = s.q.TouchSession(ctx, db.TouchSessionParams{IDHash: hash, LastSeenAt: now})
	}
	return sess, nil
}

// revalidate asks the IdP for fresh groups with the stored refresh token. The IdP is the authority: someone
// removed from the group loses access here, within GroupsRecheck, without signing out.
func (s *Service) revalidate(ctx context.Context, r *http.Request, sess *Session) error {
	st, err := s.idp.get(ctx)
	if err != nil {
		return s.revalidateUnavailable(ctx, s.q, nil, sess, err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.q.WithTx(tx)

	// Serialise on the session row: another request may have refreshed while we waited.
	locked, err := q.LockSession(ctx, sess.hash)
	if err != nil {
		return ErrNoSession
	}
	if s.opt.Now().Sub(locked.GroupsCheckedAt) <= s.cfg.GroupsRecheck {
		sess.checkedAt = locked.GroupsCheckedAt
		return nil
	}
	if len(locked.RefreshTokenEnc) == 0 {
		// No refresh token (the IdP did not grant offline access): groups cannot be re-read. Keep the
		// session, bounded by the absolute timeout, and say so once per window.
		s.log.WarnContext(ctx, "cannot re-check groups: session has no refresh token", "user_id", sess.User.ID)
		return nil
	}
	sec, err := q.GetUserSecret(ctx, sess.User.ID)
	if err != nil {
		return err
	}
	dek, err := s.keys.UnwrapDEK(sess.User.ID, sec.WrappedDek)
	if err != nil {
		return err
	}
	rt, err := s.keys.Open(dek, sess.User.ID, "refresh-token", locked.RefreshTokenEnc)
	if err != nil {
		return err
	}

	tok, err := st.oauth.TokenSource(s.idp.ctx(ctx), &oauth2.Token{RefreshToken: string(rt)}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode >= 400 && re.Response.StatusCode < 500 {
			// The IdP says this session is over (revoked, expired, user disabled).
			_ = q.DeleteSession(ctx, sess.hash)
			_ = tx.Commit(ctx)
			s.audit(ctx, r, AuditEvent{Actor: &sess.User.ID, Kind: "system", Action: "session.revoked", Result: "idp_refused"})
			return ErrNoSession
		}
		return s.revalidateUnavailable(ctx, q, tx, sess, err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return s.revalidateUnavailable(ctx, q, tx, sess, errors.New("refresh returned no id_token"))
	}
	idt, err := st.verifier.Verify(s.idp.ctx(ctx), rawID)
	if err != nil {
		return s.revalidateUnavailable(ctx, q, tx, sess, err)
	}
	var all map[string]any
	if err := idt.Claims(&all); err != nil {
		return err
	}
	role, ok := s.cfg.MapRole(groupsFrom(all[s.cfg.RoleClaim]))
	if !ok {
		_, _ = q.DeleteSessionsByUser(ctx, sess.User.ID) // not just this session: they may not use the app at all
		_ = tx.Commit(ctx)
		s.audit(ctx, r, AuditEvent{Actor: &sess.User.ID, Kind: "system", Action: "session.revoked", Result: "left_group"})
		return ErrNoSession
	}
	if role != sess.User.Role {
		if err := q.SetUserRole(ctx, db.SetUserRoleParams{ID: sess.User.ID, Role: role}); err != nil {
			return err
		}
		s.audit(ctx, r, AuditEvent{Actor: &sess.User.ID, Kind: "system", Action: "role.changed", Object: sess.User.Role + "->" + role})
		sess.User.Role = role
	}
	var idEnc, refEnc []byte
	if idEnc, err = s.keys.Seal(dek, sess.User.ID, "id-token", []byte(rawID)); err != nil {
		return err
	}
	if tok.RefreshToken != "" { // rotated
		if refEnc, err = s.keys.Seal(dek, sess.User.ID, "refresh-token", []byte(tok.RefreshToken)); err != nil {
			return err
		}
	}
	if err := q.SetSessionTokens(ctx, db.SetSessionTokensParams{IDHash: sess.hash, IDTokenEnc: idEnc, RefreshTokenEnc: refEnc, Now: s.opt.Now()}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	sess.checkedAt = s.opt.Now()
	return nil
}

// revalidateUnavailable handles an IdP that cannot be asked right now. A short outage must not log everyone
// out, but access must not outlive its authority for long either: after an hour overdue, fail closed.
//
// q must be the queries of the transaction that holds the session row lock, when there is one: deleting through
// another connection would wait on our own lock forever. tx may be nil when no transaction is open yet.
func (s *Service) revalidateUnavailable(ctx context.Context, q *db.Queries, tx pgx.Tx, sess *Session, cause error) error {
	overdue := s.opt.Now().Sub(sess.checkedAt) - s.cfg.GroupsRecheck
	if overdue > time.Hour {
		s.log.ErrorContext(ctx, "group re-check failing for over an hour: ending session", "user_id", sess.User.ID, "error", cause)
		_ = q.DeleteSession(ctx, sess.hash)
		if tx != nil {
			_ = tx.Commit(ctx)
		}
		return ErrNoSession
	}
	s.log.WarnContext(ctx, "cannot re-check groups; keeping the session for now", "user_id", sess.User.ID, "error", cause)
	return nil
}

// CheckCSRF protects state-changing requests (02 §1): the Origin must be ours, and the X-CSRF-Token header
// must match the session's secret. A request with neither Origin nor Fetch Metadata did not come from our SPA.
func (s *Service) CheckCSRF(r *http.Request, sess *Session) error {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return nil
	}
	if o := r.Header.Get("Origin"); o != "" {
		if o != s.cfg.Origin() {
			return ErrCSRF
		}
	} else if r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		return ErrCSRF
	}
	got := r.Header.Get("X-CSRF-Token")
	if len(got) == 0 || subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) != 1 {
		return ErrCSRF
	}
	return nil
}

// ---- helpers shared by the handlers --------------------------------------------------------------

type loginState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Return   string `json:"r"`
	Expires  int64  `json:"e"`
}

func (s *Service) sealLogin(ls loginState) (string, error) {
	b, _ := json.Marshal(ls)
	sealed, err := s.keys.SealMaster("login", b)
	return b64(sealed), err
}

// keepDeniedHint remembers the ID token of someone we are about to turn away. It is sealed, HttpOnly and only
// used to build the end-session URL of Logout. It is not a session: it grants nothing.
func (s *Service) keepDeniedHint(w http.ResponseWriter, rawIDToken string) {
	sealed, err := s.keys.SealMaster("denied-hint", []byte(rawIDToken))
	if err != nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cfg.DeniedCookie(), Value: b64(sealed), Path: "/", HttpOnly: true, Secure: s.cfg.Secure(),
		SameSite: http.SameSiteLaxMode, MaxAge: 900,
	})
}

// takeDeniedHint reads and clears that cookie. A cookie that does not verify gives no hint, and no error.
func (s *Service) takeDeniedHint(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(s.cfg.DeniedCookie())
	if err != nil {
		return ""
	}
	s.clearCookie(w, s.cfg.DeniedCookie())
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return ""
	}
	plain, err := s.keys.OpenMaster("denied-hint", raw)
	if err != nil {
		return ""
	}
	return string(plain)
}

func (s *Service) openLogin(r *http.Request) (loginState, error) {
	var ls loginState
	c, err := r.Cookie(s.cfg.LoginCookie())
	if err != nil {
		return ls, errors.New("no login cookie")
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return ls, errors.New("malformed login cookie")
	}
	plain, err := s.keys.OpenMaster("login", raw)
	if err != nil {
		return ls, errors.New("login cookie does not verify")
	}
	if err := json.Unmarshal(plain, &ls); err != nil {
		return ls, err
	}
	if s.opt.Now().Unix() > ls.Expires {
		return ls, errors.New("login attempt expired")
	}
	return ls, nil
}
