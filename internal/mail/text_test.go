package mail

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func msg(headers string, body string) []byte {
	return []byte("From: a@example.test\r\nTo: b@example.test\r\nSubject: s\r\n" + headers + "\r\n" + body)
}

func TestPlainTextPrefersThePlainPart(t *testing.T) {
	raw := []byte("From: a@example.test\r\nSubject: s\r\nContent-Type: multipart/alternative; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain\r\n\r\nthe plain words\r\n" +
		"--XX\r\nContent-Type: text/html\r\n\r\n<p>the html words</p>\r\n--XX--\r\n")
	got, err := PlainText(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != "the plain words" {
		t.Fatalf("got %q", got)
	}
}

func TestHTMLIsReadAsTextWithoutScriptsOrStyles(t *testing.T) {
	raw := msg("Content-Type: text/html\r\n", `<html><head><title>T-TITLE</title><style>.x{color:red}</style></head>
<body><script>alert("S-SCRIPT")</script><p>Invoice <b>4471</b> &amp; receipt</p>
<!-- C-COMMENT --><div>Next&nbsp;line</div><table><tr><td>cell one</td><td>cell two</td></tr></table>
<template>T-TEMPLATE</template></body></html>`)
	got, err := PlainText(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"T-TITLE", "color:red", "S-SCRIPT", "C-COMMENT", "T-TEMPLATE"} {
		if strings.Contains(got, hidden) {
			t.Errorf("%q should not be in the text: %q", hidden, got)
		}
	}
	for _, want := range []string{"Invoice 4471 & receipt", "Next line", "cell one", "cell two"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q should be in the text: %q", want, got)
		}
	}
}

func TestTheCharsetOfTheBodyIsHonoured(t *testing.T) {
	raw := []byte("From: a@example.test\r\nSubject: s\r\nContent-Type: text/plain; charset=ISO-8859-1\r\n\r\nCaf\xe9 cr\xe8me\r\n")
	got, err := PlainText(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != "Café crème" {
		t.Fatalf("got %q", got)
	}
}

func TestNULBytesAndBrokenUTF8AreRemoved(t *testing.T) {
	raw := msg("Content-Type: text/plain; charset=utf-8\r\n", "before\x00after \xff\xfe end")
	got, err := PlainText(raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "\x00") || !utf8.ValidString(got) {
		t.Fatalf("the text cannot be stored: %q", got)
	}
	if !strings.Contains(got, "beforeafter") {
		t.Fatalf("got %q", got)
	}
}

func TestAMessageWithNoBodyHasNoText(t *testing.T) {
	got, err := PlainText(msg("Content-Type: image/png\r\nContent-Disposition: attachment; filename=a.png\r\n", "xx"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestLongTextIsCutAtACharacterBoundary(t *testing.T) {
	long := strings.Repeat("é", MaxText) // two bytes each: the cut must not split one
	got, err := PlainText(msg("Content-Type: text/plain; charset=utf-8\r\n", long))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > MaxText || len(got) < MaxText-4 {
		t.Fatalf("length %d, want just under %d", len(got), MaxText)
	}
	if !strings.HasPrefix(long, got) {
		t.Fatal("the kept text is not a prefix of the original")
	}
}

func TestBrokenHTMLDoesNotFail(t *testing.T) {
	// An unclosed quote swallows the rest of the document, as HTML says a tag does. What came before it is kept.
	raw := msg("Content-Type: text/html\r\n", `<p>kept words</p><div <a href="x>lost</p></span></body`)
	got, err := PlainText(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "kept words") {
		t.Fatalf("got %q", got)
	}
}

func TestSnippetSkipsQuotesAndCollapsesSpace(t *testing.T) {
	text := "Hi all,\n\n> earlier words\n> more earlier\n\nThe   invoice\n  is attached.\n"
	if got := Snippet(text); got != "Hi all, The invoice is attached." {
		t.Fatalf("got %q", got)
	}
}

func TestSnippetIsAtMostSnippetRunes(t *testing.T) {
	got := Snippet(strings.Repeat("ü", 500))
	if n := len([]rune(got)); n != SnippetRunes {
		t.Fatalf("%d runes, want %d", n, SnippetRunes)
	}
}

func TestAttachmentsComeWithTheirContentWhenWanted(t *testing.T) {
	raw := []byte("From: a@example.test\r\nSubject: s\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain\r\n\r\nthe body\r\n" +
		"--XX\r\nContent-Type: text/plain; name=notes.txt\r\nContent-Disposition: attachment; filename=notes.txt\r\n\r\nattached words\r\n" +
		"--XX\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=blob.bin\r\nContent-Transfer-Encoding: base64\r\n\r\nAAECAwQF\r\n" +
		"--XX--\r\n")
	got, err := Attachments(raw, 1<<20, func(name, ct string) bool { return strings.HasSuffix(name, ".txt") })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Filename != "notes.txt" || !strings.Contains(string(got[0].Data), "attached words") {
		t.Fatalf("%+v", got)
	}
	if got[1].Filename != "blob.bin" || got[1].Data != nil || got[1].Size != 6 {
		t.Fatalf("an attachment that is not wanted is measured and dropped: %+v", got[1])
	}
	// Its numbering is the one Parse uses.
	m, _ := Parse(raw)
	if len(m.Attachments) != 2 || m.Attachments[0].Index != got[0].Index || m.Attachments[1].Index != got[1].Index {
		t.Fatalf("Parse and Attachments disagree: %+v vs %+v", m.Attachments, got)
	}
}

func TestAnAttachmentOverTheLimitIsMeasuredNotKept(t *testing.T) {
	raw := []byte("From: a@example.test\r\nSubject: s\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain; name=big.txt\r\nContent-Disposition: attachment; filename=big.txt\r\n\r\n" + strings.Repeat("x", 5000) + "\r\n--XX--\r\n")
	got, _ := Attachments(raw, 1000, func(string, string) bool { return true })
	if len(got) != 1 || !got[0].TooLarge || got[0].Data != nil || got[0].Size < 5000 {
		t.Fatalf("%+v", got)
	}
}

// Outlook gives the PDFs it attaches a Content-ID. That does not make them pictures embedded in the message: only a part that the
// message's HTML refers to by its Content-ID is. (The first real archive had its scanned and attached PDFs skipped for this.)
func TestAnAttachmentWithAContentIDIsNotInlineUnlessTheHTMLShowsIt(t *testing.T) {
	raw := []byte("From: a@example.test\r\nSubject: s\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/html\r\n\r\n<p>hello <img src=\"cid:logo@x\"></p>\r\n" +
		"--XX\r\nContent-Type: image/png; name=logo.png\r\nContent-Disposition: inline; filename=logo.png\r\nContent-ID: <logo@x>\r\nContent-Transfer-Encoding: base64\r\n\r\nAAECAwQF\r\n" +
		"--XX\r\nContent-Type: application/pdf; name=\"Brief VME.pdf\"\r\nContent-Disposition: attachment; filename=\"Brief VME.pdf\"\r\nContent-ID: <abc-123@outlook.test>\r\nContent-Transfer-Encoding: base64\r\n\r\nAAECAwQF\r\n" +
		"--XX\r\nContent-Type: image/jpeg; name=photo.jpg\r\nContent-Disposition: inline; filename=photo.jpg\r\nContent-Transfer-Encoding: base64\r\n\r\nAAECAwQF\r\n" +
		"--XX--\r\n")
	got, err := Attachments(raw, 1<<20, func(string, string) bool { return true })
	if err != nil || len(got) != 3 {
		t.Fatalf("%d attachments, %v", len(got), err)
	}
	want := map[string]bool{"logo.png": true, "Brief VME.pdf": false, "photo.jpg": false}
	for _, a := range got {
		if a.Inline != want[a.Filename] {
			t.Errorf("%s: inline %v, want %v", a.Filename, a.Inline, want[a.Filename])
		}
	}
}
