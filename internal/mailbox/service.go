package mailbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
)

// Config is what the service needs besides the database.
type Config struct {
	IMAP imap.Config
	// Audit records security-relevant events. Nil disables it (tests).
	Audit func(ctx context.Context, e auth.AuditEvent)
	// Now is the clock. Tests inject one.
	Now func() time.Time
	// ConnectAttempts bounds how often one user may try to connect within ConnectWindow. Default 5 per 5 minutes.
	ConnectAttempts int
	ConnectWindow   time.Duration
	// IdleTimeout closes unused IMAP connections. Default 5 minutes.
	IdleTimeout time.Duration
	// Images fetches remote images for users who allowed them. Nil means remote images can never be loaded.
	Images *imgproxy.Proxy
	// OnConnected is called after a mailbox was connected (or its password changed), so the index can start at once.
	OnConnected func(ctx context.Context, userID int64)
	// UserDB gives each user their own database, where their own data lives (ISO-1).
	UserDB *userdb.Manager
}

// Service reads a user's mailbox.
type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	keys *crypto.Keyring
	imap *imap.Pool
	// bg serves background work (the sync) on connections of its own, so that a long first sync never holds up the
	// connection that answers the user's clicks.
	bg  *imap.Pool
	cfg Config
	log *slog.Logger

	attempts attempts
	sorts    sortCache
}

// New creates the service.
func New(pool *pgxpool.Pool, keys *crypto.Keyring, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ConnectAttempts <= 0 {
		cfg.ConnectAttempts = 5
	}
	if cfg.ConnectWindow <= 0 {
		cfg.ConnectWindow = 5 * time.Minute
	}
	s := &Service{pool: pool, q: db.New(pool), keys: keys, cfg: cfg, log: log}
	s.imap = imap.NewPool(cfg.IMAP, s.creds, cfg.IdleTimeout)
	s.bg = imap.NewPool(cfg.IMAP, s.creds, cfg.IdleTimeout)
	s.attempts = attempts{max: cfg.ConnectAttempts, window: cfg.ConnectWindow, now: cfg.Now, by: map[int64][]time.Time{}}
	return s
}

// Start runs the background clean-up of idle connections until ctx ends.
func (s *Service) Start(ctx context.Context) { s.imap.Start(ctx); s.bg.Start(ctx) }

// Close ends every open IMAP connection. Call it when the server shuts down.
func (s *Service) Close() { s.imap.DropAll(); s.bg.DropAll() }

// DropConnections closes the user's open IMAP connection, if any. The next read logs in again.
func (s *Service) DropConnections(userID int64) { s.imap.Drop(userID); s.bg.Drop(userID) }

func (s *Service) audit(ctx context.Context, e auth.AuditEvent) {
	if s.cfg.Audit != nil {
		s.cfg.Audit(ctx, e)
	}
}

// ---- credentials --------------------------------------------------------------------------------

// creds loads and decrypts a user's mailbox login. It refuses, without contacting Dovecot, once the password is
// known to be failing: a wrong password is never retried in a loop.
func (s *Service) creds(ctx context.Context, userID int64) (imap.Credentials, error) {
	u, err := s.q.GetUser(ctx, userID)
	if err != nil {
		return imap.Credentials{}, err
	}
	sec, err := s.q.GetUserSecret(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (u.ImapLogin == nil || len(sec.ImapPasswordEnc) == 0)) {
		return imap.Credentials{}, ErrNotConnected
	}
	if err != nil {
		return imap.Credentials{}, err
	}
	if sec.PasswordFailingSince != nil {
		return imap.Credentials{}, ErrLoginFailing
	}
	dek, err := s.keys.UnwrapDEK(userID, sec.WrappedDek)
	if err != nil {
		return imap.Credentials{}, err
	}
	pw, err := s.keys.Open(dek, userID, "imap-password", sec.ImapPasswordEnc)
	if err != nil {
		return imap.Credentials{}, err
	}
	return imap.Credentials{Login: *u.ImapLogin, Password: string(pw)}, nil
}

// Background runs fn on a connection reserved for background work, with the same care as every other read: a refused
// login marks the password as failing, so nothing retries it until the user enters it again, and a user whose
// password is known to be failing is not contacted at all.
func (s *Service) Background(ctx context.Context, userID int64, fn func(*imap.Session) error) error {
	err := s.bg.Do(ctx, userID, fn)
	var ae *imap.AuthError
	if errors.As(err, &ae) {
		_ = s.q.MarkImapPasswordFailing(context.WithoutCancel(ctx), db.MarkImapPasswordFailingParams{UserID: userID, Now: s.cfg.Now()})
		s.DropConnections(userID)
		s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "system", Action: "imap.login", Result: "failed", Details: map[string]any{"reason": "refused", "purpose": "sync"}})
		return ErrLoginFailing
	}
	return err
}

// with runs fn on the user's IMAP session. A refused login marks the password as failing, so nothing retries
// it until the user enters it again.
func (s *Service) with(ctx context.Context, userID int64, fn func(*imap.Session) error) error {
	err := s.imap.Do(ctx, userID, fn)
	var ae *imap.AuthError
	if errors.As(err, &ae) {
		now := s.cfg.Now()
		_ = s.q.MarkImapPasswordFailing(context.WithoutCancel(ctx), db.MarkImapPasswordFailingParams{UserID: userID, Now: now})
		s.DropConnections(userID)
		s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "system", Action: "imap.login", Result: "failed", Details: map[string]any{"reason": "refused"}})
		return ErrLoginFailing
	}
	return err
}

// ---- connecting ---------------------------------------------------------------------------------

// Connection is the state of a user's mailbox connection. It never includes the password.
type Connection struct {
	Connected    bool
	Login        string
	VerifiedAt   *time.Time
	FailingSince *time.Time
}

// Status reports whether a mailbox is connected and whether it still works.
func (s *Service) Status(ctx context.Context, userID int64) (Connection, error) {
	u, err := s.q.GetUser(ctx, userID)
	if err != nil {
		return Connection{}, err
	}
	sec, err := s.q.GetUserSecret(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, nil
	}
	if err != nil {
		return Connection{}, err
	}
	c := Connection{Connected: u.ImapLogin != nil && len(sec.ImapPasswordEnc) > 0, VerifiedAt: sec.PasswordVerifiedAt, FailingSince: sec.PasswordFailingSince}
	if c.Connected {
		c.Login = *u.ImapLogin
	}
	return c, nil
}

func validLogin(s string) bool {
	if s == "" || len(s) > 254 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// Connect checks the login and password against Dovecot over TLS, and only then stores the password, sealed
// with the user's data key (02 §3). The same call changes the password of an already connected mailbox.
func (s *Service) Connect(ctx context.Context, userID int64, login, password string) (Connection, error) {
	login = strings.TrimSpace(login)
	if !validLogin(login) || password == "" || len(password) > 512 {
		return Connection{}, ErrBadInput // deliberately says nothing about the values
	}
	if !s.attempts.allow(userID) {
		s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "connection.connect", Result: "denied", Details: map[string]any{"reason": "too_many_attempts"}})
		return Connection{}, ErrTooManyAttempts
	}

	u, err := s.q.GetUser(ctx, userID)
	if err != nil {
		return Connection{}, err
	}
	if u.ImapLogin != nil && *u.ImapLogin != login {
		return Connection{}, ErrDifferentMailbox
	}

	sess, err := imap.Dial(ctx, s.cfg.IMAP, login, password)
	if err != nil {
		var ae *imap.AuthError
		reason := "unreachable"
		if errors.As(err, &ae) {
			reason = "refused"
		}
		s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "imap.login", Result: "failed", Details: map[string]any{"reason": reason, "purpose": "connect"}})
		s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "connection.connect", Result: "failed", Details: map[string]any{"reason": reason}})
		return Connection{}, err
	}
	sess.Close()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Connection{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.q.WithTx(tx)
	sec, err := q.GetUserSecret(ctx, userID)
	if err != nil {
		return Connection{}, fmt.Errorf("no key material for user %d: %w", userID, err)
	}
	dek, err := s.keys.UnwrapDEK(userID, sec.WrappedDek)
	if err != nil {
		return Connection{}, err
	}
	sealed, err := s.keys.Seal(dek, userID, "imap-password", []byte(password))
	if err != nil {
		return Connection{}, err
	}
	if err := q.SetImapLogin(ctx, db.SetImapLoginParams{ID: userID, ImapLogin: &login}); err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return Connection{}, ErrLoginInUse
		}
		return Connection{}, err
	}
	now := s.cfg.Now()
	if err := q.StoreImapPassword(ctx, db.StoreImapPasswordParams{UserID: userID, ImapPasswordEnc: sealed, Now: &now}); err != nil {
		return Connection{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Connection{}, err
	}
	s.DropConnections(userID) // a changed password must not be shadowed by an old connection
	s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "imap.login", Details: map[string]any{"purpose": "connect"}})
	s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "connection.connect"})
	if s.cfg.OnConnected != nil {
		s.cfg.OnConnected(ctx, userID) // the first sync starts now, not at the next poll
	}
	return Connection{Connected: true, Login: login, VerifiedAt: &now}, nil
}

// Disconnect forgets the stored password and the login. The mailbox itself is untouched.
func (s *Service) Disconnect(ctx context.Context, userID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.q.WithTx(tx)
	if err := q.ClearImapPassword(ctx, userID); err != nil {
		return err
	}
	if err := q.ClearImapLogin(ctx, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.DropConnections(userID)
	s.audit(ctx, auth.AuditEvent{Actor: &userID, Kind: "user", Action: "connection.disconnect"})
	return nil
}

// attempts limits connect attempts per user: password guessing through Franking must not be easier than at Dovecot.
type attempts struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	now    func() time.Time
	by     map[int64][]time.Time
}

func (a *attempts) allow(user int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	kept := a.by[user][:0]
	for _, t := range a.by[user] {
		if now.Sub(t) < a.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= a.max {
		a.by[user] = kept
		return false
	}
	a.by[user] = append(kept, now)
	return true
}

// ---- ids and cursors -------------------------------------------------------------------------------

const idPrefix = "msg_"

// EncodeID makes the opaque id of a message: the mailbox, its UIDVALIDITY and the UID (the IMAP identity of a
// message). It is not secret and not signed: the IMAP server enforces access, with the user's own login.
func EncodeID(mailbox string, validity, uid uint32) string {
	return idPrefix + base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(validity), 10)+":"+strconv.FormatUint(uint64(uid), 10)+":"+mailbox))
}

func decodeID(id string) (mailbox string, validity, uid uint32, err error) {
	if !strings.HasPrefix(id, idPrefix) || len(id) > 700 {
		return "", 0, 0, ErrBadID
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, idPrefix))
	if err != nil {
		return "", 0, 0, ErrBadID
	}
	parts := strings.SplitN(string(raw), ":", 3)
	if len(parts) != 3 || parts[2] == "" {
		return "", 0, 0, ErrBadID
	}
	v, err1 := strconv.ParseUint(parts[0], 10, 32)
	u, err2 := strconv.ParseUint(parts[1], 10, 32)
	if err1 != nil || err2 != nil || u == 0 {
		return "", 0, 0, ErrBadID
	}
	return parts[2], uint32(v), uint32(u), nil
}

type cursor struct {
	V uint32 `json:"v"` // UIDVALIDITY the cursor was made under
	U uint32 `json:"u"` // the last UID of the previous page
	I int    `json:"i"` // the position after it, used when that UID has since gone
}

func (c cursor) encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (cursor, error) {
	var c cursor
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(s) > 200 || json.Unmarshal(raw, &c) != nil || c.I < 0 {
		return c, ErrBadInput
	}
	return c, nil
}

// ---- listing -----------------------------------------------------------------------------------------

// Mailboxes lists the folders with their counts.
func (s *Service) Mailboxes(ctx context.Context, userID int64) ([]imap.Mailbox, error) {
	var out []imap.Mailbox
	err := s.with(ctx, userID, func(sess *imap.Session) error {
		var err error
		out, err = sess.Mailboxes(ctx)
		return err
	})
	return out, err
}

// Row is one line of the message list.
type Row struct {
	ID             string
	Subject        string
	From           []mail.Address
	Date, Arrived  time.Time
	Seen, Flagged  bool
	Answered       bool
	HasAttachments bool
	Size           int64
}

// Page is one page of a mailbox, newest first.
type Page struct {
	Items      []Row
	NextCursor string
	Total      int
}

// List returns one page of a mailbox, newest arrival first (SORT (REVERSE ARRIVAL)). The cursor remembers the
// UIDVALIDITY and where the previous page ended, so a renumbered mailbox is reported instead of paged wrongly,
// and a message deleted between two pages does not skip or repeat others.
func (s *Service) List(ctx context.Context, userID int64, mbox, cur string, limit int) (Page, error) {
	if mbox == "" || len(mbox) > 500 {
		return Page{}, ErrBadInput
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var c cursor
	if cur != "" {
		var err error
		if c, err = decodeCursor(cur); err != nil {
			return Page{}, err
		}
	}
	var page Page
	err := s.with(ctx, userID, func(sess *imap.Session) error {
		st, err := sess.Examine(ctx, mbox)
		if err != nil {
			return err
		}
		if cur != "" && c.V != st.UIDValidity {
			return imap.ErrUIDValidityChange
		}
		uids, err := s.sorted(ctx, sess, userID, mbox, st)
		if err != nil {
			return err
		}
		start := 0
		if cur != "" {
			start = min(c.I, len(uids))
			for i := max(0, min(c.I-1, len(uids)-1)); i < len(uids) && i < c.I+200; i++ { // usually right where it was
				if uids[i] == c.U {
					start = i + 1
					break
				}
			}
		}
		end := min(start+limit, len(uids))
		sums, err := sess.Summaries(ctx, uids[start:end])
		if err != nil {
			return err
		}
		page.Total = len(uids)
		page.Items = make([]Row, 0, len(sums))
		for _, m := range sums {
			from := make([]mail.Address, len(m.From))
			for i, a := range m.From {
				from[i] = mail.Address{Name: a.Name, Addr: a.Addr}
			}
			page.Items = append(page.Items, Row{
				ID: EncodeID(mbox, st.UIDValidity, m.UID), Subject: m.Subject, From: from, Date: m.Date, Arrived: m.Arrived,
				Seen: m.Seen, Flagged: m.Flagged, Answered: m.Answered, HasAttachments: m.HasAttachments, Size: m.Size,
			})
		}
		if end < len(uids) && end > start {
			page.NextCursor = cursor{V: st.UIDValidity, U: uids[end-1], I: end}.encode()
		}
		return nil
	})
	return page, err
}

// sortCache keeps the sorted UID list of a mailbox for a short while. SORT is the costly part of a page, and the
// list only changes when mail arrives or goes, which changes UIDNEXT or the message count.
type sortCache struct {
	mu sync.Mutex
	m  map[sortKey]sortEntry
}

type sortKey struct {
	user                     int64
	mailbox                  string
	validity, uidnext, count uint32
}

type sortEntry struct {
	uids    []uint32
	expires time.Time
}

func (s *Service) sorted(ctx context.Context, sess *imap.Session, userID int64, mbox string, st imap.MailboxState) ([]uint32, error) {
	k := sortKey{userID, mbox, st.UIDValidity, st.UIDNext, st.Messages}
	now := s.cfg.Now()
	s.sorts.mu.Lock()
	if e, ok := s.sorts.m[k]; ok && now.Before(e.expires) {
		s.sorts.mu.Unlock()
		return e.uids, nil
	}
	s.sorts.mu.Unlock()
	uids, err := sess.SortedUIDs(ctx)
	if err != nil {
		return nil, err
	}
	s.sorts.mu.Lock()
	defer s.sorts.mu.Unlock()
	if s.sorts.m == nil || len(s.sorts.m) >= 32 {
		s.sorts.m = map[sortKey]sortEntry{}
	}
	s.sorts.m[k] = sortEntry{uids: uids, expires: now.Add(30 * time.Second)}
	return uids, nil
}

// ---- reading -----------------------------------------------------------------------------------------

// AttachmentView describes an attachment for the reader.
type AttachmentView struct {
	Index       int
	Filename    string
	ContentType string
	Size        int64
	Inline      bool
}

// MessageView is a message ready for the reader. HTML is sanitised and safe for the sandboxed frame.
type MessageView struct {
	ID                  string
	Mailbox             string
	Subject             string
	From, To, Cc        []mail.Address
	ReplyTo             []mail.Address
	Date                time.Time
	Text                string
	HTML                string
	RemoteImagesBlocked int
	// RemoteImagesProxied are remote images that load, through the proxy, because the user allowed them.
	RemoteImagesProxied int
	// Sender is the address the reader would trust for images, and SenderImagesAllowed says whether it already is.
	Sender              string
	SenderImagesAllowed bool
	Attachments         []AttachmentView
	Size                int
}

// maxHTMLBytes bounds what is sanitised: a message with megabytes of markup is shown as text.
const maxHTMLBytes = 4 << 20

func (s *Service) fetchRaw(ctx context.Context, userID int64, id string) (mbox string, raw []byte, err error) {
	mbox, validity, uid, err := decodeID(id)
	if err != nil {
		return "", nil, err
	}
	err = s.with(ctx, userID, func(sess *imap.Session) error {
		st, err := sess.Examine(ctx, mbox)
		if err != nil {
			return err
		}
		if st.UIDValidity != validity {
			return imap.ErrUIDValidityChange
		}
		raw, err = sess.Raw(ctx, uid)
		return err
	})
	return mbox, raw, err
}

// MessageOptions are the reader's decisions about one message.
type MessageOptions struct {
	// LoadImages loads this message's remote images, through the proxy, this once.
	LoadImages bool
}

// Message fetches, parses and sanitises one message. The server's \Seen flag is untouched (BODY.PEEK). Remote images
// stay blocked unless the user asked for them for this message or trusts the sender.
func (s *Service) Message(ctx context.Context, userID int64, id string, opts MessageOptions) (MessageView, error) {
	mbox, raw, err := s.fetchRaw(ctx, userID, id)
	if err != nil {
		return MessageView{}, err
	}
	m, err := mail.Parse(raw)
	if err != nil {
		return MessageView{}, err
	}
	v := MessageView{
		ID: id, Mailbox: mbox, Subject: m.Subject, From: m.From, To: m.To, Cc: m.Cc, ReplyTo: m.ReplyTo, Date: m.Date,
		Text: m.Text, Size: len(raw),
	}
	if len(m.From) > 0 {
		if a, ok := normalizeSender(m.From[0].Addr); ok {
			v.Sender = a
			// Not knowing is the same as not trusting: a failure here must never load an image.
			if q, err := s.userQueries(ctx, userID); err == nil {
				v.SenderImagesAllowed, _ = q.ImageSenderAllowed(ctx, a)
			} else {
				s.log.WarnContext(ctx, "could not read the trusted senders", "user", userID, "error", err)
			}
		}
	}
	if m.HTML != "" && len(m.HTML) <= maxHTMLBytes {
		so := mail.SanitizeOptions{}
		if s.cfg.Images != nil && (opts.LoadImages || v.SenderImagesAllowed) {
			so.ProxyImage = func(remote string) (string, bool) { return s.imageLink(userID, remote) }
		}
		clean := mail.SanitizeHTMLWith(m.HTML, m.CID, so)
		v.HTML, v.RemoteImagesBlocked, v.RemoteImagesProxied = clean.HTML, clean.RemoteImagesBlocked, clean.RemoteImagesProxied
	}
	for _, a := range m.Attachments {
		v.Attachments = append(v.Attachments, AttachmentView{Index: a.Index, Filename: a.Filename, ContentType: a.ContentType, Size: a.Size, Inline: a.Inline})
	}
	return v, nil
}

// Raw returns the full source of a message, for "view source" and the EML download.
func (s *Service) Raw(ctx context.Context, userID int64, id string) ([]byte, error) {
	_, raw, err := s.fetchRaw(ctx, userID, id)
	return raw, err
}

// Attachment returns the content of one attachment.
func (s *Service) Attachment(ctx context.Context, userID int64, id string, index int) (mail.Attachment, []byte, error) {
	_, raw, err := s.fetchRaw(ctx, userID, id)
	if err != nil {
		return mail.Attachment{}, nil, err
	}
	a, data, err := mail.ExtractAttachment(raw, index)
	if err != nil {
		return mail.Attachment{}, nil, imap.ErrNoSuchMessage
	}
	return a, data, nil
}

// DecodeID reads an id made by EncodeID: the mailbox, the UIDVALIDITY and the UID of the message's copy.
func DecodeID(id string) (mailbox string, validity, uid uint32, err error) {
	return decodeID(id)
}

// Watch opens a connection of its own for the user, to wait for changes in INBOX (04 §3). It is not pooled: an IDLE
// holds its connection for as long as it waits. Credentials come the same way as everywhere, so a user whose password
// is known to be failing is not contacted, and a refused login marks the password as failing.
func (s *Service) Watch(ctx context.Context, userID int64, onChange func()) (*imap.Session, error) {
	cr, err := s.creds(ctx, userID)
	if err != nil {
		return nil, err
	}
	sess, err := imap.DialWatching(ctx, s.cfg.IMAP, cr.Login, cr.Password, onChange)
	if err != nil {
		var ae *imap.AuthError
		if errors.As(err, &ae) {
			_ = s.q.MarkImapPasswordFailing(context.WithoutCancel(ctx), db.MarkImapPasswordFailingParams{UserID: userID, Now: s.cfg.Now()})
		}
		return nil, err
	}
	return sess, nil
}
