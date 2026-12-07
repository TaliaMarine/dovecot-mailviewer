package mailbox_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/netguard"
)

var imgTag = regexp.MustCompile(`<img[^>]*>`)

var onePixelPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82")

// imageServer is a local image host and a proxy that may reach it and nothing else.
func imageServer(t *testing.T) (*imgproxy.Proxy, string, *int) {
	t.Helper()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; _, _ = w.Write(onePixelPNG) }))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	var port int
	fmt.Sscanf(u.Port(), "%d", &port)
	g := &netguard.Guard{Ports: []int{port}, AllowForTest: func(ap netip.AddrPort) bool { return ap.Addr().IsLoopback() && int(ap.Port()) == port }}
	return imgproxy.New(imgproxy.Options{Guard: g}), srv.URL, &hits
}

// newsletter finds a seeded newsletter: it has a header image and a tracking pixel, both remote. It fails (never
// skips) when the message is there but its images are not reported as blocked: that is the very thing under test.
func (h *harness) newsletter(id int64) (mailbox.Row, mailbox.MessageView) {
	h.t.Helper()
	for _, r := range h.allRows(id, "INBOX", 200) {
		if strings.HasPrefix(r.Subject, "Issue #") {
			v, err := h.svc.Message(context.Background(), id, r.ID, mailbox.MessageOptions{})
			if err != nil {
				h.t.Fatal(err)
			}
			if v.RemoteImagesBlocked < 2 {
				h.t.Fatalf("%q: %d remote images blocked by default, want at least 2 (header and tracking pixel)", r.Subject, v.RemoteImagesBlocked)
			}
			return r, v
		}
	}
	h.t.Fatal("no seeded newsletter (subject starting \"Issue #\") in the inbox: run task seed")
	return mailbox.Row{}, mailbox.MessageView{}
}

func TestRemoteImagesAreBlockedUnlessAllowed(t *testing.T) {
	proxy, _, _ := imageServer(t)
	h := newHarness(t, func(c *mailbox.Config) { c.Images = proxy })
	id := h.connected("bob")
	ctx := context.Background()
	row, blocked := h.newsletter(id)

	if blocked.RemoteImagesProxied != 0 || strings.Contains(blocked.HTML, mailbox.ProxyPath) || strings.Contains(blocked.HTML, "data-frk-proxied") {
		t.Fatalf("a remote image was offered without being asked for: %s", blocked.HTML)
	}
	if strings.Contains(blocked.HTML, "src=\"http") {
		t.Errorf("a remote URL is still in the page: %s", blocked.HTML)
	}

	allowed, err := h.svc.Message(ctx, id, row.ID, mailbox.MessageOptions{LoadImages: true})
	if err != nil {
		t.Fatal(err)
	}
	if allowed.RemoteImagesProxied != blocked.RemoteImagesBlocked || allowed.RemoteImagesBlocked != 0 {
		t.Errorf("allowed: %d proxied, %d blocked; before: %d blocked", allowed.RemoteImagesProxied, allowed.RemoteImagesBlocked, blocked.RemoteImagesBlocked)
	}
	// Links the reader clicks keep their addresses; what the page loads by itself must not name the sender's server.
	imgs := imgTag.FindAllString(allowed.HTML, -1)
	if len(imgs) != allowed.RemoteImagesProxied {
		t.Errorf("%d <img> tags for %d proxied images", len(imgs), allowed.RemoteImagesProxied)
	}
	for _, tag := range imgs {
		if strings.Contains(tag, ".example") || strings.Contains(tag, "track/") || strings.Contains(tag, "http") {
			t.Errorf("an image names the sender's server, so the browser could contact it: %s", tag)
		}
	}
	if strings.Count(allowed.HTML, mailbox.ProxyPath+"?t=") != allowed.RemoteImagesProxied {
		t.Errorf("every allowed image must point at the proxy: %s", allowed.HTML)
	}
	// The choice was for this one load: asking again without it blocks again.
	again, _ := h.svc.Message(ctx, id, row.ID, mailbox.MessageOptions{})
	if again.RemoteImagesProxied != 0 {
		t.Error("allowing once became allowing always")
	}
}

func TestWithoutAProxyRemoteImagesCanNeverLoad(t *testing.T) {
	h := newHarness(t) // no Images configured
	id := h.connected("bob")
	row, _ := h.newsletter(id)
	v, err := h.svc.Message(context.Background(), id, row.ID, mailbox.MessageOptions{LoadImages: true})
	if err != nil || v.RemoteImagesProxied != 0 || v.RemoteImagesBlocked == 0 {
		t.Errorf("%+v %v", v, err)
	}
	if _, err := h.svc.FetchImage(context.Background(), id, "anything"); !errors.Is(err, mailbox.ErrBadImageToken) {
		t.Errorf("fetching with no proxy: %v", err)
	}
}

func TestTrustingASenderLoadsTheirImagesAutomatically(t *testing.T) {
	proxy, _, _ := imageServer(t)
	h := newHarness(t, func(c *mailbox.Config) { c.Images = proxy })
	id := h.connected("bob")
	ctx := context.Background()
	row, v := h.newsletter(id)
	if v.Sender == "" || v.SenderImagesAllowed {
		t.Fatalf("sender %q, allowed %v", v.Sender, v.SenderImagesAllowed)
	}

	if err := h.svc.AllowImageSender(ctx, id, strings.ToUpper(v.Sender)); err != nil { // case does not matter
		t.Fatal(err)
	}
	if err := h.svc.AllowImageSender(ctx, id, v.Sender); err != nil { // twice is fine
		t.Fatal(err)
	}
	trusted, _ := h.svc.Message(ctx, id, row.ID, mailbox.MessageOptions{})
	if !trusted.SenderImagesAllowed || trusted.RemoteImagesProxied == 0 || trusted.RemoteImagesBlocked != 0 {
		t.Errorf("a trusted sender's images did not load: %+v", trusted.RemoteImagesProxied)
	}
	senders, _ := h.svc.ImageSenders(ctx, id)
	if len(senders) != 1 || senders[0] != v.Sender {
		t.Errorf("senders: %v", senders)
	}

	// Another user is not affected by this one's trust.
	other := h.connected("alice")
	var theirs mailbox.MessageView
	for _, r := range h.allRows(other, "INBOX", 200) {
		if strings.HasPrefix(r.Subject, "Issue #") {
			if m, _ := h.svc.Message(ctx, other, r.ID, mailbox.MessageOptions{}); m.Sender == v.Sender {
				theirs = m
				break
			}
		}
	}
	if theirs.ID != "" && (theirs.SenderImagesAllowed || theirs.RemoteImagesProxied != 0) {
		t.Error("one user's trusted sender applied to another user")
	}

	if err := h.svc.ForgetImageSender(ctx, id, v.Sender); err != nil {
		t.Fatal(err)
	}
	after, _ := h.svc.Message(ctx, id, row.ID, mailbox.MessageOptions{})
	if after.SenderImagesAllowed || after.RemoteImagesProxied != 0 || after.RemoteImagesBlocked == 0 {
		t.Error("forgetting a sender did not block their images again")
	}
	if h.count("select count(*) from audit_log where action in ('images.allow_sender','images.forget_sender')") < 2 {
		t.Error("trusting and forgetting a sender must be audited")
	}
}

func TestSenderAddressesAreValidatedAndBounded(t *testing.T) {
	h := newHarness(t)
	id := h.user("a")
	ctx := context.Background()
	for _, bad := range []string{"", "x", "no-at-sign", "a b@example.test", "a@b.test, c@d.test", "<a@b.test>", "a@b.test\r\nX: y", strings.Repeat("a", 300) + "@x.test", "\"a\"@b.test"} {
		if err := h.svc.AllowImageSender(ctx, id, bad); !errors.Is(err, mailbox.ErrBadInput) {
			t.Errorf("%.30q: %v", bad, err)
		}
	}
	own, err := h.cfg.UserDB.For(ctx, id) // the user's own database, where the list lives
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1000 {
		if _, err := own.Exec(ctx, "insert into image_senders (address) values ($1)", fmt.Sprintf("s%d@example.test", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.svc.AllowImageSender(ctx, id, "one-too-many@example.test"); !errors.Is(err, mailbox.ErrTooManySenders) {
		t.Errorf("the 1001st sender: %v", err)
	}
	// The database refuses an address that is not lower case, whatever the code does.
	if _, err := own.Exec(ctx, "insert into image_senders (address) values ('UPPER@example.test')"); err == nil {
		t.Error("the table accepted a mixed-case address")
	}
}

func TestProxyLinksAreSealedBoundToOneUserAndExpire(t *testing.T) {
	proxy, imageURL, hits := imageServer(t)
	h := newHarness(t, func(c *mailbox.Config) { c.Images = proxy })
	ctx := context.Background()
	a, b := h.user("a"), h.user("b")

	link, ok := h.svc.ImageLink(a, imageURL+"/pixel.png")
	if !ok {
		t.Fatal("no link made")
	}
	if strings.Contains(link, "127.0.0.1") || strings.Contains(link, "pixel.png") {
		t.Errorf("the link reveals the image URL: %s", link)
	}
	token := strings.TrimPrefix(link, mailbox.ProxyPath+"?t=")
	token, _ = url.QueryUnescape(token)

	img, err := h.svc.FetchImage(ctx, a, token)
	if err != nil || img.Type != "image/png" || *hits != 1 {
		t.Fatalf("the owner's link: %v %v (%d hits)", img.Type, err, *hits)
	}
	if _, err := h.svc.FetchImage(ctx, b, token); !errors.Is(err, mailbox.ErrBadImageToken) {
		t.Errorf("another user used the link: %v", err)
	}
	for name, bad := range map[string]string{"empty": "", "garbage": "not-a-token", "truncated": token[:len(token)/2], "flipped": flip(token), "huge": strings.Repeat("A", 5000)} {
		if _, err := h.svc.FetchImage(ctx, a, bad); !errors.Is(err, mailbox.ErrBadImageToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if *hits != 1 {
		t.Errorf("a bad link caused %d requests to the image server", *hits-1)
	}
	h.clock.Advance(31 * time.Minute)
	if _, err := h.svc.FetchImage(ctx, a, token); !errors.Is(err, mailbox.ErrBadImageToken) {
		t.Errorf("an expired link: %v", err)
	}

	// Links are only made for URLs the proxy would fetch.
	for _, refused := range []string{"file:///etc/passwd", "http://user@example.com/x.png", "ftp://example.com/x.png", "javascript:alert(1)", "http://example.com/" + strings.Repeat("a", 2100)} {
		if _, ok := h.svc.ImageLink(a, refused); ok {
			t.Errorf("a link was made for %.40q", refused)
		}
	}
}

func TestTheProxyStillRefusesPrivateAddressesBehindAValidLink(t *testing.T) {
	// A perfectly valid, sealed link for an address inside the network: the guard has the last word.
	h := newHarness(t, func(c *mailbox.Config) { c.Images = imgproxy.New(imgproxy.Options{}) })
	a := h.user("a")
	for _, target := range []string{"http://127.0.0.1/x.png", "http://169.254.169.254/latest/meta-data/", "http://10.0.0.1/x.png", "http://localhost/x.png", "http://[::1]/x.png"} {
		link, ok := h.svc.ImageLink(a, target)
		if !ok {
			continue // refused even earlier
		}
		token, _ := url.QueryUnescape(strings.TrimPrefix(link, mailbox.ProxyPath+"?t="))
		if _, err := h.svc.FetchImage(context.Background(), a, token); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: %v", target, err)
		}
	}
}

func flip(s string) string {
	b := []byte(s)
	b[len(b)/2] ^= 1
	return string(b)
}
