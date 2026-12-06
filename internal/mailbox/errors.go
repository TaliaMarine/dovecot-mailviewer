// Package mailbox is the application's view of a user's Dovecot mailbox: connecting it, and reading it live
// over IMAP. It never changes anything on the server (see internal/imap).
package mailbox

import "errors"

// Errors the API turns into answers. Each has a stable meaning the SPA can act on.
var (
	// ErrNotConnected: the user has not connected a mailbox yet (02 §3).
	ErrNotConnected = errors.New("mailbox: not connected")
	// ErrLoginFailing: the stored password stopped working. Nothing is retried until the user re-enters it,
	// so Franking never locks someone out of their mailbox by retrying a wrong password (02 §4).
	ErrLoginFailing = errors.New("mailbox: the stored password no longer works")
	// ErrTooManyAttempts: too many connect attempts in a short time.
	ErrTooManyAttempts = errors.New("mailbox: too many connection attempts")
	// ErrDifferentMailbox: the account is already connected to another Dovecot login. One login per account.
	ErrDifferentMailbox = errors.New("mailbox: this account is connected to a different mailbox")
	// ErrLoginInUse: another account already uses this Dovecot login.
	ErrLoginInUse = errors.New("mailbox: this mailbox is connected to another account")
	// ErrBadInput: the request is malformed. The message never contains what was sent.
	ErrBadInput = errors.New("mailbox: invalid input")
	// ErrBadID: a message id that is not one of ours.
	ErrBadID = errors.New("mailbox: invalid message id")
)
