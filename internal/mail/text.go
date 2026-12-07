package mail

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// MaxText is the most text kept for one message, in bytes (03 §2: 256 KB). A longer body is cut at a character
// boundary; the search index needs the start of a message far more than its tail.
const MaxText = 256 << 10

// SnippetRunes is how much of a message the list shows as its preview.
const SnippetRunes = 200

// PlainText returns the text of a message for the search index: its text/plain part, or the text of its HTML part
// when it has no plain part. Script, style and head contents are left out, and the result is never longer than
// MaxText. The text is never rendered, so nothing in it can run; this only has to be honest about what is there.
func PlainText(raw []byte) (string, error) {
	m, err := Parse(raw)
	if err != nil {
		return "", err
	}
	text := m.Text
	if strings.TrimSpace(text) == "" && m.HTML != "" {
		text = htmlText(m.HTML)
	}
	// The database keeps text as valid UTF-8 without NUL bytes; a hostile message can contain either.
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "�")
	return truncate(normalize(text), MaxText), nil
}

// Snippet is the start of a message's text as the list shows it: the first lines that are not quotations, with the
// whitespace collapsed, and at most SnippetRunes characters.
func Snippet(text string) string {
	var keep []string
	for line := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, ">") {
			continue
		}
		keep = append(keep, t)
	}
	s := strings.Join(strings.Fields(strings.Join(keep, " ")), " ")
	if utf8.RuneCountInString(s) > SnippetRunes {
		r := []rune(s)
		s = string(r[:SnippetRunes])
	}
	return s
}

// blockTags start a new line when they are read as text.
var blockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "br": true, "dd": true, "div": true, "dl": true,
	"dt": true, "fieldset": true, "figcaption": true, "footer": true, "form": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "header": true, "hr": true, "li": true, "main": true, "nav": true, "ol": true,
	"p": true, "pre": true, "section": true, "table": true, "tr": true, "ul": true,
}

// skipTags have contents that are not text a person reads.
var skipTags = map[string]bool{"head": true, "script": true, "style": true, "template": true, "title": true}

// htmlText returns the readable text of an HTML document. It works on tokens and never builds a tree, so a broken
// document costs nothing more than a few odd line breaks.
func htmlText(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	skipping := "" // the skipped element we are inside
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			if skipping == "" {
				b.Write(z.Text()) // unescaped by the tokenizer
			}
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if skipping != "" {
				if skipTags[tag] && tt == html.EndTagToken {
					skipping = ""
				}
				continue
			}
			if skipTags[tag] {
				if tt == html.StartTagToken {
					skipping = tag
				}
				continue
			}
			switch {
			case blockTags[tag]:
				b.WriteByte('\n')
			case tag == "td" || tag == "th":
				b.WriteByte('\t')
			}
		}
	}
}

// normalize tidies whitespace: no trailing spaces on a line, no runs of blank lines.
func normalize(s string) string {
	var out []string
	blank := false
	for line := range strings.SplitSeq(s, "\n") {
		t := strings.Join(strings.Fields(line), " ")
		if t == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, t)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
