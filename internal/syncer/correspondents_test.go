package syncer

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
)

// peopleArchive: carol writes twice and is answered once (she also writes from a second address under the same name), dave is written
// to twice and answers once, a list mail names three people who wrote nothing, and zed wrote one message that is then ignored.
func peopleArchive(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, 10)
	f.srv.folder("Sent").special = "sent"
	for _, m := range peopleMail() {
		f.put(m)
	}
	f.syncEvery()
	return f
}

func peopleMail() []mailSpec {
	pdf := att{"plan.pdf", "application/pdf", contractPDF}
	return []mailSpec{
		{id: "p1", subject: "Report", from: "Carol Jones <Carol@Other.test>", to: []string{me}, at: day(1, 9), body: "Please send the report.", atts: []att{pdf}},
		{folder: "Sent", id: "p2", subject: "Re: Report", from: me, to: []string{"Carol J. <carol@other.test>"}, at: day(2, 9), inReplyTo: "p1", body: "Here.", atts: []att{pdf}},
		{id: "p3", subject: "Thanks", from: "Carol Jones <carol@other.test>", to: []string{me}, at: day(3, 9), inReplyTo: "p2", body: "Thanks."},
		{id: "p4", subject: "From work", from: "Carol Jones <carol.work@acme.test>", to: []string{me}, at: day(4, 9), body: "Can you call me on this number?"},
		{folder: "Sent", id: "p5", subject: "Lunch", from: me, to: []string{"Dave <dave@example.test>"}, at: day(5, 9), body: "Lunch on Friday?"},
		{id: "p6", subject: "Re: Lunch", from: "Dave <dave@example.test>", to: []string{me}, at: day(5, 12), inReplyTo: "p5", body: "Sure."},
		{folder: "Sent", id: "p7", subject: "Plans", from: me, to: []string{"dave@example.test"}, cc: []string{"erin@example.test"}, at: day(6, 9), body: "See you then."},
		{id: "p8", subject: "Announcement", from: "Boss <boss@acme.test>", to: []string{"x1@acme.test", "x2@acme.test", "x3@acme.test"}, cc: []string{me}, at: day(7, 9), body: "News."},
		{id: "p9", subject: "Spam-ish", from: "Zed <zed@spam.test>", to: []string{me}, at: day(8, 9), body: "Buy."},
	}
}

func (f *fixture) people(p search.CorrespondentParams) search.CorrespondentPage {
	f.t.Helper()
	page, err := f.radarService().Correspondents(context.Background(), f.uid, p)
	if err != nil {
		f.t.Fatalf("%+v: %v", p, err)
	}
	return page
}

func addressesOf(p search.CorrespondentPage) []string {
	out := []string{}
	for _, c := range p.Items {
		out = append(out, c.Address)
	}
	return out
}

func TestCorrespondentsAreMergedByAddressAndCountedBothWays(t *testing.T) {
	f := peopleArchive(t)
	page := f.people(search.CorrespondentParams{})
	// carol: 2 received and 1 sent (her address is written in two cases: one person), and dave 1 and 2: the same volume. Ties are by address.
	want := []string{"carol@other.test", "dave@example.test", "boss@acme.test", "carol.work@acme.test", "erin@example.test", "zed@spam.test"}
	if !slices.Equal(addressesOf(page), want) || page.Total != 6 {
		t.Fatalf("people: %v (total %d), want %v", addressesOf(page), page.Total, want)
	}
	carol := page.Items[0]
	if carol.Received != 2 || carol.Sent != 1 || carol.Name != "Carol Jones" || carol.Domain != "other.test" || carol.VIP {
		t.Errorf("carol: %+v", carol)
	}
	if !carol.FirstAt.Equal(day(1, 9)) || !carol.LastAt.Equal(day(3, 9)) {
		t.Errorf("first and last contact: %v %v", carol.FirstAt, carol.LastAt)
	}
	dave := page.Items[1]
	if dave.Received != 1 || dave.Sent != 2 {
		t.Errorf("dave: %+v", dave)
	}
	// Erin was only on a Cc line of mine: one sent message. The three on the list that the boss wrote are nobody's correspondent.
	for _, c := range page.Items {
		if c.Address == "erin@example.test" && (c.Sent != 1 || c.Received != 0) {
			t.Errorf("erin: %+v", c)
		}
		if c.Address == "x1@acme.test" || c.Address == "me@example.test" {
			t.Errorf("%s is listed", c.Address)
		}
	}
}

func TestCorrespondentsSearchSortAndPage(t *testing.T) {
	f := peopleArchive(t)
	if got := addressesOf(f.people(search.CorrespondentParams{Search: "jones"})); !slices.Equal(got, []string{"carol@other.test", "carol.work@acme.test"}) {
		t.Errorf("by name: %v", got)
	}
	// A search by a name seen once still counts all of that person's mail.
	if page := f.people(search.CorrespondentParams{Search: "carol j."}); len(page.Items) != 1 || page.Items[0].Received != 2 || page.Items[0].Sent != 1 {
		t.Errorf("by a name seen on one message: %+v", page.Items)
	}
	if got := addressesOf(f.people(search.CorrespondentParams{Search: "@acme"})); !slices.Equal(got, []string{"boss@acme.test", "carol.work@acme.test"}) {
		t.Errorf("by part of an address: %v", got)
	}
	if got := addressesOf(f.people(search.CorrespondentParams{Org: "acme.test"})); !slices.Equal(got, []string{"boss@acme.test", "carol.work@acme.test"}) {
		t.Errorf("by organisation: %v", got)
	}
	if got := addressesOf(f.people(search.CorrespondentParams{Sort: "recent", Limit: 3})); !slices.Equal(got, []string{"zed@spam.test", "boss@acme.test", "dave@example.test"}) {
		t.Errorf("most recent contact: %v", got)
	}
	if got := addressesOf(f.people(search.CorrespondentParams{Sort: "name"})); got[0] != "boss@acme.test" || got[len(got)-1] != "zed@spam.test" {
		t.Errorf("by name: %v", got)
	}
	// Every order pages without skipping or repeating anyone.
	for _, order := range []string{"volume", "recent", "name"} {
		var seen []string
		cursor := ""
		for i := 0; i < 10; i++ {
			page := f.people(search.CorrespondentParams{Sort: order, Limit: 2, Cursor: cursor})
			seen = append(seen, addressesOf(page)...)
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
		if len(seen) != 6 || len(slices.Compact(sortedCopy(seen))) != 6 {
			t.Errorf("%s: %v", order, seen)
		}
	}
	// The query scopes whose mail counts.
	if got := addressesOf(f.people(search.CorrespondentParams{Query: "after:2025-03-05"})); !slices.Equal(got, []string{"dave@example.test", "boss@acme.test", "erin@example.test", "zed@spam.test"}) {
		t.Errorf("mail after the 5th: %v", got)
	}
	if _, err := f.radarService().Correspondents(context.Background(), f.uid, search.CorrespondentParams{Sort: "age"}); !errors.Is(err, search.ErrCorrespondentSort) {
		t.Errorf("an unknown order: %v", err)
	}
	if _, err := f.radarService().Correspondents(context.Background(), f.uid, search.CorrespondentParams{Cursor: "nope"}); !errors.Is(err, search.ErrCorrespondentCursor) {
		t.Errorf("a cursor that was not given: %v", err)
	}
}

func TestIgnoredMailDoesNotCountTowardsAnyone(t *testing.T) {
	f := peopleArchive(t)
	f.ignoreHit(f.hitOf("subject:spam-ish"))
	if got := addressesOf(f.people(search.CorrespondentParams{})); slices.Contains(got, "zed@spam.test") {
		t.Errorf("the sender of ignored mail is listed: %v", got)
	}
	f.ignoreHit(f.hitOf("subject:thanks"))
	carol := f.people(search.CorrespondentParams{Search: "carol@other"}).Items[0]
	if carol.Received != 1 || !carol.LastAt.Equal(day(2, 9)) {
		t.Errorf("carol after ignoring one of hers: %+v", carol)
	}
	if _, err := f.radarService().Correspondent(context.Background(), f.uid, "zed@spam.test"); !errors.Is(err, search.ErrNoCorrespondent) {
		t.Errorf("the card of someone who only wrote ignored mail: %v", err)
	}
	orgs, err := f.radarService().Organisations(context.Background(), f.uid, search.CorrespondentParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range orgs.Items {
		if o.Domain == "spam.test" {
			t.Errorf("an organisation of ignored mail: %+v", o)
		}
	}
}

func TestTheOrganisationsGroupPeopleByDomain(t *testing.T) {
	f := peopleArchive(t)
	s, ctx := f.radarService(), context.Background()
	if err := s.SetVIP(ctx, f.uid, "boss@acme.test", true); err != nil {
		t.Fatal(err)
	}
	orgs, err := s.Organisations(ctx, f.uid, search.CorrespondentParams{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]search.Organisation{}
	var order []string
	for _, o := range orgs.Items {
		got[o.Domain] = o
		order = append(order, o.Domain)
	}
	if !slices.Equal(order, []string{"example.test", "other.test", "acme.test", "spam.test"}) {
		t.Errorf("by volume: %v", order)
	}
	if o := got["acme.test"]; o.People != 2 || o.Received != 2 || o.Sent != 0 || o.VIPs != 1 {
		t.Errorf("acme: %+v", o)
	}
	if o := got["example.test"]; o.People != 2 || o.Received != 1 || o.Sent != 3 {
		t.Errorf("example.test (dave and erin): %+v", o)
	}
	var seen []string
	cursor := ""
	for i := 0; i < 10; i++ {
		page, err := s.Organisations(ctx, f.uid, search.CorrespondentParams{Sort: "name", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range page.Items {
			seen = append(seen, o.Domain)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if !slices.Equal(seen, []string{"acme.test", "example.test", "other.test", "spam.test"}) {
		t.Errorf("paged by name: %v", seen)
	}
}

func TestVIPsAreMarkedAndSearched(t *testing.T) {
	f := peopleArchive(t)
	s, ctx := f.radarService(), context.Background()
	if got := f.radar("is:vip"); len(got) != 0 {
		t.Fatalf("nobody is a VIP yet: %v", got)
	}
	if err := s.SetVIP(ctx, f.uid, " Carol@Other.test ", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVIP(ctx, f.uid, "carol@other.test", true); err != nil {
		t.Fatalf("marking twice: %v", err)
	}
	if got := f.radar("is:vip"); !slices.Equal(got, []string{"Report", "Thanks"}) {
		t.Errorf("is:vip: %v", got)
	}
	if got := f.radar("-is:vip from:acme"); !slices.Equal(got, []string{"Announcement", "From work"}) {
		t.Errorf("-is:vip: %v", got)
	}
	if page := f.people(search.CorrespondentParams{VIP: true}); !slices.Equal(addressesOf(page), []string{"carol@other.test"}) || !page.Items[0].VIP {
		t.Errorf("VIP filter: %+v", page.Items)
	}
	list, err := s.ListVIPs(ctx, f.uid)
	if err != nil || len(list) != 1 || list[0].Address != "carol@other.test" {
		t.Errorf("list: %v %v", list, err)
	}
	if err := s.SetVIP(ctx, f.uid, "carol@other.test", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVIP(ctx, f.uid, "carol@other.test", false); err != nil {
		t.Fatalf("taking the mark away twice: %v", err)
	}
	if got := f.radar("is:vip"); len(got) != 0 {
		t.Errorf("after taking it away: %v", got)
	}
	for _, bad := range []string{"", "no-at-sign", "a@b@c", "spaced out@x.test", "@x.test", "a@"} {
		if err := s.SetVIP(ctx, f.uid, bad, true); !errors.Is(err, search.ErrAddress) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestThePersonCard(t *testing.T) {
	f := peopleArchive(t)
	s, ctx := f.radarService(), context.Background()
	card, err := s.Correspondent(ctx, f.uid, "Carol@other.test")
	if err != nil {
		t.Fatal(err)
	}
	if card.Address != "carol@other.test" || card.Received != 2 || card.Sent != 1 || card.Threads != 1 || card.Domain != "other.test" {
		t.Errorf("card: %+v", card)
	}
	names := []string{}
	for _, n := range card.Names {
		names = append(names, n.Name)
	}
	if !slices.Equal(names, []string{"Carol Jones", "Carol J."}) || card.Names[0].Count != 2 {
		t.Errorf("names: %+v", card.Names)
	}
	if !slices.Equal(card.Aliases, []string{"carol.work@acme.test"}) {
		t.Errorf("aliases: %v", card.Aliases)
	}
	if len(card.Monthly) != 1 || card.Monthly[0] != (search.MonthVolume{Month: "2025-03", Received: 2, Sent: 1}) {
		t.Errorf("monthly: %+v", card.Monthly)
	}
	// plan.pdf was sent to her and back: one file, carried by two messages.
	if card.SharedFiles != 1 || card.SharedAttachments != 2 {
		t.Errorf("shared files %d attachments %d", card.SharedFiles, card.SharedAttachments)
	}
	// She wrote at 9:00 on the 1st and I answered at 9:00 on the 2nd; I wrote on the 2nd and she answered on the 3rd.
	if card.MyReplySecs == nil || *card.MyReplySecs != 86400 || card.TheirReplySecs == nil || *card.TheirReplySecs != 86400 {
		t.Errorf("reply times: %v %v", card.MyReplySecs, card.TheirReplySecs)
	}
	// Dave answered in three hours; I never answered his answer.
	dave, err := s.Correspondent(ctx, f.uid, "dave@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if dave.TheirReplySecs == nil || *dave.TheirReplySecs != 3*3600 || dave.MyReplySecs != nil {
		t.Errorf("dave's reply times: %v %v", dave.MyReplySecs, dave.TheirReplySecs)
	}
	if _, err := s.Correspondent(ctx, f.uid, "nobody@nowhere.test"); !errors.Is(err, search.ErrNoCorrespondent) {
		t.Errorf("an unknown address: %v", err)
	}
	if _, err := s.Correspondent(ctx, f.uid, "me@example.test"); !errors.Is(err, search.ErrNoCorrespondent) {
		t.Errorf("your own address: %v", err)
	}
	if _, err := s.Correspondent(ctx, f.uid, "not an address"); !errors.Is(err, search.ErrAddress) {
		t.Errorf("bad address: %v", err)
	}
}

// Everything new that reads the index is read in the person's own database: what one user has, another never sees.
func TestTwoUsersNeverSeeEachOthersPeopleFilesOrVIPs(t *testing.T) {
	u, control := storetest.Migrated(t, "people2")
	kr := storetest.NewKeyring(t)
	users := storetest.UserDBs(t, u, control, kr)
	alice, bob := storetest.NewUser(t, control, kr, "alice"), storetest.NewUser(t, control, kr, "bob")
	srvA, srvB := newFakeServer(), newFakeServer()
	srvA.folder("Sent").special = "sent"
	srvB.folder("Sent").special = "sent"
	for _, m := range peopleMail() {
		srvA.put(m)
	}
	srvB.put(mailSpec{id: "b1", subject: "Bob's own", from: "Bea <bea@bob.test>", to: []string{"bob@bob.test"}, at: day(2, 9), body: "Hi Bob.",
		atts: []att{{"bob.png", "image/png", logoPNG}}})
	srvB.put(mailSpec{folder: "Sent", id: "b2", subject: "Bob writes", from: "bob@bob.test", to: []string{"bea@bob.test"}, at: day(3, 9), body: "Hi Bea."})
	sy := New(users, connectorFunc(func(ctx context.Context, uid int64, fn func(Source) error) error {
		if uid == alice {
			return srvA.Do(ctx, uid, fn)
		}
		return srvB.Do(ctx, uid, fn)
	}), Config{})
	ctx := context.Background()
	for _, id := range []int64{alice, bob} {
		if _, err := sy.Discover(ctx, id); err != nil {
			t.Fatal(err)
		}
		for _, folder := range []string{"INBOX", "Sent"} {
			if _, err := sy.SyncMailbox(ctx, id, folder); err != nil {
				t.Fatal(err)
			}
		}
	}
	svc := &search.Service{Users: users, Now: func() time.Time { return radarNow }}
	if err := svc.SetVIP(ctx, alice, "carol@other.test", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetVIP(ctx, bob, "bea@bob.test", true); err != nil {
		t.Fatal(err)
	}
	// Bob sees his own, and only his own.
	p, err := svc.Correspondents(ctx, bob, search.CorrespondentParams{})
	if err != nil || !slices.Equal(addressesOf(p), []string{"bea@bob.test"}) {
		t.Fatalf("bob's people: %v %v", addressesOf(p), err)
	}
	orgs, err := svc.Organisations(ctx, bob, search.CorrespondentParams{})
	if err != nil || len(orgs.Items) != 1 || orgs.Items[0].Domain != "bob.test" {
		t.Fatalf("bob's organisations: %+v %v", orgs.Items, err)
	}
	vips, _ := svc.ListVIPs(ctx, bob)
	if len(vips) != 1 || vips[0].Address != "bea@bob.test" {
		t.Errorf("bob's VIPs: %v", vips)
	}
	shelf, err := svc.Shelf(ctx, bob, search.ShelfParams{})
	if err != nil || len(shelf.Items) != 1 || shelf.Items[0].SHA256 != shaOf(logoPNG) {
		t.Fatalf("bob's shelf: %+v %v", shelf.Items, err)
	}
	if m, _, err := svc.ShelfMessages(ctx, bob, shaOf(contractPDF), 50, ""); err != nil || len(m) != 0 {
		t.Errorf("bob asks who carried alice's file: %v %v", m, err)
	}
	if h, err := svc.Search(ctx, bob, "is:vip", 50); err != nil || len(h) != 1 || h[0].Subject != "Bob's own" {
		t.Errorf("bob's is:vip: %v %v", h, err)
	}
	if _, err := svc.Correspondent(ctx, bob, "carol@other.test"); !errors.Is(err, search.ErrNoCorrespondent) {
		t.Errorf("bob opens alice's card: %v", err)
	}
	// Alice never sees bob's, and the radar of each one reads its own sent mail: alice's "I" is not bob's.
	p, _ = svc.Correspondents(ctx, alice, search.CorrespondentParams{})
	if slices.Contains(addressesOf(p), "bea@bob.test") || len(p.Items) != 6 {
		t.Errorf("alice's people: %v", addressesOf(p))
	}
	if h, err := svc.Search(ctx, bob, "is:unanswered-by-me", 50); err != nil || len(h) != 0 {
		t.Errorf("bob's radar: %v %v", h, err)
	}
	if h, err := svc.Search(ctx, alice, "is:unanswered-by-me", 50); err != nil || len(h) == 0 {
		t.Errorf("alice's radar: %v %v", h, err)
	}
}
