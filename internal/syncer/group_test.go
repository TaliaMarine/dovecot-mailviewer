package syncer

import (
	"context"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) grouped(q string, g search.Group) []search.Hit {
	f.t.Helper()
	hits, err := (&search.Service{Users: f.users}).SearchBy(context.Background(), f.uid, q, 50, g)
	if err != nil {
		f.t.Fatalf("search %q by %q: %v", q, g, err)
	}
	return hits
}

// Grouped by conversation, a search gives one row for each conversation: its best match, and how many messages of it match.
func TestResultsGroupedByConversation(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "r@example.test", "Budget plan")
	f.reply("Sent", "r2@example.test", "Re: Budget plan", "r@example.test", "r@example.test")
	f.reply("INBOX", "r3@example.test", "Re: Budget plan", "r2@example.test", "r@example.test", "r2@example.test")
	f.srv.add("INBOX", "o@example.test", "Budget for the garden")
	f.srv.add("INBOX", "x@example.test", "Lunch")
	f.sync("INBOX")
	f.sync("Sent")

	if all := f.grouped("budget", search.GroupNone); len(all) != 4 {
		t.Fatalf("ungrouped: %d messages, want 4", len(all))
	}
	hits := f.grouped("budget", search.GroupThread)
	if len(hits) != 2 {
		t.Fatalf("grouped by conversation: %d rows, want 2", len(hits))
	}
	var whole, single *search.Hit
	for i := range hits {
		switch hits[i].GroupCount {
		case 3:
			whole = &hits[i]
		case 1:
			single = &hits[i]
		}
	}
	if whole == nil || single == nil || single.Subject != "Budget for the garden" {
		t.Fatalf("one conversation of 3 messages and one message of its own: %+v", hits)
	}
	// The conversation is the one thread: lists whole.
	if got := f.shown("thread:" + itoa(whole.ThreadID)); len(got) != 3 {
		t.Fatalf("thread: %v", got)
	}
}

// Grouped by sender, one row for each address.
func TestResultsGroupedBySender(t *testing.T) {
	f := newFixture(t, 10)
	for i, subj := range []string{"Quote one", "Quote two", "Quote three"} {
		f.srv.add("INBOX", itoa(int64(i))+"@example.test", subj)
	}
	f.sync("INBOX")
	hits := f.grouped("quote", search.GroupSender)
	if len(hits) != 1 || hits[0].GroupCount != 3 {
		t.Fatalf("%d rows, count %d: the fake server's messages all come from one address", len(hits), func() int {
			if len(hits) > 0 {
				return hits[0].GroupCount
			}
			return -1
		}())
	}
}

func TestAnUnknownGroupingIsRefused(t *testing.T) {
	f := newFixture(t, 10)
	if _, err := (&search.Service{Users: f.users}).SearchBy(context.Background(), f.uid, "x", 10, search.Group("planet")); err != search.ErrGroup {
		t.Fatalf("%v", err)
	}
}
