package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
)

// fakeServer is an IMAP server in memory: folders of messages with UIDs, flags and a change counter. The real
// Dovecot cannot be changed by this program (it only reads), so everything that changes on a server (new mail,
// expunges, moves, flag changes, a UIDVALIDITY reset) is provoked here.
type fakeServer struct {
	mu         sync.Mutex
	folders    map[string]*fakeFolder
	order      []string
	condstore  bool
	clock      time.Time
	metaCalls  int
	flagsSince []uint64 // the counter each FlagsSince call was given
	failMeta   error    // returned by the next Meta call, once
	nextValid  uint32
	bodies     map[string]string // the source of a message, by Message-ID; others get a plain default
	bodyCalls  int
	bodyUIDs   []uint32 // every UID a Bodies call asked for
	bodyErr    error    // when set, every Bodies call fails with it
}

type fakeFolder struct {
	validity uint32
	uidnext  uint32
	modseq   uint64
	msgs     map[uint32]*imap.Meta
	special  string
	noselect bool
}

func newFakeServer() *fakeServer {
	return &fakeServer{folders: map[string]*fakeFolder{}, condstore: true, clock: time.Date(2025, 3, 1, 9, 0, 0, 0, time.UTC), nextValid: 1000,
		bodies: map[string]string{}}
}

func (s *fakeServer) folder(name string) *fakeFolder {
	if f, ok := s.folders[name]; ok {
		return f
	}
	s.nextValid++
	f := &fakeFolder{validity: s.nextValid, uidnext: 1, modseq: 1, msgs: map[uint32]*imap.Meta{}}
	s.folders[name] = f
	s.order = append(s.order, name)
	return f
}

// add delivers a message and returns its UID. messageID "" makes a message without a Message-ID.
func (s *fakeServer) add(folder, messageID, subject string, flags ...string) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.folder(folder)
	uid := f.uidnext
	f.uidnext++
	f.modseq++
	s.clock = s.clock.Add(time.Minute)
	f.msgs[uid] = &imap.Meta{
		UID: uid, Flags: slices.Clone(flags), ModSeq: f.modseq, Arrived: s.clock, Size: int64(1000 + uid), Subject: subject,
		Date: s.clock.Add(-time.Hour), From: []imap.Address{{Name: "Sender", Addr: "Sender@Example.test"}}, MessageID: messageID,
	}
	return uid
}

func (s *fakeServer) expunge(folder string, uids ...uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.folders[folder]
	for _, u := range uids {
		delete(f.msgs, u)
	}
	f.modseq++
}

func (s *fakeServer) setFlags(folder string, uid uint32, flags ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.folders[folder]
	f.modseq++
	f.msgs[uid].Flags = slices.Clone(flags)
	f.msgs[uid].ModSeq = f.modseq
}

// setBody gives a message its source, which the text pass will read.
func (s *fakeServer) setBody(messageID, raw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies[messageID] = raw
}

// setSize changes what the server says a message weighs.
func (s *fakeServer) setSize(folder string, uid uint32, size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders[folder].msgs[uid].Size = size
}

// resetValidity renumbers a folder the way a server does after it rebuilt the mailbox: new UIDVALIDITY, new UIDs.
func (s *fakeServer) resetValidity(folder string, drop ...uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.folders[folder]
	s.nextValid++
	f.validity = s.nextValid
	old := f.msgs
	f.msgs = map[uint32]*imap.Meta{}
	f.uidnext = 1
	f.modseq++
	for u := uint32(1); u < uint32(len(old))+uint32(len(drop))+5; u++ {
		m, ok := old[u]
		if !ok || slices.Contains(drop, u) {
			continue
		}
		c := *m
		c.UID = f.uidnext
		c.ModSeq = f.modseq
		f.msgs[c.UID] = &c
		f.uidnext++
	}
}

// Do implements Connector. Each call is a fresh connection with nothing selected.
func (s *fakeServer) Do(ctx context.Context, _ int64, fn func(Source) error) error {
	return fn(&fakeSource{s: s})
}

type fakeSource struct {
	s   *fakeServer
	sel string
}

func (f *fakeSource) Mailboxes(context.Context) ([]imap.Mailbox, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []imap.Mailbox
	for _, n := range f.s.order {
		fo := f.s.folders[n]
		unseen := 0
		for _, m := range fo.msgs {
			if !slices.Contains(m.Flags, `\Seen`) {
				unseen++
			}
		}
		out = append(out, imap.Mailbox{Name: n, Delimiter: "/", SpecialUse: fo.special, Selectable: !fo.noselect, Messages: uint32(len(fo.msgs)), Unseen: uint32(unseen)})
	}
	return out, nil
}

func (f *fakeSource) Examine(_ context.Context, name string) (imap.MailboxState, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	fo, ok := f.s.folders[name]
	if !ok {
		return imap.MailboxState{}, imap.ErrNoSuchMailbox
	}
	f.sel = name
	st := imap.MailboxState{UIDValidity: fo.validity, UIDNext: fo.uidnext, Messages: uint32(len(fo.msgs))}
	if f.s.condstore {
		st.HighestModSeq = fo.modseq
	}
	return st, nil
}

func (f *fakeSource) AllUIDs(context.Context) ([]uint32, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []uint32
	for u := range f.s.folders[f.sel].msgs {
		out = append(out, u)
	}
	slices.Sort(out)
	return out, nil
}

func (f *fakeSource) Meta(_ context.Context, uids []uint32) ([]imap.Meta, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	f.s.metaCalls++
	if err := f.s.failMeta; err != nil {
		f.s.failMeta = nil
		return nil, err
	}
	var out []imap.Meta
	for _, u := range uids {
		if m, ok := f.s.folders[f.sel].msgs[u]; ok { // expunged since the listing: simply missing
			c := *m
			if !f.s.condstore {
				c.ModSeq = 0
			}
			out = append(out, c)
		}
	}
	return out, nil
}

// Bodies implements Source. A message with no source given gets a short plain one that names its subject.
func (f *fakeSource) Bodies(_ context.Context, uids []uint32) ([]imap.Body, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	f.s.bodyCalls++
	f.s.bodyUIDs = append(f.s.bodyUIDs, uids...)
	if f.s.bodyErr != nil {
		return nil, f.s.bodyErr
	}
	var out []imap.Body
	for _, u := range uids {
		m, ok := f.s.folders[f.sel].msgs[u]
		if !ok { // expunged since the listing
			continue
		}
		raw, ok := f.s.bodies[m.MessageID]
		if !ok {
			raw = "From: Sender <sender@example.test>\r\nSubject: " + m.Subject + "\r\nMessage-ID: <" + m.MessageID + ">\r\n" +
				"Content-Type: text/plain\r\n\r\n" + m.Subject + " default body\r\n"
		}
		out = append(out, imap.Body{UID: u, Raw: []byte(raw)})
	}
	return out, nil
}

func (f *fakeSource) FlagsSince(_ context.Context, modseq uint64) ([]imap.FlagState, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	f.s.flagsSince = append(f.s.flagsSince, modseq)
	var out []imap.FlagState
	for u, m := range f.s.folders[f.sel].msgs {
		if f.s.condstore && modseq > 0 && m.ModSeq <= modseq {
			continue
		}
		fs := imap.FlagState{UID: u, Flags: slices.Clone(m.Flags)}
		if f.s.condstore {
			fs.ModSeq = m.ModSeq
		}
		out = append(out, fs)
	}
	return out, nil
}

var errBoom = errors.New("the server dropped the connection\nwith a second line that must not be kept")

func id(n int) string { return fmt.Sprintf("m%d@example.test", n) }
