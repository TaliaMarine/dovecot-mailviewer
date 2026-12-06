package seed

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Config says where to load, and how.
type Config struct {
	Addr   string // host:port of Dovecot IMAPS
	CAFile string // PEM file to trust, for the self-signed dev certificate. Empty means system roots.
	Domain string // appended to each user name to form the Dovecot login
	Seed   uint64
	// Force allows loading into a mailbox that already has messages. Without it, Load refuses,
	// because a second run would duplicate every message.
	Force bool
	// Progress is called after each message. It may be nil.
	Progress func(user string, done, total int)
}

// Target is one mailbox to fill.
type Target struct {
	User     string // local part
	Count    int
	Password string
}

// Load generates each target's corpus and appends it over IMAPS, keeping the original dates as
// INTERNALDATE. LMTP would stamp every message with today's date, which would put a fourteen-year
// archive in a single year partition (03 §2) and make SORT ARRIVAL meaningless (04 §3).
//
// This is dev tooling. It lives outside the application's IMAP client, which never writes (G-03).
func Load(ctx context.Context, cfg Config, targets []Target) error {
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if t.Count <= 0 {
			continue
		}
		if err := loadOne(ctx, cfg, tlsCfg, t); err != nil {
			return fmt.Errorf("seed %s: %w", t.User, err)
		}
	}
	return nil
}

func tlsConfig(cfg Config) (*tls.Config, error) {
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("bad IMAP address %q: %w", cfg.Addr, err)
	}
	tc := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificates found in %s", cfg.CAFile)
		}
		tc.RootCAs = pool
	}
	return tc, nil
}

func loadOne(ctx context.Context, cfg Config, tlsCfg *tls.Config, t Target) error {
	login := t.User + "@" + cfg.Domain
	c, err := imapclient.DialTLS(cfg.Addr, &imapclient.Options{TLSConfig: tlsCfg})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer c.Close()
	if err := c.Login(login, t.Password).Wait(); err != nil {
		return fmt.Errorf("login as %s: %w", login, err)
	}
	defer func() { _ = c.Logout().Wait() }()

	if !cfg.Force {
		if n, err := existingMessages(c); err != nil {
			return err
		} else if n > 0 {
			return fmt.Errorf("%s already has %d messages; loading again would duplicate them. Reset the dev stack (task dev:reset) or pass -force", login, n)
		}
	}
	for _, f := range Folders {
		if f == "INBOX" {
			continue
		}
		if err := c.Create(f, nil).Wait(); err != nil && !isAlreadyExists(err) {
			return fmt.Errorf("create %s: %w", f, err)
		}
	}

	done := 0
	return Generate(Options{Seed: cfg.Seed, User: t.User, Domain: cfg.Domain, Count: t.Count}, func(m Message) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		flags := make([]imap.Flag, len(m.Flags))
		for i, f := range m.Flags {
			flags[i] = imap.Flag(f)
		}
		cmd := c.Append(m.Folder, int64(len(m.Raw)), &imap.AppendOptions{Flags: flags, Time: m.Date})
		if _, err := cmd.Write(m.Raw); err != nil {
			return fmt.Errorf("append %s: %w", m.MessageID, err)
		}
		if err := cmd.Close(); err != nil {
			return fmt.Errorf("append %s: %w", m.MessageID, err)
		}
		if _, err := cmd.Wait(); err != nil {
			return fmt.Errorf("append %s to %s: %w", m.MessageID, m.Folder, err)
		}
		done++
		if cfg.Progress != nil {
			cfg.Progress(t.User, done, t.Count)
		}
		return nil
	})
}

func existingMessages(c *imapclient.Client) (uint32, error) {
	list, err := c.List("", "*", &imap.ListOptions{ReturnStatus: &imap.StatusOptions{NumMessages: true}}).Collect()
	if err != nil {
		return 0, fmt.Errorf("list mailboxes: %w", err)
	}
	var n uint32
	for _, l := range list {
		if l.Status != nil && l.Status.NumMessages != nil {
			n += *l.Status.NumMessages
		}
	}
	return n, nil
}

func isAlreadyExists(err error) bool {
	var ie *imap.Error
	return errors.As(err, &ie) && ie.Code == imap.ResponseCodeAlreadyExists
}

// Rate formats a throughput for progress lines.
func Rate(n int, since time.Time) string {
	s := time.Since(since).Seconds()
	if s <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f msg/s", float64(n)/s)
}
