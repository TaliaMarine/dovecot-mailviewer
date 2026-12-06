package seed

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"testing"
	"time"
)

func generate(t testing.TB, o Options) []Message {
	t.Helper()
	if o.Domain == "" {
		o.Domain = "franking.test"
	}
	var out []Message
	if err := Generate(o, func(m Message) error { out = append(out, m); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func digest(ms []Message) string {
	h := sha256.New()
	for _, m := range ms {
		h.Write([]byte(m.Folder))
		h.Write([]byte(strings.Join(m.Flags, ",")))
		h.Write([]byte(m.Date.Format(time.RFC3339)))
		h.Write(m.Raw)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestDeterministic(t *testing.T) {
	o := Options{Seed: 42, User: "alice", Count: 800}
	if a, b := digest(generate(t, o)), digest(generate(t, o)); a != b {
		t.Fatal("the same options produced different corpora")
	}
	o2 := o
	o2.User = "bob"
	if digest(generate(t, o)) == digest(generate(t, o2)) {
		t.Fatal("different users share a corpus")
	}
	o3 := o
	o3.Seed = 43
	if digest(generate(t, o)) == digest(generate(t, o3)) {
		t.Fatal("different seeds produced the same corpus")
	}
}

func TestExactCount(t *testing.T) {
	for _, n := range []int{1, 7, 59, 60, 61, 300, 2500} {
		if got := len(generate(t, Options{Seed: 1, User: "alice", Count: n})); got != n {
			t.Errorf("Count=%d produced %d messages", n, got)
		}
	}
}

func TestChronologicalAndInRange(t *testing.T) {
	o := Options{Seed: 42, User: "alice", Count: 3000}
	ms := generate(t, o)
	start := time.Date(2012, 3, 1, 0, 0, 0, 0, brussels)
	end := time.Date(2026, 12, 4, 18, 0, 0, 0, brussels)
	for i, m := range ms {
		if m.Date.Before(start) || m.Date.After(end) {
			t.Fatalf("message %d dated %s is outside the range", i, m.Date)
		}
		if i > 0 && m.Date.Before(ms[i-1].Date) {
			t.Fatalf("message %d is older than the one before it", i)
		}
	}
}

var qpDecode = func(s string) string {
	b, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(s)))
	return string(b)
}

// walk parses a MIME entity and calls fn for every leaf part with its decoded content.
func walk(t *testing.T, h map[string][]string, body io.Reader, fn func(ctype, filename string, content []byte)) {
	t.Helper()
	get := func(k string) string {
		for kk, v := range h {
			if strings.EqualFold(kk, k) && len(v) > 0 {
				return v[0]
			}
		}
		return ""
	}
	ct, params, err := mime.ParseMediaType(get("Content-Type"))
	if err != nil {
		t.Fatalf("bad Content-Type %q: %v", get("Content-Type"), err)
	}
	if strings.HasPrefix(ct, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				t.Fatalf("multipart: %v", err)
			}
			walk(t, p.Header, p, fn)
		}
	}
	raw, _ := io.ReadAll(body)
	switch strings.ToLower(get("Content-Transfer-Encoding")) {
	case "quoted-printable":
		raw = []byte(qpDecode(string(raw)))
	case "base64":
		dec, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(string(raw)))
		if err != nil {
			t.Fatalf("bad base64 attachment: %v", err)
		}
		raw = dec
	}
	name := ""
	if _, dp, err := mime.ParseMediaType(get("Content-Disposition")); err == nil {
		name = dp["filename"]
	}
	fn(ct, name, raw)
}

func TestEveryMessageIsValidMIME(t *testing.T) {
	ms := generate(t, Options{Seed: 42, User: "alice", Count: 2500})
	ids := map[string]bool{}
	var pdfs, attachments int
	for i, m := range ms {
		if !bytes.Contains(m.Raw, []byte("\r\n\r\n")) || bytes.Contains(bytes.ReplaceAll(m.Raw, []byte("\r\n"), nil), []byte("\n")) {
			t.Fatalf("message %d does not use CRLF consistently", i)
		}
		msg, err := mail.ReadMessage(bytes.NewReader(m.Raw))
		if err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
		for _, h := range []string{"Date", "From", "To", "Message-Id", "Mime-Version", "Content-Type"} {
			if msg.Header.Get(h) == "" {
				t.Fatalf("message %d (%q) lacks %s", i, m.MessageID, h)
			}
		}
		if _, err := msg.Header.Date(); err != nil {
			t.Fatalf("message %d: bad Date: %v", i, err)
		}
		if got := msg.Header.Get("Message-Id"); got != m.MessageID || ids[got] {
			t.Fatalf("message %d: Message-ID %q is missing or duplicated", i, got)
		}
		ids[m.MessageID] = true
		if _, err := msg.Header.AddressList("From"); err != nil {
			t.Fatalf("message %d: bad From: %v", i, err)
		}
		if _, err := msg.Header.AddressList("To"); err != nil {
			t.Fatalf("message %d: bad To: %v", i, err)
		}
		// The header Date and the APPEND date agree.
		if hd, _ := msg.Header.Date(); !hd.Equal(m.Date) {
			t.Fatalf("message %d: header date %s differs from delivery date %s", i, hd, m.Date)
		}
		walk(t, msg.Header, msg.Body, func(ct, name string, content []byte) {
			if name == "" {
				return
			}
			attachments++
			if ct == "application/pdf" {
				pdfs++
				checkPDF(t, content)
			}
		})
	}
	if pdfs < 100 || attachments < 200 {
		t.Errorf("expected plenty of attachments, got %d PDFs among %d attachments", pdfs, attachments)
	}
}

// checkPDF verifies the structure well enough that a real reader will open it: header, trailer, and
// that every xref offset points at the object it claims to.
func checkPDF(t *testing.T, pdf []byte) {
	t.Helper()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatalf("not a PDF: %q…", pdf[:min(20, len(pdf))])
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("no startxref")
	}
	var off int
	for _, c := range m[1] {
		off = off*10 + int(c-'0')
	}
	if !bytes.HasPrefix(pdf[off:], []byte("xref\n0 ")) {
		t.Fatalf("startxref points at %q", pdf[off:min(off+10, len(pdf))])
	}
	for i, em := range regexp.MustCompile(`(\d{10}) 00000 n \n`).FindAllSubmatch(pdf, -1) {
		var o int
		for _, c := range em[1] {
			o = o*10 + int(c-'0')
		}
		if !bytes.HasPrefix(pdf[o:], []byte(string(rune('1'+i))+" 0 obj\n")) {
			t.Fatalf("xref entry %d points at %q", i+1, pdf[o:min(o+12, len(pdf))])
		}
	}
	if !bytes.Contains(pdf, []byte(") Tj")) {
		t.Fatal("PDF has no text")
	}
}

func TestThreading(t *testing.T) {
	ms := generate(t, Options{Seed: 42, User: "alice", Count: 3000})
	seen := map[string]bool{}
	var replies, deep int
	for _, m := range ms {
		msg, _ := mail.ReadMessage(bytes.NewReader(m.Raw))
		if irt := msg.Header.Get("In-Reply-To"); irt != "" {
			replies++
			if !seen[irt] {
				t.Fatalf("%s replies to %s, which was not delivered earlier", m.MessageID, irt)
			}
			refs := strings.Fields(msg.Header.Get("References"))
			if len(refs) == 0 || refs[len(refs)-1] != irt {
				t.Fatalf("%s: References %v must end with In-Reply-To %s", m.MessageID, refs, irt)
			}
			if len(refs) >= 4 {
				deep++
			}
			if subj, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); !strings.HasPrefix(subj, "Re: ") {
				t.Fatalf("%s: a reply should say Re:", m.MessageID)
			}
		}
		seen[m.MessageID] = true
	}
	if replies < 300 || deep < 30 {
		t.Errorf("threads look too shallow: %d replies, %d deep", replies, deep)
	}
}

func TestMixIsRealistic(t *testing.T) {
	ms := generate(t, Options{Seed: 42, User: "alice", Count: 5000})
	folders := map[string]int{}
	var unread, seen, answered, flagged, html int
	byYear := map[int]int{}
	var burst int
	for _, m := range ms {
		folders[m.Folder]++
		byYear[m.Date.Year()]++
		hasSeen := false
		for _, f := range m.Flags {
			switch f {
			case `\Seen`:
				seen++
				hasSeen = true
			case `\Answered`:
				answered++
			case `\Flagged`:
				flagged++
			}
		}
		if !hasSeen {
			unread++
		}
		if bytes.Contains(m.Raw, []byte("text/html")) {
			html++
		}
		if m.Date.After(time.Date(2025, 2, 10, 0, 0, 0, 0, brussels)) && m.Date.Before(time.Date(2025, 5, 20, 0, 0, 0, 0, brussels)) && bytes.Contains(m.Raw, []byte("jan.peeters@acme.example")) {
			burst++
		}
	}
	for _, f := range Folders {
		if folders[f] < 20 {
			t.Errorf("folder %q has only %d messages: %v", f, folders[f], folders)
		}
	}
	for name, n := range map[string]int{"read": seen, "unread": unread, "answered": answered, "flagged": flagged, "html": html} {
		if n < 10 {
			t.Errorf("only %d %s messages", n, name)
		}
	}
	if unread > len(ms)/8 {
		t.Errorf("%d of %d messages are unread: too many for a mailbox that is mostly read", unread, len(ms))
	}
	if byYear[2012] == 0 || byYear[2026] == 0 {
		t.Errorf("the corpus must span 2012 to 2026: %v", byYear)
	}
	if byYear[2025]+byYear[2026] < len(ms)/4 {
		t.Errorf("recent years should dominate: %v", byYear)
	}
	if burst < len(ms)/60 {
		t.Errorf("the spring 2025 project burst has only %d messages", burst)
	}
}

func TestFixedMessagesArePresentAndSafeToParse(t *testing.T) {
	ms := generate(t, Options{Seed: 42, User: "alice", Count: 400})
	var found = map[string]bool{}
	dec := new(mime.WordDecoder)
	for _, m := range ms {
		msg, err := mail.ReadMessage(bytes.NewReader(m.Raw))
		if err != nil {
			t.Fatal(err)
		}
		subj, _ := dec.DecodeHeader(msg.Header.Get("Subject"))
		for _, want := range []string{"🎉 Lunch tomorrow?", "請確認發票", "فاتورة رقم", "Hostile HTML: scripts", "link text does not match", "sixty recipients", "Rapport met bijlage"} {
			if strings.Contains(subj, want) {
				found[want] = true
			}
		}
		if strings.Contains(subj, "sixty recipients") {
			if to, _ := msg.Header.AddressList("To"); len(to) != 60 {
				t.Errorf("sixty-recipient message has %d recipients", len(to))
			}
		}
		if strings.Contains(subj, "Rapport met bijlage") {
			walk(t, msg.Header, msg.Body, func(_, name string, _ []byte) {
				if name != "" && name != "Ünïcode rapport – 2025.pdf" {
					t.Errorf("attachment name %q did not survive", name)
				}
			})
		}
	}
	if len(found) != 7 {
		t.Errorf("missing fixed messages, found %v", found)
	}
	// Tiny corpora skip the fixed messages: nothing to stress there.
	for _, m := range generate(t, Options{Seed: 42, User: "alice", Count: 20}) {
		if bytes.Contains(m.Raw, []byte("[test]")) {
			t.Fatal("a 20-message corpus must not contain test messages")
		}
	}
}

func TestAmountsAndInvoiceNumbersAreExtractable(t *testing.T) {
	ms := generate(t, Options{Seed: 42, User: "alice", Count: 1500})
	re := regexp.MustCompile(`INV-\d{4}-\d{4}`)
	var withBoth int
	for _, m := range ms {
		msg, _ := mail.ReadMessage(bytes.NewReader(m.Raw))
		walk(t, msg.Header, msg.Body, func(ct, _ string, content []byte) {
			if ct == "application/pdf" && re.Match(content) && regexp.MustCompile(`(€ ?\d|EUR \d)`).Match(content) {
				withBoth++
			}
		})
	}
	if withBoth < 50 {
		t.Errorf("only %d invoices carry both an invoice number and an amount in their PDF text", withBoth)
	}
}

func TestNewslettersCarryListHeaders(t *testing.T) {
	var n int
	for _, m := range generate(t, Options{Seed: 42, User: "alice", Count: 1000}) {
		msg, _ := mail.ReadMessage(bytes.NewReader(m.Raw))
		if msg.Header.Get("List-Id") != "" {
			n++
			if msg.Header.Get("List-Unsubscribe") == "" {
				t.Fatal("newsletter without List-Unsubscribe")
			}
		}
	}
	if n < 50 {
		t.Errorf("only %d newsletters", n)
	}
}

func BenchmarkGenerate10k(b *testing.B) {
	for b.Loop() {
		generate(b, Options{Seed: 42, User: "alice", Count: 10000})
	}
}
