package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// runHealthcheck is for the container's HEALTHCHECK: the image has no shell and no curl, so the binary asks itself.
// It exits non-zero unless the local server answers 200.
func runHealthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	ready := fs.Bool("ready", false, "ask /readyz (the database is reachable) instead of /healthz (the process is up)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	u, err := healthURL(os.Getenv("FRK_HTTP_ADDR"), *ready)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: %s answered %d", u, res.StatusCode)
	}
	return nil
}

// healthURL turns the listen address the server was given (":8080", "0.0.0.0:8080", "[::]:8080", "127.0.0.1:9") into
// the address to ask from inside the same container.
func healthURL(listen string, ready bool) (string, error) {
	if listen == "" {
		listen = ":8080"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("healthcheck: FRK_HTTP_ADDR %q is not host:port", listen)
	}
	if port == "" {
		return "", errors.New("healthcheck: FRK_HTTP_ADDR has no port")
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	path := "/healthz"
	if ready {
		path = "/readyz"
	}
	return "http://" + net.JoinHostPort(host, port) + path, nil
}
