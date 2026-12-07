package syncer

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// rawMsg is a message as a server would send it: headers, a blank line, and the body.
func rawMsg(messageID, subject, ctype, body string) string {
	return "From: Sender <sender@example.test>\r\nTo: alice@example.test\r\nSubject: " + subject +
		"\r\nMessage-ID: <" + messageID + ">\r\nContent-Type: " + ctype + "\r\n\r\n" + body + "\r\n"
}

func (f *fixture) search(q string) []search.Hit {
	f.t.Helper()
	hits, err := (&search.Service{Users: f.users}).Search(context.Background(), f.uid, q, 50)
	if err != nil {
		f.t.Fatalf("search %q: %v", q, err)
	}
	return hits
}

func (f *fixture) textPending(folder string) int {
	f.t.Helper()
	st, err := f.sy.Status(context.Background(), f.uid)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range st {
		if m.Name == folder {
			return m.TextPending
		}
	}
	f.t.Fatalf("no status for %s", folder)
	return 0
}

func TestTheSubjectIsSearchableBeforeTheTextIsRead(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "q1@example.test", "Quarterly numbers")
	f.srv.setBody("q1@example.test", rawMsg("q1@example.test", "Quarterly numbers", "text/plain", "Please find the zebrafish invoice 4471 attached."))

	if _, err := f.sy.Discover(context.Background(), f.uid); err != nil {
		t.Fatal(err)
	}
	f.srv.bodyErr = errBoom
	if _, err := f.sy.SyncMailbox(context.Background(), f.uid, "INBOX"); err == nil {
		t.Fatal("a failing text pass must be reported")
	}
	if n := len(f.search("Quarterly")); n != 1 {
		t.Fatalf("the subject is in the metadata, so it must be found: %d hits", n)
	}
	if n := len(f.search("zebrafish")); n != 0 {
		t.Fatalf("the body was never read, so it cannot be found: %d hits", n)
	}
	if n := f.textPending("INBOX"); n != 1 {
		t.Fatalf("the status must say one message still waits for its text, got %d", n)
	}

	f.srv.bodyErr = nil
	f.sync("INBOX")
	if n := len(f.search("zebrafish")); n != 1 {
		t.Fatalf("after the text pass the body is found: %d hits", n)
	}
	if n := f.textPending("INBOX"); n != 0 {
		t.Fatalf("nothing should still wait for text: %d", n)
	}
}

func TestTheTextIsReadOnceAndNotAgainOnAPassWithNothingNew(t *testing.T) {
	f := newFixture(t, 10)
	for i := range 3 {
		id := fmt.Sprintf("r%d@example.test", i)
		f.srv.add("INBOX", id, "Message "+fmt.Sprint(i))
	}
	res := f.sync("INBOX")
	if res.Read != 3 {
		t.Fatalf("read %d texts, want 3", res.Read)
	}
	calls := f.srv.bodyCalls
	res = f.sync("INBOX")
	if res.Read != 0 || f.srv.bodyCalls != calls {
		t.Fatalf("a pass with nothing new read %d texts and made %d body calls", res.Read, f.srv.bodyCalls-calls)
	}
}

func TestScriptsAndStylesAreNotIndexed(t *testing.T) {
	f := newFixture(t, 10)
	id := "html@example.test"
	f.srv.add("INBOX", id, "Hostile")
	f.srv.setBody(id, rawMsg(id, "Hostile", "text/html", `<html><head><style>.hidden{display:none}</style></head>
<body><script>var t = "scripttoken9";</script><p>visibleword77 in the body</p></body></html>`))
	f.sync("INBOX")

	if n := len(f.search("scripttoken9")); n != 0 {
		t.Fatalf("script text was indexed: %d hits", n)
	}
	if n := len(f.search("hidden")); n != 0 {
		t.Fatalf("style text was indexed: %d hits", n)
	}
	hits := f.search("visibleword77")
	if len(hits) != 1 || !strings.Contains(hits[0].Snippet, "visibleword77") {
		t.Fatalf("the visible text is not indexed or has no snippet: %+v", hits)
	}
}

func TestAMessageTooLargeToDownloadIsListedWithoutItsText(t *testing.T) {
	f := newFixture(t, 10)
	big := f.srv.add("INBOX", "big@example.test", "The big one")
	f.srv.setBody("big@example.test", rawMsg("big@example.test", "The big one", "text/plain", "hugeword42 body"))
	f.srv.setSize("INBOX", big, MaxTextRaw+1)
	f.sync("INBOX")

	for _, u := range f.srv.bodyUIDs {
		if u == big {
			t.Fatal("the text pass downloaded a message it was not going to keep")
		}
	}
	var state string
	var note *string
	if err := f.pool.QueryRow(context.Background(), "select state, text_note from contents where stable_key = 'mid:big@example.test'").Scan(&state, &note); err != nil {
		t.Fatal(err)
	}
	if state != "text" || note == nil || *note != "too large" {
		t.Fatalf("state %q, note %v", state, note)
	}
	if n := len(f.search("The big one")); n != 1 {
		t.Fatalf("its subject must still be searchable: %d hits", n)
	}
	if n := f.textPending("INBOX"); n != 0 {
		t.Fatalf("a message with a note is not waiting for text: %d", n)
	}
}

func TestAnInterruptedTextPassResumesWhereItStopped(t *testing.T) {
	f := newFixture(t, 2)
	for i := range 5 {
		id := fmt.Sprintf("resume%d@example.test", i)
		f.srv.add("INBOX", id, "Resume "+fmt.Sprint(i))
		f.srv.setBody(id, rawMsg(id, "Resume "+fmt.Sprint(i), "text/plain", fmt.Sprintf("resumeword%d", i)))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.sy.cfg.afterText = func(done int) {
		if done >= 2 {
			cancel() // stop after the first text batch
		}
	}
	if _, err := f.sy.Discover(ctx, f.uid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sy.SyncMailbox(ctx, f.uid, "INBOX"); err == nil {
		t.Fatal("the pass was cancelled and must say so")
	}
	f.sy.cfg.afterText = nil

	stillWaiting := f.textPending("INBOX")
	if stillWaiting == 0 || stillWaiting == 5 {
		t.Fatalf("after one batch, some but not all messages should wait for text: %d waiting", stillWaiting)
	}
	f.sync("INBOX")
	if n := f.textPending("INBOX"); n != 0 {
		t.Fatalf("the next pass left %d messages without text", n)
	}
	for i := range 5 {
		if n := len(f.search(fmt.Sprintf("resumeword%d", i))); n != 1 {
			t.Errorf("resumeword%d: %d hits", i, n)
		}
	}
}

func TestATombstoneLosesItsTextButKeepsItsRecord(t *testing.T) {
	f := newFixture(t, 10)
	u := f.srv.add("INBOX", "gone@example.test", "Vanishing")
	f.srv.setBody("gone@example.test", rawMsg("gone@example.test", "Vanishing", "text/plain", "vanishingword555 text"))
	f.sync("INBOX")
	if n := len(f.search("vanishingword555")); n != 1 {
		t.Fatalf("before it goes: %d hits", n)
	}

	f.srv.expunge("INBOX", u)
	f.sync("INBOX")
	if n := f.count("select count(*) from contents where stable_key = 'mid:gone@example.test' and body_text is null and snippet is null and sha256 is not null and subject = 'Vanishing'"); n != 1 {
		t.Fatal("the tombstone should keep its metadata and hash, and lose its text")
	}
	if n := len(f.search("vanishingword555")); n != 0 {
		t.Fatalf("a removed message is still found: %d hits", n)
	}
}

func TestAFolderLeftOutOfTheIndexIsNotSearched(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("Archive", "arch@example.test", "Old")
	f.srv.setBody("arch@example.test", rawMsg("arch@example.test", "Old", "text/plain", "archivedword888"))
	f.sync("Archive")
	if n := len(f.search("archivedword888")); n != 1 {
		t.Fatalf("before it is excluded: %d hits", n)
	}
	if _, err := f.pool.Exec(context.Background(), "update mailboxes set excluded = true where name = 'Archive'"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.search("archivedword888")); n != 0 {
		t.Fatalf("an excluded folder is searched: %d hits", n)
	}
}

func TestSearchUnderstandsPhrasesAndExclusions(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "p1@example.test", "One")
	f.srv.add("INBOX", "p2@example.test", "Two")
	f.srv.setBody("p1@example.test", rawMsg("p1@example.test", "One", "text/plain", "the quick brown fox jumps"))
	f.srv.setBody("p2@example.test", rawMsg("p2@example.test", "Two", "text/plain", "the quick brown dog"))
	f.sync("INBOX")

	if hits := f.search(`"brown fox"`); len(hits) != 1 || hits[0].Subject != "One" {
		t.Fatalf("the phrase: %+v", hits)
	}
	if hits := f.search("quick -fox"); len(hits) != 1 || hits[0].Subject != "Two" {
		t.Fatalf("the exclusion: %+v", hits)
	}
	if hits := f.search("fox OR dog"); len(hits) != 2 {
		t.Fatalf("the alternatives: %d hits", len(hits))
	}
}

func TestExactTokensAndAccentedWordsAreFound(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "tok@example.test", "Receipt")
	f.srv.setBody("tok@example.test", rawMsg("tok@example.test", "Receipt", "text/plain; charset=utf-8",
		"Invoice number INV-2024-0042 paid. Crème brûlée, thanks."))
	f.sync("INBOX")

	if n := len(f.search("INV-2024-0042")); n != 1 {
		t.Errorf("an invoice number: %d hits", n)
	}
	if n := len(f.search("creme brulee")); n != 1 {
		t.Errorf("an accented word typed without accents: %d hits", n)
	}
}

func TestBytesThePostgresCannotStoreDoNotStopTheIndex(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "odd@example.test", "Odd bytes")
	f.srv.setBody("odd@example.test", rawMsg("odd@example.test", "Odd bytes", "text/plain", "keep\x00 this \xff\xfe word"))
	f.sync("INBOX")
	var state string
	if err := f.pool.QueryRow(context.Background(), "select state from contents where stable_key = 'mid:odd@example.test'").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "text" {
		t.Fatalf("state %q", state)
	}
	if n := len(f.search("keep")); n != 1 {
		t.Fatalf("%d hits", n)
	}
	if n := len(f.search("word")); n != 1 {
		t.Fatalf("the words around the broken bytes are lost: %d hits", n)
	}
}

func TestAMessageThatCannotBeReadIsNotDownloadedAgain(t *testing.T) {
	f := newFixture(t, 10)
	bad := f.srv.add("INBOX", "bad@example.test", "Broken on purpose")
	f.srv.setBody("bad@example.test", "garbage with no header colon\r\n\r\nbody\r\n")
	f.sync("INBOX")

	var state string
	var note *string
	if err := f.pool.QueryRow(context.Background(), "select state, text_note from contents where stable_key = 'mid:bad@example.test'").Scan(&state, &note); err != nil {
		t.Fatal(err)
	}
	if state != "text" || note == nil || *note != "unreadable" {
		t.Fatalf("state %q, note %v", state, note)
	}
	calls := f.srv.bodyCalls
	f.sync("INBOX")
	for _, u := range f.srv.bodyUIDs[calls:] {
		if u == bad {
			t.Fatal("an unreadable message was downloaded again")
		}
	}
}
