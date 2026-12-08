package auth

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	u, _ := url.Parse("http://localhost:8080")
	return Config{
		BaseURL: u, IssuerURL: "http://idp.test/", ClientID: "frk", ClientSecret: "s3cret",
		RoleClaim: "groups", AdminGroups: []string{"mail-admins"}, UserGroups: []string{"mail-users"},
		IdleTimeout: 8 * time.Hour, AbsoluteTimeout: 7 * 24 * time.Hour, GroupsRecheck: 15 * time.Minute,
	}
}

func TestMapRole(t *testing.T) {
	c := testConfig()
	cases := []struct {
		groups []string
		role   string
		ok     bool
	}{
		{[]string{"mail-users"}, RoleUser, true},
		{[]string{"mail-admins"}, RoleAdmin, true}, // admin_is_user: one group is enough
		{[]string{"mail-users", "mail-admins"}, RoleAdmin, true},
		{[]string{"mail-admins", "mail-users"}, RoleAdmin, true},
		{nil, "", false},
		{[]string{}, "", false},
		{[]string{"staff", "everyone"}, "", false},
		{[]string{"MAIL-USERS"}, "", false}, // group names are case-sensitive
		{[]string{"mail-users-old"}, "", false},
	}
	for _, tc := range cases {
		if role, ok := c.MapRole(tc.groups); role != tc.role || ok != tc.ok {
			t.Errorf("MapRole(%v) = %q, %v; want %q, %v", tc.groups, role, ok, tc.role, tc.ok)
		}
	}
}

func TestGroupsFrom(t *testing.T) {
	if g := groupsFrom([]any{"a", 7, "b", nil}); len(g) != 2 || g[0] != "a" || g[1] != "b" {
		t.Errorf("array: %v", g)
	}
	if g := groupsFrom("solo"); len(g) != 1 || g[0] != "solo" {
		t.Errorf("string: %v", g)
	}
	for _, v := range []any{nil, 5, map[string]any{}, true} {
		if g := groupsFrom(v); len(g) != 0 {
			t.Errorf("%v produced %v", v, g)
		}
	}
}

func TestSafeReturnBlocksOpenRedirects(t *testing.T) {
	ok := map[string]string{"/": "/", "/m": "/m", "/m/inbox?q=1#x": "/m/inbox?q=1#x", "": "/"}
	for in, want := range ok {
		if got := safeReturn(in); got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", in, got, want)
		}
	}
	for _, evil := range []string{
		"//evil.example", "https://evil.example/", "http://evil.example", "/\\evil.example", `\\evil.example`,
		"javascript:alert(1)", "evil.example", "/\r\nX: y", "///evil.example", "/ok\\@evil",
	} {
		if got := safeReturn(evil); got != "/" {
			t.Errorf("safeReturn(%q) = %q, want /", evil, got)
		}
	}
}

func TestCookiePolicyFollowsTheScheme(t *testing.T) {
	c := testConfig()
	if c.Secure() || c.SessionCookie() != "frk_session" {
		t.Errorf("http dev: secure=%v name=%s", c.Secure(), c.SessionCookie())
	}
	u, _ := url.Parse("https://frk.example")
	c.BaseURL = u
	if !c.Secure() || c.SessionCookie() != "__Host-frk_session" || c.LoginCookie() != "__Host-frk_login" {
		t.Errorf("https: secure=%v name=%s", c.Secure(), c.SessionCookie())
	}
	if c.RedirectURL() != "https://frk.example/auth/callback" || c.Origin() != "https://frk.example" {
		t.Errorf("urls: %s %s", c.RedirectURL(), c.Origin())
	}
}

func TestValidateReportsEverythingAtOnce(t *testing.T) {
	if err := testConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	err := Config{}.Validate()
	if err == nil {
		t.Fatal("an empty config was accepted")
	}
	for _, want := range []string{"FRK_BASE_URL", "FRK_OIDC_ISSUER_URL", "FRK_OIDC_CLIENT_ID", "FRK_ROLE_CLAIM", "GROUPS", "timeouts"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
	c := testConfig()
	c.AbsoluteTimeout = time.Hour
	if c.Validate() == nil {
		t.Error("an absolute timeout shorter than the idle timeout was accepted")
	}
	if strings.Contains(testConfig().String(), "s3cret") {
		t.Error("the client secret is printed")
	}
}

// A public client (PKCE, no secret) is a valid configuration.
func TestAPublicClientNeedsNoSecret(t *testing.T) {
	c := testConfig()
	c.ClientSecret = ""
	if err := c.Validate(); err != nil {
		t.Fatalf("a public client was refused: %v", err)
	}
}
