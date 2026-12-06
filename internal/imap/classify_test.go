package imap

import (
	"errors"
	"testing"

	goimap "github.com/emersion/go-imap/v2"
)

// Calling a temporary refusal "wrong password" would lock a user out of a mailbox whose password is fine.
func TestOnlyCredentialRefusalsAreAuthErrors(t *testing.T) {
	no := func(code goimap.ResponseCode, text string) error {
		return &goimap.Error{Type: goimap.StatusResponseTypeNo, Code: code, Text: text}
	}
	cases := []struct {
		name    string
		err     error
		wantAut bool
		wantRef bool
	}{
		{"wrong password", no(goimap.ResponseCodeAuthenticationFailed, "Authentication failed."), true, false},
		{"not authorised", no(goimap.ResponseCodeAuthorizationFailed, "denied"), true, false},
		{"account expired", no(goimap.ResponseCodeExpired, "password expired"), true, false},
		{"a bare NO, the way simple servers say wrong", no("", "Login failed"), true, false},
		{"too many connections", no("LIMIT", "Maximum number of connections from user+IP exceeded"), false, true},
		{"in use", no("INUSE", "mailbox busy"), false, true},
		{"unavailable", no(goimap.ResponseCodeUnavailable, "try later"), false, true},
		{"server bug", no(goimap.ResponseCodeServerBug, "oops"), false, true},
		{"contact admin", no("CONTACTADMIN", "account locked, see your admin"), false, true},
		{"BAD is a protocol problem", &goimap.Error{Type: goimap.StatusResponseTypeBad, Text: "syntax"}, false, false},
		{"not an IMAP answer at all", errors.New("connection reset"), false, false},
	}
	for _, c := range cases {
		got := classifyLogin(c.err)
		var ae *AuthError
		var sr *ServerRefusal
		var ce *ConnError
		isAuth := errors.As(got, &ae)
		isRef := errors.As(got, &sr)
		if isAuth != c.wantAut || isRef != c.wantRef || (!isAuth && !errors.As(got, &ce)) {
			t.Errorf("%s: got %T %v (auth=%v refusal=%v), want auth=%v refusal=%v and a ConnError otherwise", c.name, got, got, isAuth, isRef, c.wantAut, c.wantRef)
		}
		if isRef && sr.Text == "" {
			t.Errorf("%s: the server's text was lost", c.name)
		}
	}
}
