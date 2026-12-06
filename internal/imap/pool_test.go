package imap

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These need the dev Dovecot (task dev:up) and skip themselves without it.
func devCreds(t *testing.T, who string) (Config, Credentials) {
	t.Helper()
	root, _ := os.Getwd()
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		root = filepath.Dir(root)
	}
	f, err := os.Open(filepath.Join(root, "deploy/dev/.env"))
	if err != nil {
		t.Skip("deploy/dev/.env not found: run `task dev:up`")
	}
	defer f.Close()
	var pw string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && k == "DEV_IMAP_"+strings.ToUpper(who) {
			pw = v
		}
	}
	cfg := Config{Addr: "localhost:1993", CAFile: filepath.Join(root, "deploy/dev/certs/tls.crt")}
	c, err := net.DialTimeout("tcp", cfg.Addr, 2*time.Second)
	if err != nil {
		t.Skip("Dovecot is not reachable: run `task dev:up`")
	}
	c.Close()
	return cfg, Credentials{Login: who + "@franking.test", Password: pw}
}

type countingLoader struct {
	creds Credentials
	calls atomic.Int32
}

func (l *countingLoader) load(context.Context, int64) (Credentials, error) {
	l.calls.Add(1)
	return l.creds, nil
}

func TestPoolReplacesABrokenConnectionOnce(t *testing.T) {
	cfg, creds := devCreds(t, "bob")
	l := &countingLoader{creds: creds}
	p := NewPool(cfg, l.load, 0)
	defer p.DropAll()
	ctx := context.Background()
	list := func(s *Session) error { _, err := s.Mailboxes(ctx); return err }

	if err := p.Do(ctx, 1, list); err != nil {
		t.Fatal(err)
	}
	if err := p.Do(ctx, 1, list); err != nil || l.calls.Load() != 1 {
		t.Fatalf("the connection was not reused: %d logins, %v", l.calls.Load(), err)
	}
	// The network drops the connection under us: the next command fails, and the pool quietly logs in again.
	p.slots[1].sess.nc.Close()
	if err := p.Do(ctx, 1, list); err != nil {
		t.Fatalf("a broken connection was not replaced: %v", err)
	}
	if l.calls.Load() != 2 {
		t.Errorf("expected exactly one new login, got %d in total", l.calls.Load())
	}
}

func TestPoolDoesNotRetryAWrongPassword(t *testing.T) {
	cfg, creds := devCreds(t, "bob")
	creds.Password = "not-the-password"
	l := &countingLoader{creds: creds}
	p := NewPool(cfg, l.load, 0)
	defer p.DropAll()
	err := p.Do(context.Background(), 1, func(*Session) error { t.Error("fn ran without a login"); return nil })
	var ae *AuthError
	if !errors.As(err, &ae) {
		t.Fatalf("want an AuthError, got %v", err)
	}
	if l.calls.Load() != 1 {
		t.Errorf("the credentials were loaded %d times for one request", l.calls.Load())
	}
}

func TestPoolClosesIdleConnectionsAndReconnectsOnDemand(t *testing.T) {
	cfg, creds := devCreds(t, "bob")
	l := &countingLoader{creds: creds}
	p := NewPool(cfg, l.load, time.Minute)
	defer p.DropAll()
	now := time.Now()
	p.now = func() time.Time { return now }
	ctx := context.Background()
	use := func(s *Session) error { _, err := s.Mailboxes(ctx); return err }

	if err := p.Do(ctx, 1, use); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if p.CloseIdle() != 0 {
		t.Error("a connection used 30 s ago was closed")
	}
	now = now.Add(2 * time.Minute)
	if p.CloseIdle() != 1 {
		t.Error("an idle connection was kept")
	}
	if err := p.Do(ctx, 1, use); err != nil || l.calls.Load() != 2 {
		t.Errorf("reconnecting on demand: %d logins, %v", l.calls.Load(), err)
	}
}

func TestPoolSerialisesAUserAndNeverSharesAcrossUsers(t *testing.T) {
	cfg, creds := devCreds(t, "bob")
	l := &countingLoader{creds: creds}
	p := NewPool(cfg, l.load, 0)
	defer p.DropAll()
	ctx := context.Background()

	var inside, maxInside atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = p.Do(ctx, 1, func(s *Session) error {
				n := inside.Add(1)
				for {
					m := maxInside.Load()
					if n <= m || maxInside.CompareAndSwap(m, n) {
						break
					}
				}
				time.Sleep(20 * time.Millisecond)
				inside.Add(-1)
				return nil
			})
		}()
	}
	wg.Wait()
	if maxInside.Load() != 1 {
		t.Errorf("%d operations ran at once on one user's connection", maxInside.Load())
	}

	// Two users get two connections, and the session of one is never handed to the other.
	var s1, s2 *Session
	_ = p.Do(ctx, 1, func(s *Session) error { s1 = s; return nil })
	_ = p.Do(ctx, 2, func(s *Session) error { s2 = s; return nil })
	if s1 == nil || s2 == nil || s1 == s2 {
		t.Error("two users shared one IMAP session")
	}
}
