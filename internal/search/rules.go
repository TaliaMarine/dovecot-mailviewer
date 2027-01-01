package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Rules (docs/spec/06 §3): when a message matches a query, add a tag to it or put it in a case. A rule is applied to mail that
// arrives after it was made, by a job that runs once the text of new messages has been read. What a rule would do to mail that is
// already here is staged as an ordinary bulk batch first (PreviewAutoRule), with a preview and exact undo. There are no mailbox
// actions: nothing here writes to IMAP (G-03).

// Errors.
var (
	// ErrRuleName means a rule needs a name of 1 to 80 characters, without control characters.
	ErrRuleName = errors.New("search: a rule needs a name of 1 to 80 characters")
	// ErrRuleExists means another rule has that name.
	ErrRuleExists = errors.New("search: a rule with that name exists already")
	// ErrRuleNotFound means there is no such rule.
	ErrRuleNotFound = errors.New("search: there is no such rule")
	// ErrRuleActions means a rule needs one to eight actions, each a tag or a case that exists.
	ErrRuleActions = errors.New("search: a rule needs one to eight actions")
)

// MaxRules is how many rules a person may have, and MaxRuleActions how many actions each.
const (
	MaxRules       = 200
	MaxRuleActions = 8
)

// ErrTooManyRules means the person has MaxRules rules already.
var ErrTooManyRules = errors.New("search: there are too many rules")

// RuleAction is what a rule does: add a tag, or put the message in a case.
type RuleAction struct {
	Kind string // "tag" or "case"
	Name string // the name of the tag or case
}

// AutoRule is a rule with what it does.
type AutoRule struct {
	ID           int64
	Name         string
	Query        string
	Enabled      bool
	Actions      []RuleAction
	MatchedTotal int64
	LastRunAt    *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func cleanRuleName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return "", ErrRuleName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrRuleName
		}
	}
	return name, nil
}

// checkRuleQuery makes sure a query can be planned, so that a rule that can never run is refused when it is made.
func (s *Service) checkRuleQuery(ctx context.Context, userID int64, q string) error {
	_, _, err := s.selectionSQL(ctx, userID, Selection{Query: q})
	return err
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// actionIDs looks the named tags and cases up.
func (s *Service) actionIDs(ctx context.Context, q queryer, acts []RuleAction) (tagIDs, caseIDs []int64, err error) {
	if len(acts) == 0 || len(acts) > MaxRuleActions {
		return nil, nil, ErrRuleActions
	}
	for _, a := range acts {
		switch a.Kind {
		case "tag":
			id, err := s.tagID(ctx, q, a.Name)
			if err != nil {
				return nil, nil, err
			}
			tagIDs = append(tagIDs, id)
		case "case":
			id, err := s.caseID(ctx, q, a.Name)
			if err != nil {
				return nil, nil, err
			}
			caseIDs = append(caseIDs, id)
		default:
			return nil, nil, ErrRuleActions
		}
	}
	return tagIDs, caseIDs, nil
}

func setActions(ctx context.Context, tx pgx.Tx, ruleID int64, tagIDs, caseIDs []int64) error {
	if _, err := tx.Exec(ctx, `delete from rule_actions where rule_id = $1`, ruleID); err != nil {
		return err
	}
	for _, t := range tagIDs {
		if _, err := tx.Exec(ctx, `insert into rule_actions (rule_id, tag_id) values ($1, $2)`, ruleID, t); err != nil {
			return err
		}
	}
	for _, c := range caseIDs {
		if _, err := tx.Exec(ctx, `insert into rule_actions (rule_id, case_id) values ($1, $2)`, ruleID, c); err != nil {
			return err
		}
	}
	return nil
}

// CreateAutoRule makes a rule. It starts at the newest message: it applies to new mail only, and the existing mail is a choice made
// with PreviewAutoRule.
func (s *Service) CreateAutoRule(ctx context.Context, userID int64, name, q string, acts []RuleAction) (AutoRule, error) {
	name, err := cleanRuleName(name)
	if err != nil {
		return AutoRule{}, err
	}
	q = strings.TrimSpace(q)
	if err := s.checkRuleQuery(ctx, userID, q); err != nil {
		return AutoRule{}, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return AutoRule{}, err
	}
	tagIDs, caseIDs, err := s.actionIDs(ctx, pool, acts)
	if err != nil {
		return AutoRule{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return AutoRule{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from rules`).Scan(&n); err != nil {
		return AutoRule{}, err
	}
	if n >= MaxRules {
		return AutoRule{}, ErrTooManyRules
	}
	var id int64
	err = tx.QueryRow(ctx, `insert into rules (name, query, applied_through) values ($1, $2, coalesce((select max(id) from contents), 0)) returning id`, name, q).Scan(&id)
	if isUnique(err) {
		return AutoRule{}, ErrRuleExists
	}
	if err != nil {
		return AutoRule{}, err
	}
	if err := setActions(ctx, tx, id, tagIDs, caseIDs); err != nil {
		return AutoRule{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AutoRule{}, err
	}
	return s.getRule(ctx, pool, id)
}

// AutoRulePatch is what UpdateAutoRule changes. Nil leaves a field as it is.
type AutoRulePatch struct {
	Name    *string
	Query   *string
	Enabled *bool
	Actions *[]RuleAction
}

// UpdateAutoRule changes a rule. Turning a rule on again starts it at the newest message, so that mail that came while it was off is
// not tagged behind the person's back.
func (s *Service) UpdateAutoRule(ctx context.Context, userID, id int64, p AutoRulePatch) (AutoRule, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return AutoRule{}, err
	}
	var name, q *string
	if p.Name != nil {
		n, err := cleanRuleName(*p.Name)
		if err != nil {
			return AutoRule{}, err
		}
		name = &n
	}
	if p.Query != nil {
		t := strings.TrimSpace(*p.Query)
		if err := s.checkRuleQuery(ctx, userID, t); err != nil {
			return AutoRule{}, err
		}
		q = &t
	}
	var tagIDs, caseIDs []int64
	if p.Actions != nil {
		if tagIDs, caseIDs, err = s.actionIDs(ctx, pool, *p.Actions); err != nil {
			return AutoRule{}, err
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return AutoRule{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	var was bool
	if err := tx.QueryRow(ctx, `select enabled from rules where id = $1 for update`, id).Scan(&was); errors.Is(err, pgx.ErrNoRows) {
		return AutoRule{}, ErrRuleNotFound
	} else if err != nil {
		return AutoRule{}, err
	}
	_, err = tx.Exec(ctx, `update rules set name = coalesce($2, name), query = coalesce($3, query), enabled = coalesce($4, enabled), updated_at = now(),
  applied_through = case when $4::boolean is true and not $5 then coalesce((select max(id) from contents), 0) else applied_through end where id = $1`, id, name, q, p.Enabled, was)
	if isUnique(err) {
		return AutoRule{}, ErrRuleExists
	}
	if err != nil {
		return AutoRule{}, err
	}
	if p.Actions != nil {
		if err := setActions(ctx, tx, id, tagIDs, caseIDs); err != nil {
			return AutoRule{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return AutoRule{}, err
	}
	return s.getRule(ctx, pool, id)
}

// DeleteAutoRule removes a rule. What it has tagged stays tagged.
func (s *Service) DeleteAutoRule(ctx context.Context, userID, id int64) error {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, `delete from rules where id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRuleNotFound
	}
	return nil
}

const ruleCols = `r.id, r.name, r.query, r.enabled, r.matched_total, r.last_run_at, r.created_at, r.updated_at`

func (s *Service) loadRuleActions(ctx context.Context, pool *pgxpool.Pool, rules []AutoRule) error {
	if len(rules) == 0 {
		return nil
	}
	ids := make([]int64, len(rules))
	at := map[int64]int{}
	for i, r := range rules {
		ids[i] = r.ID
		at[r.ID] = i
	}
	rows, err := pool.Query(ctx, `select a.rule_id, case when a.tag_id is not null then 'tag' else 'case' end, coalesce(t.name, k.name)
from rule_actions a left join tags t on t.id = a.tag_id left join cases k on k.id = a.case_id where a.rule_id = any($1::bigint[]) order by a.id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rid int64
		var a RuleAction
		if err := rows.Scan(&rid, &a.Kind, &a.Name); err != nil {
			return err
		}
		rules[at[rid]].Actions = append(rules[at[rid]].Actions, a)
	}
	return rows.Err()
}

func scanRule(row pgx.Row) (AutoRule, error) {
	var r AutoRule
	err := row.Scan(&r.ID, &r.Name, &r.Query, &r.Enabled, &r.MatchedTotal, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

func (s *Service) getRule(ctx context.Context, pool *pgxpool.Pool, id int64) (AutoRule, error) {
	r, err := scanRule(pool.QueryRow(ctx, `select `+ruleCols+` from rules r where r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return AutoRule{}, ErrRuleNotFound
	}
	if err != nil {
		return AutoRule{}, err
	}
	rs := []AutoRule{r}
	if err := s.loadRuleActions(ctx, pool, rs); err != nil {
		return AutoRule{}, err
	}
	return rs[0], nil
}

// GetAutoRule returns one rule.
func (s *Service) GetAutoRule(ctx context.Context, userID, id int64) (AutoRule, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return AutoRule{}, err
	}
	return s.getRule(ctx, pool, id)
}

// ListAutoRules returns the person's rules, by name.
func (s *Service) ListAutoRules(ctx context.Context, userID int64) ([]AutoRule, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `select `+ruleCols+` from rules r order by lower(r.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutoRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.loadRuleActions(ctx, pool, out)
}

// PreviewAutoRule stages what the rule would do to the mail that is already here: one bulk batch for each of its actions, with the
// usual preview. Apply them with ApplyBulk (and undo them with UndoBulk). The rule itself is not changed.
func (s *Service) PreviewAutoRule(ctx context.Context, userID, id int64) ([]Batch, error) {
	r, err := s.GetAutoRule(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	out := make([]Batch, 0, len(r.Actions))
	for _, a := range r.Actions {
		act := BulkAction{Source: "rule"}
		if a.Kind == "tag" {
			act.Kind, act.Tag = TagAdd, a.Name
		} else {
			act.Kind, act.Case = CaseAdd, a.Name
		}
		b, err := s.StageBulk(ctx, userID, Selection{Query: r.Query}, act)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// RunAutoRules applies the person's enabled rules to the mail that has come since each last looked. A message is looked at once its
// text has been read, so that a rule about what a message says sees it; mail whose text is still to be read holds the rule
// back at that message and no further. It returns how many messages the rules acted on. It is safe to run at any time, and
// twice at once: each rule is locked while it runs.
func (s *Service) RunAutoRules(ctx context.Context, userID int64) (int, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return 0, err
	}
	rows, err := pool.Query(ctx, `select id from rules where enabled order by id`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	total := 0
	for _, id := range ids {
		n, err := s.runRule(ctx, pool, userID, id)
		if err != nil {
			return total, fmt.Errorf("rule %d: %w", id, err)
		}
		total += n
	}
	return total, nil
}

func (s *Service) runRule(ctx context.Context, pool *pgxpool.Pool, userID, id int64) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	var q string
	var lo int64
	err = tx.QueryRow(ctx, `select query, applied_through from rules where id = $1 and enabled for update skip locked`, id).Scan(&q, &lo)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil // turned off, deleted or being run
	}
	if err != nil {
		return 0, err
	}
	var hi int64
	if err := tx.QueryRow(ctx, `select coalesce((select min(id) - 1 from contents where state = 'metadata'), (select coalesce(max(id), 0) from contents))`).Scan(&hi); err != nil {
		return 0, err
	}
	if hi <= lo {
		return 0, nil
	}
	selSQL, args, err := s.selectionSQL(ctx, userID, Selection{Query: q})
	if err != nil {
		// A query that cannot be planned any more (a tag it names was deleted, say) must not stop the other rules.
		var qe *query.Error
		if errors.As(err, &qe) {
			return 0, nil
		}
		return 0, err
	}
	args = append(args, lo, hi)
	ranged := fmt.Sprintf("%s and c.id > $%d and c.id <= $%d", selSQL, len(args)-1, len(args))
	var matched int
	if err := tx.QueryRow(ctx, "select count(*) from ("+ranged+") s", args...).Scan(&matched); err != nil {
		return 0, err
	}
	if matched > 0 {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`insert into content_tags (content_id, tag_id, stable_key, source)
select c.id, a.tag_id, c.stable_key, 'rule' from contents c join (%s) s on s.id = c.id cross join rule_actions a
where a.rule_id = $%d and a.tag_id is not null on conflict do nothing`, ranged, len(args)+1), append(args, id)...); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`insert into case_items (case_id, content_id, stable_key, source)
select a.case_id, c.id, c.stable_key, 'rule' from contents c join (%s) s on s.id = c.id cross join rule_actions a
where a.rule_id = $%d and a.case_id is not null on conflict do nothing`, ranged, len(args)+1), append(args, id)...); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(ctx, `update rules set applied_through = $2, matched_total = matched_total + $3, last_run_at = now() where id = $1`, id, hi, matched); err != nil {
		return 0, err
	}
	return matched, tx.Commit(ctx)
}
