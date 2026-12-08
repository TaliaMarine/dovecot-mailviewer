package syncer

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
)

// threadOf is the thread the message with this Message-ID is in, 0 when it is not in the index.
func (f *fixture) threadOf(msgID string) int64 {
	f.t.Helper()
	var id *int64
	if err := f.pool.QueryRow(context.Background(), "select thread_id from contents where stable_key = $1", "mid:"+msgID).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", msgID, err)
	}
	if id == nil {
		return 0
	}
	return *id
}

// reply adds a message that names the ones before it, the way a mail client writes a reply.
func (f *fixture) reply(folder, msgID, subject string, inReplyTo string, refs ...string) {
	f.t.Helper()
	uid := f.srv.add(folder, msgID, subject)
	f.srv.edit(folder, uid, func(m *imap.Meta) {
		if inReplyTo != "" {
			m.InReplyTo = []string{inReplyTo}
		}
		m.References = refs
	})
}

// Replies join the conversation across folders: a reply that is in Sent joins the thread of the message it answers.
func TestRepliesJoinTheirConversationAcrossFolders(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "root@example.test", "Plans")
	f.srv.add("Archive", "other@example.test", "Unrelated lunch")
	f.reply("Sent", "reply@example.test", "Re: Plans", "root@example.test", "root@example.test")
	f.reply("INBOX", "again@example.test", "Re: Plans", "reply@example.test", "root@example.test", "reply@example.test")
	f.sync("INBOX")
	f.sync("Archive")
	f.sync("Sent")

	root := f.threadOf("root@example.test")
	if root == 0 {
		t.Fatal("the root message has no thread")
	}
	for _, id := range []string{"reply@example.test", "again@example.test"} {
		if got := f.threadOf(id); got != root {
			t.Errorf("%s is in thread %d, want the root's %d", id, got, root)
		}
	}
	if got := f.threadOf("other@example.test"); got == root {
		t.Errorf("an unrelated message joined the thread")
	}
}

// A reply whose parent is not in the index still joins the conversation through the message it names.
func TestAMissingParentStillJoinsTheConversation(t *testing.T) {
	f := newFixture(t, 10)
	f.reply("INBOX", "child@example.test", "Re: gone", "parent-not-here@example.test", "parent-not-here@example.test")
	f.reply("INBOX", "grandchild@example.test", "Re: gone", "child@example.test", "parent-not-here@example.test", "child@example.test")
	f.sync("INBOX")
	if a, b := f.threadOf("child@example.test"), f.threadOf("grandchild@example.test"); a == 0 || a != b {
		t.Fatalf("child %d, grandchild %d: they must be one thread", a, b)
	}
}

// Messages that name nothing are joined on their subject, but only within 30 days of each other.
func TestSubjectsJoinOnlyWithinTheWindow(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "a@example.test", "Quarterly numbers")
	f.srv.add("INBOX", "b@example.test", "Quarterly numbers")
	f.srv.add("INBOX", "c@example.test", "Quarterly numbers")
	// The fake clock moves a minute per message; push the last one a year out.
	uid := f.srv.add("INBOX", "far@example.test", "Quarterly numbers")
	f.srv.edit("INBOX", uid, func(m *imap.Meta) { m.Arrived = m.Arrived.Add(400 * 24 * time.Hour); m.Date = m.Arrived })
	f.sync("INBOX")
	first := f.threadOf("a@example.test")
	if f.threadOf("b@example.test") != first || f.threadOf("c@example.test") != first {
		t.Fatal("messages with the same subject a minute apart must be one thread")
	}
	if f.threadOf("far@example.test") == first {
		t.Fatal("a message with the same subject a year later must not join the thread")
	}
}

// A thread keeps its id as messages arrive, and a message that a thread is searched by is found with it.
func TestAThreadKeepsItsIdAndIsSearchable(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "start@example.test", "Garden")
	f.sync("INBOX")
	id := f.threadOf("start@example.test")
	f.reply("Archive", "later@example.test", "Re: Garden", "start@example.test", "start@example.test")
	f.sync("Archive")
	if got := f.threadOf("start@example.test"); got != id {
		t.Fatalf("the thread's id changed from %d to %d", id, got)
	}
	hits, err := f.service().Search(context.Background(), f.uid, fmt.Sprintf("thread:%d", id), 10)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, h := range hits {
		subjects = append(subjects, h.Subject)
	}
	slices.Sort(subjects)
	if !slices.Equal(subjects, []string{"Garden", "Re: Garden"}) {
		t.Fatalf("thread:%d shows %v", id, subjects)
	}
	if hits[0].ThreadID != id {
		t.Errorf("the hit does not name its thread")
	}
}

// The thread operator takes a number, and says so when it does not get one.
func TestTheThreadOperatorNeedsANumber(t *testing.T) {
	f := newFixture(t, 10)
	if _, err := f.service().Search(context.Background(), f.uid, "thread:abc", 10); err == nil {
		t.Fatal("a thread that is not a number was accepted")
	}
}
