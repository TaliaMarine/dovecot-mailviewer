package search

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Correspondents and organisations (docs/spec/06 §5). They are derived from the messages, not stored: a person is an address (lower
// case), an organisation is the part after its @. Everything is computed through the planner's conditions, so an ignored message is not
// counted and a person who only wrote ignored mail is not listed.
//
// "You" is a set of addresses (selfAddresses, radar.go). A message from you counts once for each person it was sent to, in To or Cc
// ("sent"); a message from somebody else counts for that person ("received"). People who only appear on the To or Cc line of mail
// that others wrote are not counted: a list of 300 recipients is not 300 correspondents.

// Errors.
var (
	// ErrNoCorrespondent means nobody by that address wrote or was written to in the mail that is shown.
	ErrNoCorrespondent = errors.New("search: no such correspondent")
	// ErrCorrespondentSort means an order the list does not have.
	ErrCorrespondentSort = errors.New("search: unknown order for correspondents")
	// ErrCorrespondentCursor means a page cursor that was not given by this list.
	ErrCorrespondentCursor = errors.New("search: that page cursor is not one the list gave")
)

// CorrespondentParams is a request for the list of people.
type CorrespondentParams struct {
	Query  string // which messages count, in the search language; empty is all shown mail
	Search string // part of a name or an address
	Org    string // only people at this domain
	VIP    bool   // only VIPs
	Sort   string // "volume" (default), "recent" or "name"
	Limit  int    // 1 to 200, default 50
	Cursor string
}

// Correspondent is a person in the list.
type Correspondent struct {
	Address  string
	Name     string // a name used with the address (the person card lists them all, most used first)
	Domain   string
	Received int // messages from them
	Sent     int // messages from you to them
	FirstAt  time.Time
	LastAt   time.Time
	VIP      bool
}

// CorrespondentPage is a page of people.
type CorrespondentPage struct {
	Items []Correspondent
	Total int
	Next  string
}

// Organisation is a domain and the people at it.
type Organisation struct {
	Domain   string
	People   int
	Received int
	Sent     int
	VIPs     int
	FirstAt  time.Time
	LastAt   time.Time
}

// OrganisationPage is a page of organisations.
type OrganisationPage struct {
	Items []Organisation
	Total int
	Next  string
}

// edgesCTE is the statement fragment that lists, for the messages a query selects, one row for each person on the other end of each
// message (edges), and then one row for each person (agg). The parameters it needs are added to the compiler it returns. With a
// search, agg keeps the people whose address or any name seen for them matches.
func (s *Service) edgesCTE(ctx context.Context, userID int64, root query.Node, org, search string, vipOnly bool) (string, *compiler, error) {
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	where, c, err := whereOf(root, s.clock(), sc, viewOf(root))
	if err != nil {
		return "", nil, err
	}
	self, err := sc.self()
	if err != nil {
		return "", nil, err
	}
	if self == nil {
		self = []string{}
	}
	me := c.arg(self) + "::text[]"
	fromFilter, toFilter := "", ""
	if org != "" {
		o := c.arg(strings.ToLower(strings.TrimPrefix(org, "@")))
		fromFilter += " and split_part(lower(c.from_addr), '@', 2) = " + o
		toFilter += " and split_part(lower(a->>'addr'), '@', 2) = " + o
	}
	if vipOnly {
		fromFilter += " and lower(c.from_addr) in (select address from vips)"
		toFilter += " and lower(a->>'addr') in (select address from vips)"
	}
	named, match := "false", ""
	if search != "" {
		p := c.arg("%" + escapeLike(search) + "%")
		named = "bool_or(coalesce(e.name, '') ilike " + p + ")"
		match = "where a.named or a.addr ilike " + p
	}
	// One scan for the mail that others wrote and one for the mail that you wrote, each with its own visibility test: the messages are
	// not collected in between, which is what made the list cost twice as much.
	cte := fmt.Sprintf(`edges as (
  select lower(c.from_addr) as addr, c.from_name as name, c.received_at, 1 as recv, 0 as sent
  from contents c where coalesce(c.from_addr, '') <> '' and lower(c.from_addr) <> all(%[3]s)%[4]s and %[1]s and %[2]s
  union all
  select lower(a->>'addr'), a->>'name', c.received_at, 0, 1
  from contents c cross join lateral jsonb_array_elements(c.to_addrs || c.cc_addrs) a
  where lower(c.from_addr) = any(%[3]s) and coalesce(a->>'addr', '') <> '' and lower(a->>'addr') <> all(%[3]s)%[5]s and %[1]s and %[2]s
),
agg as (
  select a.* from (
    select e.addr, max(e.name) filter (where coalesce(e.name, '') <> '') as name,
      sum(e.recv)::int as recv, sum(e.sent)::int as sent, min(e.received_at) as first_at, max(e.received_at) as last_at,
      %[6]s as named
    from edges e group by e.addr
  ) a %[7]s
)`, where, visible, me, fromFilter, toFilter, named, match)
	return cte, c, nil
}

// pageCursor is what a cursor carries: the value the list is ordered by, and the key that breaks ties.
func pageCursor(sortName, value, key string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(sortName + "\x00" + value + "\x00" + key))
}

func readPageCursor(sortName, cur string) (value, key string, err error) {
	b, err := base64.RawURLEncoding.DecodeString(cur)
	parts := strings.Split(string(b), "\x00")
	if err != nil || len(parts) != 3 || parts[0] != sortName {
		return "", "", ErrCorrespondentCursor
	}
	return parts[1], parts[2], nil
}

// listOrder says how a list is ordered: the SQL value, its type for the cursor, and the direction. The key breaks ties, ascending.
type listOrder struct {
	value string
	kind  string // "int", "time" or "text"
	desc  bool
}

// keysetAfter is the condition that a row comes after the one the cursor names: the list is ordered by the value (in the order's
// direction) and then by the key, always ascending.
func keysetAfter(o listOrder, key, value, keyValue string) string {
	cmp := ">"
	if o.desc {
		cmp = "<"
	}
	return fmt.Sprintf("where (%[1]s %[2]s %[3]s or (%[1]s = %[3]s and %[4]s > %[5]s))", o.value, cmp, value, key, keyValue)
}

func (o listOrder) cursorArg(c *compiler, raw string) (any, error) {
	switch o.kind {
	case "time":
		us, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, ErrCorrespondentCursor
		}
		return time.UnixMicro(us).UTC(), nil
	case "int":
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, ErrCorrespondentCursor
		}
		return n, nil
	}
	return raw, nil
}

func (o listOrder) cursorValue(v any) string {
	switch x := v.(type) {
	case time.Time:
		return strconv.FormatInt(x.UnixMicro(), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	case string:
		return x
	}
	return ""
}

// Correspondents lists the people the person wrote to or heard from, the most mail first by default.
func (s *Service) Correspondents(ctx context.Context, userID int64, p CorrespondentParams) (CorrespondentPage, error) {
	var out CorrespondentPage
	orders := map[string]listOrder{
		"volume": {"(a.recv + a.sent)", "int", true},
		"recent": {"a.last_at", "time", true},
		"name":   {"lower(coalesce(a.name, a.addr))", "text", false},
	}
	if p.Sort == "" {
		p.Sort = "volume"
	}
	ord, ok := orders[p.Sort]
	if !ok {
		return out, ErrCorrespondentSort
	}
	if p.Limit <= 0 || p.Limit > 200 {
		p.Limit = 50
	}
	root, err := s.parseOptional(p.Query)
	if err != nil {
		return out, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return out, err
	}
	cte, c, err := s.edgesCTE(ctx, userID, root, p.Org, strings.TrimSpace(p.Search), p.VIP)
	if err != nil {
		return out, err
	}
	dir := "asc"
	if ord.desc {
		dir = "desc"
	}
	keyset := ""
	if p.Cursor != "" {
		raw, key, err := readPageCursor(p.Sort, p.Cursor)
		if err != nil {
			return out, err
		}
		v, err := ord.cursorArg(c, raw)
		if err != nil {
			return out, err
		}
		keyset = keysetAfter(ord, "a.addr", c.arg(v), c.arg(key))
	}
	sql := fmt.Sprintf(`with %s,
total as (select count(*) as n from agg a)
select a.addr, coalesce(a.name, ''), a.recv, a.sent, a.first_at, a.last_at, exists (select 1 from vips v where v.address = a.addr), %[2]s as ordval, t.n
from agg a cross join total t %[3]s
order by %[2]s %[4]s, a.addr limit %[5]s`, cte, ord.value, keyset, dir, c.arg(int64(p.Limit+1)))
	rows, err := pool.Query(ctx, sql, c.args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Items = []Correspondent{}
	var ordvals []any
	for rows.Next() {
		var x Correspondent
		var ov any
		if err := rows.Scan(&x.Address, &x.Name, &x.Received, &x.Sent, &x.FirstAt, &x.LastAt, &x.VIP, &ov, &out.Total); err != nil {
			return out, err
		}
		x.Domain = domainOf(x.Address)
		out.Items = append(out.Items, x)
		ordvals = append(ordvals, ov)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > p.Limit {
		out.Items = out.Items[:p.Limit]
		last := out.Items[p.Limit-1]
		out.Next = pageCursor(p.Sort, ord.cursorValue(ordvals[p.Limit-1]), last.Address)
	}
	return out, nil
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return addr[i+1:]
	}
	return ""
}

// Organisations groups the people by the domain of their address, the most mail first by default. The same filters and the same
// rules about what counts as for Correspondents; Org is not used.
func (s *Service) Organisations(ctx context.Context, userID int64, p CorrespondentParams) (OrganisationPage, error) {
	var out OrganisationPage
	orders := map[string]listOrder{
		"volume": {"(o.recv + o.sent)", "int", true},
		"recent": {"o.last_at", "time", true},
		"name":   {"o.domain", "text", false},
	}
	if p.Sort == "" {
		p.Sort = "volume"
	}
	ord, ok := orders[p.Sort]
	if !ok {
		return out, ErrCorrespondentSort
	}
	if p.Limit <= 0 || p.Limit > 200 {
		p.Limit = 50
	}
	root, err := s.parseOptional(p.Query)
	if err != nil {
		return out, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return out, err
	}
	cte, c, err := s.edgesCTE(ctx, userID, root, "", strings.TrimSpace(p.Search), p.VIP)
	if err != nil {
		return out, err
	}
	dir := "asc"
	if ord.desc {
		dir = "desc"
	}
	keyset := ""
	if p.Cursor != "" {
		raw, key, err := readPageCursor(p.Sort, p.Cursor)
		if err != nil {
			return out, err
		}
		v, err := ord.cursorArg(c, raw)
		if err != nil {
			return out, err
		}
		keyset = keysetAfter(ord, "o.domain", c.arg(v), c.arg(key))
	}
	sql := fmt.Sprintf(`with %s,
o as (
  select split_part(a.addr, '@', 2) as domain, count(*)::int as people, sum(a.recv)::int as recv, sum(a.sent)::int as sent,
    (count(*) filter (where exists (select 1 from vips v where v.address = a.addr)))::int as vips, min(a.first_at) as first_at, max(a.last_at) as last_at
  from agg a group by 1
),
total as (select count(*) as n from o)
select o.domain, o.people, o.recv, o.sent, o.vips, o.first_at, o.last_at, %[2]s as ordval, t.n
from o cross join total t %[3]s
order by %[2]s %[4]s, o.domain limit %[5]s`, cte, ord.value, keyset, dir, c.arg(int64(p.Limit+1)))
	rows, err := pool.Query(ctx, sql, c.args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Items = []Organisation{}
	var ordvals []any
	for rows.Next() {
		var x Organisation
		var ov any
		if err := rows.Scan(&x.Domain, &x.People, &x.Received, &x.Sent, &x.VIPs, &x.FirstAt, &x.LastAt, &ov, &out.Total); err != nil {
			return out, err
		}
		out.Items = append(out.Items, x)
		ordvals = append(ordvals, ov)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > p.Limit {
		out.Items = out.Items[:p.Limit]
		out.Next = pageCursor(p.Sort, ord.cursorValue(ordvals[p.Limit-1]), out.Items[p.Limit-1].Domain)
	}
	return out, nil
}
