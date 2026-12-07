package search

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Facets and the timeline counts (05 §5, 12 §2). They are disjunctive: a facet counts the results of the query with
// its own filter taken out, so that picking "Archive" does not make every other folder vanish from the list. A filter
// counts for this only when it is a top-level term of the query. A filter inside an OR is kept, as written.

// MailboxCount is how many matching messages a folder holds.
type MailboxCount struct {
	Name       string
	SpecialUse string
	Count      int
}

// Facets is what the facet rail shows for a query.
type Facets struct {
	Total             int            // messages that match the whole query
	Mailboxes         []MailboxCount // folders, counting without the query's in: terms
	WithAttachments   int            // counting without the query's has: terms
	WithoutAttachment int
}

// Bucket is how many matching messages arrived in one month (yyyy-mm, UTC).
type Bucket struct {
	Month string
	Count int
}

// dateTerms are the fields the timeline filters by: removed when the timeline counts.
var dateTerms = isTerm("after", "before", "date", "newer", "older")

// isTerm matches a top-level term of the given fields, with or without a minus.
func isTerm(names ...string) func(query.Node) bool {
	return func(n query.Node) bool {
		if not, ok := n.(*query.Not); ok {
			n = not.Child
		}
		f, ok := n.(*query.Field)
		return ok && slices.Contains(names, f.Name)
	}
}

// without returns the query with its top-level terms that drop accepts taken out. Nothing left is a nil root.
func without(root query.Node, drop func(query.Node) bool) query.Node {
	if root == nil || drop(root) {
		return nil
	}
	and, ok := root.(*query.And)
	if !ok {
		return root
	}
	var keep []query.Node
	for _, c := range and.Children {
		if !drop(c) {
			keep = append(keep, c)
		}
	}
	switch len(keep) {
	case 0:
		return nil
	case 1:
		return keep[0]
	}
	return &query.And{Children: keep, At: and.At}
}

// visible is the condition that a message has a copy on the server in a folder the user has not left out.
const visible = `exists (select 1 from message_locations lv join mailboxes mv on mv.id = lv.mailbox_id ` +
	`where lv.content_id = c.id and lv.expunged_at is null and not mv.excluded)`

// Facets counts the messages a query matches, for the facet rail. An empty query is everything.
func (s *Service) Facets(ctx context.Context, userID int64, text string) (Facets, error) {
	var out Facets
	root, err := s.parseOptional(text)
	if err != nil {
		return out, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return out, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return out, err
	}
	v := viewOf(root)
	now := s.clock()

	// Total.
	where, c, err := whereOf(root, now, sc, v)
	if err != nil {
		return out, err
	}
	if err := pool.QueryRow(ctx, "select count(*) from contents c where "+where+" and "+visible, c.args...).Scan(&out.Total); err != nil {
		return out, err
	}

	// Folders, without the query's own in: terms.
	where, c, err = whereOf(without(root, isTerm("in")), now, sc, v)
	if err != nil {
		return out, err
	}
	rows, err := pool.Query(ctx, `select m.name, coalesce(m.special_use, ''), count(distinct c.id)
from contents c
join message_locations l on l.content_id = c.id and l.expunged_at is null
join mailboxes m on m.id = l.mailbox_id and not m.excluded
where `+where+`
group by m.name, m.special_use order by m.name`, c.args...)
	if err != nil {
		return out, err
	}
	out.Mailboxes = []MailboxCount{}
	for rows.Next() {
		var m MailboxCount
		if err := rows.Scan(&m.Name, &m.SpecialUse, &m.Count); err != nil {
			rows.Close()
			return out, err
		}
		out.Mailboxes = append(out.Mailboxes, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	// Attachments, without the query's own has: terms.
	where, c, err = whereOf(without(root, isTerm("has")), now, sc, v)
	if err != nil {
		return out, err
	}
	if err := pool.QueryRow(ctx, `select count(*) filter (where c.has_attachments), count(*) filter (where not c.has_attachments)
from contents c where `+where+` and `+visible, c.args...).Scan(&out.WithAttachments, &out.WithoutAttachment); err != nil {
		return out, err
	}
	return out, nil
}

// Histogram counts the messages a query matches by the month they arrived, oldest first. The query's own date terms
// are left out, so that the timeline still shows the whole span the other terms reach.
func (s *Service) Histogram(ctx context.Context, userID int64, text string) ([]Bucket, error) {
	root, err := s.parseOptional(text)
	if err != nil {
		return nil, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, err
	}
	where, c, err := whereOf(without(root, dateTerms), s.clock(), sc, viewOf(root))
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `select to_char(date_trunc('month', c.received_at at time zone 'UTC'), 'YYYY-MM') as month, count(*)
from contents c where `+where+` and `+visible+` group by 1 order by 1`, c.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bucket{}
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Month, &b.Count); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// parseOptional reads a query that may be empty, which means everything.
func (s *Service) parseOptional(text string) (query.Node, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	if len(text) > MaxQueryBytes {
		return nil, errTooLong
	}
	q, err := query.Parse(text)
	if err != nil {
		return nil, err
	}
	return q.Root, nil
}

func (s *Service) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
