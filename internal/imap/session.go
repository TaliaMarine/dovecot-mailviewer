// Package imap is the application's only way to read mail from Dovecot, and it is read-only by construction
// (G-03, 04 §7). It is the one place in the server allowed to import the IMAP client, and a test fails the
// build if this package ever issues a command that changes the mailbox, opens one for writing, or fetches a
// body in a way that would set \Seen. See guard_test.go.
package imap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Config says where Dovecot is and how to trust it.
type Config struct {
	Addr   string // host:port of the IMAPS listener
	CAFile string // PEM file to trust instead of the system roots (the dev stack is self-signed)
	// Timeout bounds one operation. Zero means 30 seconds.
	Timeout time.Duration
}

func (c Config) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 30 * time.Second
}

func (c Config) tls() (*tls.Config, error) {
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return nil, fmt.Errorf("imap: bad address %q: %w", c.Addr, err)
	}
	t := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("imap: CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("imap: no certificates in %s", c.CAFile)
		}
		t.RootCAs = pool
	}
	return t, nil
}

// Session is one authenticated, read-only IMAP connection. It is not safe for concurrent use: the Pool hands
// it to one caller at a time.
type Session struct {
	c        *imapclient.Client
	nc       net.Conn
	cfg      Config
	selected string
	state    MailboxState
	mu       sync.Mutex
	closed   bool
}

// Dial connects over TLS and logs in with the password (AUTHENTICATE PLAIN is what LOGIN amounts to over TLS).
func Dial(ctx context.Context, cfg Config, login, password string) (*Session, error) {
	return dial(ctx, cfg, login, password, &imapclient.Options{})
}

func dial(ctx context.Context, cfg Config, login, password string, opts *imapclient.Options) (*Session, error) {
	tc, err := cfg.tls()
	if err != nil {
		return nil, err
	}
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: tc}
	nc, err := d.DialContext(ctx, "tcp", cfg.Addr)
	if err != nil {
		return nil, conn(err)
	}
	// The greeting and the login get a deadline. It is cleared afterwards: the client reads continuously in the
	// background, and a lingering read deadline would kill an idle connection.
	_ = nc.SetDeadline(time.Now().Add(15 * time.Second))
	opts.TLSConfig = tc
	c := imapclient.New(nc, opts)
	s := &Session{c: c, nc: nc, cfg: cfg}
	if err := c.Login(login, password).Wait(); err != nil {
		_ = nc.Close()
		return nil, classifyLogin(err)
	}
	_ = nc.SetDeadline(time.Time{})
	return s, nil
}

// classifyLogin separates "the credentials were refused" from everything else. Only the first may ever be treated
// as a bad password: calling a temporary condition (connection limit, server busy) a wrong password would lock a
// user out of a mailbox whose password is fine, until they re-entered it.
func classifyLogin(err error) error {
	var ie *goimap.Error
	if !errors.As(err, &ie) {
		return conn(err)
	}
	text := strings.TrimSpace(ie.Text)
	switch {
	case ie.Type != goimap.StatusResponseTypeNo:
		return conn(err) // BAD or anything else: a protocol problem, not a verdict on the password
	case ie.Code == goimap.ResponseCodeAuthenticationFailed, ie.Code == goimap.ResponseCodeAuthorizationFailed,
		ie.Code == goimap.ResponseCodeExpired, ie.Code == "":
		return &AuthError{Text: text} // a bare NO to LOGIN is how servers without response codes say "wrong"
	}
	return conn(&ServerRefusal{Code: string(ie.Code), Text: text})
}

// Close ends the connection. Safe to call twice.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	_ = s.c.Close()
	_ = s.nc.Close()
}

// run executes one operation, giving up (and closing the connection) when ctx ends or the timeout passes. A
// connection abandoned mid-command is in an unknown state, so it is not reused.
func (s *Session) run(ctx context.Context, op func() error) error {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.timeout())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- op() }()
	select {
	case err := <-done:
		return classifyOp(err)
	case <-ctx.Done():
		s.Close()
		return conn(ctx.Err())
	}
}

func classifyOp(err error) error {
	if err == nil {
		return nil
	}
	var ie *goimap.Error
	if errors.As(err, &ie) {
		return err // the server answered: not a connection problem
	}
	var ne net.Error
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.As(err, &ne) ||
		strings.Contains(err.Error(), "closed") || strings.Contains(err.Error(), "connection") {
		return conn(err)
	}
	return err
}

// ---- mailboxes ---------------------------------------------------------------------------------------

// Mailbox is a folder with the counts shown in the sidebar.
type Mailbox struct {
	Name       string
	Delimiter  string
	SpecialUse string // "archive", "sent", "trash", "junk", "drafts", "flagged", "all", or ""
	Selectable bool
	Messages   uint32
	Unseen     uint32
}

var specialUse = map[goimap.MailboxAttr]string{
	goimap.MailboxAttrArchive: "archive", goimap.MailboxAttrSent: "sent", goimap.MailboxAttrTrash: "trash",
	goimap.MailboxAttrJunk: "junk", goimap.MailboxAttrDrafts: "drafts", goimap.MailboxAttrFlagged: "flagged", goimap.MailboxAttrAll: "all",
}

// Mailboxes lists every folder with its message and unseen counts (LIST-STATUS, one round trip).
func (s *Session) Mailboxes(ctx context.Context) ([]Mailbox, error) {
	var out []Mailbox
	err := s.run(ctx, func() error {
		list, err := s.c.List("", "*", &goimap.ListOptions{
			ReturnStatus:     &goimap.StatusOptions{NumMessages: true, NumUnseen: true},
			ReturnSpecialUse: true,
		}).Collect()
		if err != nil {
			return err
		}
		for _, l := range list {
			m := Mailbox{Name: l.Mailbox, Delimiter: string(l.Delim), Selectable: true}
			for _, a := range l.Attrs {
				if a == goimap.MailboxAttrNoSelect || a == goimap.MailboxAttrNonExistent {
					m.Selectable = false
				}
				if u, ok := specialUse[a]; ok {
					m.SpecialUse = u
				}
			}
			if l.Status != nil {
				if l.Status.NumMessages != nil {
					m.Messages = *l.Status.NumMessages
				}
				if l.Status.NumUnseen != nil {
					m.Unseen = *l.Status.NumUnseen
				}
			}
			out = append(out, m)
		}
		return nil
	})
	return out, err
}

// MailboxState is what EXAMINE reports.
type MailboxState struct {
	UIDValidity uint32
	UIDNext     uint32
	Messages    uint32
	// HighestModSeq is the mailbox's change counter, 0 when the server has no CONDSTORE.
	HighestModSeq uint64
}

// Examine opens a mailbox read-only. It never uses SELECT: with EXAMINE the server itself refuses any change
// to the mailbox, whatever else goes wrong (04 §7).
func (s *Session) Examine(ctx context.Context, mailbox string) (MailboxState, error) {
	var st MailboxState
	err := s.run(ctx, func() error {
		// With CONDSTORE the server also reports the mailbox's change counter, which lets a sync ask for only what
		// changed since last time. It is still EXAMINE: nothing can be written.
		cond := s.c.Caps().Has(goimap.CapCondStore)
		data, err := s.c.Select(mailbox, &goimap.SelectOptions{ReadOnly: true, CondStore: cond}).Wait()
		if err != nil {
			return err
		}
		st = MailboxState{UIDValidity: data.UIDValidity, UIDNext: uint32(data.UIDNext), Messages: data.NumMessages, HighestModSeq: data.HighestModSeq}
		return nil
	})
	if err != nil {
		var ie *goimap.Error
		if errors.As(err, &ie) && (ie.Code == goimap.ResponseCodeNonExistent || ie.Type == goimap.StatusResponseTypeNo) {
			return st, ErrNoSuchMailbox
		}
		return st, err
	}
	s.selected, s.state = mailbox, st
	return st, nil
}

// Selected reports which mailbox is open, if any.
func (s *Session) Selected() (string, MailboxState) { return s.selected, s.state }

// SortedUIDs returns the UIDs of the open mailbox, newest arrival first (SORT (REVERSE ARRIVAL)).
func (s *Session) SortedUIDs(ctx context.Context) ([]uint32, error) {
	var uids []uint32
	err := s.run(ctx, func() error {
		var err error
		uids, err = s.c.UIDSort(&imapclient.SortOptions{
			SearchCriteria: &goimap.SearchCriteria{},
			SortCriteria:   []imapclient.SortCriterion{{Key: imapclient.SortKeyArrival, Reverse: true}},
		}).Wait()
		return err
	})
	return uids, err
}

// ---- messages ----------------------------------------------------------------------------------------

// Address is a mailbox address from an envelope.
type Address struct{ Name, Addr string }

// Summary is one row of the message list.
type Summary struct {
	UID            uint32
	Subject        string
	From           []Address
	Date           time.Time // the Date header, from the envelope
	Arrived        time.Time // INTERNALDATE
	Seen           bool
	Flagged        bool
	Answered       bool
	Size           int64
	HasAttachments bool
}

func addrs(in []goimap.Address) []Address {
	out := make([]Address, 0, len(in))
	for _, a := range in {
		out = append(out, Address{Name: a.Name, Addr: a.Addr()})
	}
	return out
}

// Summaries fetches the list rows for the given UIDs of the open mailbox, in the order asked.
func (s *Session) Summaries(ctx context.Context, uids []uint32) ([]Summary, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	var bufs []*imapclient.FetchMessageBuffer
	err := s.run(ctx, func() error {
		var err error
		bufs, err = s.c.Fetch(uidSet(uids), &goimap.FetchOptions{
			UID: true, Flags: true, Envelope: true, InternalDate: true, RFC822Size: true,
			BodyStructure: &goimap.FetchItemBodyStructure{},
		}).Collect()
		return err
	})
	if err != nil {
		return nil, err
	}
	by := make(map[uint32]Summary, len(bufs))
	for _, b := range bufs {
		sum := Summary{UID: uint32(b.UID), Arrived: b.InternalDate, Size: b.RFC822Size}
		if e := b.Envelope; e != nil {
			sum.Subject, sum.Date, sum.From = e.Subject, e.Date, addrs(e.From)
		}
		if sum.Date.IsZero() {
			sum.Date = b.InternalDate
		}
		for _, f := range b.Flags {
			switch f {
			case goimap.FlagSeen:
				sum.Seen = true
			case goimap.FlagFlagged:
				sum.Flagged = true
			case goimap.FlagAnswered:
				sum.Answered = true
			}
		}
		if b.BodyStructure != nil {
			sum.HasAttachments = hasAttachment(b.BodyStructure)
		}
		by[sum.UID] = sum
	}
	out := make([]Summary, 0, len(uids))
	for _, u := range uids {
		if s, ok := by[u]; ok {
			out = append(out, s) // a message expunged since the SORT is simply missing
		}
	}
	return out, nil
}

func hasAttachment(bs goimap.BodyStructure) bool {
	found := false
	bs.Walk(func(_ []int, part goimap.BodyStructure) bool {
		sp, ok := part.(*goimap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		if d := sp.Disposition(); d != nil && strings.EqualFold(d.Value, "attachment") {
			found = true
		} else if !strings.EqualFold(sp.Type, "text") && sp.Filename() != "" && (d == nil || !strings.EqualFold(d.Value, "inline")) {
			found = true
		}
		return !found
	})
	return found
}

// hasCalendar reports whether a message has a text/calendar part: an invitation, or a reply to one.
func hasCalendar(bs goimap.BodyStructure) bool {
	found := false
	bs.Walk(func(_ []int, part goimap.BodyStructure) bool {
		if sp, ok := part.(*goimap.BodyStructureSinglePart); ok && strings.EqualFold(sp.Type, "text") && strings.EqualFold(sp.Subtype, "calendar") {
			found = true
		}
		return !found
	})
	return found
}

// MaxMessageBytes bounds what is fetched into memory for reading, downloading or exporting one message.
const MaxMessageBytes = 64 << 20

// Raw returns the full source of a message. BODY.PEEK is used, so the server does not mark it \Seen: reading
// mail here never changes it there (G-03, G-03a).
func (s *Session) Raw(ctx context.Context, uid uint32) ([]byte, error) {
	var size int64 = -1
	err := s.run(ctx, func() error {
		bufs, err := s.c.Fetch(uidSet([]uint32{uid}), &goimap.FetchOptions{UID: true, RFC822Size: true}).Collect()
		if err == nil && len(bufs) == 1 {
			size = bufs[0].RFC822Size
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if size < 0 {
		return nil, ErrNoSuchMessage
	}
	if size > MaxMessageBytes {
		return nil, ErrTooLarge
	}
	var raw []byte
	err = s.run(ctx, func() error {
		section := &goimap.FetchItemBodySection{Peek: true}
		bufs, err := s.c.Fetch(uidSet([]uint32{uid}), &goimap.FetchOptions{UID: true, BodySection: []*goimap.FetchItemBodySection{section}}).Collect()
		if err != nil {
			return err
		}
		if len(bufs) == 1 {
			raw = bufs[0].FindBodySection(section)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, ErrNoSuchMessage
	}
	return raw, nil
}

func uidSet(uids []uint32) goimap.UIDSet {
	var set goimap.UIDSet
	for _, u := range uids {
		set.AddNum(goimap.UID(u))
	}
	return set
}
