package search

import (
	"context"
	"errors"
	"strings"
	"time"
)

// VIPs (docs/spec/06 §5): the addresses the person marked as important. The flag is the person's own and is never written to IMAP.
// is:vip matches the mail those addresses sent. Suggesting VIPs (high two-way volume, fast replies) is not built: the flag is manual.

// ErrAddress means the text is not an address this app can keep: one @, no spaces, at most 254 characters.
var ErrAddress = errors.New("search: write an address such as alice@example.test")

// CleanAddress lower-cases an address and checks its shape. Correspondents are merged by this form.
func CleanAddress(a string) (string, error) {
	a = strings.ToLower(strings.TrimSpace(a))
	at := strings.Index(a, "@")
	if len(a) < 3 || len(a) > 254 || at < 1 || at != strings.LastIndex(a, "@") || at == len(a)-1 || strings.ContainsAny(a, " \t\r\n<>\",;") {
		return "", ErrAddress
	}
	return a, nil
}

// VIP is a marked address.
type VIP struct {
	Address   string
	CreatedAt time.Time
}

// SetVIP marks an address as a VIP, or takes the mark away. Both are repeatable: marking a VIP again changes nothing.
func (s *Service) SetVIP(ctx context.Context, userID int64, address string, vip bool) error {
	a, err := CleanAddress(address)
	if err != nil {
		return err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return err
	}
	if vip {
		_, err = pool.Exec(ctx, "insert into vips (address) values ($1) on conflict do nothing", a)
	} else {
		_, err = pool.Exec(ctx, "delete from vips where address = $1", a)
	}
	return err
}

// ListVIPs returns the marked addresses, the newest first.
func (s *Service) ListVIPs(ctx context.Context, userID int64) ([]VIP, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, "select address, created_at from vips order by created_at desc, address")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VIP{}
	for rows.Next() {
		var v VIP
		if err := rows.Scan(&v.Address, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// vipCond is is:vip: the message is from an address marked as a VIP.
const vipCond = "exists (select 1 from vips vp where vp.address = lower(c.from_addr))"
