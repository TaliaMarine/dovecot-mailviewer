package seed

import (
	"context"
	"fmt"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Append puts one message into a folder of a dev mailbox and returns its UID. The watch test uses it to make mail arrive
// while the watch is waiting. It is dev tooling: the application itself never writes to a mailbox.
func Append(ctx context.Context, cfg Config, login, password, folder string, raw []byte, when time.Time) (uint32, error) {
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return 0, err
	}
	c, err := imapclient.DialTLS(cfg.Addr, &imapclient.Options{TLSConfig: tlsCfg})
	if err != nil {
		return 0, fmt.Errorf("connect: %w", err)
	}
	defer c.Close()
	if err := c.Login(login, password).Wait(); err != nil {
		return 0, fmt.Errorf("login as %s: %w", login, err)
	}
	defer func() { _ = c.Logout().Wait() }()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Time: when})
	if _, err := cmd.Write(raw); err != nil {
		return 0, fmt.Errorf("append to %s: %w", folder, err)
	}
	if err := cmd.Close(); err != nil {
		return 0, fmt.Errorf("append to %s: %w", folder, err)
	}
	data, err := cmd.Wait()
	if err != nil {
		return 0, fmt.Errorf("append to %s: %w", folder, err)
	}
	return uint32(data.UID), nil
}

// Remove expunges one message from a folder of a dev mailbox, by UID. It undoes Append after a test.
func Remove(ctx context.Context, cfg Config, login, password, folder string, uid uint32) error {
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return err
	}
	c, err := imapclient.DialTLS(cfg.Addr, &imapclient.Options{TLSConfig: tlsCfg})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer c.Close()
	if err := c.Login(login, password).Wait(); err != nil {
		return fmt.Errorf("login as %s: %w", login, err)
	}
	defer func() { _ = c.Logout().Wait() }()
	if _, err := c.Select(folder, nil).Wait(); err != nil {
		return fmt.Errorf("select %s: %w", folder, err)
	}
	var set imap.UIDSet
	set.AddNum(imap.UID(uid))
	if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		return fmt.Errorf("flag %d: %w", uid, err)
	}
	if err := c.UIDExpunge(set).Close(); err != nil {
		return fmt.Errorf("expunge %d: %w", uid, err)
	}
	return nil
}
