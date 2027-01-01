package search

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The person card (docs/spec/06 §5): what is known about one address, from the mail that is shown.

// NameCount is a name seen with an address and how often.
type NameCount struct {
	Name  string
	Count int
}

// MonthVolume is the mail of one month (yyyy-mm, UTC) in both directions.
type MonthVolume struct {
	Month    string
	Received int
	Sent     int
}

// CorrespondentCard is everything the person card shows.
type CorrespondentCard struct {
	Address  string
	Domain   string
	Names    []NameCount // the names seen with the address, the most used first
	Aliases  []string    // other addresses that wrote under one of those names: likely the same person, which this app does not merge
	Received int
	Sent     int
	FirstAt  time.Time
	LastAt   time.Time
	Threads  int
	Monthly  []MonthVolume // the last 60 months that have mail, oldest first
	// SharedFiles is how many different files (by SHA-256) travelled in the mail between the two of you, and SharedAttachments how many
	// times (an attachment in a message counts once).
	SharedFiles       int
	SharedAttachments int
	// MyReplySecs is the median time you take to answer a message from them, and TheirReplySecs the median time they take to answer
	// yours, in seconds, over the conversations you share. Replies after more than 90 days are not counted. Nil when there are none.
	MyReplySecs    *float64
	TheirReplySecs *float64
	VIP            bool
}

// Correspondent returns the card of one address. It fails with ErrNoCorrespondent when no shown mail is between you and that address
// (and the address is not a VIP).
func (s *Service) Correspondent(ctx context.Context, userID int64, address string) (CorrespondentCard, error) {
	var card CorrespondentCard
	addr, err := CleanAddress(address)
	if err != nil {
		return card, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return card, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return card, err
	}
	self, err := sc.self()
	if err != nil {
		return card, err
	}
	if self == nil {
		self = []string{}
	}
	if slices.Contains(self, addr) {
		return card, ErrNoCorrespondent
	}
	card.Address, card.Domain = addr, domainOf(addr)

	where, c, err := whereOf(nil, s.clock(), sc, viewShown)
	if err != nil {
		return card, err
	}
	a, me := c.arg(addr), c.arg(self)+"::text[]"
	// The messages between the two of you, found from the index of senders (theirs) and from your own mail (yours), each once.
	base := fmt.Sprintf(`with sel as (
  select c.id, c.thread_id, c.received_at, c.from_name, c.to_addrs, c.cc_addrs, true as theirs
  from contents c where lower(c.from_addr) = %[1]s and %[2]s and %[3]s
  union all
  select c.id, c.thread_id, c.received_at, c.from_name, c.to_addrs, c.cc_addrs, false
  from contents c where lower(c.from_addr) = any(%[4]s) and %[2]s and %[3]s
    and exists (select 1 from jsonb_array_elements(c.to_addrs || c.cc_addrs) x where lower(x->>'addr') = %[1]s)
)`, a, where, visible, me)

	// Everything the card counts, in one statement: the messages are found once.
	var names, monthly []byte
	if err := pool.QueryRow(ctx, base+fmt.Sprintf(`
select
  (select count(*) from sel where theirs)::int, (select count(*) from sel where not theirs)::int,
  coalesce((select min(received_at) from sel), 'epoch'), coalesce((select max(received_at) from sel), 'epoch'),
  (select count(distinct coalesce(thread_id, -id)) from sel)::int,
  (select coalesce(jsonb_agg(jsonb_build_object('name', n, 'count', k) order by k desc, n), '[]') from (
     select n, count(*) as k from (
       select s.from_name as n from sel s where s.theirs
       union all
       select x->>'name' from sel s cross join lateral jsonb_array_elements(s.to_addrs || s.cc_addrs) x where not s.theirs and lower(x->>'addr') = %[1]s
     ) z where coalesce(n, '') <> '' group by n order by 2 desc, 1 limit 10) y),
  (select coalesce(jsonb_agg(jsonb_build_object('month', month, 'received', received, 'sent', sent) order by month), '[]') from (
     select to_char(date_trunc('month', received_at at time zone 'UTC'), 'YYYY-MM') as month, count(*) filter (where theirs)::int as received,
       count(*) filter (where not theirs)::int as sent from sel group by 1 order by 1 desc limit 60) y),
  (select count(distinct at.sha256)::int from attachments at join sel s on s.id = at.content_id where at.sha256 is not null),
  (select count(*)::int from attachments at join sel s on s.id = at.content_id where at.sha256 is not null),
  exists (select 1 from vips where address = %[1]s)`, a), c.args...).
		Scan(&card.Received, &card.Sent, &card.FirstAt, &card.LastAt, &card.Threads, &names, &monthly, &card.SharedFiles, &card.SharedAttachments, &card.VIP); err != nil {
		return card, err
	}
	if card.Received+card.Sent == 0 && !card.VIP {
		return card, ErrNoCorrespondent
	}
	var nameRows []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	if err := json.Unmarshal(names, &nameRows); err != nil {
		return card, err
	}
	card.Names = make([]NameCount, 0, len(nameRows))
	for _, n := range nameRows {
		card.Names = append(card.Names, NameCount{Name: n.Name, Count: n.Count})
	}
	var monthRows []struct {
		Month    string `json:"month"`
		Received int    `json:"received"`
		Sent     int    `json:"sent"`
	}
	if err := json.Unmarshal(monthly, &monthRows); err != nil {
		return card, err
	}
	card.Monthly = make([]MonthVolume, 0, len(monthRows))
	for _, m := range monthRows {
		card.Monthly = append(card.Monthly, MonthVolume{Month: m.Month, Received: m.Received, Sent: m.Sent})
	}

	// Aliases: other addresses that wrote under one of the names this address uses.
	if len(card.Names) > 0 {
		names := make([]string, 0, len(card.Names))
		for _, n := range card.Names {
			if len(n.Name) >= 3 && !slices.Contains([]rune(n.Name), '@') {
				names = append(names, n.Name)
			}
		}
		if len(names) > 0 {
			w2, c2, err := whereOf(nil, s.clock(), sc, viewShown)
			if err != nil {
				return card, err
			}
			rows, err := pool.Query(ctx, fmt.Sprintf(`select lower(c.from_addr) from contents c
where lower(c.from_name) = any(%s::text[]) and lower(c.from_addr) <> %s and lower(c.from_addr) <> all(%s::text[]) and %s and %s
group by 1 order by count(*) desc, 1 limit 5`, c2.arg(lowerAll(names)), c2.arg(addr), c2.arg(self), w2, visible), c2.args...)
			if err != nil {
				return card, err
			}
			card.Aliases = []string{}
			for rows.Next() {
				var x string
				if err := rows.Scan(&x); err != nil {
					rows.Close()
					return card, err
				}
				card.Aliases = append(card.Aliases, x)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return card, err
			}
		}
	}
	if card.Aliases == nil {
		card.Aliases = []string{}
	}

	// Median reply times, over the conversations the two of you share.
	w3, c3, err := whereOf(nil, s.clock(), sc, viewShown)
	if err != nil {
		return card, err
	}
	a3, me3 := c3.arg(addr), c3.arg(self)+"::text[]"
	err = pool.QueryRow(ctx, fmt.Sprintf(`
with t as (
  select c.id, c.thread_id, c.received_at, (lower(c.from_addr) = %[1]s) as theirs, (lower(c.from_addr) = any(%[2]s)) as mine
  from contents c
  where c.thread_id in (select c1.thread_id from contents c1 where c1.thread_id is not null and (lower(c1.from_addr) = %[1]s))
    and %[3]s and %[4]s and (lower(c.from_addr) = %[1]s or lower(c.from_addr) = any(%[2]s))
),
mine as (
  select extract(epoch from (r.at - t1.received_at)) as secs from t t1
  cross join lateral (select min(t2.received_at) as at from t t2 where t2.thread_id = t1.thread_id and t2.mine and (t2.received_at, t2.id) > (t1.received_at, t1.id)) r
  where t1.theirs and r.at is not null
),
theirs as (
  select extract(epoch from (r.at - t1.received_at)) as secs from t t1
  cross join lateral (select min(t2.received_at) as at from t t2 where t2.thread_id = t1.thread_id and t2.theirs and (t2.received_at, t2.id) > (t1.received_at, t1.id)) r
  where t1.mine and r.at is not null
)
select (select percentile_cont(0.5) within group (order by secs) from mine where secs <= 7776000),
       (select percentile_cont(0.5) within group (order by secs) from theirs where secs <= 7776000)`, a3, me3, w3, visible), c3.args...).
		Scan(&card.MyReplySecs, &card.TheirReplySecs)
	if err != nil {
		return card, err
	}
	return card, nil
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	return out
}
