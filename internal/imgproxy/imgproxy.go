// Package imgproxy fetches a remote image for the reader, so that the sender of a message never learns the reader's
// address, browser or the moment they opened it (12 §5, 04 §5). Remote images are blocked by default. This is used only
// after the user allowed them for a message or a sender.
package imgproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/netguard"
)

// Errors a caller maps to an answer.
var (
	ErrNotImage = errors.New("imgproxy: the response is not a supported image")
	ErrTooLarge = errors.New("imgproxy: the image is too large")
	ErrUpstream = errors.New("imgproxy: the image server did not give an image")
	ErrBusy     = errors.New("imgproxy: too many images are being fetched")
)

// Image is a fetched image. Type comes from the bytes, never from what the server claimed.
type Image struct {
	Type string
	Data []byte
}

// Proxy fetches images through a netguard client.
type Proxy struct {
	client   *http.Client
	maxBytes int64

	mu   sync.Mutex
	slot map[int64]chan struct{}
	per  int
}

// Options configures New.
type Options struct {
	Guard *netguard.Guard
	// MaxBytes bounds one image after decompression. Default 5 MiB.
	MaxBytes int64
	// PerUser bounds how many images one user may have in flight. Default 6.
	PerUser int
}

// New creates a proxy. Without a Guard the default one is used: public web servers only.
func New(o Options) *Proxy {
	g := o.Guard
	if g == nil {
		g = &netguard.Guard{}
	}
	p := &Proxy{client: g.Client(), maxBytes: o.MaxBytes, per: o.PerUser, slot: map[int64]chan struct{}{}}
	if p.maxBytes <= 0 {
		p.maxBytes = 5 << 20
	}
	if p.per <= 0 {
		p.per = 6
	}
	return p
}

// supported are the image kinds browsers show safely. SVG is left out: it is a document, and can carry script.
var supported = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (p *Proxy) acquire(ctx context.Context, user int64) (release func(), err error) {
	p.mu.Lock()
	ch := p.slot[user]
	if ch == nil {
		ch = make(chan struct{}, p.per)
		p.slot[user] = ch
	}
	p.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, ErrBusy // a message with hundreds of images must not be able to tie up the server
	}
}

// Fetch downloads an image for a user. The request carries no cookies, no referrer and no identity: all the
// image's server sees is a generic client at the server's address.
func (p *Proxy) Fetch(ctx context.Context, user int64, rawURL string) (Image, error) {
	u, err := netguard.Parse(rawURL)
	if err != nil {
		return Image{}, err
	}
	release, err := p.acquire(ctx, user)
	if err != nil {
		return Image{}, err
	}
	defer release()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Image{}, netguard.ErrBlocked
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ImageProxy)")
	req.Header.Set("Accept", "image/png,image/jpeg,image/gif,image/webp;q=0.9,*/*;q=0.1")
	// No Referer, no cookies, no Authorization: the client has no jar, and nothing of the reader's is copied over.

	resp, err := p.client.Do(req)
	if err != nil {
		return Image{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Image{}, ErrUpstream
	}
	if resp.ContentLength > p.maxBytes {
		return Image{}, ErrTooLarge
	}
	// The limit applies to what is decompressed, so a small download that expands into gigabytes is cut off too.
	data, err := io.ReadAll(io.LimitReader(resp.Body, p.maxBytes+1))
	if err != nil {
		return Image{}, err
	}
	if int64(len(data)) > p.maxBytes {
		return Image{}, ErrTooLarge
	}
	typ := http.DetectContentType(data[:min(len(data), 512)])
	if !supported[typ] {
		return Image{}, ErrNotImage
	}
	return Image{Type: typ, Data: data}, nil
}
