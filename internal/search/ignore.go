package search

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

// Ignore (docs/spec/06 §8): hiding mail everywhere, reversibly. What is hidden is decided by the planner (plan.go), so
// every search, count, facet and timeline agrees with the Ignored view. This file is the person's side: rules, manual
// ignores, exceptions, and the record of each change.

// ErrNotInIndex means the message is not one the index holds, so it cannot be ignored or restored.
var ErrNotInIndex = errors.New("search: that message is not in the index")

// RuleInfo is an ignore rule as the person sees it.
type RuleInfo struct {
	ID        int64
	Name      string
	Query     string
	Active    bool
	CreatedAt time.Time
	Matches   int // live messages the rule's query matches, hidden or not
}

// RulePreview is what a rule would hide, shown before it is made to apply (IGN-3).
type RulePreview struct {
	Count     int              // messages that would become hidden
	Sample    []PreviewMessage // up to 20 of them, newest first
	Mailboxes []string         // the folders they are in
}

// PreviewMessage is one message of a preview.
type PreviewMessage struct {
	Subject    string
	FromName   string
	FromAddr   string
	ReceivedAt time.Time
}

// RuleDeleted says how much a deleted rule was hiding, before and after (IGN-5).
type RuleDeleted struct {
	HiddenBefore int
	HiddenAfter  int
}

// activeRules reads the rules that hide mail now.
func (s *Service) activeRules(ctx context.Context, userID int64) ([]Rule, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListIgnoreRules(ctx)
	if err != nil {
		return nil, err
	}
	var out []Rule
	for _, r := range rows {
		if !r.Active {
			continue
		}
		parsed, err := query.Parse(r.QueryText)
		if err != nil {
			return nil, err
		}
		out = append(out, Rule{ID: r.ID, Name: r.Name, Root: parsed.Root})
	}
	return out, nil
}

// ListRules returns the rules, oldest first, each with what it hides now.
func (s *Service) ListRules(ctx context.Context, userID int64) ([]RuleInfo, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListIgnoreRules(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RuleInfo, 0, len(rows))
	for _, r := range rows {
		info := RuleInfo{ID: r.ID, Name: r.Name, Query: r.QueryText, Active: r.Active, CreatedAt: r.CreatedAt}
		matches, err := s.matches(ctx, userID, r.QueryText)
		if err != nil {
			return nil, err
		}
		info.Matches = matches
		out = append(out, info)
	}
	return out, nil
}

// matches counts the live messages a rule's query matches, whether they are hidden now or not. Visibility is left out
// on purpose: the rule is what hides them, so counting only what is shown would count a rule's own effect.
func (s *Service) matches(ctx context.Context, userID int64, text string) (int, error) {
	parsed, err := query.Parse(text)
	if err != nil {
		return 0, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return 0, err
	}
	c := &compiler{now: s.clock(), view: viewShown}
	where, err := c.node(parsed.Root)
	if err != nil {
		return 0, err
	}
	var n int
	err = pool.QueryRow(ctx, "select count(*) from contents c where ("+where+") and "+visible, c.args...).Scan(&n)
	return n, err
}

// checkRule parses and validates a rule written by the person.
func (s *Service) checkRule(text string) (query.Query, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return query.Query{}, ErrEmptyQuery
	}
	if len(text) > MaxQueryBytes {
		return query.Query{}, errTooLong
	}
	parsed, err := query.Parse(text)
	if err != nil {
		return query.Query{}, err
	}
	if err := ValidateRule(parsed.Root, s.clock()); err != nil {
		return query.Query{}, err
	}
	return parsed, nil
}

// PreviewRule says what a rule would hide: how many shown messages it matches, a sample, and the folders they are in.
// Nothing is changed.
func (s *Service) PreviewRule(ctx context.Context, userID int64, text string) (RulePreview, error) {
	var out RulePreview
	parsed, err := s.checkRule(text)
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
	where, c, err := whereOf(parsed.Root, s.clock(), sc, viewShown)
	if err != nil {
		return out, err
	}
	if err := pool.QueryRow(ctx, "select count(*) from contents c where "+where+" and "+visible, c.args...).Scan(&out.Count); err != nil {
		return out, err
	}
	rows, err := pool.Query(ctx, "select c.subject, c.from_name, c.from_addr, c.received_at from contents c where "+where+" and "+visible+
		" order by c.received_at desc, c.id desc limit 20", c.args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var m PreviewMessage
		var name, addr *string
		if err := rows.Scan(&m.Subject, &name, &addr, &m.ReceivedAt); err != nil {
			rows.Close()
			return out, err
		}
		if name != nil {
			m.FromName = *name
		}
		if addr != nil {
			m.FromAddr = *addr
		}
		out.Sample = append(out.Sample, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Sample = nonNilSample(out.Sample)
	mrows, err := pool.Query(ctx, `select distinct m.name from contents c
join message_locations l on l.content_id = c.id and l.expunged_at is null
join mailboxes m on m.id = l.mailbox_id and not m.excluded
where `+where+` and `+visible+` order by m.name limit 50`, c.args...)
	if err != nil {
		return out, err
	}
	defer mrows.Close()
	out.Mailboxes = []string{}
	for mrows.Next() {
		var name string
		if err := mrows.Scan(&name); err != nil {
			return out, err
		}
		out.Mailboxes = append(out.Mailboxes, name)
	}
	return out, mrows.Err()
}

func nonNilSample(s []PreviewMessage) []PreviewMessage {
	if s == nil {
		return []PreviewMessage{}
	}
	return s
}

// CreateRule makes a rule apply: from now on it hides what it matches, the history included. Call it only after the
// person has seen the preview (IGN-3).
func (s *Service) CreateRule(ctx context.Context, userID int64, name, text string) (RuleInfo, error) {
	if _, err := s.checkRule(text); err != nil {
		return RuleInfo{}, err
	}
	text = strings.TrimSpace(text)
	name = strings.TrimSpace(name)
	if name == "" {
		name = text
	}
	if len([]rune(name)) > 200 {
		name = string([]rune(name)[:200])
	}
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return RuleInfo{}, err
	}
	row, err := q.InsertIgnoreRule(ctx, udb.InsertIgnoreRuleParams{Name: name, QueryText: text})
	if err != nil {
		return RuleInfo{}, err
	}
	matches, err := s.matches(ctx, userID, text)
	if err != nil {
		return RuleInfo{}, err
	}
	if err := s.record(ctx, userID, "rule_create", map[string]any{"rule": row.ID, "query": text, "matches": matches}); err != nil {
		return RuleInfo{}, err
	}
	return RuleInfo{ID: row.ID, Name: row.Name, Query: row.QueryText, Active: row.Active, CreatedAt: row.CreatedAt, Matches: matches}, nil
}

// DeleteRule takes a rule away. What it hid comes back, except the messages ignored by hand and the exceptions, which
// the planner keeps hidden or shown on their own (IGN-5). The counts before and after are returned.
func (s *Service) DeleteRule(ctx context.Context, userID, id int64) (RuleDeleted, error) {
	var out RuleDeleted
	before, err := s.Facets(ctx, userID, "in:ignored")
	if err != nil {
		return out, err
	}
	out.HiddenBefore = before.Total
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return out, err
	}
	n, err := q.DeleteIgnoreRule(ctx, id)
	if err != nil {
		return out, err
	}
	if n == 0 {
		return out, pgx.ErrNoRows
	}
	after, err := s.Facets(ctx, userID, "in:ignored")
	if err != nil {
		return out, err
	}
	out.HiddenAfter = after.Total
	if err := s.record(ctx, userID, "rule_delete", map[string]any{"rule": id, "hidden_before": out.HiddenBefore, "hidden_after": out.HiddenAfter}); err != nil {
		return out, err
	}
	return out, nil
}

// contentOf finds the message a copy of a folder is.
func (s *Service) contentOf(ctx context.Context, userID int64, mailbox string, validity, uid uint32) (int64, *udb.Queries, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return 0, nil, err
	}
	id, err := q.ContentOfMessage(ctx, udb.ContentOfMessageParams{Name: mailbox, Uidvalidity: int64(validity), Uid: int64(uid)})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrNotInIndex
	}
	return id, q, err
}

// IgnoreMessage hides one message by hand. It stays hidden whatever the rules do, until it is restored.
func (s *Service) IgnoreMessage(ctx context.Context, userID int64, mailbox string, validity, uid uint32) error {
	id, q, err := s.contentOf(ctx, userID, mailbox, validity, uid)
	if err != nil {
		return err
	}
	if err := q.DeleteSuppression(ctx, udb.DeleteSuppressionParams{ContentID: id, Kind: "rehabilitated"}); err != nil {
		return err
	}
	if err := q.UpsertSuppression(ctx, udb.UpsertSuppressionParams{ContentID: id, Kind: "ignored"}); err != nil {
		return err
	}
	return s.record(ctx, userID, "ignore", map[string]any{"content": id})
}

// RestoreMessage shows a message again. It takes the manual ignore away, and when a rule would still hide it, the
// restore is an exception: the rule keeps matching it, and the exception is what keeps it shown. It reports whether
// that exception was needed.
func (s *Service) RestoreMessage(ctx context.Context, userID int64, mailbox string, validity, uid uint32) (exception bool, err error) {
	id, q, err := s.contentOf(ctx, userID, mailbox, validity, uid)
	if err != nil {
		return false, err
	}
	if err := q.DeleteSuppression(ctx, udb.DeleteSuppressionParams{ContentID: id, Kind: "ignored"}); err != nil {
		return false, err
	}
	exception, err = s.matchesRule(ctx, userID, id)
	if err != nil {
		return false, err
	}
	if exception {
		if err := q.UpsertSuppression(ctx, udb.UpsertSuppressionParams{ContentID: id, Kind: "rehabilitated"}); err != nil {
			return false, err
		}
	}
	if err := s.record(ctx, userID, "restore", map[string]any{"content": id, "exception": exception}); err != nil {
		return false, err
	}
	return exception, nil
}

// matchesRule reports whether a message matches one of the active rules.
func (s *Service) matchesRule(ctx context.Context, userID, contentID int64) (bool, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return false, err
	}
	rules, err := s.activeRules(ctx, userID)
	if err != nil {
		return false, err
	}
	// The message is $1; the rules' parameters follow it.
	c := &compiler{now: s.clock(), view: viewShown, args: []any{contentID}}
	cond, err := c.anyRule(rules)
	if err != nil || cond == "" {
		return false, err
	}
	var ok bool
	err = pool.QueryRow(ctx, "select exists (select 1 from contents c where c.id = $1 and ("+cond+"))", c.args...).Scan(&ok)
	return ok, err
}

// record writes one change to the person's own activity log.
func (s *Service) record(ctx context.Context, userID int64, kind string, detail map[string]any) error {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return err
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	return q.InsertActivity(ctx, udb.InsertActivityParams{Kind: kind, Detail: b})
}
