package netguard

import (
	"net/url"
	"strings"
)

type parsedURL struct {
	*url.URL
}

func (u *parsedURL) Port() string {
	if p := u.URL.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// parseStd accepts only http and https URLs without credentials. A URL with a user part ("http://evil@127.0.0.1/") is
// refused outright: nothing legitimate in an email image needs it, and it is a classic way to disguise a host.
func parseStd(raw string) (*parsedURL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" || u.Opaque != "" || strings.ContainsAny(u.Host, `\`) {
		return nil, ErrBlocked
	}
	return &parsedURL{u}, nil
}

// Parse validates and parses a URL for fetching.
func Parse(raw string) (*url.URL, error) {
	u, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	return u.URL, nil
}
