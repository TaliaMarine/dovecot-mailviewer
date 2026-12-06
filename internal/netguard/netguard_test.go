package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIsBlocked(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.1.2.3", "::1", "0.0.0.0", "::", "10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255", "192.168.1.1",
		"169.254.169.254", "169.254.0.1", "fe80::1", "fd00::1", "fc00::1", "100.64.0.1", "100.127.255.255", "224.0.0.1", "239.255.255.255", "ff02::1",
		"255.255.255.255", "240.0.0.1", "192.0.0.1", "192.0.2.5", "198.18.0.1", "198.51.100.7", "203.0.113.9", "2001:db8::1", "0.1.2.3",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::ffff:7f00:1",
		// The ranges this package adds itself must hold when an attacker spells the address as IPv4-mapped IPv6 too.
		"::ffff:100.64.0.1", "::ffff:192.0.2.1", "::ffff:198.18.0.1", "::ffff:240.0.0.1", "::ffff:0.0.0.1", "::ffff:203.0.113.5", "64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "2002:7f00:1::1",
	}
	for _, s := range blocked {
		if !IsBlocked(netip.MustParseAddr(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	allowed := []string{"93.184.216.34", "8.8.8.8", "1.1.1.1", "151.101.1.69", "2606:4700:4700::1111", "2a00:1450:4001:81b::200e", "172.15.0.1", "172.32.0.1", "100.63.255.255", "100.128.0.1"}
	for _, s := range allowed {
		if IsBlocked(netip.MustParseAddr(s)) {
			t.Errorf("%s is a public address and must be allowed", s)
		}
	}
	if !IsBlocked(netip.Addr{}) {
		t.Error("the zero address must be blocked")
	}
}

func TestHostnameSpellings(t *testing.T) {
	good := []string{"example.com", "images.example.co.uk", "a-b.example.org", "cdn1.example.net", "xn--bcher-kva.example", "EXAMPLE.COM", "example.com."}
	for _, h := range good {
		if !validHostname(h) {
			t.Errorf("%q should be a valid host name", h)
		}
	}
	bad := []string{
		"", "2130706433", "0x7f000001", "0x7f.0.0.1", "0177.0.0.1", "127.1", "127.0.1", "1.2.3", "1.2.3.4.5", "017700000001", "999.999.999.999",
		"exa mple.com", "example.com/path", "ex_ample.com", "-bad.example.com", "bad-.example.com", "a..b.com", ".example.com", "example.0x1",
		strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 130) + "com", "user@example.com", "example.com:80", "exam\\ple.com", "exam\x00ple.com", "例え.jp",
	}
	for _, h := range bad {
		if validHostname(h) {
			t.Errorf("%q must not be accepted as a host name", h)
		}
	}
}

func TestURLsThatAreRefusedOutright(t *testing.T) {
	g := &Guard{}
	for _, raw := range []string{
		"", "file:///etc/passwd", "ftp://example.com/x.png", "gopher://example.com:70/", "javascript:alert(1)", "data:image/png;base64,AAAA", "//example.com/x.png",
		"example.com/x.png", "http://", "http:///x", "http://user@example.com/x.png", "http://user:pw@example.com/x.png", "http://evil.example@127.0.0.1/",
		"http://127.0.0.1:22/", "http://example.com:22/", "http://example.com:6379/", "http://example.com:8080/", "http://example.com:25/", "http://example.com:3306/",
		"http://example.com:0/", "http://example.com:65536/", "http://exa mple.com/", "http://example.com/a b", "http://example.com/\x00", "http://example.com/\r\nHost: x",
		"http://example.com\\@127.0.0.1/", "ws://example.com/", "http://example.com:443/x" + strings.Repeat("a", 2100),
	} {
		if err := g.Check(raw); err == nil {
			t.Errorf("Check(%q) accepted it", raw)
		}
	}
	for _, raw := range []string{"http://example.com/x.png", "https://example.com/x.png?a=b&c=d", "http://example.com:80/x", "https://example.com:443/x", "https://images.example.com/a/b/c.jpg#frag"} {
		if err := g.Check(raw); err != nil {
			t.Errorf("Check(%q) = %v", raw, err)
		}
	}
}

type fakeResolver struct {
	mu    sync.Mutex
	hosts map[string][]string
	calls map[string]int
}

func (f *fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[host]++
	var out []netip.Addr
	for _, s := range f.hosts[strings.ToLower(host)] {
		out = append(out, netip.MustParseAddr(s))
	}
	if len(out) == 0 {
		return nil, errors.New("no such host")
	}
	return out, nil
}

// get runs a request through the guarded client and reports the error.
func get(g *Guard, rawURL string) error {
	resp, err := g.Client().Get(rawURL)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func isBlocked(err error) bool { return errors.Is(err, ErrBlocked) }

func TestLoopbackAndPrivateAddressesCannotBeReachedEvenOnAllowedPorts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret internal page") }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port := u.Port()

	g := &Guard{Ports: []int{atoi(port)}, Resolver: &fakeResolver{hosts: map[string][]string{
		"internal.example": {"10.1.2.3"}, "loopback.example": {"127.0.0.1"}, "meta.example": {"169.254.169.254"}, "v6.example": {"::1"},
		"mapped.example": {"::ffff:127.0.0.1"}, "mixed.example": {"93.184.216.34", "127.0.0.1"}, "mixed2.example": {"127.0.0.1", "93.184.216.34"}, "nat64.example": {"64:ff9b::7f00:1"},
	}}}
	for _, target := range []string{
		"http://127.0.0.1:" + port + "/", "http://[::1]:" + port + "/", "http://[::ffff:127.0.0.1]:" + port + "/", "http://[::ffff:7f00:1]:" + port + "/",
		"http://10.1.2.3:" + port + "/", "http://169.254.169.254:" + port + "/latest/meta-data/",
		"http://localhost:" + port + "/", "http://internal.example:" + port + "/", "http://loopback.example:" + port + "/", "http://meta.example:" + port + "/",
		"http://v6.example:" + port + "/", "http://mapped.example:" + port + "/", "http://nat64.example:" + port + "/",
		// One bad answer among good ones is still refused, whichever order DNS gives them in.
		"http://mixed.example:" + port + "/", "http://mixed2.example:" + port + "/",
		// IPv4 spelled as one number, in hex, or in octal.
		"http://2130706433:" + port + "/", "http://0x7f000001:" + port + "/", "http://0x7f.0.0.1:" + port + "/", "http://0177.0.0.1:" + port + "/", "http://127.1:" + port + "/",
	} {
		if err := get(g, target); err == nil || !(isBlocked(err) || strings.Contains(err.Error(), "no such host")) {
			t.Errorf("%s: want a refusal, got %v", target, err)
		}
	}
	// The same server IS reachable when a test explicitly allows its address: proof the client works, and that
	// the refusals above came from the guard and not from a broken test.
	ok := &Guard{Ports: []int{atoi(port)}, AllowForTest: allowLoopback}
	if err := get(ok, srv.URL); err != nil {
		t.Fatalf("a test-allowed loopback address should work: %v", err)
	}
}

func TestOnlyPortsOnTheListAreDialled(t *testing.T) {
	g := &Guard{Resolver: &fakeResolver{hosts: map[string][]string{"public.example": {"93.184.216.34"}}}}
	for _, p := range []string{"22", "25", "6379", "3306", "5432", "8080", "9000", "1", "65535"} {
		if err := get(g, "http://public.example:"+p+"/"); !isBlocked(err) {
			t.Errorf("port %s: %v", p, err)
		}
	}
}

func TestRedirectsAreJudgedHopByHop(t *testing.T) {
	var hits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits++; fmt.Fprint(w, "internal") }))
	defer target.Close()
	tu, _ := url.Parse(target.URL)

	// The public-looking server redirects to places a user must not reach.
	for _, dest := range []string{"http://169.254.169.254/latest/meta-data/", "http://10.0.0.1/admin", "http://[::1]/", "file:///etc/passwd", "http://internal.example:" + tu.Port() + "/", "http://" + tu.Host + "/"} {
		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dest, http.StatusFound) }))
		ru, _ := url.Parse(redirector.URL)
		redirectorPort := atoi(ru.Port())
		g := &Guard{
			Ports:    []int{redirectorPort, atoi(tu.Port())},
			Resolver: &fakeResolver{hosts: map[string][]string{"internal.example": {"10.0.0.5"}}},
			// Only the redirector is reachable (it plays the public server). Every place it points to is off limits,
			// including the "internal" server on the same loopback address, which is told apart by its port.
			AllowForTest: func(ap netip.AddrPort) bool { return ap.Addr().IsLoopback() && int(ap.Port()) == redirectorPort },
		}
		err := get(g, redirector.URL)
		redirector.Close()
		if err == nil {
			t.Errorf("a redirect to %s was followed", dest)
		}
	}
	if hits != 0 {
		t.Errorf("the internal server was reached %d times through redirects", hits)
	}
}

// allowLoopback lets a test reach servers on this machine.
func allowLoopback(ap netip.AddrPort) bool { return ap.Addr().IsLoopback() }

func TestRedirectLoopsAndLongChainsStop(t *testing.T) {
	var srv *httptest.Server
	n := 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		http.Redirect(w, r, srv.URL+fmt.Sprintf("/%d", n), http.StatusFound)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	g := &Guard{Ports: []int{atoi(u.Port())}, AllowForTest: allowLoopback, MaxRedirects: 3}
	if err := get(g, srv.URL); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("an endless redirect chain: %v", err)
	}
	if n > 6 {
		t.Errorf("%d requests were made following redirects", n)
	}
}

// DNS rebinding: the answer must be looked up once, checked, and that very address used. A name that resolves to a
// public address for the check and a private one for the connection must not work.
func TestTheCheckedAddressIsTheOneDialled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "x") }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	r := &fakeResolver{hosts: map[string][]string{"rebind.example": {"127.0.0.1"}}}
	g := &Guard{Ports: []int{atoi(u.Port())}, Resolver: r, AllowForTest: allowLoopback}
	if err := get(g, "http://rebind.example:"+u.Port()+"/"); err != nil {
		t.Fatal(err)
	}
	if r.calls["rebind.example"] != 1 {
		t.Errorf("the name was resolved %d times for one connection: a second lookup is a rebinding window", r.calls["rebind.example"])
	}
}

func TestUnresolvableHostsAreNotReportedAsBlocked(t *testing.T) {
	g := &Guard{Resolver: &fakeResolver{}}
	err := get(g, "http://gone.example/x.png")
	if err == nil || isBlocked(err) || !errors.Is(err, ErrNoSuchHost) {
		t.Errorf("a name that does not exist is not an attack: %v", err)
	}
}

// Go reads proxy variables from the environment once per process and caches them, so the behaviour cannot be tested
// reliably through the environment. The property that matters is that the transport has no proxy function at all: a
// proxy would be asked to connect to whatever the guard refuses, and would see every request.
func TestNoProxyIsConfigured(t *testing.T) {
	tr, ok := (&Guard{}).Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("the client does not use an *http.Transport")
	}
	if tr.Proxy != nil {
		t.Error("the transport has a Proxy function: requests would bypass the dial checks")
	}
	if tr.DialContext == nil || tr.DialTLSContext != nil || tr.Dial != nil || tr.DialTLS != nil {
		t.Error("every connection must go through the guarded DialContext, and no other dialer may be set")
	}
}

func TestSlowServersAreCutOff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { time.Sleep(3 * time.Second) }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	g := &Guard{Ports: []int{atoi(u.Port())}, AllowForTest: allowLoopback, Timeout: 500 * time.Millisecond}
	start := time.Now()
	if err := get(g, srv.URL); err == nil {
		t.Error("a slow server was waited for")
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func atoi(s string) int {
	var n int
	fmt.Sscanf(s, "%d", &n)
	return n
}

var _ = net.JoinHostPort
