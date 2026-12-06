package auth_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// These drive the mailbox endpoints the way the SPA does: through the session cookie, the CSRF header and JSON.

func (e *env) api(c *http.Client, method, path, csrf string, body any) (*http.Response, []byte) {
	e.t.Helper()
	var rd io.Reader
	hdr := map[string]string{"Origin": e.base}
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
		hdr["Content-Type"] = "application/json"
	}
	if csrf != "" {
		hdr["X-CSRF-Token"] = csrf
	}
	r := e.do(c, method, path, hdr, rd)
	b, _ := io.ReadAll(r.Body)
	return r, b
}

func problemType(b []byte) string {
	var p struct{ Type string }
	_ = json.Unmarshal(b, &p)
	return strings.TrimPrefix(p.Type, "about:blank#")
}

func TestMailboxEndpointsNeedASession(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for _, ep := range []struct{ method, path string }{
		{"GET", "/api/v1/connection"}, {"POST", "/api/v1/connection"}, {"DELETE", "/api/v1/connection"}, {"GET", "/api/v1/mailboxes"},
		{"GET", "/api/v1/messages?mailbox=INBOX"}, {"GET", "/api/v1/messages/msg_x"}, {"GET", "/api/v1/messages/msg_x/raw"}, {"GET", "/api/v1/messages/msg_x/attachments/0"},
	} {
		r, b := e.api(c, ep.method, ep.path, "", nil)
		if r.StatusCode != 401 || problemType(b) != "unauthenticated" {
			t.Errorf("%s %s without a session: %d %s", ep.method, ep.path, r.StatusCode, b)
		}
	}
}

func TestConnectAndReadThroughTheAPI(t *testing.T) {
	pw := devPasswords(t)
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	csrf := e.meJSON(c).CSRFToken

	// Not connected yet.
	if _, b := e.api(c, "GET", "/api/v1/connection", "", nil); !strings.Contains(string(b), `"connected":false`) {
		t.Errorf("connection before connecting: %s", b)
	}
	if r, b := e.api(c, "GET", "/api/v1/mailboxes", "", nil); r.StatusCode != 409 || problemType(b) != "mailbox-not-connected" {
		t.Errorf("mailboxes before connecting: %d %s", r.StatusCode, b)
	}

	// Connecting changes state, so it needs the CSRF token.
	body := map[string]string{"login": "bob@franking.test", "password": pw["bob"]}
	if r, _ := e.api(c, "POST", "/api/v1/connection", "", body); r.StatusCode != 403 {
		t.Errorf("connect without a CSRF token: %d", r.StatusCode)
	}
	// A wrong password shows Dovecot's own message, a 422 the SPA can act on, and never repeats the password.
	wrong := map[string]string{"login": "bob@franking.test", "password": "wrong-password-xyz"}
	r, b := e.api(c, "POST", "/api/v1/connection", csrf, wrong)
	if r.StatusCode != 422 || problemType(b) != "mailbox-login-refused" || !strings.Contains(strings.ToLower(string(b)), "authentication failed") || strings.Contains(string(b), "wrong-password-xyz") {
		t.Errorf("wrong password: %d %s", r.StatusCode, b)
	}
	if e.meJSON(c).MailboxConnected {
		t.Error("a refused connect marked the mailbox as connected")
	}

	// The right one.
	r, b = e.api(c, "POST", "/api/v1/connection", csrf, body)
	if r.StatusCode != 200 || !strings.Contains(string(b), `"connected":true`) || strings.Contains(string(b), pw["bob"]) {
		t.Fatalf("connect: %d %s", r.StatusCode, b)
	}
	if !e.meJSON(c).MailboxConnected {
		t.Error("/me does not say the mailbox is connected")
	}

	// Folders, a page, one message.
	r, b = e.api(c, "GET", "/api/v1/mailboxes", "", nil)
	var boxes struct {
		Items []struct {
			Name     string
			Messages int
		}
	}
	_ = json.Unmarshal(b, &boxes)
	if r.StatusCode != 200 || len(boxes.Items) < 5 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("mailboxes: %d %s", r.StatusCode, b)
	}
	r, b = e.api(c, "GET", "/api/v1/messages?mailbox=INBOX&limit=20", "", nil)
	var page struct {
		Items []struct {
			ID, Subject    string
			HasAttachments bool `json:"has_attachments"`
			Seen           bool
		}
		NextCursor string `json:"next_cursor"`
		Total      int
	}
	_ = json.Unmarshal(b, &page)
	if r.StatusCode != 200 || len(page.Items) != 20 || page.NextCursor == "" || page.Total < 100 {
		t.Fatalf("list: %d %s", r.StatusCode, b)
	}
	if r2, b2 := e.api(c, "GET", "/api/v1/messages?mailbox=INBOX&limit=20&cursor="+page.NextCursor, "", nil); r2.StatusCode != 200 || bytes.Contains(b2, []byte(page.Items[0].ID)) {
		t.Errorf("the second page repeats the first: %d", r2.StatusCode)
	}
	var withAtt string
	for _, it := range page.Items {
		if it.HasAttachments {
			withAtt = it.ID
		}
	}
	if withAtt == "" {
		_, b = e.api(c, "GET", "/api/v1/messages?mailbox=INBOX&limit=200", "", nil)
		_ = json.Unmarshal(b, &page)
		for _, it := range page.Items {
			if it.HasAttachments {
				withAtt = it.ID
			}
		}
	}
	r, b = e.api(c, "GET", "/api/v1/messages/"+withAtt, "", nil)
	var msg struct {
		Subject     string
		Attachments []struct {
			Index       int
			Filename    string
			ContentType string `json:"content_type"`
		}
	}
	_ = json.Unmarshal(b, &msg)
	if r.StatusCode != 200 || len(msg.Attachments) == 0 {
		t.Fatalf("message: %d %s", r.StatusCode, b)
	}

	// Downloads are inert: an attachment and the raw source can only be saved, never rendered.
	r, b = e.api(c, "GET", "/api/v1/messages/"+withAtt+"/attachments/0", "", nil)
	if r.StatusCode != 200 || len(b) == 0 || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment;") ||
		r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") || r.Header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("attachment download: %d %v", r.StatusCode, r.Header)
	}
	r, b = e.api(c, "GET", "/api/v1/messages/"+withAtt+"/raw", "", nil)
	if r.StatusCode != 200 || !bytes.Contains(b, []byte("Message-ID:")) || r.Header.Get("Content-Type") != "message/rfc822" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment;") {
		t.Errorf("raw download: %d %v", r.StatusCode, r.Header)
	}

	// Errors use the stable slugs the SPA maps to wording.
	for path, want := range map[string]string{
		"/api/v1/messages?mailbox=NoSuchFolder": "mailbox-not-found",
		"/api/v1/messages/msg_garbage":          "bad-id",
		"/api/v1/messages/nonsense":             "bad-id",
	} {
		if r, b := e.api(c, "GET", path, "", nil); problemType(b) != want {
			t.Errorf("%s: %d %s, want %s", path, r.StatusCode, b, want)
		}
	}
	if r, _ := e.api(c, "GET", "/api/v1/messages?mailbox=INBOX&limit=0", "", nil); r.StatusCode != 422 {
		t.Errorf("limit=0: %d", r.StatusCode)
	}

	// Disconnecting forgets everything, and needs the token too.
	if r, _ := e.api(c, "DELETE", "/api/v1/connection", "", nil); r.StatusCode != 403 {
		t.Errorf("disconnect without a CSRF token: %d", r.StatusCode)
	}
	if r, _ := e.api(c, "DELETE", "/api/v1/connection", csrf, nil); r.StatusCode != 204 {
		t.Errorf("disconnect: %d", r.StatusCode)
	}
	if r, b := e.api(c, "GET", "/api/v1/mailboxes", "", nil); r.StatusCode != 409 || problemType(b) != "mailbox-not-connected" {
		t.Errorf("after disconnecting: %d %s", r.StatusCode, b)
	}
}

func TestThePasswordIsNeverEchoedOrLogged(t *testing.T) {
	devPasswords(t)
	e := newEnv(t)
	c := e.client()
	e.signIn(c, "sub-alice", "")
	csrf := e.meJSON(c).CSRFToken
	secret := "TopSecret-" + strings.Repeat("z", 20)

	for name, body := range map[string]any{
		"login missing":     map[string]string{"password": secret},
		"login empty":       map[string]string{"login": "", "password": secret},
		"login with space":  map[string]string{"login": "a b", "password": secret},
		"password too long": map[string]string{"login": "bob@franking.test", "password": secret + strings.Repeat("x", 600)},
		"extra field":       map[string]any{"login": "bob@franking.test", "password": secret, "admin": true},
		"wrong type":        map[string]any{"login": 5, "password": secret},
	} {
		r, b := e.api(c, "POST", "/api/v1/connection", csrf, body)
		if strings.Contains(string(b), secret) {
			t.Errorf("%s: the response repeats the password: %s", name, b)
		}
		if r.StatusCode < 400 || r.StatusCode >= 500 {
			t.Logf("%s: %d", name, r.StatusCode)
		}
	}
	// Not a JSON body at all, but containing the password.
	r := e.do(c, "POST", "/api/v1/connection", map[string]string{"Origin": e.base, "X-CSRF-Token": csrf, "Content-Type": "application/json"}, strings.NewReader(`{"login":"x","password":"`+secret+`"`))
	b, _ := io.ReadAll(r.Body)
	if strings.Contains(string(b), secret) {
		t.Errorf("a malformed body was echoed: %s", b)
	}
	if strings.Contains(e.logs.String(), secret) {
		t.Error("the password reached the server log")
	}
	if e.count("select count(*) from audit_log a where a::text like '%' || $1 || '%'", secret) != 0 {
		t.Error("the password reached the audit log")
	}
}
