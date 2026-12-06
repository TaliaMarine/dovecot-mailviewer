package imap

import (
	"errors"
	"fmt"
)

// AuthError means the server refused the login. Text is the server's own explanation ("Authentication failed."),
// which is what the person is shown: it is theirs to act on, and not a secret (02 §3).
type AuthError struct{ Text string }

func (e *AuthError) Error() string { return "imap: login refused: " + e.Text }

// ServerRefusal means the server answered a login with a refusal that is NOT about the credentials: too many
// connections for this user (LIMIT), already in use (INUSE), temporarily unavailable, and so on. The password may be
// perfectly good, so nothing is marked as failing and the person is told what the server said (it is not secret).
type ServerRefusal struct{ Code, Text string }

func (e *ServerRefusal) Error() string {
	return "imap: the server refused the login for a reason other than the password: " + e.Text
}

// ConnError means the connection failed or broke: the network, TLS verification, a server that hung up.
// It says nothing about the credentials, and it is what makes the pool reconnect.
type ConnError struct{ Err error }

func (e *ConnError) Error() string { return "imap: connection: " + e.Err.Error() }
func (e *ConnError) Unwrap() error { return e.Err }

// Errors about what was asked for.
var (
	ErrNoSuchMailbox     = errors.New("imap: no such mailbox")
	ErrNoSuchMessage     = errors.New("imap: no such message")
	ErrUIDValidityChange = errors.New("imap: the mailbox was renumbered since this id was issued")
	ErrTooLarge          = errors.New("imap: message is too large")
)

func conn(err error) error {
	if err == nil {
		return nil
	}
	var c *ConnError
	if errors.As(err, &c) {
		return err
	}
	return &ConnError{Err: err}
}

func wrap(op string, err error) error { return fmt.Errorf("imap %s: %w", op, err) }
