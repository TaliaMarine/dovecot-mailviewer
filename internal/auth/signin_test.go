package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestSignInHappyPath(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if r := e.me(c); r.StatusCode != 401 {
		t.Fatalf("before sign-in /me = %d, want 401", r.StatusCode)
	}

	final := e.signIn(c, "sub-alice", "/m/inbox")
	if final.StatusCode != http.StatusFound || final.Header.Get("Location") != "/m/inbox" {
		t.Fatalf("callback: %d -> %q", final.StatusCode, final.Header.Get("Location"))
	}
	me := e.meJSON(c)
	if me.Role != "user" || me.Email != "alice@franking.test" || me.Name != "Alice Example" || !strings.HasPrefix(me.ID, "usr_") || me.CSRFToken == "" || me.MailboxConnected {
		t.Fatalf("me = %+v", me)
	}

	// The cookie: opaque, HttpOnly, SameSite=Lax, and not the value that is stored.
	var sc *http.Cookie
	for _, ck := range final.Cookies() {
		if ck.Name == "frk_session" {
			sc = ck
		}
	}
	if sc == nil || !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/" || sc.Secure || len(sc.Value) < 40 {
		t.Fatalf("session cookie = %+v", sc)
	}
	if e.count("select count(*) from sessions where id_hash = $1", []byte(sc.Value)) != 0 {
		t.Error("the raw cookie value is stored; only its hash should be")
	}
	// Tokens are stored sealed, never in the clear.
	var idEnc, rtEnc []byte
	if err := e.pool.QueryRow(context.Background(), "select id_token_enc, refresh_token_enc from sessions").Scan(&idEnc, &rtEnc); err != nil {
		t.Fatal(err)
	}
	if len(idEnc) == 0 || len(rtEnc) == 0 || strings.Contains(string(idEnc), "eyJ") || strings.Contains(string(rtEnc), "rt-sub-alice") {
		t.Error("tokens are missing or stored in plaintext")
	}
	if e.count("select count(*) from user_secrets where length(wrapped_dek) > 0") != 1 {
		t.Error("the user's data key was not created")
	}
	if !hasAudit(e.audits(), "login.success:ok") {
		t.Errorf("audit: %v", e.audits())
	}
}

func TestRolesFollowGroups(t *testing.T) {
	e := newEnv(t)
	bob := e.client()
	e.signIn(bob, "sub-bob", "")
	if r := e.meJSON(bob).Role; r != "admin" {
		t.Errorf("bob (mail-admins) is %q, want admin", r)
	}

	// carol belongs to no allowed group: she goes to the deny page and gets nothing.
	carol := e.client()
	final := e.signIn(carol, "sub-carol", "")
	if final.Header.Get("Location") != "/denied" {
		t.Fatalf("carol landed on %q, want /denied", final.Header.Get("Location"))
	}
	if r := e.me(carol); r.StatusCode != 401 {
		t.Errorf("carol has a session: /me = %d", r.StatusCode)
	}
	if e.count("select count(*) from users where email = 'carol@franking.test'") != 0 || e.count("select count(*) from sessions") != 1 {
		t.Error("a denied person must leave no user row or session behind")
	}
	if !hasAudit(e.audits(), "login.denied:denied") {
		t.Errorf("audit: %v", e.audits())
	}

	// She can still end her IdP session to try another account. Without a session the end-session request would
	// lack the id_token_hint IdPs insist on, so the denial leaves a sealed, single-use hint behind.
	r := e.do(carol, "POST", "/auth/logout", map[string]string{"Origin": e.base}, nil)
	var out struct {
		EndSessionURL string `json:"end_session_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&out)
	if r.StatusCode != 200 || mustQuery(t, out.EndSessionURL, "id_token_hint") == "" {
		t.Fatalf("denied logout: %d %q: the id_token_hint is missing", r.StatusCode, out.EndSessionURL)
	}
	r = e.do(carol, "POST", "/auth/logout", map[string]string{"Origin": e.base}, nil)
	out.EndSessionURL = ""
	_ = json.NewDecoder(r.Body).Decode(&out)
	if mustQuery(t, out.EndSessionURL, "id_token_hint") != "" {
		t.Error("the denied hint can be used twice")
	}
}

func TestTamperedDeniedHintIsIgnored(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-carol", "")
	u, _ := url.Parse(e.base)
	c.Jar.SetCookies(u, []*http.Cookie{{Name: "frk_denied", Value: "AAAA" + cookieValue(c, e.base, "frk_denied"), Path: "/"}})
	r := e.do(c, "POST", "/auth/logout", map[string]string{"Origin": e.base}, nil)
	var out struct {
		EndSessionURL string `json:"end_session_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&out)
	if r.StatusCode != 200 || mustQuery(t, out.EndSessionURL, "id_token_hint") != "" {
		t.Errorf("a tampered hint was trusted or caused an error: %d %q", r.StatusCode, out.EndSessionURL)
	}
}

func TestUnauthenticatedRequestsAreRefused(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]*http.Client{"no cookie": e.client(), "garbage cookie": func() *http.Client {
		c := e.client()
		u, _ := url.Parse(e.base)
		c.Jar.SetCookies(u, []*http.Cookie{{Name: "frk_session", Value: strings.Repeat("A", 43), Path: "/"}})
		return c
	}()} {
		r := e.me(c)
		if r.StatusCode != 401 || r.Header.Get("Content-Type") != "application/problem+json" || r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.Header.Get("Content-Type"))
		}
		var p struct{ Type string }
		_ = json.NewDecoder(r.Body).Decode(&p)
		if p.Type != "about:blank#unauthenticated" {
			t.Errorf("%s: problem type %q", name, p.Type)
		}
	}
	// The public operation stays public.
	if r := e.do(e.client(), "GET", "/api/v1/meta", nil, nil); r.StatusCode != 200 {
		t.Errorf("/meta = %d", r.StatusCode)
	}
}

func TestOpenRedirectIsBlocked(t *testing.T) {
	e := newEnv(t)
	for _, evil := range []string{"//evil.example/x", "https://evil.example", "/\\evil.example"} {
		c := e.client()
		if loc := e.signIn(c, "sub-alice", evil).Header.Get("Location"); loc != "/" {
			t.Errorf("return=%q redirected to %q, want /", evil, loc)
		}
	}
}

func TestSigningInAgainEndsThePreviousSession(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	old := e.count("select count(*) from sessions")
	first := cookieValue(c, e.base, "frk_session")
	e.signIn(c, "sub-alice", "")
	second := cookieValue(c, e.base, "frk_session")
	if first == second {
		t.Fatal("the session cookie did not change at sign-in")
	}
	if old != 1 || e.count("select count(*) from sessions") != 1 {
		t.Errorf("the previous session survived a new sign-in (session fixation): %d -> %d", old, e.count("select count(*) from sessions"))
	}
	// An attacker's pre-set cookie is not adopted either.
	e.pool.Exec(context.Background(), "delete from sessions")
	attacker := e.client()
	u, _ := url.Parse(e.base)
	attacker.Jar.SetCookies(u, []*http.Cookie{{Name: "frk_session", Value: "attacker-chosen-value-attacker-chosen-value", Path: "/"}})
	e.signIn(attacker, "sub-alice", "")
	if v := cookieValue(attacker, e.base, "frk_session"); v == "attacker-chosen-value-attacker-chosen-value" {
		t.Error("a pre-set session cookie was accepted")
	}
}

func TestCallbackRejectsForgeries(t *testing.T) {
	cases := []struct {
		name   string
		tweak  func(*env)
		reason string
	}{
		{"id_token signed by someone else", func(e *env) { e.idp.signWithOther = true }, "id_token_invalid"},
		{"wrong audience", func(e *env) { e.idp.audience = "another-app" }, "id_token_invalid"},
		{"expired id_token", func(e *env) { e.idp.expired = true }, "id_token_invalid"},
		{"nonce replayed from another login", func(e *env) { e.idp.badNonce = true }, "nonce_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			tc.tweak(e)
			c := e.client()
			final := e.signIn(c, "sub-alice", "")
			if final.Header.Get("Location") != "/signin-failed" {
				t.Fatalf("landed on %q, want /signin-failed", final.Header.Get("Location"))
			}
			if e.me(c).StatusCode != 401 || e.count("select count(*) from sessions") != 0 || e.count("select count(*) from users") != 0 {
				t.Error("a forged sign-in left a user or session behind")
			}
			if !strings.Contains(e.logs.String(), "reason="+tc.reason) {
				t.Errorf("log does not name the reason %s:\n%s", tc.reason, e.logs.String())
			}
			if !hasAudit(e.audits(), "login.failure:failed") {
				t.Errorf("audit: %v", e.audits())
			}
			if strings.Contains(final.Header.Get("Location"), tc.reason) {
				t.Error("the failure reason leaked to the browser")
			}
		})
	}
}

func TestCallbackNeedsItsOwnLoginState(t *testing.T) {
	e := newEnv(t)
	// A callback with a valid-looking code but no login cookie: someone else's flow, or a replay.
	c := e.client()
	e.idp.mu.Lock()
	e.idp.loginAs = "sub-alice"
	e.idp.mu.Unlock()
	r1 := e.do(c, "GET", "/auth/login", nil, nil)
	authz := e.get(c, r1.Header.Get("Location"))
	callback := authz.Header.Get("Location")

	fresh := e.client() // no login cookie
	if loc := e.get(fresh, callback).Header.Get("Location"); loc != "/signin-failed" {
		t.Errorf("callback without login state landed on %q", loc)
	}
	// The same flow, with the wrong state.
	u, _ := url.Parse(callback)
	q := u.Query()
	q.Set("state", "forged")
	u.RawQuery = q.Encode()
	if loc := e.get(c, u.String()).Header.Get("Location"); loc != "/signin-failed" {
		t.Errorf("callback with a forged state landed on %q", loc)
	}
	// The login cookie is single use: even the genuine callback fails after that attempt.
	if loc := e.get(c, callback).Header.Get("Location"); loc != "/signin-failed" {
		t.Errorf("the login cookie was reusable: landed on %q", loc)
	}
	if e.count("select count(*) from sessions") != 0 {
		t.Error("a session was created")
	}
}

func TestIdPErrorsAreHandled(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	r1 := e.do(c, "GET", "/auth/login", nil, nil)
	state := mustQuery(t, r1.Header.Get("Location"), "state")
	cb := e.base + "/auth/callback?error=access_denied&state=" + url.QueryEscape(state)
	if loc := e.get(c, cb).Header.Get("Location"); loc != "/denied" {
		t.Errorf("access_denied landed on %q, want /denied", loc)
	}
	c2 := e.client()
	r1 = e.do(c2, "GET", "/auth/login", nil, nil)
	state = mustQuery(t, r1.Header.Get("Location"), "state")
	cb = e.base + "/auth/callback?error=server_error&state=" + url.QueryEscape(state)
	if loc := e.get(c2, cb).Header.Get("Location"); loc != "/signin-failed" {
		t.Errorf("server_error landed on %q, want /signin-failed", loc)
	}
}

func TestLoginWhenTheIdPIsDown(t *testing.T) {
	e := newEnv(t)
	e.idp.srv.Close()
	r := e.do(e.client(), "GET", "/auth/login", nil, nil)
	if r.StatusCode != 503 || r.Header.Get("Content-Type") != "application/problem+json" {
		t.Errorf("IdP down: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
}

func cookieValue(c *http.Client, base, name string) string {
	u, _ := url.Parse(base)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == name {
			return ck.Value
		}
	}
	return ""
}

func mustQuery(t *testing.T, rawURL, key string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get(key)
}
