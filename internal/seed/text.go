package seed

import (
	"fmt"
	"html"
	"strings"
)

// htmlFromText renders plain text as simple HTML: paragraphs, quoted blocks, and the signature.
func htmlFromText(text string) string {
	var b strings.Builder
	b.WriteString("<html><body style=\"font-family: sans-serif\">\n")
	var para, quote []string
	flushPara := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + strings.Join(para, "<br>\n") + "</p>\n")
			para = nil
		}
	}
	flushQuote := func() {
		if len(quote) > 0 {
			b.WriteString("<blockquote>" + strings.Join(quote, "<br>\n") + "</blockquote>\n")
			quote = nil
		}
	}
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, ">"):
			flushPara()
			quote = append(quote, html.EscapeString(strings.TrimPrefix(strings.TrimPrefix(l, ">"), " ")))
		case l == "":
			flushPara()
			flushQuote()
		case l == "-- ":
			flushPara()
			flushQuote()
			para = append(para, "--")
		default:
			flushQuote()
			para = append(para, html.EscapeString(l))
		}
	}
	flushPara()
	flushQuote()
	b.WriteString("</body></html>\n")
	return b.String()
}

// newsletterHTML is a typical marketing-style body: a remote header image, a 1x1 tracking pixel, and links.
// Remote content stays blocked until the user allows it (12 §5).
func newsletterHTML(name, topic, text, domain, user string) string {
	var items strings.Builder
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "* ") {
			n++
			fmt.Fprintf(&items, "<li><a href=\"https://%s/read/%d\">%s</a></li>\n", domain, n, html.EscapeString(l[2:]))
		}
	}
	return fmt.Sprintf(`<html><body style="font-family: sans-serif">
<img src="https://%[1]s/img/header.png" width="600" alt="%[2]s">
<h2>%[2]s</h2>
<p>In this issue: %[3]s.</p>
<ul>
%[4]s</ul>
<p><small>You are receiving this because you subscribed. <a href="https://%[1]s/unsubscribe?u=%[5]s">Unsubscribe</a>.</small></p>
<img src="https://%[1]s/track/open.gif?u=%[5]s" width="1" height="1" alt="">
</body></html>
`, domain, html.EscapeString(name), html.EscapeString(topic), items.String(), user)
}

func receiptHTML(vendor, item string, ent entities) string {
	return fmt.Sprintf(`<html><body style="font-family: sans-serif">
<h2>Thank you for your order</h2>
<table border="0" cellpadding="4">
<tr><th align="left">Item</th><th align="left">Amount</th></tr>
<tr><td>%s</td><td>%s</td></tr>
<tr><td><b>Total</b></td><td><b>%s</b></td></tr>
</table>
<p>Invoice %s from %s. Due on %s.</p>
</body></html>
`, html.EscapeString(item), html.EscapeString(ent.amount), html.EscapeString(ent.amount), ent.inv, html.EscapeString(vendor), ent.due)
}
