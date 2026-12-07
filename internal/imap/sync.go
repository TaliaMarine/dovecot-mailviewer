package imap

import (
	"bufio"
	"bytes"
	"context"
	"net/textproto"
	"slices"
	"strings"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// The operations the sync engine needs (04 §3). All of them read: EXAMINE, SEARCH, and FETCH with BODY.PEEK.

// AllUIDs returns every UID of the open mailbox, ascending, by UID SEARCH ALL. With ESEARCH the server answers with a
// compact range list, so a mailbox of 100,000 messages costs a few kilobytes.
func (s *Session) AllUIDs(ctx context.Context) ([]uint32, error) {
	var out []uint32
	err := s.run(ctx, func() error {
		data, err := s.c.UIDSearch(&goimap.SearchCriteria{}, &goimap.SearchOptions{ReturnAll: s.c.Caps().Has(goimap.CapESearch)}).Wait()
		if err != nil {
			return err
		}
		uids := data.AllUIDs()
		out = make([]uint32, 0, len(uids))
		for _, u := range uids {
			out = append(out, uint32(u))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(out)
	return out, nil
}

// Meta is what the index keeps of a message before its text is fetched.
type Meta struct {
	UID            uint32
	Flags          []string // system flags and keywords, as the server wrote them
	ModSeq         uint64   // 0 without CONDSTORE
	Arrived        time.Time
	Size           int64
	Subject        string
	Date           time.Time // the Date header; zero when it is missing or unreadable
	From           []Address
	To             []Address
	Cc             []Address
	ReplyTo        []Address
	MessageID      string   // without the angle brackets
	InReplyTo      []string // without the angle brackets
	References     []string
	ListID         string
	HasAttachments bool
}

// metaHeaders are the header fields fetched next to the envelope.
var metaHeaders = []string{"References", "List-Id", "Message-Id", "In-Reply-To"}

// Meta fetches the index data for the given UIDs of the open mailbox. A message expunged since the UIDs were
// listed is simply missing from the answer.
func (s *Session) Meta(ctx context.Context, uids []uint32) ([]Meta, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	section := &goimap.FetchItemBodySection{Specifier: goimap.PartSpecifierHeader, HeaderFields: metaHeaders, Peek: true}
	var bufs []*imapclient.FetchMessageBuffer
	err := s.run(ctx, func() error {
		var err error
		bufs, err = s.c.Fetch(uidSet(uids), &goimap.FetchOptions{
			UID: true, Flags: true, InternalDate: true, RFC822Size: true, Envelope: true, ModSeq: s.c.Caps().Has(goimap.CapCondStore),
			BodyStructure: &goimap.FetchItemBodyStructure{},
			BodySection:   []*goimap.FetchItemBodySection{section},
		}).Collect()
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Meta, 0, len(bufs))
	for _, b := range bufs {
		m := Meta{UID: uint32(b.UID), Arrived: b.InternalDate, Size: b.RFC822Size, ModSeq: b.ModSeq}
		for _, f := range b.Flags {
			m.Flags = append(m.Flags, string(f))
		}
		if e := b.Envelope; e != nil {
			m.Subject, m.Date = e.Subject, e.Date
			m.From, m.To, m.Cc, m.ReplyTo = addrs(e.From), addrs(e.To), addrs(e.Cc), addrs(e.ReplyTo)
			m.MessageID = trimAngle(e.MessageID)
			for _, r := range e.InReplyTo {
				if r = trimAngle(r); r != "" {
					m.InReplyTo = append(m.InReplyTo, r)
				}
			}
		}
		if b.BodyStructure != nil {
			m.HasAttachments = hasAttachment(b.BodyStructure)
		}
		if raw := b.FindBodySection(section); raw != nil {
			applyHeader(&m, raw)
		}
		out = append(out, m)
	}
	return out, nil
}

// applyHeader reads the fetched header fields. They fill in what the envelope does not carry (References, List-Id)
// and what a malformed envelope lost (the Message-Id).
func applyHeader(m *Meta, raw []byte) {
	h, _ := textproto.NewReader(bufio.NewReader(bytes.NewReader(append(bytes.TrimRight(raw, "\r\n"), "\r\n\r\n"...)))).ReadMIMEHeader()
	if refs := h.Get("References"); refs != "" {
		m.References = splitIDs(refs)
	}
	if lid := strings.TrimSpace(h.Get("List-Id")); lid != "" {
		m.ListID = strings.ToLower(trimAngle(lastAngle(lid)))
	}
	if m.MessageID == "" {
		m.MessageID = trimAngle(strings.TrimSpace(h.Get("Message-Id")))
	}
	if len(m.InReplyTo) == 0 {
		m.InReplyTo = splitIDs(h.Get("In-Reply-To"))
	}
}

func trimAngle(s string) string { return strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "<>")) }

// lastAngle returns the <id> of a List-Id such as `Some list <list.example.org>`.
func lastAngle(s string) string {
	if i := strings.LastIndex(s, "<"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j > 0 {
			return s[i : i+j+1]
		}
	}
	return s
}

// splitIDs reads a list of message ids written as <a@b> <c@d>.
func splitIDs(s string) []string {
	var out []string
	for _, f := range strings.Fields(s) {
		if f = trimAngle(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// FlagState is the flags of one message, and the change counter of that state.
type FlagState struct {
	UID    uint32
	Flags  []string
	ModSeq uint64
}

// FlagsSince returns the flags of every message that changed after modseq (UID FETCH 1:* (FLAGS) (CHANGEDSINCE n)).
// With modseq 0, or on a server without CONDSTORE, it returns the flags of every message.
func (s *Session) FlagsSince(ctx context.Context, modseq uint64) ([]FlagState, error) {
	var bufs []*imapclient.FetchMessageBuffer
	err := s.run(ctx, func() error {
		cond := s.c.Caps().Has(goimap.CapCondStore)
		opts := &goimap.FetchOptions{UID: true, Flags: true, ModSeq: cond}
		if cond && modseq > 0 {
			opts.ChangedSince = modseq
		}
		var all goimap.UIDSet
		all.AddRange(1, 0) // 1:*
		var err error
		bufs, err = s.c.Fetch(all, opts).Collect()
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]FlagState, 0, len(bufs))
	for _, b := range bufs {
		f := FlagState{UID: uint32(b.UID), ModSeq: b.ModSeq}
		for _, fl := range b.Flags {
			f.Flags = append(f.Flags, string(fl))
		}
		out = append(out, f)
	}
	return out, nil
}

// Body is the whole source of one message, as the server holds it.
type Body struct {
	UID uint32
	Raw []byte
}

// Bodies fetches the whole source of the given UIDs of the open mailbox, for the text pass. BODY.PEEK is used, so the
// server does not mark them read. A message expunged since the UIDs were listed is missing from the answer. The
// caller keeps each batch to a size it can hold: the whole batch is in memory at once.
func (s *Session) Bodies(ctx context.Context, uids []uint32) ([]Body, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	section := &goimap.FetchItemBodySection{Peek: true}
	var bufs []*imapclient.FetchMessageBuffer
	err := s.run(ctx, func() error {
		var err error
		bufs, err = s.c.Fetch(uidSet(uids), &goimap.FetchOptions{
			UID: true, BodySection: []*goimap.FetchItemBodySection{section},
		}).Collect()
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Body, 0, len(bufs))
	for _, b := range bufs {
		if raw := b.FindBodySection(section); raw != nil {
			out = append(out, Body{UID: uint32(b.UID), Raw: raw})
		}
	}
	return out, nil
}
