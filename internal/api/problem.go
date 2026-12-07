package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/netguard"
)

func init() {
	// Huma echoes the offending input back in validation errors ("value"), to help debugging. This API receives
	// passwords, and an error that repeats the request body, or a field of it, puts that into responses that proxies,
	// browser tools and error reporters keep. No error from this API carries input.
	build := huma.NewError
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		e := build(status, msg, errs...)
		if m, ok := e.(*huma.ErrorModel); ok {
			for _, d := range m.Errors {
				if d != nil {
					d.Value = nil
				}
			}
		}
		return e
	}
}

// Problem is an RFC 9457 error with a stable `type` slug the SPA maps to its own wording (01 §5).
type Problem struct {
	Type   string `json:"type" example:"about:blank#mailbox-login-failed"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func (p *Problem) Error() string             { return p.Title + ": " + p.Detail }
func (p *Problem) GetStatus() int            { return p.Status }
func (p *Problem) ContentType(string) string { return "application/problem+json" }

func problem(status int, slug, detail string) *Problem {
	return &Problem{Type: "about:blank#" + slug, Title: http.StatusText(status), Status: status, Detail: detail}
}

// mapError turns what the services return into answers. Details are written for the person reading them and
// never include input, passwords or message content. The cause of a 5xx goes to the log only.
func mapError(log *slog.Logger, err error) error {
	var ae *imap.AuthError
	var ce *imap.ConnError
	var sr *imap.ServerRefusal
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mailbox.ErrNotConnected):
		return problem(http.StatusConflict, "mailbox-not-connected", "Connect your mailbox first.")
	case errors.Is(err, mailbox.ErrLoginFailing):
		return problem(http.StatusConflict, "mailbox-login-failed", "Mailbox login failed. Re-enter your password.")
	case errors.Is(err, mailbox.ErrTooManyAttempts):
		return problem(http.StatusTooManyRequests, "too-many-attempts", "Too many attempts. Wait a few minutes and try again.")
	case errors.Is(err, mailbox.ErrDifferentMailbox):
		return problem(http.StatusConflict, "mailbox-different", "This account is connected to a different mailbox. Disconnect it first.")
	case errors.Is(err, mailbox.ErrLoginInUse):
		return problem(http.StatusConflict, "mailbox-in-use", "This mailbox is already connected to another account.")
	case errors.Is(err, mailbox.ErrBadInput):
		return problem(http.StatusBadRequest, "bad-request", "The request is not valid.")
	case errors.Is(err, mailbox.ErrBadID):
		return problem(http.StatusBadRequest, "bad-id", "That is not a message id.")
	case errors.Is(err, mailbox.ErrBadImageToken):
		return problem(http.StatusBadRequest, "image-link-invalid", "This image link is not valid any more. Reload the message.")
	case errors.Is(err, mailbox.ErrTooManySenders):
		return problem(http.StatusConflict, "too-many-senders", "The list of trusted senders is full. Remove some first.")
	case errors.Is(err, netguard.ErrBlocked):
		return problem(http.StatusForbidden, "image-blocked", "This image is not on a public web server, so it was not loaded.")
	case errors.Is(err, imgproxy.ErrNotImage):
		return problem(http.StatusUnsupportedMediaType, "image-unsupported", "That is not an image Franking shows.")
	case errors.Is(err, imgproxy.ErrTooLarge):
		return problem(http.StatusRequestEntityTooLarge, "image-too-large", "That image is too large to load.")
	case errors.Is(err, imgproxy.ErrBusy):
		return problem(http.StatusTooManyRequests, "image-busy", "Too many images are loading at once.")
	case errors.Is(err, imgproxy.ErrUpstream), errors.Is(err, netguard.ErrNoSuchHost):
		return problem(http.StatusBadGateway, "image-unavailable", "The image could not be loaded.")
	case errors.As(err, &ae):
		// Dovecot's own words ("Authentication failed."), as the spec asks (02 §3).
		return problem(http.StatusUnprocessableEntity, "mailbox-login-refused", "The mail server refused this login: "+ae.Text)
	case errors.Is(err, imap.ErrNoSuchMailbox):
		return problem(http.StatusNotFound, "mailbox-not-found", "There is no such folder.")
	case errors.Is(err, imap.ErrNoSuchMessage):
		return problem(http.StatusNotFound, "message-not-found", "That message is no longer on the server.")
	case errors.Is(err, imap.ErrUIDValidityChange):
		return problem(http.StatusConflict, "mailbox-changed", "This folder was renumbered on the server. Reload the list.")
	case errors.Is(err, imap.ErrTooLarge):
		return problem(http.StatusRequestEntityTooLarge, "message-too-large", "This message is too large to open here.")
	case errors.As(err, &sr):
		return problem(http.StatusServiceUnavailable, "mailbox-server-busy", "The mail server declined the login for now: "+sr.Text)
	case errors.As(err, &ce):
		log.Warn("mail server unreachable", "error", err)
		return problem(http.StatusBadGateway, "mailbox-unreachable", "Can't reach the mail server. Try again in a moment.")
	}
	if errors.Is(err, context.Canceled) {
		// The person went away, or the page moved on, while the answer was being made. Nobody is waiting for it, so it
		// is not an error (499 is the usual code for it).
		log.Debug("request cancelled", "error", err)
		return problem(499, "cancelled", "The request was cancelled.")
	}
	log.Error("unhandled error", "error", err)
	return problem(http.StatusInternalServerError, "internal", "Something went wrong.")
}
