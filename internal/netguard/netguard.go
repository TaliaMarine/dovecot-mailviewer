// Package netguard lets the server fetch a URL on behalf of a user (the image proxy, 04 §5) without letting that
// become a way into the server's own network: no loopback, no private ranges, no cloud metadata, no odd ports, no
// redirects into any of those, and no trusting a DNS answer twice.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// ErrBlocked is returned for anything that is not a public web address. The reason stays out of the message that
// reaches users: it would map the internal network for whoever asks.
var ErrBlocked = errors.New("netguard: address is not allowed")

// blockedRanges are public-looking or special ranges that must never be fetched, beyond what the standard library
// classifies as private, loopback, link-local, multicast or unspecified.
var blockedRanges = mustPrefixes(
	"0.0.0.0/8",       // "this network"
	"100.64.0.0/10",   // carrier-grade NAT, also used by some clouds internally
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"240.0.0.0/4",     // reserved, including 255.255.255.255
	"64:ff9b::/96",    // NAT64: would carry an IPv4 address past the checks above
	"100::/64",        // discard-only
	"2001:db8::/32",   // documentation
	"fc00::/7",        // unique local
	"fe80::/10",       // link-local
	"fec0::/10",       // deprecated site-local
	"2002::/16",       // 6to4: embeds an IPv4 address
)

func mustPrefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// IsBlocked reports whether an address may not be fetched. IPv4-mapped IPv6 addresses are judged as the IPv4
// address they carry.
func IsBlocked(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return true
	}
	for _, p := range blockedRanges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// validHostname accepts a DNS name, or a canonical IPv6 literal (judged later). It refuses the spellings of IPv4
// addresses that resolvers disagree about: "2130706433", "0x7f.0.0.1", "0177.0.0.1", "127.1". Only a dotted quad is
// an IPv4 literal here; any other name must end in a label that contains a letter and is not a hex or octal number.
func validHostname(h string) bool {
	if h == "" || len(h) > 253 || strings.HasSuffix(h, "..") {
		return false
	}
	h = strings.TrimSuffix(h, ".")
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, r := range l {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	last := labels[len(labels)-1]
	hasLetter := false
	for _, r := range last {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			hasLetter = true
		}
	}
	if !hasLetter {
		return false // a numeric last label is an IPv4 spelling in disguise
	}
	return !(strings.HasPrefix(strings.ToLower(last), "0x") && len(last) > 2) // "0x7f" as a TLD is a hex number
}

// Resolver is what Guard needs from DNS. net.Resolver satisfies it. Tests pass their own.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Guard makes HTTP clients that can only reach public web servers.
type Guard struct {
	Resolver Resolver
	// Ports are the ports that may be dialled. Default 80 and 443.
	Ports []int
	// Timeout bounds a whole request including redirects and the body. Default 10 s.
	Timeout time.Duration
	// MaxRedirects defaults to 3.
	MaxRedirects int
	// AllowForTest lets an address and port through that IsBlocked would refuse. It exists so tests can reach one local
	// server while another stays off limits, and nothing in the application sets it.
	AllowForTest func(netip.AddrPort) bool
}

func (g *Guard) ports() []int {
	if len(g.Ports) > 0 {
		return g.Ports
	}
	return []int{80, 443}
}

func (g *Guard) resolver() Resolver {
	if g.Resolver != nil {
		return g.Resolver
	}
	return net.DefaultResolver
}

// Check validates a URL without fetching it. It is cheap, and the proxy uses it to refuse early. The dial check
// below is the one that cannot be bypassed.
func (g *Guard) Check(rawURL string) error {
	u, err := parseURL(rawURL)
	if err != nil {
		return err
	}
	return g.checkPort(u.Port())
}

func (g *Guard) checkPort(port string) error {
	for _, p := range g.ports() {
		if fmt.Sprint(p) == port {
			return nil
		}
	}
	return ErrBlocked
}

// dial resolves the host, refuses unless EVERY answer is public, and connects to the address it checked. Connecting to
// a name instead would let a second DNS answer (rebinding) choose a different, private, address after the check.
func (g *Guard) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, ErrBlocked
	}
	if err := g.checkPort(port); err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		if !validHostname(host) {
			return nil, ErrBlocked
		}
		if ips, err = g.resolver().LookupNetIP(ctx, "ip", host); err != nil || len(ips) == 0 {
			return nil, fmt.Errorf("netguard: cannot resolve host: %w", errors.Join(err, ErrNoSuchHost))
		}
	}
	portNum := 0
	fmt.Sscanf(port, "%d", &portNum)
	for _, ip := range ips {
		if IsBlocked(ip) && (g.AllowForTest == nil || !g.AllowForTest(netip.AddrPortFrom(ip.Unmap(), uint16(portNum)))) {
			return nil, ErrBlocked
		}
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	var last error
	for _, ip := range ips {
		c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

// ErrNoSuchHost is a name that does not resolve: the sender's problem, not ours.
var ErrNoSuchHost = errors.New("no such host")

func parseURL(raw string) (*parsedURL, error) {
	if len(raw) == 0 || len(raw) > 2048 {
		return nil, ErrBlocked
	}
	for _, r := range raw {
		if r < 0x21 || r == 0x7f { // controls and spaces
			return nil, ErrBlocked
		}
	}
	u, err := parseStd(raw)
	if err != nil {
		return nil, ErrBlocked
	}
	return u, nil
}

// Client returns an HTTP client that may only reach public hosts. It has no cookies, no proxy, no credentials in
// URLs, a limited number of redirects, and every connection (including those for redirects) goes through the dial check.
func (g *Guard) Client() *http.Client {
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	maxRedirects := g.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = 3
	}
	tr := &http.Transport{
		Proxy:                 nil, // never an environment proxy: it would see and relay what the guard refuses
		DialContext:           g.dial,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 7 * time.Second,
		MaxIdleConns:          20,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    false,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("netguard: too many redirects")
			}
			if _, err := parseURL(req.URL.String()); err != nil {
				return err
			}
			return nil // the dial check judges the next hop's address
		},
	}
}
