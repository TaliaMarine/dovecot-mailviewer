package seed

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"
)

// render turns a draft into an RFC 5322 message with CRLF line endings.
func (g *gen) render(d *draft) []byte {
	var h bytes.Buffer
	hdr := func(name, value string) { h.WriteString(foldHeader(name, value)) }

	hdr("Date", d.date.Format(time.RFC1123Z))
	hdr("From", address(d.from))
	hdr("To", addresses(d.to))
	if len(d.cc) > 0 {
		hdr("Cc", addresses(d.cc))
	}
	hdr("Subject", encodeHeader(d.subject))
	hdr("Message-ID", g.messageID(d.n))
	if d.inReplyTo != "" {
		hdr("In-Reply-To", d.inReplyTo)
		hdr("References", strings.Join(d.references, " "))
	}
	for _, kv := range d.extra {
		hdr(kv[0], kv[1])
	}
	hdr("MIME-Version", "1.0")

	ctype, body := g.body(d)
	hdr("Content-Type", ctype)
	if !strings.HasPrefix(ctype, "multipart/") {
		hdr("Content-Transfer-Encoding", "quoted-printable")
	}
	h.WriteString("\r\n")
	h.Write(body)
	return h.Bytes()
}

// body returns the Content-Type header value and the encoded body.
func (g *gen) body(d *draft) (string, []byte) {
	var text, alt []byte
	text = qpEncode(d.text)
	if d.html == "" && len(d.atts) == 0 {
		return "text/plain; charset=UTF-8", text
	}

	altType := "text/plain; charset=UTF-8"
	if d.html != "" {
		b := fmt.Sprintf("=_alt_%d", d.n)
		var buf bytes.Buffer
		part(&buf, b, "text/plain; charset=UTF-8", "quoted-printable", "", text)
		part(&buf, b, "text/html; charset=UTF-8", "quoted-printable", "", qpEncode(d.html))
		buf.WriteString("--" + b + "--\r\n")
		alt, altType = buf.Bytes(), fmt.Sprintf("multipart/alternative; boundary=\"%s\"", b)
	}
	if len(d.atts) == 0 {
		return altType, alt
	}

	b := fmt.Sprintf("=_mix_%d", d.n)
	var buf bytes.Buffer
	if alt != nil {
		part(&buf, b, altType, "", "", alt)
	} else {
		part(&buf, b, "text/plain; charset=UTF-8", "quoted-printable", "", text)
	}
	for _, a := range d.atts {
		ct := a.ctype
		if !strings.Contains(ct, ";") {
			ct = mime.FormatMediaType(ct, map[string]string{"name": a.name})
		} else {
			ct += "; name=" + quoteParam(a.name)
		}
		disp := mime.FormatMediaType("attachment", map[string]string{"filename": a.name})
		part(&buf, b, ct, "base64", disp, wrap76(base64.StdEncoding.EncodeToString(a.data)))
	}
	buf.WriteString("--" + b + "--\r\n")
	return fmt.Sprintf("multipart/mixed; boundary=\"%s\"", b), buf.Bytes()
}

func part(buf *bytes.Buffer, boundary, ctype, cte, disposition string, body []byte) {
	buf.WriteString("--" + boundary + "\r\n")
	buf.WriteString("Content-Type: " + ctype + "\r\n")
	if cte != "" {
		buf.WriteString("Content-Transfer-Encoding: " + cte + "\r\n")
	}
	if disposition != "" {
		buf.WriteString("Content-Disposition: " + disposition + "\r\n")
	}
	buf.WriteString("\r\n")
	buf.Write(body)
	if !bytes.HasSuffix(body, []byte("\r\n")) {
		buf.WriteString("\r\n")
	}
}

func quoteParam(s string) string {
	if isASCII(s) {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	return `"` + mime.QEncoding.Encode("UTF-8", s) + `"`
}

func qpEncode(s string) []byte {
	var b bytes.Buffer
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func wrap76(s string) []byte {
	var b bytes.Buffer
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
	return b.Bytes()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// encodeHeader applies RFC 2047 to unstructured header text that is not plain ASCII.
func encodeHeader(s string) string {
	if isASCII(s) {
		return s
	}
	return mime.QEncoding.Encode("UTF-8", s)
}

func address(p party) string {
	return (&mail.Address{Name: p.name, Address: p.addr}).String()
}

func addresses(ps []party) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = address(p)
	}
	return strings.Join(out, ", ")
}

// foldHeader writes "Name: value" folded at spaces before 78 columns. Values that already contain
// folds (RFC 2047 encoded words) are left alone.
func foldHeader(name, value string) string {
	if strings.Contains(value, "\r\n") {
		return name + ": " + value + "\r\n"
	}
	var b strings.Builder
	line := name + ":"
	for _, w := range strings.Split(value, " ") {
		if len(line)+1+len(w) > 76 && line != name+":" && line != "" {
			b.WriteString(line + "\r\n")
			line = " " + w
			continue
		}
		line += " " + w
	}
	b.WriteString(line + "\r\n")
	return b.String()
}
