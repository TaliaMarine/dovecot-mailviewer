package syncer

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// mailSpec is one message of a test mailbox, with the people and the words that the correspondents, the radar and the shelf read.
type mailSpec struct {
	folder, id, subject string
	from                string   // "Name <addr>" or an address
	to, cc              []string // the same
	at                  time.Time
	inReplyTo           string
	body                string
	atts                []att
	flags               []string
}

func addr(s string) imap.Address {
	if i := strings.Index(s, "<"); i > 0 {
		return imap.Address{Name: strings.TrimSpace(s[:i]), Addr: strings.Trim(s[i:], "<>")}
	}
	return imap.Address{Addr: s}
}

func addrs(list []string) []imap.Address {
	out := []imap.Address{}
	for _, s := range list {
		out = append(out, addr(s))
	}
	return out
}

// put adds a message to the fixture's fake server.
func (f *fixture) put(m mailSpec) { f.srv.put(m) }

// put adds a message to the fake server with its people, its date and its source.
func (s *fakeServer) put(m mailSpec) {
	if m.folder == "" {
		m.folder = "INBOX"
	}
	if m.at.IsZero() {
		m.at = time.Date(2025, 3, 1, 9, 0, 0, 0, time.UTC)
	}
	s.mu.Lock()
	s.folder(m.folder) // it exists before its kind is set
	s.mu.Unlock()
	uid := s.add(m.folder, m.id, m.subject, m.flags...)
	s.edit(m.folder, uid, func(x *imap.Meta) {
		x.From = []imap.Address{addr(m.from)}
		x.To, x.Cc = addrs(m.to), addrs(m.cc)
		x.Arrived, x.Date = m.at, m.at
		x.HasAttachments = len(m.atts) > 0
		if m.inReplyTo != "" {
			x.InReplyTo = []string{m.inReplyTo}
			x.References = []string{m.inReplyTo}
		}
	})
	raw := rawWithAttachments(m.id, m.subject, m.body, m.atts...)
	s.setBody(m.id, strings.Replace(raw, "From: Sender <sender@example.test>", "From: "+m.from, 1))
}

func (f *fixture) syncEvery() {
	f.t.Helper()
	for _, n := range []string{"INBOX", "Sent", "Archive", "Drafts"} {
		if _, ok := f.srv.folders[n]; ok {
			f.sync(n)
		}
	}
}

// radarNow is the clock of the radar tests.
var radarNow = time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC)

func day(n int, hour int) time.Time { return time.Date(2025, 3, n, hour, 0, 0, 0, time.UTC) }

const me = "Me <me@example.test>"

// radarArchive is a mailbox for the follow-up radar: the person sends from me@example.test, and every case the radar must tell apart.
func radarArchive(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, 10)
	f.srv.folder("Sent").special = "sent"
	f.srv.folder("Drafts").special = "drafts"
	ask := "Could you send the numbers today?\r\nThanks."
	for _, m := range []mailSpec{
		// Answered: carol asked, I replied (no question in the reply).
		{id: "carol1", subject: "Report", from: "Carol <carol@other.test>", to: []string{me}, at: day(1, 9), body: ask},
		{folder: "Sent", id: "carol2", subject: "Re: Report", from: me, to: []string{"carol@other.test"}, at: day(2, 9), inReplyTo: "carol1", body: "Here it is."},
		// Waiting on dave: I asked nine days ago.
		{folder: "Sent", id: "dave1", subject: "Friday", from: me, to: []string{"Dave <dave@example.test>"}, at: day(1, 10), body: "Shall we meet on Friday?\r\nBest"},
		// No question: nothing to wait for.
		{folder: "Sent", id: "erin1", subject: "Notes", from: me, to: []string{"erin@example.test"}, at: day(1, 11), body: "Here are the notes."},
		// A question asked two days ago is not late yet (the default is three).
		{folder: "Sent", id: "frank1", subject: "Quick one", from: me, to: []string{"frank@example.test"}, at: day(8, 15), body: "Are you free for a call?"},
		// A question in a quoted line only.
		{folder: "Sent", id: "quote1", subject: "Quoted", from: me, to: []string{"quinn@example.test"}, at: day(1, 12), body: "Thanks, noted.\r\n> Are you coming on Friday?\r\n"},
		// A web address with a query string is not a question.
		{folder: "Sent", id: "url1", subject: "Link", from: me, to: []string{"uma@example.test"}, at: day(1, 13), body: "See https://example.test/page?id=4 for the form."},
		// Unanswered by me: gina asked me directly, a week ago.
		{id: "gina1", subject: "Approval", from: "Gina <gina@other.test>", to: []string{me}, at: day(3, 9), body: "Could you approve this request?\r\nGina"},
		// I am only in Cc: nobody asked me.
		{id: "hank1", subject: "FYI", from: "Hank <hank@other.test>", to: []string{"someone@other.test"}, cc: []string{me}, at: day(3, 10), body: "Do you all agree?\r\n"},
		// A no-reply sender asks a question of everyone.
		{id: "news1", subject: "Newsletter", from: "Shop <noreply@shop.test>", to: []string{me}, at: day(3, 11), body: "Did you see our offer?\r\n"},
		// I answered ivan later in the same conversation: not unanswered.
		{id: "ivan1", subject: "Lunch", from: "Ivan <ivan@other.test>", to: []string{me}, at: day(4, 9), body: "Are you free for lunch?"},
		{folder: "Sent", id: "ivan2", subject: "Re: Lunch", from: me, to: []string{"ivan@other.test"}, at: day(4, 10), inReplyTo: "ivan1", body: "Yes."},
		// A draft with a question is not sent.
		{folder: "Drafts", id: "draft1", subject: "Draft", from: me, to: []string{"dora@example.test"}, at: day(2, 9), body: "Will you join us?"},
		// Asked of me ten days ago and twelve hours ago: the age decides the bucket.
		{id: "jack1", subject: "Contract", from: "Jack <jack@other.test>", to: []string{me}, at: time.Date(2025, 2, 20, 9, 0, 0, 0, time.UTC), body: "Can you review the contract?"},
		{id: "kim1", subject: "Tonight", from: "Kim <kim@other.test>", to: []string{me}, at: time.Date(2025, 3, 10, 0, 0, 0, 0, time.UTC), body: "Are you coming tonight?"},
	} {
		f.put(m)
	}
	f.syncEvery()
	return f
}

func (f *fixture) radarService() *search.Service {
	s := f.service()
	s.Now = func() time.Time { return radarNow }
	return s
}

func (f *fixture) radar(q string) []string {
	f.t.Helper()
	hits, err := f.radarService().Search(context.Background(), f.uid, q, 50)
	if err != nil {
		f.t.Fatalf("%q: %v", q, err)
	}
	return subjectsOf(hits)
}

func TestTheRadarFindsWhatYouAreWaitingFor(t *testing.T) {
	f := radarArchive(t)
	for _, c := range []struct {
		q    string
		want []string
	}{
		// Friday: the only question of mine that has waited three days and has no answer. The quoted line, the link and the draft are not questions
		// or not sent; frank's question is two days old.
		{"is:awaiting-reply", []string{"Friday"}},
		{"awaiting:1w", []string{"Friday"}},
		{"awaiting:1m", nil},
		{"awaiting:1d", []string{"Friday", "Quick one"}},
		{"is:awaiting-reply -awaiting:1w", nil},
		{"is:awaiting-reply from:dave", nil}, // the question is mine, and dave is on the To line
		{"is:awaiting-reply to:dave", []string{"Friday"}},
	} {
		if got := f.radar(c.q); !slices.Equal(got, sortedCopy(c.want)) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
}

func TestTheRadarFindsWhatYouOweAnAnswer(t *testing.T) {
	f := radarArchive(t)
	for _, c := range []struct {
		q    string
		want []string
	}{
		// Approval, Contract and Tonight were asked of me directly and I never wrote back. Report was answered, Lunch was answered, FYI is
		// a Cc, the newsletter is automated.
		{"is:unanswered-by-me", []string{"Approval", "Contract", "Tonight"}},
		{"unanswered:3d", []string{"Approval", "Contract"}},
		{"unanswered:1w", []string{"Approval", "Contract"}},
		{"unanswered:1m", nil},
		{"is:unanswered-by-me -unanswered:1w", []string{"Tonight"}},
	} {
		if got := f.radar(c.q); !slices.Equal(got, sortedCopy(c.want)) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
}

func TestAReplyEndsTheWaitAndIgnoredMailDoesNotShow(t *testing.T) {
	f := radarArchive(t)
	ctx := context.Background()
	// Dave answers: nothing is awaited any more.
	f.put(mailSpec{id: "dave2", subject: "Re: Friday", from: "Dave <dave@example.test>", to: []string{me}, at: day(2, 9), inReplyTo: "dave1", body: "Friday works."})
	f.sync("INBOX")
	if got := f.radar("is:awaiting-reply"); len(got) != 0 {
		t.Fatalf("after a reply: %v", got)
	}
	// Ignoring the message hides it from the radar, and ignoring it does not make the others appear.
	h := f.hitOf("subject:Approval")
	f.ignoreHit(h)
	if got := f.radar("is:unanswered-by-me"); !slices.Equal(got, []string{"Contract", "Tonight"}) {
		t.Fatalf("after ignoring one: %v", got)
	}
	if _, err := f.radarService().Search(ctx, f.uid, "in:ignored is:unanswered-by-me", 50); err != nil {
		t.Fatalf("the Ignored view takes the radar too: %v", err)
	}
	if got := f.radar("in:ignored is:unanswered-by-me"); !slices.Equal(got, []string{"Approval"}) {
		t.Fatalf("in the Ignored view: %v", got)
	}
}

func TestTheRadarNeedsKnownAddressesAndTheAccountCounts(t *testing.T) {
	// With no Sent folder, the account's own address is what says who "I" is.
	f := newFixture(t, 10)
	f.put(mailSpec{id: "q1", subject: "Question for you", from: "Gina <gina@other.test>", to: []string{"alice@example.test"}, at: day(3, 9), body: "Can you approve this?"})
	f.syncEvery()
	if got := f.radar("is:unanswered-by-me"); len(got) != 0 {
		t.Fatalf("nobody's addresses are known: %v", got)
	}
	s := f.radarService()
	s.Accounts = func(context.Context, int64) []string { return []string{"Alice@Example.test", "not an address"} }
	hits, err := s.Search(context.Background(), f.uid, "is:unanswered-by-me", 50)
	if err != nil || len(hits) != 1 {
		t.Fatalf("with the account's address: %v %v", hits, err)
	}
	// A saved rule cannot use the radar: it does not know whose mail is whose.
	if _, err := s.CreateRule(context.Background(), f.uid, "Radar", "is:awaiting-reply"); err == nil {
		t.Fatal("a rule with the radar in it was accepted")
	}
	// Bad ages are refused with a place.
	for _, q := range []string{"awaiting:soon", "unanswered:0d", "awaiting:3x"} {
		if _, err := s.Search(context.Background(), f.uid, q, 5); err == nil {
			t.Errorf("%q was accepted", q)
		}
	}
}

func TestTheRadarLensesWork(t *testing.T) {
	f := radarArchive(t)
	s := f.radarService()
	ctx := context.Background()
	for _, tpl := range search.Templates() {
		if _, err := s.CreateLens(ctx, f.uid, tpl.Name, tpl.Query); err != nil {
			t.Fatalf("template %q: %v", tpl.Name, err)
		}
	}
	lenses, err := s.ListLenses(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, l := range lenses {
		if l.Problem != "" {
			t.Errorf("lens %q: %s", l.Name, l.Problem)
		}
		got[l.Name] = l.Count
	}
	if got["Waiting on others"] != 1 || got["Needs reply"] != 3 || got["VIPs"] != 0 {
		t.Errorf("lens counts: %v", got)
	}
}
