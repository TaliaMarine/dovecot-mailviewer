package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func shaOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

var (
	contractPDF = []byte("%PDF-1.4 the same contract, sent again and again")
	logoPNG     = []byte("\x89PNG\r\n\x1a\n logo bytes")
	otherPNG    = []byte("\x89PNG\r\n\x1a\n another picture")
	vectorSVG   = []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	notesTXT    = []byte("just some notes")
)

// shelfArchive has one PDF sent three times (two of them in one conversation, one under another name), two pictures, a vector picture,
// and a message whose only attachment is a small text file.
func shelfArchive(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, 10)
	f.srv.folder("Sent").special = "sent"
	for _, m := range []mailSpec{
		{id: "a1", subject: "Contract", from: "Carol <carol@other.test>", to: []string{me}, at: day(1, 9), body: "See the contract.",
			atts: []att{{"contract.pdf", "application/pdf", contractPDF}, {"logo.png", "image/png", logoPNG}}},
		{folder: "Sent", id: "a2", subject: "Re: Contract", from: me, to: []string{"carol@other.test"}, at: day(2, 9), inReplyTo: "a1", body: "Signed.",
			atts: []att{{"contract-signed.pdf", "application/pdf", contractPDF}}},
		{id: "c1", subject: "Again", from: "Dave <dave@example.test>", to: []string{me}, at: day(5, 9), body: "Once more.",
			atts: []att{{"Contract.PDF", "application/pdf", contractPDF}, {"photo.png", "image/png", otherPNG}}},
		{id: "s1", subject: "Vector", from: "Dave <dave@example.test>", to: []string{me}, at: day(6, 9), body: "An icon.",
			atts: []att{{"icon.svg", "image/svg+xml", vectorSVG}}},
		{id: "n1", subject: "Notes", from: "Erin <erin@example.test>", to: []string{me}, at: time.Date(2024, 3, 3, 9, 0, 0, 0, time.UTC), body: "Notes.",
			atts: []att{{"notes.txt", "text/plain", notesTXT}}},
	} {
		f.put(m)
	}
	f.syncEvery()
	return f
}

func shelfItems(t *testing.T, f *fixture, p search.ShelfParams) search.ShelfPage {
	t.Helper()
	page, err := f.radarService().Shelf(context.Background(), f.uid, p)
	if err != nil {
		t.Fatalf("%+v: %v", p, err)
	}
	return page
}

func bySHA(page search.ShelfPage) map[string]search.ShelfItem {
	out := map[string]search.ShelfItem{}
	for _, it := range page.Items {
		out[it.SHA256] = it
	}
	return out
}

func TestTheSameFileSentThreeTimesIsOneItemWithCounts(t *testing.T) {
	f := shelfArchive(t)
	page := shelfItems(t, f, search.ShelfParams{})
	if page.Total != 5 || len(page.Items) != 5 || page.Pending != 0 {
		t.Fatalf("total %d items %d pending %d", page.Total, len(page.Items), page.Pending)
	}
	pdf, ok := bySHA(page)[shaOf(contractPDF)]
	if !ok {
		t.Fatalf("the contract is not on the shelf: %+v", page.Items)
	}
	if pdf.Copies != 3 || pdf.Threads != 2 || pdf.Kind != "pdf" || pdf.Ext != "pdf" || pdf.Size != int64(len(contractPDF)) {
		t.Errorf("the contract: copies %d threads %d kind %s ext %s size %d", pdf.Copies, pdf.Threads, pdf.Kind, pdf.Ext, pdf.Size)
	}
	// The newest copy names it, and the other names are kept.
	if pdf.Filename != "Contract.PDF" || pdf.Latest.Subject != "Again" || pdf.Latest.Mailbox != "INBOX" || pdf.Latest.UID == 0 {
		t.Errorf("newest copy: %q in %q, %s uid %d", pdf.Filename, pdf.Latest.Subject, pdf.Latest.Mailbox, pdf.Latest.UID)
	}
	slices.Sort(pdf.Names)
	if !slices.Equal(pdf.Names, []string{"contract-signed.pdf", "contract.pdf"}) {
		t.Errorf("other names: %v", pdf.Names)
	}
	if got := bySHA(page)[shaOf(logoPNG)]; got.Copies != 1 || got.Kind != "image" || got.Threads != 1 {
		t.Errorf("the logo: %+v", got)
	}
	// The newest file is first.
	if page.Items[0].Filename != "icon.svg" {
		t.Errorf("order: %s first", page.Items[0].Filename)
	}
	// What the stored hash is: the hash of the bytes, and nothing else is kept of them.
	var stored []byte
	if err := f.pool.QueryRow(context.Background(), "select sha256 from attachments where filename = 'notes.txt'").Scan(&stored); err != nil || hex.EncodeToString(stored) != shaOf(notesTXT) {
		t.Errorf("stored hash %x %v", stored, err)
	}
}

func TestShelfFacetsCountFilesNotCopies(t *testing.T) {
	f := shelfArchive(t)
	page := shelfItems(t, f, search.ShelfParams{})
	kinds := map[string]int{}
	for _, k := range page.Facets.Kinds {
		kinds[k.Key] = k.Count
	}
	if kinds["pdf"] != 1 || kinds["image"] != 3 || kinds["document"] != 1 {
		t.Errorf("kinds: %v", kinds)
	}
	years := map[string]int{}
	for _, y := range page.Facets.Years {
		years[y.Key] = y.Count
	}
	if years["2025"] != 4 || years["2024"] != 1 {
		t.Errorf("years: %v", years)
	}
	// A filter narrows the items, and its own facet still shows the others.
	pdfs := shelfItems(t, f, search.ShelfParams{Filter: search.ShelfFilter{Kind: "pdf"}})
	if len(pdfs.Items) != 1 || pdfs.Total != 1 {
		t.Fatalf("kind=pdf: %d items", len(pdfs.Items))
	}
	if len(pdfs.Facets.Kinds) < 3 {
		t.Errorf("the kind facet lost its siblings: %v", pdfs.Facets.Kinds)
	}
	senders := map[string]int{}
	for _, s := range pdfs.Facets.Senders {
		senders[s.Key] = s.Count
	}
	if senders["carol@other.test"] != 1 || senders["dave@example.test"] != 1 || senders["me@example.test"] != 1 {
		t.Errorf("senders of the PDF: %v", senders)
	}
	if got := shelfItems(t, f, search.ShelfParams{Filter: search.ShelfFilter{Year: 2024}}); len(got.Items) != 1 || got.Items[0].Filename != "notes.txt" {
		t.Errorf("year=2024: %+v", got.Items)
	}
	if got := shelfItems(t, f, search.ShelfParams{Filter: search.ShelfFilter{Size: "tiny", Ext: "png"}}); len(got.Items) != 2 {
		t.Errorf("tiny pngs: %d", len(got.Items))
	}
	if _, err := f.radarService().Shelf(context.Background(), f.uid, search.ShelfParams{Filter: search.ShelfFilter{Kind: "nonsense"}}); err == nil {
		t.Error("an unknown kind was accepted")
	}
}

func TestShelfFollowsTheQueryLanguage(t *testing.T) {
	f := shelfArchive(t)
	for _, c := range []struct {
		q    string
		want []string // file names of the items, sorted
	}{
		{"ext:pdf", []string{"Contract.PDF"}},
		{"ext:.png", []string{"logo.png", "photo.png"}},
		{"mime:image/*", []string{"icon.svg", "logo.png", "photo.png"}},
		{"mime:application/pdf", []string{"Contract.PDF"}},
		{"from:dave", []string{"Contract.PDF", "icon.svg", "photo.png"}},
		{"from:dave -ext:svg", []string{"Contract.PDF", "photo.png"}},
		{"has:pdf subject:again", []string{"Contract.PDF"}},
		{"att:>1", []string{"Contract.PDF", "logo.png", "photo.png"}},
		{"att:0", nil},
		{"in:sent", []string{"contract-signed.pdf"}},
		{"filename:notes*", []string{"notes.txt"}},
	} {
		page := shelfItems(t, f, search.ShelfParams{Query: c.q})
		var got []string
		for _, it := range page.Items {
			got = append(got, it.Filename)
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
	// The terms work in search too: they select messages.
	if got := f.radar("ext:pdf"); !slices.Equal(got, []string{"Again", "Contract", "Re: Contract"}) {
		t.Errorf("search ext:pdf: %v", got)
	}
	if got := f.radar("att:>1"); !slices.Equal(got, []string{"Again", "Contract"}) {
		t.Errorf("search att:>1: %v", got)
	}
	for _, q := range []string{"ext:", "mime:pdf", "att:many", "att:>"} {
		if _, err := f.radarService().Search(context.Background(), f.uid, q, 5); err == nil {
			t.Errorf("%q was accepted", q)
		}
	}
}

func TestShelfPagesByKeyset(t *testing.T) {
	f := shelfArchive(t)
	for _, order := range []string{"recent", "size", "copies"} {
		var seen []string
		cursor := ""
		for pages := 0; pages < 10; pages++ {
			page := shelfItems(t, f, search.ShelfParams{Sort: order, Limit: 2, Cursor: cursor})
			for _, it := range page.Items {
				seen = append(seen, it.SHA256)
			}
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
		if len(seen) != 5 {
			t.Errorf("%s: %d items over the pages, want 5", order, len(seen))
		}
		slices.Sort(seen)
		if len(slices.Compact(slices.Clone(seen))) != len(seen) {
			t.Errorf("%s: an item came twice: %v", order, seen)
		}
	}
	if page := shelfItems(t, f, search.ShelfParams{Sort: "copies", Limit: 1}); page.Items[0].SHA256 != shaOf(contractPDF) {
		t.Errorf("the most sent file is first by copies: %s", page.Items[0].Filename)
	}
	if page := shelfItems(t, f, search.ShelfParams{Sort: "size"}); page.Items[0].Size < page.Items[len(page.Items)-1].Size {
		t.Errorf("by size the biggest is first")
	}
	if _, err := f.radarService().Shelf(context.Background(), f.uid, search.ShelfParams{Cursor: "garbage"}); err == nil {
		t.Error("a cursor that was not given was accepted")
	}
	if _, err := f.radarService().Shelf(context.Background(), f.uid, search.ShelfParams{Sort: "size", Cursor: cursorFor(t, f)}); err == nil {
		t.Error("a cursor of another order was accepted")
	}
}

func cursorFor(t *testing.T, f *fixture) string {
	t.Helper()
	page := shelfItems(t, f, search.ShelfParams{Sort: "recent", Limit: 1})
	return page.Next
}

func TestEveryMessageThatCarriedAFile(t *testing.T) {
	f := shelfArchive(t)
	s, ctx := f.radarService(), context.Background()
	msgs, next, err := s.ShelfMessages(ctx, f.uid, shaOf(contractPDF), 2, "")
	if err != nil || len(msgs) != 2 || next == "" {
		t.Fatalf("first page: %d messages, next %q, %v", len(msgs), next, err)
	}
	rest, next2, err := s.ShelfMessages(ctx, f.uid, shaOf(contractPDF), 2, next)
	if err != nil || len(rest) != 1 || next2 != "" {
		t.Fatalf("second page: %d messages, next %q, %v", len(rest), next2, err)
	}
	subjects := []string{msgs[0].Subject, msgs[1].Subject, rest[0].Subject}
	if !slices.Equal(subjects, []string{"Again", "Re: Contract", "Contract"}) {
		t.Errorf("newest first: %v", subjects)
	}
	if msgs[0].Filename != "Contract.PDF" || msgs[0].Mailbox != "INBOX" || msgs[1].Mailbox != "Sent" {
		t.Errorf("where each one is: %+v", msgs)
	}
	// Ignoring a message takes it out of the list, and out of the counts on the shelf.
	f.ignoreHit(f.hitOf("subject:again"))
	msgs, _, _ = s.ShelfMessages(ctx, f.uid, shaOf(contractPDF), 50, "")
	if len(msgs) != 2 {
		t.Errorf("after ignoring one: %d messages", len(msgs))
	}
	if it := bySHA(shelfItems(t, f, search.ShelfParams{}))[shaOf(contractPDF)]; it.Copies != 2 || it.Threads != 1 {
		t.Errorf("counts after ignoring: %+v", it)
	}
	// The picture that only the ignored message had is off the shelf.
	if _, ok := bySHA(shelfItems(t, f, search.ShelfParams{}))[shaOf(otherPNG)]; ok {
		t.Error("a file of ignored mail is on the shelf")
	}
	if _, _, err := s.ShelfMessages(ctx, f.uid, "not-a-hash", 5, ""); err == nil {
		t.Error("a name that is not a hash was accepted")
	}
	if none, _, err := s.ShelfMessages(ctx, f.uid, shaOf([]byte("never sent")), 5, ""); err != nil || len(none) != 0 {
		t.Errorf("a file nobody sent: %v %v", none, err)
	}
}

func TestMessagesIndexedBeforeGetTheirHashesOnTheNextRead(t *testing.T) {
	f := shelfArchive(t)
	ctx := context.Background()
	// Hashes the way the database was before 00017: gone, and the message waiting to be read again.
	if _, err := f.pool.Exec(ctx, "update attachments set sha256 = null; update contents set attachments_read = false where has_attachments"); err != nil {
		t.Fatal(err)
	}
	page := shelfItems(t, f, search.ShelfParams{})
	if page.Total != 0 || page.Pending != 5 {
		t.Fatalf("before the second reading: %d files, %d messages pending", page.Total, page.Pending)
	}
	f.syncEvery()
	page = shelfItems(t, f, search.ShelfParams{})
	if page.Total != 5 || page.Pending != 0 {
		t.Fatalf("after: %d files, %d pending", page.Total, page.Pending)
	}
}
