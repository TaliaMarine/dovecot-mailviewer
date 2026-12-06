package auth_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCSRFProtectsStateChangingRequests(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	tok := e.meJSON(c).CSRFToken

	post := func(h map[string]string) int { return e.do(c, "POST", "/api/v1/echo", h, nil).StatusCode }
	good := map[string]string{"Origin": e.base, "X-CSRF-Token": tok}

	if got := post(good); got != 200 {
		t.Fatalf("a correct request got %d", got)
	}
	bad := map[string]map[string]string{
		"no token":                     {"Origin": e.base},
		"wrong token":                  {"Origin": e.base, "X-CSRF-Token": tok[:len(tok)-1] + "x"},
		"another origin":               {"Origin": "https://evil.example", "X-CSRF-Token": tok},
		"same host, wrong port":        {"Origin": "http://127.0.0.1:1", "X-CSRF-Token": tok},
		"null origin":                  {"Origin": "null", "X-CSRF-Token": tok},
		"no origin, no fetch metadata": {"X-CSRF-Token": tok},
		"cross-site fetch metadata":    {"Sec-Fetch-Site": "cross-site", "X-CSRF-Token": tok},
		"empty token":                  {"Origin": e.base, "X-CSRF-Token": ""},
	}
	for name, h := range bad {
		if got := post(h); got != 403 {
			t.Errorf("%s: got %d, want 403", name, got)
		}
	}
	// Same-origin Fetch Metadata is an acceptable substitute for Origin.
	if got := post(map[string]string{"Sec-Fetch-Site": "same-origin", "X-CSRF-Token": tok}); got != 200 {
		t.Errorf("same-origin fetch metadata: got %d", got)
	}
	// Reads need no token.
	if e.me(c).StatusCode != 200 {
		t.Error("GET needs no CSRF token")
	}
	if !hasAudit(e.audits(), "csrf.rejected:denied") {
		t.Errorf("rejections are not audited: %v", e.audits())
	}
	// Another user's token does not work on this session.
	other := e.client()
	e.signIn(other, "sub-bob", "")
	if got := post(map[string]string{"Origin": e.base, "X-CSRF-Token": e.meJSON(other).CSRFToken}); got != 403 {
		t.Errorf("bob's CSRF token worked on alice's session: %d", got)
	}
}

func TestIdleAndAbsoluteTimeouts(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")

	// Activity keeps a session alive past the idle timeout...
	for i := 0; i < 3; i++ {
		e.clock.Advance(7 * time.Hour)
		if e.me(c).StatusCode != 200 {
			t.Fatalf("session ended after %dh of regular activity", (i+1)*7)
		}
	}
	// ...but a gap longer than the idle timeout ends it.
	e.clock.Advance(9 * time.Hour)
	if e.me(c).StatusCode != 401 {
		t.Error("session survived 9h of inactivity")
	}
	if e.count("select count(*) from sessions") != 0 {
		t.Error("an expired session was not deleted")
	}

	// The absolute timeout ends even an active session: here a request every 6 hours, never idle for long.
	c2 := e.client()
	e.signIn(c2, "sub-alice", "")
	for elapsed := 6; elapsed < 7*24; elapsed += 6 {
		e.clock.Advance(6 * time.Hour)
		if e.me(c2).StatusCode != 200 {
			t.Fatalf("an active session ended after %dh, before the 7-day cap", elapsed)
		}
	}
	e.clock.Advance(6 * time.Hour) // 7 days exactly has passed, plus the first request after it
	e.clock.Advance(time.Minute)
	if e.me(c2).StatusCode != 401 {
		t.Error("an active session outlived the 7-day absolute timeout")
	}
}

func TestGroupChangesTakeEffectAtTheNextRecheck(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	rt1 := e.refreshTokenFor("sub-alice")

	// Within the recheck window nothing is asked of the IdP, even if the groups changed.
	e.idp.setGroups("sub-alice", "mail-admins")
	e.clock.Advance(10 * time.Minute)
	if e.meJSON(c).Role != "user" || e.idp.refreshCalls != 0 {
		t.Fatalf("re-read the groups too early (calls=%d)", e.idp.refreshCalls)
	}
	// Past the window, promotion is picked up and the refresh token rotates.
	e.clock.Advance(10 * time.Minute)
	if got := e.meJSON(c).Role; got != "admin" {
		t.Fatalf("promotion not picked up: role %q", got)
	}
	if e.idp.refreshCalls != 1 || e.refreshTokenFor("sub-alice") == rt1 {
		t.Errorf("refresh calls=%d, token rotated=%v", e.idp.refreshCalls, e.refreshTokenFor("sub-alice") != rt1)
	}
	if !hasAudit(e.audits(), "role.changed:ok") {
		t.Errorf("a role change must be audited: %v", e.audits())
	}

	// Removal from every group ends access completely, for every session of that person.
	second := e.client()
	e.signIn(second, "sub-alice", "")
	e.idp.setGroups("sub-alice")
	e.clock.Advance(16 * time.Minute)
	if e.me(c).StatusCode != 401 {
		t.Error("someone removed from all groups kept their session")
	}
	if e.me(second).StatusCode != 401 || e.count("select count(*) from sessions") != 0 {
		t.Error("their other sessions survived")
	}
	if !hasAudit(e.audits(), "session.revoked:left_group") {
		t.Errorf("audit: %v", e.audits())
	}
}

func TestDemotionFromAdminToUser(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-bob", "")
	e.idp.setGroups("sub-bob", "mail-users")
	e.clock.Advance(16 * time.Minute)
	if got := e.meJSON(c).Role; got != "user" {
		t.Errorf("bob lost mail-admins but is still %q", got)
	}
}

func TestIdPRevokingTheSessionEndsIt(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	e.idp.refreshStatus = 400 // invalid_grant: revoked, or the user was disabled at the IdP
	e.clock.Advance(16 * time.Minute)
	if e.me(c).StatusCode != 401 {
		t.Error("a refresh the IdP refused did not end the session")
	}
}

func TestIdPOutageIsToleratedBrieflyThenFailsClosed(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	e.idp.refreshStatus = 503 // not a verdict on the session: the IdP is unwell
	e.clock.Advance(16 * time.Minute)
	if e.me(c).StatusCode != 200 {
		t.Fatal("a short IdP outage logged people out")
	}
	e.clock.Advance(30 * time.Minute)
	if e.me(c).StatusCode != 200 {
		t.Fatal("session ended before the grace period")
	}
	e.clock.Advance(2 * time.Hour) // now far past due, with the IdP still unable to confirm
	if e.me(c).StatusCode != 401 {
		t.Error("access outlived its authority: the session must end after a long outage")
	}
	// When the IdP comes back, signing in works again.
	e.idp.refreshStatus = 0
	c2 := e.client()
	e.signIn(c2, "sub-alice", "")
	if e.me(c2).StatusCode != 200 {
		t.Error("cannot sign in after the outage")
	}
}

func TestConcurrentRequestsSpendTheRefreshTokenOnce(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	e.idp.slowRefresh = 150 * time.Millisecond
	e.clock.Advance(16 * time.Minute)

	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- e.me(c).StatusCode }()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != 200 {
			t.Errorf("a concurrent request failed with %d: the rotating refresh token was spent twice", code)
		}
	}
	if e.idp.refreshCalls != 1 {
		t.Errorf("the IdP saw %d refresh calls, want exactly 1", e.idp.refreshCalls)
	}
}

func TestSessionWithoutRefreshTokenKeepsWorking(t *testing.T) {
	e := newEnv(t)
	e.idp.omitRefresh = true
	c := e.client()
	e.signIn(c, "sub-alice", "")
	e.clock.Advance(20 * time.Minute)
	if e.me(c).StatusCode != 200 {
		t.Error("a session without a refresh token was ended at the recheck")
	}
	if !strings.Contains(e.logs.String(), "cannot re-check groups") {
		t.Error("the missing refresh token should be logged")
	}
}

func TestDisabledUsersAreLockedOut(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	e.pool.Exec(t.Context(), "update users set status = 'disabled'")
	if e.me(c).StatusCode != 401 {
		t.Error("a disabled user's session still works")
	}
	if loc := e.signIn(e.client(), "sub-alice", "").Header.Get("Location"); loc != "/denied" {
		t.Errorf("a disabled user could sign in: %q", loc)
	}
}

func TestLogout(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	tok := e.meJSON(c).CSRFToken

	if r := e.do(c, "POST", "/auth/logout", map[string]string{"Origin": e.base}, nil); r.StatusCode != 403 {
		t.Errorf("logout without a CSRF token got %d", r.StatusCode)
	}
	if e.me(c).StatusCode != 200 {
		t.Fatal("a rejected logout ended the session")
	}
	r := e.do(c, "POST", "/auth/logout", map[string]string{"Origin": e.base, "X-CSRF-Token": tok}, nil)
	if r.StatusCode != 200 {
		t.Fatalf("logout got %d", r.StatusCode)
	}
	var body struct {
		EndSessionURL string `json:"end_session_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	u, err := url.Parse(body.EndSessionURL)
	if err != nil || !strings.HasPrefix(body.EndSessionURL, e.idp.issuer()+"/end-session?") ||
		u.Query().Get("id_token_hint") == "" || u.Query().Get("post_logout_redirect_uri") != e.base+"/" || u.Query().Get("client_id") != "frk-test" {
		t.Errorf("end_session_url = %q", body.EndSessionURL)
	}
	if e.me(c).StatusCode != 401 || e.count("select count(*) from sessions") != 0 {
		t.Error("the session survived logout")
	}
	// Logging out again is harmless, and still says where to end the IdP session (someone who was denied
	// needs that to switch account), but without an id_token_hint because there is no session to take it from.
	r = e.do(c, "POST", "/auth/logout", map[string]string{"Origin": e.base}, nil)
	var again struct {
		EndSessionURL string `json:"end_session_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&again)
	if r.StatusCode != 200 || !strings.HasPrefix(again.EndSessionURL, e.idp.issuer()+"/end-session?") || strings.Contains(again.EndSessionURL, "id_token_hint") {
		t.Errorf("second logout: %d %q", r.StatusCode, again.EndSessionURL)
	}
	if r := e.do(c, "POST", "/auth/logout", map[string]string{"Origin": "https://evil.example"}, nil); r.StatusCode != 403 {
		t.Errorf("a foreign Origin was accepted on logout without a session: %d", r.StatusCode)
	}
	if !hasAudit(e.audits(), "logout:ok") {
		t.Errorf("audit: %v", e.audits())
	}
}

func TestBackchannelLogout(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.client(), e.client()
	e.signIn(alice, "sub-alice", "")
	e.signIn(bob, "sub-bob", "")
	form := func(tok string) *http.Response {
		return e.do(e.client(), "POST", "/auth/backchannel-logout", map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
			strings.NewReader(url.Values{"logout_token": {tok}}.Encode()))
	}

	rejected := map[string]string{
		"not a token": "garbage",
		"signed by others": func() string {
			e.idp.signWithOther = true
			defer func() { e.idp.signWithOther = false }()
			return e.idp.logoutToken(e.idp.sid("sub-alice"), "", nil)
		}(),
		"has a nonce":    e.idp.logoutToken(e.idp.sid("sub-alice"), "", func(c map[string]any) { c["nonce"] = "n" }),
		"wrong event":    e.idp.logoutToken(e.idp.sid("sub-alice"), "", func(c map[string]any) { c["events"] = map[string]any{"other": map[string]any{}} }),
		"no sid or sub":  e.idp.logoutToken("", "", nil),
		"expired":        e.idp.logoutToken(e.idp.sid("sub-alice"), "", func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }),
		"wrong audience": e.idp.logoutToken(e.idp.sid("sub-alice"), "", func(c map[string]any) { c["aud"] = "other" }),
	}
	for name, tok := range rejected {
		if r := form(tok); r.StatusCode != 400 {
			t.Errorf("%s: got %d, want 400", name, r.StatusCode)
		}
	}
	if e.me(alice).StatusCode != 200 || e.me(bob).StatusCode != 200 {
		t.Fatal("a rejected logout token ended a session")
	}

	if r := form(e.idp.logoutToken(e.idp.sid("sub-alice"), "", nil)); r.StatusCode != 200 {
		t.Fatalf("valid logout token got %d", r.StatusCode)
	}
	if e.me(alice).StatusCode != 401 {
		t.Error("alice's session survived her logout at the IdP")
	}
	if e.me(bob).StatusCode != 200 {
		t.Error("bob was logged out by alice's logout token")
	}
	// A token with only a subject ends all of that person's sessions.
	if r := form(e.idp.logoutToken("", "sub-bob", nil)); r.StatusCode != 200 || e.me(bob).StatusCode != 401 {
		t.Error("a logout token naming a subject did not end the session")
	}
	if !hasAudit(e.audits(), "backchannel_logout:ok") || !hasAudit(e.audits(), "backchannel_logout:failed") {
		t.Errorf("audit: %v", e.audits())
	}
}

// refreshTokenFor returns the sealed refresh token bytes of the person's newest session, as a comparable string.
func (e *env) refreshTokenFor(sub string) string {
	e.t.Helper()
	var b []byte
	err := e.pool.QueryRow(t0(e.t), "select s.refresh_token_enc from sessions s join users u on u.id = s.user_id where u.oidc_sub = $1 order by s.created_at desc limit 1", sub).Scan(&b)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}
