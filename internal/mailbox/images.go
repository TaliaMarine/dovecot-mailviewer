package mailbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/netguard"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

// ProxyPath is where the image proxy lives. The reader's frame is allowed to load images from here and from nowhere else.
const ProxyPath = "/api/v1/proxy/image"

// maxImageSenders bounds a user's list of trusted senders.
const maxImageSenders = 1000

// Errors for the image endpoints.
var (
	// ErrBadImageToken: the token is not ours, was altered, belongs to someone else, or has expired.
	ErrBadImageToken = errors.New("mailbox: invalid or expired image link")
	// ErrTooManySenders: the list of trusted senders is full.
	ErrTooManySenders = errors.New("mailbox: too many trusted senders")
)

type imageToken struct {
	URL  string `json:"u"`
	User int64  `json:"n"`
	Exp  int64  `json:"e"`
}

// imageLink makes the proxy URL for a remote image: a sealed token naming the image, the user it is for, and an
// expiry. Anyone holding it (a forwarded link, a leaked log) can neither read it, change it, nor use it as another user.
func (s *Service) imageLink(userID int64, remote string) (string, bool) {
	if _, err := netguard.Parse(remote); err != nil {
		return "", false // a URL the proxy would refuse is not worth offering
	}
	b, _ := json.Marshal(imageToken{URL: remote, User: userID, Exp: s.cfg.Now().Add(30 * time.Minute).Unix()})
	sealed, err := s.keys.SealMaster("image-proxy", b)
	if err != nil {
		return "", false
	}
	return ProxyPath + "?t=" + url.QueryEscape(base64.RawURLEncoding.EncodeToString(sealed)), true
}

func (s *Service) openImageLink(userID int64, token string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(token) > 4096 {
		return "", ErrBadImageToken
	}
	plain, err := s.keys.OpenMaster("image-proxy", raw)
	if err != nil {
		return "", ErrBadImageToken
	}
	var t imageToken
	if json.Unmarshal(plain, &t) != nil || t.User != userID || s.cfg.Now().Unix() > t.Exp {
		return "", ErrBadImageToken
	}
	return t.URL, nil
}

// FetchImage fetches the image behind a proxy link, for the user the link was made for.
func (s *Service) FetchImage(ctx context.Context, userID int64, token string) (imgproxy.Image, error) {
	if s.cfg.Images == nil {
		return imgproxy.Image{}, ErrBadImageToken
	}
	remote, err := s.openImageLink(userID, token)
	if err != nil {
		return imgproxy.Image{}, err
	}
	return s.cfg.Images.Fetch(ctx, userID, remote)
}

func normalizeSender(a string) (string, bool) {
	a = strings.ToLower(strings.TrimSpace(a))
	if len(a) < 3 || len(a) > 254 || !strings.Contains(a, "@") || strings.ContainsAny(a, " \t\r\n<>,;\"") {
		return "", false
	}
	return a, true
}

// userQueries opens the user's own database (made on first use).
func (s *Service) userQueries(ctx context.Context, userID int64) (*udb.Queries, error) {
	if s.cfg.UserDB == nil {
		return nil, errors.New("mailbox: no user database manager is configured")
	}
	return s.cfg.UserDB.Queries(ctx, userID)
}

// AllowImageSender makes the user's remote images load automatically for mail from this address.
func (s *Service) AllowImageSender(ctx context.Context, userID int64, address string) error {
	a, ok := normalizeSender(address)
	if !ok {
		return ErrBadInput
	}
	q, err := s.userQueries(ctx, userID)
	if err != nil {
		return err
	}
	n, err := q.CountImageSenders(ctx)
	if err != nil {
		return err
	}
	if n >= maxImageSenders {
		return ErrTooManySenders
	}
	if err := q.AllowImageSender(ctx, a); err != nil {
		return err
	}
	s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "images.allow_sender", Object: a})
	return nil
}

// ForgetImageSender stops loading images automatically for an address.
func (s *Service) ForgetImageSender(ctx context.Context, userID int64, address string) error {
	a, ok := normalizeSender(address)
	if !ok {
		return ErrBadInput
	}
	q, err := s.userQueries(ctx, userID)
	if err != nil {
		return err
	}
	if err := q.ForgetImageSender(ctx, a); err != nil {
		return err
	}
	s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "images.forget_sender", Object: a})
	return nil
}

// ImageSenders lists the addresses whose images load automatically.
func (s *Service) ImageSenders(ctx context.Context, userID int64) ([]string, error) {
	q, err := s.userQueries(ctx, userID)
	if err != nil {
		return nil, err
	}
	out, err := q.ListImageSenders(ctx)
	if out == nil {
		out = []string{}
	}
	return out, err
}
