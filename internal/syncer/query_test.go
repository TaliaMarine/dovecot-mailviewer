package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// edit changes a message the fake server holds, for the people, attachments and sizes a test needs.
func (s *fakeServer) edit(folder string, uid uint32, fn func(*imap.Meta)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.folders[folder].msgs[uid])
}

func subjectsOf(hits []search.Hit) []string {
	out := []string{}
	for _, h := range hits {
		out = append(out, h.Subject)
	}
	slices.Sort(out)
	return out
}

// seedArchive is a small mailbox that every query test searches: people, folders, flags, dates and sizes all differ.
func seedArchive(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, 10)
	m1 := f.srv.add("INBOX", "m1@example.test", "Budget review", `\Flagged`)
	f.srv.edit("INBOX", m1, func(m *imap.Meta) {
		m.From = []imap.Address{{Name: "Alice Smith", Addr: "alice@acme.test"}}
		m.To = []imap.Address{{Name: "Bob", Addr: "bob@example.test"}}
		m.HasAttachments, m.Size = true, 3000
	})
	f.srv.setBody("m1@example.test", rawMsg("m1@example.test", "Budget review", "text/plain", "budget numbers for the zebra project"))

	m2 := f.srv.add("INBOX", "m2@example.test", "Lunch?")
	f.srv.edit("INBOX", m2, func(m *imap.Meta) {
		m.From = []imap.Address{{Name: "Carol", Addr: "carol@other.test"}}
		m.To = []imap.Address{{Name: "Alice", Addr: "alice@acme.test"}}
	})
	f.srv.setBody("m2@example.test", rawMsg("m2@example.test", "Lunch?", "text/plain", "pizza tomorrow"))

	m3 := f.srv.add("Archive", "m3@example.test", "Invoice 4471")
	f.srv.edit("Archive", m3, func(m *imap.Meta) {
		m.From = []imap.Address{{Name: "Acme Billing", Addr: "billing@acme.test"}}
		m.Cc = []imap.Address{{Name: "Dave", Addr: "dave@example.test"}}
		m.Size = 5 << 20
	})
	f.srv.setBody("m3@example.test", rawMsg("m3@example.test", "Invoice 4471", "text/plain; charset=utf-8",
		"Invoice number INV-2024-0042 is due. Crème brûlée."))
	f.srv.folders["Archive"].special = "archive"

	// An old message in the inbox, arrived in 2019.
	old := f.srv.add("INBOX", "old@example.test", "Old contract")
	f.srv.edit("INBOX", old, func(m *imap.Meta) { m.Arrived = time.Date(2019, 5, 1, 9, 0, 0, 0, time.UTC) })

	f.sync("INBOX")
	f.sync("Archive")
	return f
}

func (f *fixture) run(q string) ([]search.Hit, error) {
	return (&search.Service{Users: f.users, Now: func() time.Time { return time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC) }}).
		Search(context.Background(), f.uid, q, 50)
}

func TestTheQueryLanguageFindsMessagesByTheirParts(t *testing.T) {
	f := seedArchive(t)
	cases := []struct {
		q    string
		want []string
	}{
		{"budget", []string{"Budget review"}},
		{`"budget numbers"`, []string{"Budget review"}},
		{"from:alice", []string{"Budget review"}},
		{"from:alice@acme.test", []string{"Budget review"}},
		{"from:@acme.test", []string{"Budget review", "Invoice 4471"}},
		{"from:Acme", []string{"Budget review", "Invoice 4471"}}, // the domain acme.test contains it too
		{"to:bob", []string{"Budget review"}},
		{"to:@other.test", nil},
		{"cc:dave@example.test", []string{"Invoice 4471"}},
		{"participant:alice", []string{"Budget review", "Lunch?"}},
		{`subject:"budget review"`, []string{"Budget review"}},
		{"subject:invoice", []string{"Invoice 4471"}},
		{"body:pizza", []string{"Lunch?"}},
		{"in:archive", []string{"Invoice 4471"}},
		{"in:INBOX", []string{"Budget review", "Lunch?", "Old contract"}},
		{"in:inbox -in:archive has:attachment", []string{"Budget review"}},
		{"in:Projects/Q4", nil},
		{"is:flagged", []string{"Budget review"}},
		{"has:attachment", []string{"Budget review"}},
		{"INV-2024-0042", []string{"Invoice 4471"}},
		{"creme brulee", []string{"Invoice 4471"}},
		{"invoice*", []string{"Invoice 4471"}},
		{"inv*", []string{"Invoice 4471"}},
	}
	for _, c := range cases {
		hits, err := f.run(c.q)
		if err != nil {
			t.Errorf("%q: %v", c.q, err)
			continue
		}
		if got, want := subjectsOf(hits), sortedCopy(c.want); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", c.q, got, want)
		}
	}
}

func TestBooleanOperatorsAndNegation(t *testing.T) {
	f := seedArchive(t)
	cases := []struct {
		q    string
		want []string
	}{
		{"pizza OR invoice", []string{"Invoice 4471", "Lunch?"}},
		{"(pizza OR invoice) in:INBOX", []string{"Lunch?"}},
		{"pizza AND tomorrow", []string{"Lunch?"}},
		{"pizza AND budget", nil},
		{"budget -zebra", nil},
		{"budget -pizza", []string{"Budget review"}},
		{"-in:archive from:acme", []string{"Budget review"}},
		{"-in:archive from:alice", []string{"Budget review"}},
		{"-has:attachment -in:archive", []string{"Lunch?", "Old contract"}},
	}
	for _, c := range cases {
		hits, err := f.run(c.q)
		if err != nil {
			t.Errorf("%q: %v", c.q, err)
			continue
		}
		if got, want := subjectsOf(hits), sortedCopy(c.want); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", c.q, got, want)
		}
	}
}

func TestDatesAreReadFromTheArrivalOfTheMessage(t *testing.T) {
	f := seedArchive(t)
	cases := []struct {
		q    string
		want []string
	}{
		{"after:2025-03-01", []string{"Budget review", "Invoice 4471", "Lunch?"}},
		{"before:2025-03-01", []string{"Old contract"}},
		{"date:2019", []string{"Old contract"}},
		{"date:2025-03", []string{"Budget review", "Invoice 4471", "Lunch?"}},
		{"date:2025-03-01", []string{"Budget review", "Invoice 4471", "Lunch?"}},
		{"date:2025-04", nil},
		{"newer:30d", []string{"Budget review", "Invoice 4471", "Lunch?"}},
		{"older:2y", []string{"Old contract"}},
		{"newer:1w", nil},
	}
	for _, c := range cases {
		hits, err := f.run(c.q)
		if err != nil {
			t.Errorf("%q: %v", c.q, err)
			continue
		}
		if got, want := subjectsOf(hits), sortedCopy(c.want); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", c.q, got, want)
		}
	}
}

func TestSizesAreComparedInBytes(t *testing.T) {
	f := seedArchive(t)
	for q, want := range map[string][]string{
		"size:>1MB":            {"Invoice 4471"},
		"size:<1MB":            {"Budget review", "Lunch?", "Old contract"},
		"size:>=3000":          {"Budget review", "Invoice 4471"},
		"size:>2KB -size:>1MB": {"Budget review"},
	} {
		hits, err := f.run(q)
		if err != nil {
			t.Errorf("%q: %v", q, err)
			continue
		}
		if got := subjectsOf(hits); !slices.Equal(got, sortedCopy(want)) {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}

// The values are data, never SQL, and % and _ match themselves.
func TestValuesCannotChangeTheStatement(t *testing.T) {
	f := seedArchive(t)
	for _, q := range []string{
		`subject:"x' or 1=1 --"`, `from:"'; drop table contents; --"`, "subject:%", "subject:_", `body:\`,
		"budget OR '1'='1", `in:"INBOX' or '1'='1"`,
	} {
		hits, err := f.run(q)
		if err != nil {
			// A malformed query may be refused, but never by running SQL.
			var e *query.Error
			if !errors.As(err, &e) {
				t.Errorf("%q: %v", q, err)
			}
			continue
		}
		for _, h := range hits {
			if h.Subject == "Lunch?" || h.Subject == "Old contract" {
				t.Errorf("%q matched %q: the value was read as SQL or as a wildcard", q, h.Subject)
			}
		}
	}
	if n := f.count("select count(*) from contents"); n != 4 {
		t.Fatalf("the messages changed: %d", n)
	}
}

// Every query the language knows but the index cannot answer yet is refused, at the place it was written, instead
// of matching nothing.
func TestWhatIsNotAvailableYetIsRefusedWithItsPlace(t *testing.T) {
	f := seedArchive(t)
	cases := []struct {
		q    string
		char int
		msg  string
	}{
		{"budget cat:done", 8, "the cat: search is not available yet"},
		{"has:calendar", 1, "has: knows attachment, note, case, tag, pdf, image, docx and xlsx"},
		{"frm:alice", 1, "this field is not known"},
		{"budget AND size:5", 12, "size: start with > or <"},
		{"after:yesterday", 1, "after: write a date"},
		{"older:soon", 1, "older: write an age"},
		{"size:>10XB", 1, "size: write a size"},
		{"subject:*", 1, ""}, // a lone * is a literal in the subject: this is answered, not refused
	}
	for _, c := range cases {
		_, err := f.run(c.q)
		if c.msg == "" {
			if err != nil {
				t.Errorf("%q: %v", c.q, err)
			}
			continue
		}
		var e *query.Error
		if !errors.As(err, &e) {
			t.Errorf("%q: got %v, want a positioned error", c.q, err)
			continue
		}
		if e.At.Start+1 != c.char {
			t.Errorf("%q: points at character %d, want %d", c.q, e.At.Start+1, c.char)
		}
		if !strings.Contains(e.Msg, c.msg) {
			t.Errorf("%q: %q, want it to mention %q", c.q, e.Msg, c.msg)
		}
	}
}

// Ranking: the message whose subject matches a bare word comes before one where it is only in the body.
func TestTheBestMatchComesFirst(t *testing.T) {
	f := seedArchive(t)
	m := f.srv.add("INBOX", "rank@example.test", "Zebra")
	f.srv.setBody("rank@example.test", rawMsg("rank@example.test", "Zebra", "text/plain", "a note about a zebra"))
	f.sync("INBOX")
	hits, err := f.run("zebra")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Subject != "Zebra" {
		t.Fatalf("the subject match should lead: %v (%d)", subjectsOf(hits), m)
	}
}

// Query language errors come back as *query.Error through Search, so the API can say where.
func TestAParseErrorIsReturnedAsAPositionedError(t *testing.T) {
	f := seedArchive(t)
	_, err := f.run(`budget "unclosed`)
	var e *query.Error
	if !errors.As(err, &e) || e.At.Start != 7 {
		t.Fatalf("%v", err)
	}
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	slices.Sort(out)
	if out == nil {
		out = []string{}
	}
	return out
}
