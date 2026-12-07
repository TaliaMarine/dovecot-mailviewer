package imap

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// These run against the seeded dev Dovecot (task dev:up, task seed) and change nothing in it.

func bobSession(t *testing.T) *Session {
	t.Helper()
	cfg, cr := devCreds(t, "bob")
	s, err := Dial(context.Background(), cfg, cr.Login, cr.Password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func unseenOf(t *testing.T, s *Session, name string) uint32 {
	t.Helper()
	list, err := s.Mailboxes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if m.Name == name {
			return m.Unseen
		}
	}
	t.Fatalf("no mailbox %s", name)
	return 0
}

func TestSyncReadsTheWholeMailboxAndChangesNothing(t *testing.T) {
	ctx := context.Background()
	s := bobSession(t)
	unseenBefore := unseenOf(t, s, "INBOX")
	st, err := s.Examine(ctx, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if st.UIDValidity == 0 || st.HighestModSeq == 0 {
		t.Fatalf("the state lacks what a sync needs (validity %d, modseq %d): does Dovecot offer CONDSTORE?", st.UIDValidity, st.HighestModSeq)
	}

	uids, err := s.AllUIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if uint32(len(uids)) != st.Messages || !slices.IsSorted(uids) || len(uids) == 0 {
		t.Fatalf("%d UIDs for %d messages, sorted: %v", len(uids), st.Messages, slices.IsSorted(uids))
	}
	if uids[len(uids)-1] >= st.UIDNext {
		t.Errorf("a UID %d at or beyond UIDNEXT %d", uids[len(uids)-1], st.UIDNext)
	}

	// Metadata for a spread of messages, newest and oldest, plus a UID that does not exist.
	ask := []uint32{uids[0], uids[len(uids)/2], uids[len(uids)-1], 999999}
	metas, err := s.Meta(ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 3 {
		t.Fatalf("%d answers for 3 real messages and one that does not exist", len(metas))
	}
	for _, m := range metas {
		if m.Arrived.IsZero() || m.Size <= 0 || m.UID == 0 {
			t.Errorf("incomplete: %+v", m)
		}
		if m.Subject == "" && len(m.From) == 0 {
			t.Errorf("no envelope: %+v", m)
		}
		if m.MessageID == "" || strings.ContainsAny(m.MessageID, "<> ") {
			t.Errorf("message id %q: want it without brackets", m.MessageID)
		}
		if m.ModSeq == 0 {
			t.Errorf("uid %d has no modseq", m.UID)
		}
	}

	// Flags: everything, then nothing changed since the mailbox's own counter.
	all, err := s.FlagsSince(ctx, 0)
	if err != nil || len(all) != len(uids) {
		t.Fatalf("flags for %d of %d messages: %v", len(all), len(uids), err)
	}
	seen := 0
	for _, f := range all {
		if slices.Contains(f.Flags, `\Seen`) {
			seen++
		}
	}
	if want := len(uids) - int(unseenBefore); seen != want {
		t.Errorf("%d messages are seen, the server says %d", seen, want)
	}
	none, err := s.FlagsSince(ctx, st.HighestModSeq)
	if err != nil || len(none) != 0 {
		t.Errorf("%d changes after the newest counter (%v)", len(none), err)
	}

	// Nothing above set a flag or created a folder.
	if after := unseenOf(t, s, "INBOX"); after != unseenBefore {
		t.Errorf("reading changed the unseen count from %d to %d", unseenBefore, after)
	}
}

func TestMetaCarriesThreadingAndListHeaders(t *testing.T) {
	ctx := context.Background()
	s := bobSession(t)
	if _, err := s.Examine(ctx, "INBOX"); err != nil {
		t.Fatal(err)
	}
	uids, _ := s.AllUIDs(ctx)
	metas, err := s.Meta(ctx, uids)
	if err != nil {
		t.Fatal(err)
	}
	var replies, refs, lists int
	for _, m := range metas {
		if len(m.InReplyTo) > 0 {
			replies++
		}
		if len(m.References) > 0 {
			refs++
			for _, r := range m.References {
				if strings.ContainsAny(r, "<> ") {
					t.Fatalf("reference %q has brackets or spaces", r)
				}
			}
		}
		if m.ListID != "" {
			lists++
			if strings.ContainsAny(m.ListID, "<> ") || m.ListID != strings.ToLower(m.ListID) {
				t.Errorf("list id %q", m.ListID)
			}
		}
	}
	if replies == 0 || refs == 0 {
		t.Errorf("no threading data in %d messages (%d replies, %d with references): the seeded corpus has threads", len(metas), replies, refs)
	}
	t.Logf("%d messages: %d replies, %d with references, %d from lists", len(metas), replies, refs, lists)
}

func TestExamineWithoutAMailboxIsStillAnError(t *testing.T) {
	s := bobSession(t)
	if _, err := s.Examine(context.Background(), "No/Such/Folder"); err != ErrNoSuchMailbox {
		t.Errorf("%v", err)
	}
}
