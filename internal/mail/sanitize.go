package mail

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Sanitized is HTML that is safe to put in the reader's sandboxed frame.
type Sanitized struct {
	HTML string
	// RemoteImagesBlocked counts <img> tags whose source was a remote URL and was not loaded: a remote image is a
	// tracking pixel until the user decides otherwise (12 §5).
	RemoteImagesBlocked int
	// RemoteImagesProxied counts remote images rewritten to go through the image proxy, because the user allowed them.
	RemoteImagesProxied int
}

// SanitizeOptions says what may be loaded.
type SanitizeOptions struct {
	// ProxyImage turns a remote image URL into the URL of the proxy that will fetch it for the reader. Returning false
	// leaves the image blocked. Nil blocks every remote image, which is the default.
	ProxyImage func(remoteURL string) (string, bool)
}

var (
	policyOnce sync.Once
	policy     *bluemonday.Policy
)

// The data: URLs we accept are images of the four kinds browsers show safely. SVG is excluded: it can carry script.
var dataImage = regexp.MustCompile(`^image/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/]+=*$`)

func buildPolicy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowURLSchemes("http", "https", "mailto", "cid")
	p.AllowURLSchemeWithCustomPolicy("data", func(u *url.URL) bool { return dataImage.MatchString(u.Opaque) })
	p.RequireParseableURLs(true)
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	p.AllowAttrs("width", "height", "align", "valign", "bgcolor", "colspan", "rowspan", "cellpadding", "cellspacing", "border").OnElements("table", "tr", "td", "th")
	p.AllowAttrs("align").OnElements("p", "div", "h1", "h2", "h3", "h4", "h5", "h6")
	// Inline styles carry most of the layout of real mail. Only plain presentation is allowed, with values that
	// cannot fetch anything (no url(), no expressions, no escapes).
	p.AllowStyles("color", "background-color", "text-align", "font-weight", "font-style", "text-decoration",
		"font-size", "line-height", "width", "height", "margin", "margin-top", "margin-bottom", "margin-left", "margin-right",
		"padding", "padding-top", "padding-bottom", "padding-left", "padding-right", "vertical-align", "border", "border-top",
		"border-bottom", "border-left", "border-right", "white-space").MatchingHandler(safeCSSValue).Globally()
	return p
}

var safeCSS = regexp.MustCompile(`^[a-zA-Z0-9#%.,() +\-]+$`)

func safeCSSValue(v string) bool {
	if len(v) > 100 || !safeCSS.MatchString(v) {
		return false
	}
	l := strings.ToLower(v)
	return !strings.Contains(l, "url(") && !strings.Contains(l, "expression") && !strings.Contains(l, "javascript") && !strings.Contains(l, "image")
}

// SanitizeHTML removes everything dangerous from a message's HTML: scripts, handlers, forms, frames, remote
// loading of any kind. Inline images (cid:) are embedded as data: URLs when the message carried them, and remote
// images are blocked. The result is a fragment, ready to be placed inside a document the caller controls.
func SanitizeHTML(in string, cid map[string]InlineImage) Sanitized {
	return SanitizeHTMLWith(in, cid, SanitizeOptions{})
}

// SanitizeHTMLWith is SanitizeHTML with a say in what happens to remote images.
func SanitizeHTMLWith(in string, cid map[string]InlineImage, opts SanitizeOptions) Sanitized {
	policyOnce.Do(func() { policy = buildPolicy() })
	clean := policy.Sanitize(in)

	nodes, err := html.ParseFragment(strings.NewReader(clean), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return Sanitized{HTML: clean}
	}
	var out Sanitized
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			revalidateStyle(n)
			if n.DataAtom == atom.Img {
				rewriteImage(n, cid, &out, opts)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	var buf bytes.Buffer
	for _, n := range nodes {
		walk(n)
		_ = html.Render(&buf, n)
	}
	out.HTML = buf.String()
	return out
}

func rewriteImage(n *html.Node, cid map[string]InlineImage, out *Sanitized, opts SanitizeOptions) {
	var src string
	attrs := n.Attr[:0]
	for _, a := range n.Attr {
		if a.Key == "src" {
			src = a.Val
			continue
		}
		attrs = append(attrs, a)
	}
	n.Attr = attrs
	switch {
	case strings.HasPrefix(src, "cid:"):
		if img, ok := cid[strings.Trim(strings.TrimPrefix(src, "cid:"), "<>")]; ok {
			n.Attr = append(n.Attr, html.Attribute{Key: "src", Val: "data:" + img.ContentType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)})
			return
		}
		n.Attr = append(n.Attr, html.Attribute{Key: "data-frk-blocked", Val: "missing"})
	case strings.HasPrefix(src, "data:"):
		n.Attr = append(n.Attr, html.Attribute{Key: "src", Val: src}) // the policy already admitted only image data
	case src != "":
		if opts.ProxyImage != nil {
			if proxied, ok := opts.ProxyImage(src); ok {
				out.RemoteImagesProxied++
				n.Attr = append(n.Attr, html.Attribute{Key: "src", Val: proxied}, html.Attribute{Key: "data-frk-proxied", Val: "1"})
				return
			}
		}
		out.RemoteImagesBlocked++
		n.Attr = append(n.Attr, html.Attribute{Key: "data-frk-blocked", Val: "remote"})
	}
}

// allowedStyleProps are the only CSS properties that survive. It mirrors the list given to the sanitiser.
var allowedStyleProps = map[string]bool{}

func init() {
	for _, p := range strings.Fields(`color background-color text-align font-weight font-style text-decoration font-size line-height
		width height margin margin-top margin-bottom margin-left margin-right padding padding-top padding-bottom padding-left
		padding-right vertical-align border border-top border-bottom border-left border-right white-space`) {
		allowedStyleProps[p] = true
	}
}

// revalidateStyle checks every declaration of a style attribute against the strict rule, on the text that will
// actually be sent. The sanitiser hands its value handler a normalised copy (CSS escapes already removed) and then
// emits the original, so a value like "\28" can pass the handler and still reach the page. This closes that gap.
func revalidateStyle(n *html.Node) {
	for i, a := range n.Attr {
		if a.Key != "style" {
			continue
		}
		var keep []string
		for _, decl := range strings.Split(a.Val, ";") {
			prop, val, ok := strings.Cut(decl, ":")
			prop, val = strings.ToLower(strings.TrimSpace(prop)), strings.TrimSpace(val)
			if ok && allowedStyleProps[prop] && safeCSSValue(val) {
				keep = append(keep, prop+": "+val)
			}
		}
		if len(keep) == 0 {
			n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
		} else {
			n.Attr[i].Val = strings.Join(keep, "; ")
		}
		return
	}
}
