package imap

import (
	"context"
	"errors"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// The watch (04 §3): a connection of its own that waits for the server to say a mailbox changed, so that new mail
// reaches the index in seconds. It only reads: it selects a mailbox read-only, then waits (IDLE), and every change the
// server reports is passed on. Nothing is sent to the server but IDLE and DONE.

// DialWatching is Dial for a connection that will IDLE. onChange is called, on the client's own goroutine, for each
// notice that a mailbox changed: new mail, an expunge, a flag change. It must not block; it is the caller's way of
// asking for a pass, and a pass is what decides what changed.
func DialWatching(ctx context.Context, cfg Config, login, password string, onChange func()) (*Session, error) {
	opts := &imapclient.Options{UnilateralDataHandler: &imapclient.UnilateralDataHandler{
		Expunge: func(uint32) { onChange() },
		Mailbox: func(*imapclient.UnilateralDataMailbox) { onChange() },
		Fetch:   func(*imapclient.FetchMessageData) { onChange() },
	}}
	return dial(ctx, cfg, login, password, opts)
}

// Idle waits on this connection until the mailbox changes (the changes come to the onChange of DialWatching), the
// context ends, or the connection fails. It returns nil when the context ends, and an error when the connection is
// lost: the caller then reconnects.
func (s *Session) Idle(ctx context.Context, mailbox string) error {
	if _, err := s.Examine(ctx, mailbox); err != nil {
		return err
	}
	cmd, err := s.c.Idle()
	if err != nil {
		return classifyOp(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		_ = cmd.Close()
		<-done
		return nil
	case err := <-done:
		if err == nil {
			err = errors.New("the connection ended while waiting for changes")
		}
		return classifyOp(err)
	}
}

// idleCapable reports whether the server can IDLE at all (RFC 2177). Without it the watch has nothing to offer, and the
// periodic poll covers the mailbox.
func (s *Session) idleCapable() bool { return s.c.Caps().Has(goimap.CapIdle) }
