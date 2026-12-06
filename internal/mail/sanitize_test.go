package mail

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// assertSafe walks sanitised output with a real tokenizer and fails on anything the reader must never receive.
func assertSafe(t testing.TB, out string, context string) {
	t.Helper()
	allowedTag := map[string]bool{}
	for _, tag := range strings.Fields(`a abbr acronym article aside b bdi bdo big blockquote br caption center cite code col colgroup dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 header hr i img ins kbd li main mark nav ol p pre q rp rt ruby s samp section small span strike strong sub summary sup table tbody td tfoot th thead time tr tt u ul var wbr`) {
		allowedTag[tag] = true
	}
	z := html.NewTokenizer(strings.NewReader(out))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if z.Err() != io.EOF {
				t.Errorf("%s: output does not tokenize: %v", context, z.Err())
			}
			return
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		tag := string(name)
		if !allowedTag[tag] {
			t.Errorf("%s: forbidden element <%s> in output: %s", context, tag, out)
		}
		for hasAttr {
			var k, v []byte
			k, v, hasAttr = z.TagAttr()
			key, val := strings.ToLower(string(k)), strings.ToLower(strings.TrimSpace(string(v)))
			if strings.HasPrefix(key, "on") {
				t.Errorf("%s: event handler %s in output: %s", context, key, out)
			}
			switch key {
			case "href":
				if sch := browserScheme(string(v)); sch != "" && sch != "http" && sch != "https" && sch != "mailto" {
					t.Errorf("%s: href with the scheme %q: %q", context, sch, string(v))
				}
			case "src":
				if tag != "img" || !strings.HasPrefix(val, "data:image/") {
					t.Errorf("%s: <%s src=%q> would load or run something", context, tag, val)
				}
			case "srcset", "background", "poster", "action", "formaction", "xlink:href", "ping":
				t.Errorf("%s: attribute %s must not survive: %s", context, key, out)
			case "style":
				for _, bad := range []string{"url(", "expression", "javascript", "@import", "\\", "image", "behavior", "-moz-binding"} {
					if strings.Contains(val, bad) {
						t.Errorf("%s: style %q contains %q", context, val, bad)
					}
				}
			}
		}
	}
}

// browserScheme returns the URL scheme the way a browser would read it: tabs and newlines are removed anywhere,
// leading control characters and spaces are trimmed, and a scheme is only what precedes the first colon when that is
// a valid scheme name. "" means a relative URL.
func browserScheme(raw string) string {
	r := strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(raw)
	r = strings.TrimLeft(r, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x0b\x0c\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f ")
	i := strings.IndexByte(r, ':')
	if i <= 0 {
		return ""
	}
	sch := strings.ToLower(r[:i])
	for j := 0; j < len(sch); j++ {
		c := sch[j]
		letter := c >= 'a' && c <= 'z'
		if !(letter || j > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return "" // not a scheme: a relative URL that happens to contain a colon
		}
	}
	return sch
}

func TestBrowserScheme(t *testing.T) {
	for in, want := range map[string]string{
		"https://x": "https", "JaVaScRiPt:alert(1)": "javascript", " javascript:x": "javascript", "java\tscript:x": "javascript",
		"\x01javascript:x": "javascript", "0#:": "", "/a:b": "", "a/b:c": "", "#frag:x": "", "mailto:a@b": "mailto", "": "", "1http:x": "",
	} {
		if got := browserScheme(in); got != want {
			t.Errorf("browserScheme(%q) = %q, want %q", in, got, want)
		}
	}
}

var xssVectors = []string{
	`<script>alert(1)</script>`,
	`<SCRIPT SRC=https://evil/x.js></SCRIPT>`,
	`<img src=x onerror=alert(1)>`,
	`<img src="javascript:alert(1)">`,
	`<a href="javascript:alert(1)">x</a>`,
	`<a href="JaVaScRiPt:alert(1)">x</a>`,
	`<a href=" javascript:alert(1)">x</a>`,
	"<a href=\"java\tscript:alert(1)\">x</a>",
	`<a href="&#106;avascript:alert(1)">x</a>`,
	`<a href="vbscript:msgbox(1)">x</a>`,
	`<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>`,
	`<a href="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+">x</a>`,
	`<svg onload=alert(1)><script>alert(2)</script></svg>`,
	`<svg><a xlink:href="javascript:alert(1)"><text>x</text></a></svg>`,
	`<math><mi xlink:href="javascript:alert(1)">x</mi></math>`,
	`<iframe src="https://evil/frame"></iframe>`,
	`<iframe srcdoc="<script>alert(1)</script>"></iframe>`,
	`<object data="https://evil/o.swf"></object>`,
	`<embed src="https://evil/e.swf">`,
	`<form action="https://evil/login" method=post><input name=password type=password><button>Go</button></form>`,
	`<input type=image src="https://evil/i.gif">`,
	`<button formaction="https://evil">x</button>`,
	`<meta http-equiv="refresh" content="0;url=https://evil/">`,
	`<base href="https://evil/">`,
	`<link rel=stylesheet href="https://evil/x.css">`,
	`<style>@import url(https://evil/x.css); body{background:url(https://evil/x)}</style>`,
	`<div style="background:url(https://evil/x)">x</div>`,
	`<div style="background-image:url('javascript:alert(1)')">x</div>`,
	`<div style="width:expression(alert(1))">x</div>`,
	`<div style="behavior:url(x.htc)">x</div>`,
	`<div style="color:red;background:\75rl(https://evil/x)">x</div>`,
	`<div style="Color:\28">x</div>`,
	`<div style="color:\28 red">x</div>`,
	`<td background="https://evil/x.png">x</td>`,
	`<img srcset="https://evil/1x.png 1x, https://evil/2x.png 2x" src="https://evil/p.png">`,
	`<picture><source srcset="https://evil/x.png"><img src="https://evil/y.png"></picture>`,
	`<video src="https://evil/v.mp4" poster="https://evil/p.png" onerror=alert(1)></video>`,
	`<audio src="https://evil/a.mp3" onloadstart=alert(1)></audio>`,
	`<noscript><img src=x onerror=alert(1)></noscript>`,
	`<!--[if gte mso 9]><script>alert(1)</script><![endif]-->`,
	`<![CDATA[<script>alert(1)</script>]]>`,
	`<a href="https://evil/" ping="https://evil/track">x</a>`,
	`<details open ontoggle=alert(1)>x</details>`,
	`<body onload=alert(1)><p onclick=alert(2) onmouseover=alert(3)>x</p></body>`,
	`<scr<script>ipt>alert(1)</scr</script>ipt>`,
	`<img """><script>alert(1)</script>">`,
	`<a href=//evil/x>protocol-relative</a>`,
	`<div id="x" class="y" data-a="b" style="color:red">x</div>`,
	`<template><script>alert(1)</script></template>`,
	`<xmp><script>alert(1)</script></xmp>`,
	`<plaintext><script>alert(1)</script>`,
	`<isindex action="javascript:alert(1)">`,
	"<img src=\x01javascript:alert(1)>",
}

func TestSanitizeNeverLetsAnythingDangerousThrough(t *testing.T) {
	for _, v := range xssVectors {
		out := SanitizeHTML(v, nil)
		assertSafe(t, out.HTML, fmt.Sprintf("%.60q", v))
		// Hostile markup may legitimately survive as inert, escaped TEXT (&lt;script&gt;…), which is why the
		// structural check above is the real test. These literal tags, though, must never appear as markup.
		low := strings.ToLower(out.HTML)
		for _, bad := range []string{"<script", "<style", "<iframe", "<object", "<embed", "<form", "<meta", "<link", "<base", " on", "javascript:", "src=\"http"} {
			if strings.Contains(low, bad) && !(bad == " on" && !strings.Contains(low, " onerror") && !strings.Contains(low, " onload") && !strings.Contains(low, " onclick")) {
				t.Errorf("%.60q: output still contains %q: %s", v, bad, out.HTML)
			}
		}
	}
}

func TestRemoteImagesAreBlockedAndCounted(t *testing.T) {
	out := SanitizeHTML(`<p>Hi</p><img src="https://tracker.example/p.gif?u=1" width=1 height=1><img src="http://x.example/a.png" alt="logo">`, nil)
	if out.RemoteImagesBlocked != 2 {
		t.Errorf("counted %d remote images, want 2: %s", out.RemoteImagesBlocked, out.HTML)
	}
	if strings.Contains(out.HTML, "tracker.example") || strings.Contains(out.HTML, "x.example") || strings.Contains(out.HTML, " src=") {
		t.Errorf("a remote image URL survived: %s", out.HTML)
	}
	if !strings.Contains(out.HTML, `alt="logo"`) || !strings.Contains(out.HTML, `data-frk-blocked="remote"`) {
		t.Errorf("a blocked image should keep its alt text and say it was blocked: %s", out.HTML)
	}
}

func TestInlineImagesAreEmbeddedOnlyFromTheMessage(t *testing.T) {
	cid := map[string]InlineImage{"logo@x": {ContentType: "image/png", Data: []byte("PNGDATA")}}
	out := SanitizeHTML(`<img src="cid:logo@x"><img src="cid:missing@x">`, cid)
	if !strings.Contains(out.HTML, `src="data:image/png;base64,UE5HREFUQQ=="`) {
		t.Errorf("the message's own image was not embedded: %s", out.HTML)
	}
	if strings.Contains(out.HTML, "cid:") || !strings.Contains(out.HTML, `data-frk-blocked="missing"`) {
		t.Errorf("an unknown cid should be marked missing, not left as a URL: %s", out.HTML)
	}
	assertSafe(t, out.HTML, "cid")
	// data: images are fine, any other data: URL is not
	ok := SanitizeHTML(`<img src="data:image/png;base64,iVBORw0KGgo=">`, nil)
	if !strings.Contains(ok.HTML, "data:image/png;base64,iVBORw0KGgo=") {
		t.Errorf("a PNG data URL should survive: %s", ok.HTML)
	}
	for _, bad := range []string{`<img src="data:image/svg+xml;base64,PHN2Zz4=">`, `<img src="data:text/html;base64,PHNjcmlwdD4=">`, `<img src="data:image/png,<script>">`} {
		if out := SanitizeHTML(bad, nil); strings.Contains(out.HTML, "data:") {
			t.Errorf("%s: a dangerous data URL survived: %s", bad, out.HTML)
		}
	}
}

func TestLayoutSurvives(t *testing.T) {
	in := `<table width="600" cellpadding="4" bgcolor="#eeeeee"><tr><td style="color:#336699; font-weight:bold; padding:8px 12px" align="center">Total</td></tr></table>` +
		`<p style="text-align:right">x</p><a href="https://example.com/a?b=1&c=2">link</a> <a href="mailto:a@b.example">mail</a> <b>b</b><ul><li>i</li></ul><blockquote>q</blockquote>`
	out := SanitizeHTML(in, nil).HTML
	for _, want := range []string{"<table", `width="600"`, "color: #336699", "font-weight: bold", "padding: 8px 12px", `href="https://example.com/a?b=1&amp;c=2"`, "mailto:a@b.example", "<blockquote>", "<li>"} {
		if !strings.Contains(out, want) {
			t.Errorf("legitimate markup lost %q: %s", want, out)
		}
	}
	if !strings.Contains(out, `rel="`) || !strings.Contains(out, "noreferrer") || !strings.Contains(out, `target="_blank"`) {
		t.Errorf("external links must open safely: %s", out)
	}
	assertSafe(t, out, "layout")
}

func TestSafeCSSValue(t *testing.T) {
	for _, ok := range []string{"red", "#fff", "12px", "1px solid #ccc", "bold", "rgb(1, 2, 3)", "50%", "8px 12px"} {
		if !safeCSSValue(ok) {
			t.Errorf("%q should be allowed", ok)
		}
	}
	for _, bad := range []string{"url(x)", "URL(x)", "expression(1)", "javascript:x", "red; background:blue", "\\75rl(x)", "red/*x*/", "image-set(x)", strings.Repeat("a", 200), "a{b}"} {
		if safeCSSValue(bad) {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func FuzzSanitizeHTML(f *testing.F) {
	for _, v := range xssVectors {
		f.Add(v)
	}
	f.Add(`<p style="color:red">x</p><img src="cid:a">`)
	f.Fuzz(func(t *testing.T, in string) {
		out := SanitizeHTML(in, map[string]InlineImage{"a": {ContentType: "image/png", Data: []byte{1, 2, 3}}})
		assertSafe(t, out.HTML, "fuzz")
	})
}
