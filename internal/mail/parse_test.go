package mail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/seed"
)

func corpus(t testing.TB, n int) []seed.Message {
	t.Helper()
	var out []seed.Message
	if err := seed.Generate(seed.Options{Seed: 7, User: "alice", Domain: "franking.test", Count: n}, func(m seed.Message) error {
		out = append(out, m)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParsesTheWholeGeneratedCorpus(t *testing.T) {
	var withText, withHTML, withAtt int
	for _, sm := range corpus(t, 600) {
		m, err := Parse(sm.Raw)
		if err != nil {
			t.Fatalf("%s: %v", sm.MessageID, err)
		}
		if m.MessageID != strings.Trim(sm.MessageID, "<>") {
			t.Errorf("%s: message id %q", sm.MessageID, m.MessageID)
		}
		if m.Date.IsZero() || !m.Date.Equal(sm.Date) {
			t.Errorf("%s: date %v, want %v", sm.MessageID, m.Date, sm.Date)
		}
		if len(m.From) != 1 || m.From[0].Addr == "" || len(m.To) == 0 {
			t.Errorf("%s: addresses %+v %+v", sm.MessageID, m.From, m.To)
		}
		if m.Text != "" {
			withText++
		}
		if m.HTML != "" {
			withHTML++
		}
		if len(m.Attachments) > 0 {
			withAtt++
		}
		// Every attachment can be fetched again by its number, and is what the listing said it was.
		for _, a := range m.Attachments {
			got, data, err := ExtractAttachment(sm.Raw, a.Index)
			if err != nil {
				t.Fatalf("%s: attachment %d: %v", sm.MessageID, a.Index, err)
			}
			if got.Filename != a.Filename || got.ContentType != a.ContentType || int64(len(data)) != a.Size {
				t.Errorf("%s: attachment %d listed as %+v but extracted as %+v (%d bytes)", sm.MessageID, a.Index, a, got, len(data))
			}
			if a.ContentType == "application/pdf" && !bytes.HasPrefix(data, []byte("%PDF-")) {
				t.Errorf("%s: %s is not a PDF after decoding", sm.MessageID, a.Filename)
			}
		}
		if _, _, err := ExtractAttachment(sm.Raw, len(m.Attachments)); err == nil {
			t.Errorf("%s: an attachment number past the end was accepted", sm.MessageID)
		}
	}
	if withText < 500 || withHTML < 100 || withAtt < 100 {
		t.Errorf("corpus coverage looks wrong: %d with text, %d with HTML, %d with attachments", withText, withHTML, withAtt)
	}
}

func TestEverySanitisedBodyInTheCorpusIsSafe(t *testing.T) {
	var n int
	for _, sm := range corpus(t, 600) {
		m, _ := Parse(sm.Raw)
		if m.HTML == "" {
			continue
		}
		out := SanitizeHTML(m.HTML, m.CID)
		assertSafe(t, out.HTML, sm.MessageID)
		n++
	}
	if n < 100 {
		t.Fatalf("only %d HTML bodies checked", n)
	}
}

func TestTheHostileMessagesAreDefused(t *testing.T) {
	found := 0
	for _, sm := range corpus(t, 200) {
		m, _ := Parse(sm.Raw)
		if !strings.Contains(m.Subject, "Hostile HTML") {
			continue
		}
		found++
		out := SanitizeHTML(m.HTML, m.CID)
		assertSafe(t, out.HTML, m.Subject)
		for _, bad := range []string{"<script", "onclick", "onerror", "onload", "<form", "<iframe", "<object", "<svg", "evil.example/pixel", "<meta", "<base"} {
			if strings.Contains(strings.ToLower(out.HTML), bad) {
				t.Errorf("%s: %q survived: %s", m.Subject, bad, out.HTML)
			}
		}
		if strings.Contains(m.Subject, "scripts") && out.RemoteImagesBlocked < 1 {
			t.Errorf("the tracking pixel was not counted as a blocked remote image")
		}
	}
	if found != 2 {
		t.Fatalf("found %d hostile messages, want 2", found)
	}
}

func raw(lines ...string) []byte { return []byte(strings.Join(lines, "\r\n") + "\r\n") }

func TestCharsets(t *testing.T) {
	// ISO-8859-1 body, quoted-printable, and an encoded-word subject in the same charset.
	m, err := Parse(raw(
		"From: =?ISO-8859-1?Q?Ren=E9_Dupont?= <rene@example.test>", "To: a@example.test",
		"Subject: =?ISO-8859-1?Q?Caf=E9_cr=E8me?=", "Date: Mon, 02 Jan 2006 15:04:05 +0100", "Message-ID: <1@example.test>",
		"MIME-Version: 1.0", "Content-Type: text/plain; charset=ISO-8859-1", "Content-Transfer-Encoding: quoted-printable", "",
		"Voil=E0 un caf=E9 et du cr=E8me br=FBl=E9e.",
	))
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Café crème" || m.From[0].Name != "René Dupont" || !strings.Contains(m.Text, "Voilà un café et du crème brûlée.") {
		t.Errorf("latin-1 was not decoded: %q / %q / %q", m.Subject, m.From[0].Name, m.Text)
	}

	// Windows-1252 smart quotes, base64.
	body := base64.StdEncoding.EncodeToString([]byte{0x93, 'h', 'i', 0x94, ' ', 0x80, '5'})
	m, _ = Parse(raw("From: a@example.test", "To: b@example.test", "Subject: x", "MIME-Version: 1.0",
		"Content-Type: text/plain; charset=windows-1252", "Content-Transfer-Encoding: base64", "", body))
	if m.Text != "“hi” €5" {
		t.Errorf("windows-1252: %q", m.Text)
	}

	// Shift_JIS and GBK.
	sjis := base64.StdEncoding.EncodeToString([]byte{0x93, 0xfa, 0x96, 0x7b, 0x8c, 0xea}) // 日本語
	m, _ = Parse(raw("From: a@example.test", "To: b@example.test", "Subject: x", "MIME-Version: 1.0",
		"Content-Type: text/plain; charset=shift_jis", "Content-Transfer-Encoding: base64", "", sjis))
	if m.Text != "日本語" {
		t.Errorf("shift_jis: %q", m.Text)
	}
	gbk := base64.StdEncoding.EncodeToString([]byte{0xd6, 0xd0, 0xce, 0xc4}) // 中文
	m, _ = Parse(raw("From: a@example.test", "To: b@example.test", "Subject: x", "MIME-Version: 1.0",
		"Content-Type: text/plain; charset=gbk", "Content-Transfer-Encoding: base64", "", gbk))
	if m.Text != "中文" {
		t.Errorf("gbk: %q", m.Text)
	}

	// A charset nobody knows must not lose the message.
	m, err = Parse(raw("From: a@example.test", "To: b@example.test", "Subject: still here", "MIME-Version: 1.0",
		"Content-Type: text/plain; charset=x-martian", "", "hello"))
	if err != nil || m.Subject != "still here" {
		t.Errorf("an unknown charset lost the message: %v %+v", err, m)
	}
}

func TestStructure(t *testing.T) {
	m, err := Parse(raw(
		"From: a@example.test", "To: b@example.test, \"C, D\" <c@example.test>", "Cc: e@example.test", "Subject: parts",
		"MIME-Version: 1.0", `Content-Type: multipart/mixed; boundary="MIX"`, "",
		"--MIX", `Content-Type: multipart/related; boundary="REL"`, "",
		"--REL", `Content-Type: multipart/alternative; boundary="ALT"`, "",
		"--ALT", "Content-Type: text/plain; charset=utf-8", "", "plain version",
		"--ALT", "Content-Type: text/html; charset=utf-8", "", `<p>html version</p><img src="cid:pic@x">`,
		"--ALT--",
		"--REL", "Content-Type: image/png", "Content-ID: <pic@x>", "Content-Transfer-Encoding: base64", "Content-Disposition: inline", "", "iVBORw0KGgo=",
		"--REL--",
		"--MIX", `Content-Type: application/pdf; name="inv.pdf"`, `Content-Disposition: attachment; filename="invoice 1.pdf"`, "Content-Transfer-Encoding: base64", "", base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 fake")),
		"--MIX", "Content-Type: application/octet-stream", `Content-Disposition: attachment; filename="../../etc/passwd"`, "", "x",
		"--MIX", "Content-Type: message/rfc822", "", "From: inner@example.test", "Subject: forwarded", "", "inner body",
		"--MIX--",
	))
	if err != nil {
		t.Fatal(err)
	}
	if m.Text != "plain version" || !strings.Contains(m.HTML, "html version") {
		t.Errorf("bodies: %q / %q", m.Text, m.HTML)
	}
	if len(m.To) != 2 || m.To[1].Name != "C, D" || len(m.Cc) != 1 {
		t.Errorf("addresses: %+v %+v", m.To, m.Cc)
	}
	if len(m.Attachments) != 4 {
		t.Fatalf("attachments: %+v", m.Attachments)
	}
	if a := m.Attachments[0]; a.Filename != "pic.png" && !strings.HasPrefix(a.Filename, "attachment-") || !a.Inline || a.ContentID != "pic@x" {
		t.Errorf("the inline image: %+v", a)
	}
	if a := m.Attachments[1]; a.Filename != "invoice 1.pdf" || a.ContentType != "application/pdf" || a.Inline {
		t.Errorf("the pdf: %+v", a)
	}
	if a := m.Attachments[2]; a.Filename != "passwd" {
		t.Errorf("a path in a filename must be reduced to its last element: %+v", a)
	}
	if _, ok := m.CID["pic@x"]; !ok {
		t.Error("the inline image was not kept for embedding")
	}
	if out := SanitizeHTML(m.HTML, m.CID); !strings.Contains(out.HTML, "data:image/png;base64,") {
		t.Errorf("cid image not embedded: %s", out.HTML)
	}
}

func TestDamagedMessagesNeverPanicOrHang(t *testing.T) {
	good := string(raw("From: a@example.test", "To: b@example.test", "Subject: s", "MIME-Version: 1.0", `Content-Type: multipart/mixed; boundary="B"`, "",
		"--B", "Content-Type: text/plain", "", "hello", "--B", `Content-Type: application/pdf; name="a.pdf"`, "Content-Transfer-Encoding: base64", "", "JVBERi0xLjQ=", "--B--"))
	var cases [][]byte
	for i := 0; i < len(good); i += 7 { // every prefix: a connection that dropped mid-message
		cases = append(cases, []byte(good[:i]))
	}
	cases = append(cases, nil, []byte("\x00\x00\x00"), []byte("garbage without headers"), []byte("Subject:"), bytes.Repeat([]byte("--B\r\n"), 5000),
		[]byte("Content-Type: multipart/mixed\r\n\r\nno boundary at all"),
		[]byte(strings.Repeat("Content-Type: multipart/mixed; boundary=\"B\"\r\n\r\n--B\r\n", 1)+strings.Repeat("--B\r\nContent-Type: multipart/mixed; boundary=\"B\"\r\n\r\n", 200)))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i, c := range cases {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("case %d panicked: %v", i, r)
					}
				}()
				_, _ = Parse(c)
				_, _, _ = ExtractAttachment(c, 0)
			}()
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("parsing a damaged message hung")
	}
}

func TestPartsAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("From: a@example.test\r\nTo: b@example.test\r\nSubject: many\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"B\"\r\n\r\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "--B\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"f%d.bin\"\r\n\r\nx\r\n", i)
	}
	b.WriteString("--B--\r\n")
	m, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Attachments) > maxAttachment {
		t.Errorf("%d attachments listed, the limit is %d", len(m.Attachments), maxAttachment)
	}
}

func TestSafeFilename(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf": "report.pdf", "../../etc/passwd": "passwd", `C:\Users\x\evil.exe`: "evil.exe", `a"b.txt`: "a_b.txt",
		"a\r\nb.txt": "a__b.txt", "": "attachment", "..": "attachment", "...hidden": "hidden", "résumé 日本語.pdf": "résumé 日本語.pdf",
		"con*?.txt": "con__.txt", "a|b<c>.txt": "a_b_c_.txt",
	} {
		if got := SafeFilename(in); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("a", 400) + ".pdf"
	if got := SafeFilename(long); len([]rune(got)) > 120 || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("a long name must be shortened but keep its extension: %d runes, %q", len([]rune(got)), got[len(got)-8:])
	}
}
