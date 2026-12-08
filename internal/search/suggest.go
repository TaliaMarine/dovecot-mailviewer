package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Autocomplete (docs/spec/05 §7, 12 §4): while a person types a term such as from:ali, the values that match what they
// typed, each with how many messages it holds. Counts are of the messages that are shown, so ignored mail is neither
// suggested nor counted.

// Suggestion is a value that could complete a term.
type Suggestion struct {
	Value string // what goes after the colon
	Label string // how to show it
	Count int
}

// SuggestFields are the fields whose values can be suggested.
var SuggestFields = []string{"from", "to", "cc", "in"}

// ErrSuggestField means the field has no values to suggest.
var ErrSuggestField = errors.New("search: no suggestions for that field")

// Suggest returns up to limit values of a field that start with prefix (or, for people, whose name does), the most
// frequent first.
func (s *Service) Suggest(ctx context.Context, userID int64, field, prefix string, limit int) ([]Suggestion, error) {
	field = strings.ToLower(field)
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	if len(prefix) > 100 {
		prefix = prefix[:100]
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, err
	}
	where, c, err := whereOf(nil, s.clock(), sc, viewShown)
	if err != nil {
		return nil, err
	}
	p := c.arg(escapeLike(prefix) + "%")
	lim := c.arg(int64(limit))

	var sql string
	switch field {
	case "from":
		sql = fmt.Sprintf(`select c.from_addr, coalesce(max(c.from_name), ''), count(*) from contents c
where c.from_addr is not null and (c.from_addr ilike %s or c.from_name ilike %s) and %s and %s
group by c.from_addr order by count(*) desc, c.from_addr limit %s`, p, p, where, visible, lim)
	case "to", "cc":
		col := "c.to_addrs"
		if field == "cc" {
			col = "c.cc_addrs"
		}
		sql = fmt.Sprintf(`select a->>'addr', coalesce(max(a->>'name'), ''), count(distinct c.id)
from contents c cross join lateral jsonb_array_elements(%s) as a
where (a->>'addr' ilike %s or a->>'name' ilike %s) and %s and %s
group by a->>'addr' order by count(distinct c.id) desc, a->>'addr' limit %s`, col, p, p, where, visible, lim)
	case "in":
		sql = fmt.Sprintf(`select m.name, '', count(distinct c.id) from contents c
join message_locations l on l.content_id = c.id and l.expunged_at is null
join mailboxes m on m.id = l.mailbox_id and not m.excluded
where m.name ilike %s and %s
group by m.name order by count(distinct c.id) desc, m.name limit %s`, p, where, lim)
	default:
		return nil, ErrSuggestField
	}
	rows, err := pool.Query(ctx, sql, c.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suggestion{}
	for rows.Next() {
		var s Suggestion
		var name string
		if err := rows.Scan(&s.Value, &name, &s.Count); err != nil {
			return nil, err
		}
		s.Label = s.Value
		if name != "" && name != s.Value {
			s.Label = name + " <" + s.Value + ">"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
