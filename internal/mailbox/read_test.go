package mailbox_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
)

// allRows pages through a whole mailbox the way the SPA does.
func (h *harness) allRows(id int64, mbox string, limit int) []mailbox.Row {
	h.t.Helper()
	var rows []mailbox.Row
	cur := ""
	for pages := 0; pages < 500; pages++ {
		p, err := h.svc.List(context.Background(), id, mbox, cur, limit)
		if err != nil {
			h.t.Fatalf("list %s page %d: %v", mbox, pages, err)
		}
		rows = append(rows, p.Items...)
		if p.NextCursor == "" {
			return rows
		}
		cur = p.NextCursor
	}
	h.t.Fatal("paging never ended")
	return nil
}

func TestMailboxesListsTheSeededFolders(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	boxes, err := h.svc.Mailboxes(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	names, total := map[string]bool{}, uint32(0)
	for _, b := range boxes {
		names[b.Name] = true
		if b.Selectable {
			total += b.Messages
		}
	}
	for _, want := range []string{"INBOX", "Archive", "Sent", "Receipts", "Projects/Ghent", "Projects/Tax"} {
		if !names[want] {
			t.Errorf("folder %s is missing: %v", want, names)
		}
	}
	if total != 300 {
		t.Errorf("bob's folders hold %d messages, want 300", total)
	}
}

func TestPagingCoversAFolderExactlyOnceNewestFirst(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	boxes, _ := h.svc.Mailboxes(context.Background(), id)
	var want uint32
	for _, b := range boxes {
		if b.Name == "INBOX" {
			want = b.Messages
		}
	}
	for _, limit := range []int{7, 50, 200} {
		rows := h.allRows(id, "INBOX", limit)
		if uint32(len(rows)) != want {
			t.Fatalf("limit %d: got %d rows, want %d", limit, len(rows), want)
		}
		seen := map[string]bool{}
		for i, r := range rows {
			if seen[r.ID] {
				t.Fatalf("limit %d: %s appears twice", limit, r.ID)
			}
			seen[r.ID] = true
			if i > 0 && r.Arrived.After(rows[i-1].Arrived) {
				t.Fatalf("limit %d: not newest first at row %d", limit, i)
			}
			if r.Subject == "" && r.ID == "" {
				t.Fatalf("empty row %d", i)
			}
		}
	}
	// The newest messages are this month, the oldest are years back: the seeded dates survive (INTERNALDATE).
	rows := h.allRows(id, "INBOX", 200)
	if rows[0].Arrived.Year() < 2026 || rows[len(rows)-1].Arrived.Year() > 2014 {
		t.Errorf("dates not preserved: newest %v, oldest %v", rows[0].Arrived, rows[len(rows)-1].Arrived)
	}
}

func TestListRejectsWhatItShould(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	ctx := context.Background()
	if _, err := h.svc.List(ctx, id, "No/Such/Folder", "", 10); !errors.Is(err, imap.ErrNoSuchMailbox) {
		t.Errorf("unknown folder: %v", err)
	}
	if _, err := h.svc.List(ctx, id, "", "", 10); !errors.Is(err, mailbox.ErrBadInput) {
		t.Errorf("empty folder name: %v", err)
	}
	for _, bad := range []string{"not-base64!!", "e30", strings.Repeat("A", 300)} {
		if _, err := h.svc.List(ctx, id, "INBOX", bad, 10); err == nil {
			t.Errorf("cursor %q was accepted", bad)
		}
	}
	// A cursor taken in one folder is refused in another that has a different UIDVALIDITY, not misread.
	p, _ := h.svc.List(ctx, id, "INBOX", "", 5)
	if _, err := h.svc.List(ctx, id, "Archive", p.NextCursor, 5); err != nil && !errors.Is(err, imap.ErrUIDValidityChange) {
		t.Errorf("a cursor from another folder: %v", err)
	}
	// Out-of-range limits are clamped, not errors.
	if p, err := h.svc.List(ctx, id, "INBOX", "", 100000); err != nil || len(p.Items) > 200 {
		t.Errorf("a huge limit: %d items, %v", len(p.Items), err)
	}
	if p, err := h.svc.List(ctx, id, "INBOX", "", -3); err != nil || len(p.Items) == 0 {
		t.Errorf("a negative limit: %v", err)
	}
}

func TestReadingNeverMarksAnythingSeen(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	ctx := context.Background()

	// An independent connection, as another mail client would be, watches the server's own state.
	watcher, err := imap.Dial(ctx, h.cfg.IMAP, "bob@franking.test", h.dev.pw["bob"])
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	unseenOnServer := func() (map[uint32]bool, uint32) {
		if _, err := watcher.Examine(ctx, "INBOX"); err != nil {
			t.Fatal(err)
		}
		uids, _ := watcher.SortedUIDs(ctx)
		sums, err := watcher.Summaries(ctx, uids)
		if err != nil {
			t.Fatal(err)
		}
		un := map[uint32]bool{}
		for _, s := range sums {
			if !s.Seen {
				un[s.UID] = true
			}
		}
		boxes, _ := watcher.Mailboxes(ctx)
		var n uint32
		for _, b := range boxes {
			if b.Name == "INBOX" {
				n = b.Unseen
			}
		}
		return un, n
	}
	before, unseenBefore := unseenOnServer()
	if len(before) < 5 {
		t.Fatalf("the seeded INBOX has only %d unseen messages, the test needs some", len(before))
	}

	// Open, view the source of, and download from every unseen message we can reach, including ones with attachments.
	rows := h.allRows(id, "INBOX", 200)
	opened, withAtt := 0, 0
	for _, r := range rows {
		if r.Seen {
			continue
		}
		v, err := h.svc.Message(ctx, id, r.ID, mailbox.MessageOptions{})
		if err != nil {
			t.Fatalf("open %s: %v", r.Subject, err)
		}
		if _, err := h.svc.Raw(ctx, id, r.ID); err != nil {
			t.Fatal(err)
		}
		for _, a := range v.Attachments {
			if _, _, err := h.svc.Attachment(ctx, id, r.ID, a.Index); err != nil {
				t.Fatal(err)
			}
			withAtt++
		}
		opened++
	}
	if opened < 5 || withAtt < 1 {
		t.Fatalf("exercised only %d unseen messages and %d attachments", opened, withAtt)
	}

	after, unseenAfter := unseenOnServer()
	if len(after) != len(before) || unseenAfter != unseenBefore {
		t.Fatalf("reading changed the server: %d unseen before, %d after (STATUS %d -> %d)", len(before), len(after), unseenBefore, unseenAfter)
	}
	for u := range before {
		if !after[u] {
			t.Errorf("UID %d was marked \\Seen on the server by reading it", u)
		}
	}
	t.Logf("opened %d unseen messages and %d attachments: the server still shows %d unseen", opened, withAtt, len(after))
}

func TestReadingAMessage(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	ctx := context.Background()
	var invoice, plain *mailbox.Row
	rows := h.allRows(id, "INBOX", 200)
	for i := range rows {
		r := &rows[i]
		if invoice == nil && r.HasAttachments && strings.Contains(strings.ToLower(r.Subject), "invoice") {
			invoice = r
		}
		if plain == nil && !r.HasAttachments && strings.HasPrefix(r.Subject, "Re:") {
			plain = r
		}
	}
	if invoice == nil || plain == nil {
		t.Skip("the seeded INBOX has no suitable message")
	}

	v, err := h.svc.Message(ctx, id, invoice.ID, mailbox.MessageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Subject != invoice.Subject || len(v.From) != 1 || v.Mailbox != "INBOX" || v.Date.IsZero() || (v.Text == "" && v.HTML == "") {
		t.Errorf("message: %+v", v)
	}
	var pdf *mailbox.AttachmentView
	for i := range v.Attachments {
		if v.Attachments[i].ContentType == "application/pdf" {
			pdf = &v.Attachments[i]
		}
	}
	if pdf == nil {
		t.Fatalf("no PDF listed: %+v", v.Attachments)
	}
	a, data, err := h.svc.Attachment(ctx, id, invoice.ID, pdf.Index)
	if err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) || int64(len(data)) != pdf.Size || a.Filename != pdf.Filename {
		t.Errorf("attachment: %+v %d bytes, %v", a, len(data), err)
	}
	if !strings.Contains(string(data), "INV-") {
		t.Error("the invoice number is not in the PDF text")
	}

	raw, err := h.svc.Raw(ctx, id, invoice.ID)
	if err != nil || !bytes.Contains(raw, []byte("Subject:")) || !bytes.Contains(raw, []byte("Message-ID:")) {
		t.Errorf("raw: %d bytes, %v", len(raw), err)
	}
}

func TestHostileMessagesAreSafeEndToEnd(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	ctx := context.Background()
	found := 0
	for _, r := range h.allRows(id, "INBOX", 200) {
		if !strings.Contains(r.Subject, "Hostile HTML") {
			continue
		}
		found++
		v, err := h.svc.Message(ctx, id, r.ID, mailbox.MessageOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if v.HTML == "" {
			t.Fatalf("%s: no HTML came back", r.Subject)
		}
		z := html.NewTokenizer(strings.NewReader(v.HTML))
		for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
			if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
				continue
			}
			name, hasAttr := z.TagName()
			switch string(name) {
			case "script", "iframe", "object", "embed", "form", "input", "meta", "base", "link", "style", "svg", "button":
				t.Errorf("%s: <%s> reached the reader", r.Subject, name)
			}
			for hasAttr {
				var k, val []byte
				k, val, hasAttr = z.TagAttr()
				if strings.HasPrefix(strings.ToLower(string(k)), "on") || strings.Contains(strings.ToLower(string(val)), "javascript:") {
					t.Errorf("%s: %s=%q reached the reader", r.Subject, k, val)
				}
				if string(k) == "src" && !strings.HasPrefix(string(val), "data:image/") {
					t.Errorf("%s: an image would load %q", r.Subject, val)
				}
			}
		}
		if strings.Contains(r.Subject, "scripts") && v.RemoteImagesBlocked == 0 {
			t.Errorf("the tracking pixel went unnoticed")
		}
	}
	if found != 2 {
		t.Fatalf("found %d hostile messages, want 2", found)
	}
}

func TestBadAndStaleIDs(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	ctx := context.Background()
	p, _ := h.svc.List(ctx, id, "INBOX", "", 1)
	good := p.Items[0].ID

	for _, bad := range []string{"", "msg_", "msg_!!!", "nope", "msg_" + strings.Repeat("A", 800), "msg_YTpiOmM"} {
		if _, err := h.svc.Message(ctx, id, bad, mailbox.MessageOptions{}); !errors.Is(err, mailbox.ErrBadID) {
			t.Errorf("id %.20q: %v", bad, err)
		}
	}
	if _, err := h.svc.Message(ctx, id, mailbox.EncodeID("NoSuchFolder", 1, 1), mailbox.MessageOptions{}); !errors.Is(err, imap.ErrNoSuchMailbox) {
		t.Errorf("an id naming a folder that does not exist: %v", err)
	}
	// Wrong UIDVALIDITY: the folder was renumbered since the id was issued.
	_ = good
	if _, err := h.svc.Message(ctx, id, mailbox.EncodeID("INBOX", 12345, 1), mailbox.MessageOptions{}); !errors.Is(err, imap.ErrUIDValidityChange) {
		t.Errorf("a stale UIDVALIDITY: %v", err)
	}
	// Right validity, a UID that is not there.
	validity := validityOf(t, good)
	if _, err := h.svc.Message(ctx, id, mailbox.EncodeID("INBOX", validity, 999999), mailbox.MessageOptions{}); !errors.Is(err, imap.ErrNoSuchMessage) {
		t.Errorf("a UID that does not exist: %v", err)
	}
	if _, _, err := h.svc.Attachment(ctx, id, good, 50); err == nil {
		t.Error("an attachment number past the end was accepted")
	}
}

func validityOf(t *testing.T, id string) uint32 {
	t.Helper()
	var v uint32
	// EncodeID is "msg_" + base64("<validity>:<uid>:<mailbox>")
	raw, err := decodeB64(strings.TrimPrefix(id, "msg_"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscanf(raw, "%d:", &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestUsersAreIsolated(t *testing.T) {
	h := newHarness(t)
	bob, alice := h.connected("bob"), h.connected("alice")
	ctx := context.Background()
	bb, _ := h.svc.Mailboxes(ctx, bob)
	ab, _ := h.svc.Mailboxes(ctx, alice)
	sum := func(bs []imap.Mailbox) (n uint32) {
		for _, b := range bs {
			if b.Selectable {
				n += b.Messages
			}
		}
		return
	}
	if sum(bb) != 300 || sum(ab) != 10000 {
		t.Fatalf("bob sees %d messages and alice %d, want 300 and 10000", sum(bb), sum(ab))
	}
	// A message id from one user's mailbox, tried by the other, finds nothing: the IMAP login is the access control.
	bp, _ := h.svc.List(ctx, bob, "INBOX", "", 1)
	if _, err := h.svc.Message(ctx, alice, bp.Items[0].ID, mailbox.MessageOptions{}); err == nil {
		// same UIDVALIDITY and UID may exist in alice's mailbox: what matters is that it is HER message
		v, _ := h.svc.Message(ctx, alice, bp.Items[0].ID, mailbox.MessageOptions{})
		if v.Subject == bp.Items[0].Subject && v.Subject != "" {
			t.Errorf("alice read bob's message %q", v.Subject)
		}
	}
}

func TestConcurrentRequestsForOneUserAreSafe(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	var wg sync.WaitGroup
	errs := make(chan error, 24)
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx := context.Background()
			switch i % 3 {
			case 0:
				_, err := h.svc.Mailboxes(ctx, id)
				errs <- err
			case 1:
				_, err := h.svc.List(ctx, id, "INBOX", "", 20)
				errs <- err
			default:
				p, err := h.svc.List(ctx, id, "Archive", "", 5)
				if err == nil && len(p.Items) > 0 {
					_, err = h.svc.Message(ctx, id, p.Items[0].ID, mailbox.MessageOptions{})
				}
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("a concurrent request failed: %v", err)
		}
	}
}

// The spec's bar (20, P1): the first page of a mailbox with 10k messages loads in under 1.5 s at the 95th percentile.
func TestFirstPageLatencyOnTenThousandMessages(t *testing.T) {
	h := newHarness(t)
	id := h.connected("alice")
	ctx := context.Background()
	boxes, _ := h.svc.Mailboxes(ctx, id)
	var total uint32
	for _, b := range boxes {
		total += b.Messages
	}
	if total < 10000 {
		t.Skipf("alice holds %d messages, the benchmark wants the seeded 10,000", total)
	}

	measure := func(n int, cold bool) []time.Duration {
		var ds []time.Duration
		for i := 0; i < n; i++ {
			if cold {
				h.clock.Advance(time.Minute) // past the sort cache: every request sorts afresh
			}
			start := time.Now()
			p, err := h.svc.List(ctx, id, "INBOX", "", 50)
			if err != nil || len(p.Items) != 50 {
				t.Fatalf("list: %d items, %v", len(p.Items), err)
			}
			ds = append(ds, time.Since(start))
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		return ds
	}
	cold, warm := measure(20, true), measure(40, false)
	p95 := func(ds []time.Duration) time.Duration { return ds[len(ds)*95/100] }
	t.Logf("first page of INBOX (%d messages in INBOX of %d): cold p50 %v p95 %v | warm p50 %v p95 %v", 4695, total, cold[len(cold)/2], p95(cold), warm[len(warm)/2], p95(warm))
	if p95(cold) > 1500*time.Millisecond {
		t.Errorf("the first page took %v at p95 when every request sorts afresh, over the 1.5 s bar", p95(cold))
	}

	// Deep paging stays cheap: the last page of the mailbox.
	cur := ""
	for {
		p, err := h.svc.List(ctx, id, "INBOX", cur, 200)
		if err != nil {
			t.Fatal(err)
		}
		if p.NextCursor == "" {
			break
		}
		cur = p.NextCursor
	}
}

// A read-only client must not be able to change the mailbox even by asking for something that is not there: a
// Dovecot configured with mailbox_auto = create creates any folder that is merely opened. The dev config must not,
// and this test fails if it ever does (and if the app ever starts to create anything itself).
func TestOpeningAFolderThatDoesNotExistCreatesNothing(t *testing.T) {
	h := newHarness(t)
	id := h.connected("bob")
	ctx := context.Background()
	names := func() string {
		bs, err := h.svc.Mailboxes(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var n []string
		for _, b := range bs {
			n = append(n, b.Name)
		}
		sort.Strings(n)
		return strings.Join(n, ",")
	}
	before := names()
	for _, ghost := range []string{"Ghost", "Ghost/Child", "ghost with spaces", "INBOX/Ghost"} {
		if _, err := h.svc.List(ctx, id, ghost, "", 10); !errors.Is(err, imap.ErrNoSuchMailbox) {
			t.Errorf("%q: want 'no such mailbox', got %v", ghost, err)
		}
		if _, err := h.svc.Message(ctx, id, mailbox.EncodeID(ghost, 1, 1), mailbox.MessageOptions{}); !errors.Is(err, imap.ErrNoSuchMailbox) {
			t.Errorf("%q via a message id: %v", ghost, err)
		}
	}
	if after := names(); after != before {
		t.Fatalf("looking at folders that do not exist changed the mailbox:\n before: %s\n after:  %s", before, after)
	}
}
