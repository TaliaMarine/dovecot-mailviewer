package mailbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

func TestConnectStoresThePasswordSealedAndNowhereElse(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.user("a")
	pw := h.dev.pw["bob"]

	c, err := h.svc.Connect(ctx, id, "bob@franking.test", pw)
	if err != nil || !c.Connected || c.Login != "bob@franking.test" {
		t.Fatalf("connect: %+v %v", c, err)
	}
	st, err := h.svc.Status(ctx, id)
	if err != nil || !st.Connected || st.Login != "bob@franking.test" || st.VerifiedAt == nil || st.FailingSince != nil {
		t.Fatalf("status: %+v %v", st, err)
	}

	// The password is in the database only as ciphertext, and appears in no other table or log row.
	var enc []byte
	if err := h.pool.QueryRow(ctx, "select imap_password_enc from user_secrets where user_id=$1", id).Scan(&enc); err != nil || len(enc) < 30 {
		t.Fatalf("no sealed password: %v", err)
	}
	for _, table := range []string{"users", "user_secrets", "sessions", "audit_log"} {
		if h.count("select count(*) from "+table+" t where t::text like '%' || $1 || '%'", pw) != 0 {
			t.Errorf("the password appears in clear in %s", table)
		}
	}
	// And it is exactly what the service reads back: the sealed value opens under the user's key.
	sec, _ := h.q.GetUserSecret(ctx, id)
	dek, _ := h.keys.UnwrapDEK(id, sec.WrappedDek)
	if got, err := h.keys.Open(dek, id, "imap-password", enc); err != nil || string(got) != pw {
		t.Errorf("the stored value does not open to the password: %v", err)
	}
	if _, err := h.keys.Open(dek, id, "refresh-token", enc); err == nil {
		t.Error("the sealed password opens for another purpose")
	}
	if h.count("select count(*) from audit_log where action='connection.connect' and result='ok'") != 1 || h.count("select count(*) from audit_log where action='imap.login' and result='ok'") != 1 {
		t.Error("connecting must be audited")
	}
}

func TestConnectRefusedShowsDovecotsOwnMessageAndStoresNothing(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.user("a")
	bad := "definitely-not-the-password"
	_, err := h.svc.Connect(ctx, id, "bob@franking.test", bad)
	var ae *imap.AuthError
	if !errors.As(err, &ae) || !strings.Contains(strings.ToLower(ae.Text), "authentication failed") {
		t.Fatalf("want the server's own refusal, got %v", err)
	}
	if strings.Contains(err.Error(), bad) {
		t.Error("the error repeats the password")
	}
	st, _ := h.svc.Status(ctx, id)
	if st.Connected || h.count("select count(*) from users where imap_login is not null") != 0 {
		t.Error("a refused login left something stored")
	}
	if h.count("select count(*) from audit_log where action='imap.login' and result='failed'") != 1 {
		t.Error("a refused login must be audited")
	}
	if h.count("select count(*) from audit_log a where a::text like '%' || $1 || '%'", bad) != 0 {
		t.Error("the audit log contains the password")
	}
	// A wrong password is not a mailbox that is unreachable.
	var ce *imap.ConnError
	if errors.As(err, &ce) {
		t.Error("a refusal was reported as a connection problem")
	}
}

func TestConnectValidatesInputWithoutEchoingIt(t *testing.T) {
	h := newHarness(t)
	id := h.user("a")
	secret := "sekrit-" + strings.Repeat("x", 600)
	for name, in := range map[string][2]string{
		"empty login": {"", "pw"}, "empty password": {"bob@franking.test", ""}, "spaces in the login": {"bob @franking.test", "pw"},
		"newline": {"bob\n@franking.test", "pw"}, "long password": {"bob@franking.test", secret}, "long login": {strings.Repeat("a", 300), "pw"},
		"control char": {"bob\x00@franking.test", "pw"},
	} {
		_, err := h.svc.Connect(context.Background(), id, in[0], in[1])
		if !errors.Is(err, mailbox.ErrBadInput) {
			t.Errorf("%s: got %v", name, err)
		} else if strings.Contains(err.Error(), "sekrit") || strings.Contains(err.Error(), in[0]) && in[0] != "" {
			t.Errorf("%s: the error echoes the input: %v", name, err)
		}
	}
}

func TestConnectAttemptsAreLimitedPerUser(t *testing.T) {
	// Dovecot delays each failed login by two seconds on purpose, so the limit is set low to keep this quick.
	h := newHarness(t, func(c *mailbox.Config) { c.ConnectAttempts = 2 })
	ctx := context.Background()
	a, b := h.user("a"), h.user("b")
	for i := 0; i < 2; i++ {
		if _, err := h.svc.Connect(ctx, a, "bob@franking.test", "wrong"); errors.Is(err, mailbox.ErrTooManyAttempts) {
			t.Fatalf("attempt %d was already limited", i+1)
		}
	}
	if _, err := h.svc.Connect(ctx, a, "bob@franking.test", h.dev.pw["bob"]); !errors.Is(err, mailbox.ErrTooManyAttempts) {
		t.Errorf("the 3rd attempt, even with the right password, must wait: %v", err)
	}
	if _, err := h.svc.Connect(ctx, b, "alice@franking.test", h.dev.pw["alice"]); err != nil {
		t.Errorf("another user was affected: %v", err)
	}
	h.clock.Advance(6 * time.Minute)
	if _, err := h.svc.Connect(ctx, a, "bob@franking.test", h.dev.pw["bob"]); err != nil {
		t.Errorf("after the window the user can try again: %v", err)
	}
	if h.count("select count(*) from audit_log where action='connection.connect' and result='denied'") != 1 {
		t.Error("a refused attempt must be audited")
	}
}

func TestOneMailboxPerAccountAndOneAccountPerMailbox(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := h.user("a"), h.user("b")
	if _, err := h.svc.Connect(ctx, a, "bob@franking.test", h.dev.pw["bob"]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Connect(ctx, a, "alice@franking.test", h.dev.pw["alice"]); !errors.Is(err, mailbox.ErrDifferentMailbox) {
		t.Errorf("an account already connected cannot silently switch mailbox: %v", err)
	}
	if _, err := h.svc.Connect(ctx, b, "bob@franking.test", h.dev.pw["bob"]); !errors.Is(err, mailbox.ErrLoginInUse) {
		t.Errorf("two accounts must not share a mailbox: %v", err)
	}
	// The same call re-enters the password for the same mailbox.
	if _, err := h.svc.Connect(ctx, a, "bob@franking.test", h.dev.pw["bob"]); err != nil {
		t.Errorf("reconnecting the same mailbox: %v", err)
	}
	// After disconnecting, the mailbox is free again.
	if err := h.svc.Disconnect(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Connect(ctx, b, "bob@franking.test", h.dev.pw["bob"]); err != nil {
		t.Errorf("a disconnected mailbox should be connectable by someone else: %v", err)
	}
}

func TestDisconnectForgetsEverything(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.connected("bob")
	if _, err := h.svc.Mailboxes(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Disconnect(ctx, id); err != nil {
		t.Fatal(err)
	}
	st, _ := h.svc.Status(ctx, id)
	if st.Connected {
		t.Error("still connected")
	}
	if h.count("select count(*) from user_secrets where imap_password_enc is not null") != 0 {
		t.Error("the password survived disconnecting")
	}
	if _, err := h.svc.Mailboxes(ctx, id); !errors.Is(err, mailbox.ErrNotConnected) {
		t.Errorf("a disconnected account must not read mail: %v", err)
	}
	if h.count("select count(*) from audit_log where action='connection.disconnect'") != 1 {
		t.Error("disconnecting must be audited")
	}
}

func TestUnreachableAndUntrustedServersAreNotAuthFailures(t *testing.T) {
	ctx := context.Background()
	for name, mut := range map[string]func(*mailbox.Config){
		"nothing listening":       func(c *mailbox.Config) { c.IMAP.Addr = "127.0.0.1:1" },
		"certificate not trusted": func(c *mailbox.Config) { c.IMAP.CAFile = "" },
	} {
		h := newHarness(t, mut)
		id := h.user("a")
		_, err := h.svc.Connect(ctx, id, "bob@franking.test", h.dev.pw["bob"])
		var ce *imap.ConnError
		var ae *imap.AuthError
		if !errors.As(err, &ce) || errors.As(err, &ae) {
			t.Errorf("%s: want a connection error, got %v", name, err)
		}
		if st, _ := h.svc.Status(ctx, id); st.Connected {
			t.Errorf("%s: a mailbox that could not be verified was stored", name)
		}
	}
}

func TestAWrongStoredPasswordIsNeverRetried(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.connected("bob")

	// The password changed on the mail side: replace the stored one with a wrong one.
	sec, _ := h.q.GetUserSecret(ctx, id)
	dek, _ := h.keys.UnwrapDEK(id, sec.WrappedDek)
	wrong, _ := h.keys.Seal(dek, id, "imap-password", []byte("changed-on-the-server"))
	now := time.Now()
	if err := h.q.StoreImapPassword(ctx, db.StoreImapPasswordParams{UserID: id, ImapPasswordEnc: wrong, Now: &now}); err != nil {
		t.Fatal(err)
	}
	// A live connection from before would hide it, as in real life it only breaks at the next login.
	if _, err := h.svc.Mailboxes(ctx, id); !errors.Is(err, mailbox.ErrLoginFailing) {
		// the pooled connection from connected() may still be alive: drop it by reconnecting the pool path
		t.Logf("first call: %v (a warm connection may still be in use)", err)
	}
	h.svc.DropConnections(id)
	if _, err := h.svc.Mailboxes(ctx, id); !errors.Is(err, mailbox.ErrLoginFailing) {
		t.Fatalf("a refused stored password must be reported as such: %v", err)
	}
	st, _ := h.svc.Status(ctx, id)
	if st.FailingSince == nil {
		t.Fatal("the failure was not recorded")
	}
	if h.count("select count(*) from audit_log where action='imap.login' and result='failed'") != 1 {
		t.Error("the refused login must be audited exactly once")
	}

	// From here Dovecot is not contacted again until the password is re-entered: pointing the service at a closed
	// port must still give the same answer, not a connection error.
	cfg := h.cfg
	cfg.IMAP.Addr = "127.0.0.1:1"
	offline := mailbox.New(h.pool, h.keys, cfg, nil)
	for i := 0; i < 5; i++ {
		if _, err := offline.Mailboxes(ctx, id); !errors.Is(err, mailbox.ErrLoginFailing) {
			t.Fatalf("call %d: %v (the server must not be tried again with a password known to be wrong)", i, err)
		}
	}

	// Re-entering the right password fixes it.
	if _, err := h.svc.Connect(ctx, id, "bob@franking.test", h.dev.pw["bob"]); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.svc.Status(ctx, id); st.FailingSince != nil {
		t.Error("the failure was not cleared by reconnecting")
	}
	if _, err := h.svc.Mailboxes(ctx, id); err != nil {
		t.Errorf("reading after reconnecting: %v", err)
	}
}

// Dovecot limits connections per user and address. Reaching that limit says nothing about the password, so it must
// not be recorded as a failed login: that would lock a user out of a working mailbox until they re-entered it.
func TestAConnectionLimitIsNotAWrongPassword(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.connected("bob")
	h.svc.DropConnections(id)

	var hogs []*imap.Session
	defer func() {
		for _, s := range hogs {
			s.Close()
		}
	}()
	for i := 0; i < 12; i++ { // more than Dovecot's mail_max_userip_connections of 10
		s, err := imap.Dial(ctx, h.cfg.IMAP, "bob@franking.test", h.dev.pw["bob"])
		if err != nil {
			break
		}
		hogs = append(hogs, s)
	}
	if len(hogs) < 5 || len(hogs) >= 12 {
		t.Skipf("could not reach the server's connection limit (opened %d)", len(hogs))
	}

	_, err := h.svc.Mailboxes(ctx, id)
	var sr *imap.ServerRefusal
	var ae *imap.AuthError
	if !errors.As(err, &sr) || errors.As(err, &ae) || errors.Is(err, mailbox.ErrLoginFailing) {
		t.Fatalf("a connection limit was treated as %v", err)
	}
	if st, _ := h.svc.Status(ctx, id); st.FailingSince != nil {
		t.Fatal("the password was marked as failing because of a connection limit")
	}
	if h.count("select count(*) from audit_log where action='imap.login' and result='failed'") != 0 {
		t.Error("a connection limit was audited as a failed login")
	}

	// As soon as the connections are free, reading works again without the user doing anything.
	for _, s := range hogs {
		s.Close()
	}
	hogs = nil
	time.Sleep(500 * time.Millisecond)
	if _, err := h.svc.Mailboxes(ctx, id); err != nil {
		t.Errorf("after the limit cleared: %v", err)
	}
}
