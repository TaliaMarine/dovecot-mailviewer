package auth_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// fakeIDP is a small OIDC provider that signs real tokens, so the code under test goes through the same
// verification it would with Authentik. It verifies PKCE, rotates refresh tokens like Authentik does, and
// has switches to misbehave.
type fakeIDP struct {
	t        *testing.T
	srv      *httptest.Server
	key      *rsa.PrivateKey
	otherKey *rsa.PrivateKey // for tokens signed by somebody else
	clientID string
	secret   string

	mu            sync.Mutex
	people        map[string]*person
	loginAs       string
	codes         map[string]*grant
	refresh       map[string]string // refresh token -> sub
	refreshCalls  int
	nextSID       int
	now           func() time.Time
	signWithOther bool          // sign the next id_tokens with the wrong key
	audience      string        // override aud
	badNonce      bool          // return a different nonce
	expired       bool          // issue already-expired tokens
	refreshStatus int           // when non-zero, the token endpoint answers refresh grants with this status
	omitRefresh   bool          // do not issue refresh tokens
	slowRefresh   time.Duration // delay refresh grants
	sidFor        map[string]string
}

type person struct {
	Email, Name string
	Groups      []string
}

type grant struct {
	sub, nonce, challenge, redirect string
	used                            bool
}

func newFakeIDP(t *testing.T, clientID, secret string) *fakeIDP {
	t.Helper()
	k1, _ := rsa.GenerateKey(rand.Reader, 2048)
	k2, _ := rsa.GenerateKey(rand.Reader, 2048)
	f := &fakeIDP{
		t: t, key: k1, otherKey: k2, clientID: clientID, secret: secret,
		people: map[string]*person{}, codes: map[string]*grant{}, refresh: map[string]string{}, sidFor: map[string]string{},
		now: time.Now,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /authorize", f.authorize)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /jwks", f.jwks)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIDP) issuer() string { return f.srv.URL }

func (f *fakeIDP) addPerson(sub, email, name string, groups ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.people[sub] = &person{Email: email, Name: name, Groups: groups}
}

func (f *fakeIDP) setGroups(sub string, groups ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.people[sub].Groups = groups
}

func (f *fakeIDP) discovery(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"issuer": f.issuer(), "authorization_endpoint": f.issuer() + "/authorize", "token_endpoint": f.issuer() + "/token",
		"jwks_uri": f.issuer() + "/jwks", "end_session_endpoint": f.issuer() + "/end-session",
		"id_token_signing_alg_values_supported": []string{"RS256"}, "response_types_supported": []string{"code"},
		"subject_types_supported": []string{"public"}, "code_challenge_methods_supported": []string{"S256"},
	})
}

func (f *fakeIDP) jwks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
}

// authorize signs in whoever `loginAs` names, and redirects back with a code. Real Authentik shows a form.
func (f *fakeIDP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		http.Error(w, "PKCE S256 required", http.StatusBadRequest)
		return
	}
	if q.Get("client_id") != f.clientID || q.Get("response_type") != "code" {
		http.Error(w, "bad client", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	code := fmt.Sprintf("code-%d", len(f.codes)+1)
	f.codes[code] = &grant{sub: f.loginAs, nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
	f.mu.Unlock()
	u, _ := url.Parse(q.Get("redirect_uri"))
	v := u.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (f *fakeIDP) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user, pass, ok := r.BasicAuth()
	if !ok {
		user, pass = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if user != f.clientID || pass != f.secret {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		g := f.codes[r.PostForm.Get("code")]
		if g == nil || g.used || g.redirect != r.PostForm.Get("redirect_uri") {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		g.used = true // a code works once
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		f.issue(w, g.sub, g.nonce, true)
	case "refresh_token":
		f.refreshCalls++
		if f.slowRefresh > 0 {
			f.mu.Unlock()
			time.Sleep(f.slowRefresh)
			f.mu.Lock()
		}
		if f.refreshStatus != 0 {
			oauthError(w, f.refreshStatus, "invalid_grant")
			return
		}
		sub, ok := f.refresh[r.PostForm.Get("refresh_token")]
		if !ok {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		delete(f.refresh, r.PostForm.Get("refresh_token")) // rotation: each refresh token works once
		f.issue(w, sub, "", true)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

// issue writes a token response. Caller holds mu.
func (f *fakeIDP) issue(w http.ResponseWriter, sub, nonce string, withRefresh bool) {
	p := f.people[sub]
	if p == nil {
		oauthError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	if f.sidFor[sub] == "" {
		f.nextSID++
		f.sidFor[sub] = fmt.Sprintf("sid-%s-%d", sub, f.nextSID)
	}
	now := f.now()
	exp := now.Add(time.Hour)
	if f.expired {
		exp = now.Add(-time.Minute)
	}
	aud := f.clientID
	if f.audience != "" {
		aud = f.audience
	}
	if f.badNonce {
		nonce = "not-the-nonce"
	}
	claims := map[string]any{
		"iss": f.issuer(), "sub": sub, "aud": aud, "exp": exp.Unix(), "iat": now.Unix(), "sid": f.sidFor[sub],
		"email": p.Email, "name": p.Name, "groups": p.Groups,
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	resp := map[string]any{"access_token": "at-" + sub, "token_type": "Bearer", "expires_in": 3600, "id_token": f.sign(claims)}
	if withRefresh && !f.omitRefresh {
		rt := fmt.Sprintf("rt-%s-%d", sub, len(f.refresh)+f.refreshCalls+int(now.UnixNano()%1000))
		f.refresh[rt] = sub
		resp["refresh_token"] = rt
	}
	writeJSON(w, resp)
}

func (f *fakeIDP) sign(claims map[string]any) string {
	key := f.key
	kid := "k1"
	if f.signWithOther {
		key, kid = f.otherKey, "k1" // same kid, different key: a forgery
	}
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
	if err != nil {
		f.t.Fatal(err)
	}
	s, err := jwt.Signed(sig).Claims(claims).Serialize()
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// logoutToken builds a back-channel logout token. mutate lets a test break it.
func (f *fakeIDP) logoutToken(sid, sub string, mutate func(map[string]any)) string {
	now := f.now()
	c := map[string]any{
		"iss": f.issuer(), "aud": f.clientID, "iat": now.Unix(), "exp": now.Add(2 * time.Minute).Unix(), "jti": fmt.Sprint(now.UnixNano()),
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}},
	}
	if sid != "" {
		c["sid"] = sid
	}
	if sub != "" {
		c["sub"] = sub
	}
	if mutate != nil {
		mutate(c)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sign(c)
}

func (f *fakeIDP) sid(sub string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sidFor[sub]
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
