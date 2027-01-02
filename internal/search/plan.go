package search

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// The planner turns a query AST into one SQL statement over the user's own database (05 §2). Everything a value
// contributes is a parameter, never text in the statement, so no query can change the statement.
//
// Dates are read in UTC for now: the user's timezone (05 §1) is not stored in the index yet.

// Plan is a statement and its parameters.
type Plan struct {
	SQL  string
	Args []any
	// Words are the positive words and phrases of the query, in the form websearch_to_tsquery reads: what the hits are
	// highlighted with.
	Words []string
}

// notYet names the fields of the language that the data model has but nothing fills yet. They are refused with a
// position, rather than matching nothing and looking like a search that found nothing.
var notYet = map[string]string{
	"bcc": "bcc:", "cat": "cat:", "taxonomy": "taxonomy:", "entity": "entity:",
	"amount": "amount:", "currency": "currency:", "lang": "lang:",
	"near": "near:", "like": "like:", "dkim": "dkim:",
}

// specialUse are the folder kinds that in: accepts by name (05 §1).
var specialUse = map[string]bool{"sent": true, "archive": true, "trash": true, "junk": true, "drafts": true, "flagged": true, "all": true}

// Rule is an ignore rule as the planner reads it: the query it was written as, parsed.
type Rule struct {
	ID   int64
	Name string
	Root query.Node
}

// view says which messages a query looks at: the shown ones (every query, unless it asks otherwise), or only the hidden
// ones (the Ignored view, 06 §8). A query asks for the Ignored view with a positive is:ignored or in:ignored.
type view int

const (
	viewShown view = iota
	viewIgnored
)

// viewOf reads which view a query is for.
func viewOf(root query.Node) view {
	if mentionsIgnored(root, true) {
		return viewIgnored
	}
	return viewShown
}

// mentionsIgnored reports whether a query asks for the hidden messages: a positive is:ignored or in:ignored. With
// anyPolarity, a negated one counts too (a rule may not use the term at all).
func mentionsIgnored(root query.Node, positiveOnly bool) bool {
	found := false
	walk(root, false, func(n query.Node, negated bool) {
		if f, ok := n.(*query.Field); ok && (f.Name == "is" || f.Name == "in") && strings.EqualFold(f.Value, "ignored") {
			if !positiveOnly || !negated {
				found = true
			}
		}
	})
	return found
}

// preferredFolder is the folder a positive in: term names, when it names one (not a kind of folder, and not "any"). It
// is "" otherwise, which prefers nothing.
func preferredFolder(root query.Node) string {
	name := ""
	walk(root, false, func(n query.Node, negated bool) {
		f, ok := n.(*query.Field)
		if !ok || negated || f.Name != "in" || name != "" {
			return
		}
		if v := strings.ToLower(f.Value); v != "any" && v != "ignored" {
			name = f.Value
		}
	})
	return name
}

// walk visits every node of a query, telling the function whether it sits under a minus.
func walk(n query.Node, negated bool, fn func(query.Node, bool)) {
	if n == nil {
		return
	}
	fn(n, negated)
	switch n := n.(type) {
	case *query.Not:
		walk(n.Child, !negated, fn)
	case *query.Group:
		walk(n.Child, negated, fn)
	case *query.And:
		for _, c := range n.Children {
			walk(c, negated, fn)
		}
	case *query.Or:
		for _, c := range n.Children {
			walk(c, negated, fn)
		}
	}
}

// ValidateRule checks a rule the person has written: it must compile, and it must not refer to the hidden messages
// at all (a rule is what hides them, so it cannot depend on what is hidden).
func ValidateRule(root query.Node, now time.Time) error {
	if mentionsIgnored(root, false) {
		return &query.Error{Msg: "a rule cannot use is:ignored or in:ignored: a rule is what hides mail"}
	}
	// What a rule hides must not change because a lens was edited somewhere else.
	lensed := false
	walk(root, false, func(n query.Node, _ bool) {
		if f, ok := n.(*query.Field); ok && f.Name == "lens" {
			lensed = true
		}
	})
	if lensed {
		return &query.Error{Msg: "a rule cannot refer to a lens: write out what it should match"}
	}
	_, _, err := whereOf(root, now, scope{}, viewShown)
	return err
}

// compile plans a query: a statement that returns the matching messages, best match first, and at most limit of
// them. The limit is the last parameter. rules are the active ignore rules, which hide what they match.
//
// With a Group, the result has one row for each group of matching messages (a conversation, or a sender): the best
// match of the group, with the number of messages of the group that match.
func compile(q query.Query, now time.Time, limit int, sc scope, group Group, rankNorm int) (Plan, error) {
	where, c, err := whereOf(q.Root, now, sc, viewOf(q.Root))
	if err != nil {
		return Plan{}, err
	}
	// The copy shown is the one in the folder the query asks for, when it asks for one; else the inbox's, else the newest.
	prefer := c.arg(preferredFolder(q.Root))
	rank := "0::real"
	if len(c.words) > 0 {
		joined := "frk_fold(" + c.arg(strings.Join(c.words, " ")) + ")"
		rank = fmt.Sprintf("greatest(ts_rank_cd(c.tsv, websearch_to_tsquery('english', %[1]s), %[2]d), "+
			"ts_rank_cd(c.tsv_nl, websearch_to_tsquery('dutch', %[1]s), %[2]d), ts_rank_cd(c.tsv_fr, websearch_to_tsquery('french', %[1]s), %[2]d), "+
			"ts_rank_cd(c.tsv_exact, websearch_to_tsquery('simple', unaccent(%[1]s)), %[2]d))::real", joined, rankNorm)
	}
	if key := group.key(); key != "" {
		// The winner of each group is picked among the matching messages first, and only the winners are given a folder
		// to open from: the lookup of a copy costs most of the statement, and a group needs it once.
		sql := fmt.Sprintf(`select c.id, c.subject, c.from_name, c.from_addr, c.sent_at, c.received_at, c.snippet, c.has_attachments,
  loc.mailbox, loc.uid, loc.uidvalidity, loc.flags, g.rank,
  exists (select 1 from read_state rs where rs.content_id = c.id) as is_read, c.thread_id, g.group_n
from (
  select c.id, %[1]s as rank,
    row_number() over (partition by %[2]s order by %[1]s desc, c.received_at desc, c.id desc) as rn,
    count(*) over (partition by %[2]s) as group_n
  from contents c
  where %[4]s
) g
join contents c on c.id = g.id
join lateral (
  select m.name as mailbox, l.uid, l.uidvalidity, l.flags
  from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by upper(m.name) = upper(%[3]s) desc, m.name = 'INBOX' desc, l.internal_date desc
  limit 1
) loc on true
where g.rn = 1
order by g.rank desc, c.received_at desc, c.id desc
limit %[5]s`, rank, key, prefer, where, c.arg(int64(limit)))
		return Plan{SQL: sql, Args: c.args, Words: c.words}, nil
	}
	sql := fmt.Sprintf(`select c.id, c.subject, c.from_name, c.from_addr, c.sent_at, c.received_at, c.snippet, c.has_attachments,
  loc.mailbox, loc.uid, loc.uidvalidity, loc.flags, %s as rank,
  exists (select 1 from read_state rs where rs.content_id = c.id) as is_read, c.thread_id, 1 as group_n
from contents c
join lateral (
  select m.name as mailbox, l.uid, l.uidvalidity, l.flags
  from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by upper(m.name) = upper(%s) desc, m.name = 'INBOX' desc, l.internal_date desc
  limit 1
) loc on true
where %s
order by rank desc, c.received_at desc, c.id desc
limit %s`, rank, prefer, where, c.arg(int64(limit)))
	return Plan{SQL: sql, Args: c.args, Words: c.words}, nil
}

// Group says what the results are one row of.
type Group string

const (
	// GroupNone is one row for each message.
	GroupNone Group = ""
	// GroupThread is one row for each conversation.
	GroupThread Group = "thread"
	// GroupSender is one row for each sender address.
	GroupSender Group = "sender"
)

// ErrGroup means a grouping this search does not know.
var ErrGroup = errors.New("search: unknown grouping")

// Valid reports whether g is a grouping.
func (g Group) Valid() bool { return g == GroupNone || g == GroupThread || g == GroupSender }

// key is the SQL that gives the group of a message (aliased c): messages with the same value are one row. A message
// with no thread, or no sender address, is a group of its own.
func (g Group) key() string {
	switch g {
	case GroupThread:
		return "coalesce(c.thread_id, -c.id)"
	case GroupSender:
		return "coalesce(nullif(lower(c.from_addr), ''), 'id:' || c.id)"
	}
	return ""
}

// whereOf compiles the condition of a query over the candidate messages (aliased c), with the visibility its view
// calls for added. A nil root matches everything the view shows. It returns the compiler, so that the caller can add
// more parameters to the same statement.
func whereOf(root query.Node, now time.Time, sc scope, v view) (string, *compiler, error) {
	c := &compiler{now: now, sc: sc, view: v}
	where := "true"
	if root != nil {
		w, err := c.node(root)
		if err != nil {
			return "", c, err
		}
		where = w
	}
	vis, err := c.visibility()
	if err != nil {
		return "", c, err
	}
	return "(" + where + ") and " + vis, c, nil
}

// visibility is the condition that keeps hidden messages out of a shown view, and keeps only the hidden ones in the
// Ignored view. It is the one place the hiding rule of 06 §8 is written: a message is hidden when it has a manual
// ignore or matches an active rule, unless it has an exception.
func (c *compiler) visibility() (string, error) {
	hidden, err := c.hidden()
	if err != nil {
		return "", err
	}
	av, err := c.agentVisibility()
	if err != nil {
		return "", err
	}
	if c.view == viewIgnored {
		if av != "" {
			return "(" + hidden + ") and " + av, nil
		}
		return hidden, nil
	}
	if av != "" {
		return "not " + hidden + " and " + av, nil
	}
	return "not " + hidden, nil
}

// hidden is the condition that a message is hidden.
func (c *compiler) hidden() (string, error) {
	parts := []string{"exists (select 1 from suppressions sg where sg.content_id = c.id and sg.kind = 'ignored')"}
	ruleCond, err := c.anyRule(c.sc.rules)
	if err != nil {
		return "", err
	}
	if ruleCond != "" {
		parts = append(parts, ruleCond)
	}
	return fmt.Sprintf("((%s) and not exists (select 1 from suppressions sx where sx.content_id = c.id and sx.kind = 'rehabilitated'))",
		strings.Join(parts, " or ")), nil
}

// anyRule is the condition that a message matches one of the rules, or "" when there are none.
func (c *compiler) anyRule(rules []Rule) (string, error) {
	if len(rules) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(rules))
	c.quiet++ // what a rule matches does not rank the results
	defer func() { c.quiet-- }()
	for _, r := range rules {
		w, err := c.node(r.Root)
		if err != nil {
			return "", fmt.Errorf("search: rule %q: %w", r.Name, err)
		}
		parts = append(parts, "("+w+")")
	}
	return strings.Join(parts, " or "), nil
}

// reason is why a message is hidden: by hand, by the rules that match it, or both.
type reason struct {
	Manual bool
	Rules  []string
}

// reasons says, for each message in ids, why it is hidden: a manual ignore, and the active rules that match it. A
// message that is not hidden has no entry.
func (s *Service) reasons(ctx context.Context, pool *pgxpool.Pool, rules []Rule, ids []int64) (map[int64]reason, error) {
	out := map[int64]reason{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx, "select content_id from suppressions where kind = 'ignored' and content_id = any($1::bigint[])", ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		r := out[id]
		r.Manual = true
		out[id] = r
	}
	rows.Close()
	for _, rule := range rules {
		c := &compiler{now: s.clock(), view: viewShown}
		w, err := c.node(rule.Root)
		if err != nil {
			return nil, err
		}
		q := fmt.Sprintf("select c.id from contents c where c.id = any($%d::bigint[]) and (%s)", len(c.args)+1, w)
		rows, err := pool.Query(ctx, q, append(c.args, ids)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			r := out[id]
			r.Rules = append(r.Rules, rule.Name)
			out[id] = r
		}
		rows.Close()
	}
	return out, nil
}

// compiler holds the parameters of one statement while its conditions are written.
type compiler struct {
	now     time.Time
	args    []any
	words   []string // the positive text terms, for ranking
	negated int      // how deep the walk is inside a minus: words there do not rank
	quiet   int      // how deep the walk is inside a rule: words there do not rank either
	sc      scope    // the rules and lenses the query is planned against
	view    view
	lensing []string // the lenses being expanded, innermost last: how a cycle is told
}

// scope is what a query is planned against besides its own text: the ignore rules that hide mail, and the lenses it may
// refer to (lens:"VIPs"), by lower-case name.
type scope struct {
	rules  []Rule
	lenses map[string]query.Node
	// self reads the addresses that are the person's own, for the follow-up radar (06 §6). Nil where they are not known.
	self func() ([]string, error)
	// agent says the call is an access token's (agent.go): its restrictions, if any, are restrict, and the Ignored view is closed.
	agent    bool
	restrict query.Node
}

func (c *compiler) arg(v any) string {
	c.args = append(c.args, v)
	return fmt.Sprintf("$%d", len(c.args))
}

func (c *compiler) node(n query.Node) (string, error) {
	switch n := n.(type) {
	case *query.Text:
		return c.text(n)
	case *query.Field:
		return c.field(n)
	case *query.Not:
		c.negated++
		inner, err := c.node(n.Child)
		c.negated--
		if err != nil {
			return "", err
		}
		return "not (" + inner + ")", nil
	case *query.Group:
		inner, err := c.node(n.Child)
		if err != nil {
			return "", err
		}
		return "(" + inner + ")", nil
	case *query.And:
		return c.join(n.Children, " and ")
	case *query.Or:
		return c.join(n.Children, " or ")
	}
	return "", &query.Error{Msg: "unknown part of the query"}
}

func (c *compiler) join(children []query.Node, op string) (string, error) {
	parts := make([]string, 0, len(children))
	for _, ch := range children {
		s, err := c.node(ch)
		if err != nil {
			return "", err
		}
		parts = append(parts, s)
	}
	return "(" + strings.Join(parts, op) + ")", nil
}

// text matches a word or phrase against the subject, the people and the body, in the english vector and the exact one.
// A word ending in * matches the start of a token, in the exact vector.
func (c *compiler) text(n *query.Text) (string, error) {
	if !n.Quoted && strings.HasSuffix(n.Value, "*") {
		stem := keepLetters(strings.TrimSuffix(n.Value, "*"))
		if stem == "" {
			return "", &query.Error{At: n.At, Msg: "a prefix needs at least one letter or digit before the *"}
		}
		return fmt.Sprintf("c.tsv_exact @@ to_tsquery('simple', unaccent(%s) || ':*')", c.arg(stem)), nil
	}
	value := n.Value
	if n.Quoted {
		value = `"` + strings.ReplaceAll(value, `"`, "") + `"`
	}
	if c.negated == 0 && c.quiet == 0 {
		c.words = append(c.words, value)
	}
	a := "frk_fold(" + c.arg(value) + ")"
	// A word matches in any of the stemmers (English, Dutch, French), or exactly with its accents folded.
	cond := fmt.Sprintf("c.tsv @@ websearch_to_tsquery('english', %[1]s) or c.tsv_nl @@ websearch_to_tsquery('dutch', %[1]s) or "+
		"c.tsv_fr @@ websearch_to_tsquery('french', %[1]s) or c.tsv_exact @@ websearch_to_tsquery('simple', unaccent(%[1]s))", a)
	// A word of five letters or more also matches the longer words that begin with it, which joins forms that no stemmer does
	// ("plaats" and "plaatsen": Dutch Snowball reads them as `plat` and `plaats`). It is only a way in: the rank comes from the
	// stemmers, so these matches follow the others.
	if !n.Quoted && isPrefixable(n.Value) {
		cond += fmt.Sprintf(" or c.tsv_exact @@ to_tsquery('simple', unaccent(%s) || ':*')", c.arg(strings.ToLower(n.Value)))
	}
	return "(" + cond + ")", nil
}

func (c *compiler) field(n *query.Field) (string, error) {
	if _, ok := notYet[n.Name]; ok {
		return "", &query.Error{At: n.At, Msg: "the " + n.Name + ": search is not available yet"}
	}
	switch n.Name {
	case "from":
		return c.person("c.from_addr", "c.from_name", "c.from_domain", n.Value), nil
	case "to":
		return c.people("c.to_addrs", n.Value), nil
	case "cc":
		return c.people("c.cc_addrs", n.Value), nil
	case "participant":
		return fmt.Sprintf("(%s or %s or %s)",
			c.person("c.from_addr", "c.from_name", "c.from_domain", n.Value), c.people("c.to_addrs", n.Value), c.people("c.cc_addrs", n.Value)), nil
	case "subject":
		return fmt.Sprintf("c.subject ilike %s", c.arg("%"+escapeLike(n.Value)+"%")), nil
	case "body":
		return fmt.Sprintf("c.body_text ilike %s", c.arg("%"+escapeLike(n.Value)+"%")), nil
	case "list":
		return fmt.Sprintf("c.list_id ilike %s", c.arg("%"+escapeLike(n.Value)+"%")), nil
	case "in":
		return c.in(n)
	case "lens":
		return c.lens(n)
	case "tag":
		return c.tag(n)
	case "bundle":
		return c.bundle(n)
	case "case":
		name := strings.TrimSpace(n.Value)
		if name == "" {
			return "", &query.Error{At: n.At, Msg: "case: write the name of a case"}
		}
		return fmt.Sprintf("exists (select 1 from case_items ci join cases k on k.id = ci.case_id where ci.content_id = c.id and lower(k.name) = lower(%s))", c.arg(name)), nil
	case "attachment":
		return c.attachmentText(n)
	case "ext", "mime", "att":
		return c.shelfField(n)
	case "awaiting", "unanswered":
		cond, _, err := c.radar(n)
		return cond, err
	case "note":
		return fmt.Sprintf("exists (select 1 from notes nt where nt.content_id = c.id and nt.body ilike %s)", c.arg("%"+escapeLike(n.Value)+"%")), nil
	case "thread":
		id, err := strconv.ParseInt(n.Value, 10, 64)
		if err != nil || id <= 0 {
			return "", &query.Error{At: n.At, Msg: "thread: write the id of a conversation, as a number"}
		}
		return fmt.Sprintf("c.thread_id = %s", c.arg(id)), nil
	case "is":
		return c.is(n)
	case "has":
		return c.has(n)
	case "filename":
		return fmt.Sprintf("exists (select 1 from attachments at where at.content_id = c.id and at.filename ilike %s)", c.arg(globToLike(n.Value))), nil
	case "after", "before":
		return c.date(n)
	case "older", "newer":
		return c.age(n)
	case "date":
		return c.dateRange(n)
	case "size":
		return c.size(n)
	}
	return "", &query.Error{At: n.At, Msg: "this field is not known"}
}

// person matches an address, a name, or a whole domain written @domain.
func (c *compiler) person(addr, name, domain, v string) string {
	switch {
	case strings.HasPrefix(v, "@"):
		return fmt.Sprintf("%s = %s", domain, c.arg(strings.ToLower(strings.TrimPrefix(v, "@"))))
	case strings.Contains(v, "@"):
		return fmt.Sprintf("lower(%s) = %s", addr, c.arg(strings.ToLower(v)))
	}
	p := c.arg("%" + escapeLike(v) + "%")
	return fmt.Sprintf("(%s ilike %s or %s ilike %s)", addr, p, name, p)
}

// people matches any entry of a jsonb list of {name, addr} (to, cc).
func (c *compiler) people(list, v string) string {
	var cond string
	switch {
	case strings.HasPrefix(v, "@"):
		cond = fmt.Sprintf("split_part(lower(a->>'addr'), '@', 2) = %s", c.arg(strings.ToLower(strings.TrimPrefix(v, "@"))))
	case strings.Contains(v, "@"):
		cond = fmt.Sprintf("lower(a->>'addr') = %s", c.arg(strings.ToLower(v)))
	default:
		p := c.arg("%" + escapeLike(v) + "%")
		cond = fmt.Sprintf("(a->>'addr' ilike %s or a->>'name' ilike %s)", p, p)
	}
	return fmt.Sprintf("exists (select 1 from jsonb_array_elements(%s) as a where %s)", list, cond)
}

// in: a folder by its name (INBOX in any case), a kind of folder (in:sent), or in:any.
func (c *compiler) in(n *query.Field) (string, error) {
	v := strings.ToLower(n.Value)
	if v == "any" {
		return "true", nil
	}
	if v == "ignored" {
		return c.hidden()
	}
	// A parameter is only made for the condition that uses it: an unused one cannot be typed by Postgres.
	// A kind of folder (in:archive) is the folder with that special use, or one called that; a name is the name.
	var cond string
	if specialUse[v] {
		cond = fmt.Sprintf("(m2.special_use = %s or upper(m2.name) = upper(%s))", c.arg(v), c.arg(n.Value))
	} else {
		cond = fmt.Sprintf("upper(m2.name) = upper(%s)", c.arg(n.Value))
	}
	return fmt.Sprintf("exists (select 1 from message_locations l2 join mailboxes m2 on m2.id = l2.mailbox_id "+
		"where l2.content_id = c.id and l2.expunged_at is null and not m2.excluded and %s)", cond), nil
}

// is: the states the server knows. Read state is the app's own (G-03a) and is not built, so is:unread is refused.
func (c *compiler) is(n *query.Field) (string, error) {
	v := strings.ToLower(n.Value)
	if v == "ignored" {
		return c.hidden()
	}
	// Read state is the app's own (G-03a): a message is read when it has a row in read_state.
	switch v {
	case "read":
		return "exists (select 1 from read_state rs where rs.content_id = c.id)", nil
	case "unread":
		return "not exists (select 1 from read_state rs where rs.content_id = c.id)", nil
	}
	if v == "vip" {
		return vipCond, nil
	}
	if cond, ok, err := c.radar(n); ok {
		return cond, err
	}
	flag := map[string]string{"flagged": `\Flagged`, "answered": `\Answered`, "draft": `\Draft`}[v]
	if flag == "" {
		return "", &query.Error{At: n.At, Msg: "is: does not know this state yet"}
	}
	return fmt.Sprintf("exists (select 1 from message_locations l3 where l3.content_id = c.id and l3.expunged_at is null and %s = any(l3.flags))",
		c.arg(flag)), nil
}

// day parses a yyyy-mm-dd, yyyy-mm or yyyy date into the start and end of the period it names.
func day(s string) (time.Time, time.Time, bool) {
	for _, layout := range []struct {
		f    string
		next func(time.Time) time.Time
	}{
		{"2006-01-02", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }},
		{"2006-01", func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }},
		{"2006", func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }},
	} {
		if t, err := time.ParseInLocation(layout.f, s, time.UTC); err == nil {
			return t, layout.next(t), true
		}
	}
	return time.Time{}, time.Time{}, false
}

func (c *compiler) date(n *query.Field) (string, error) {
	start, _, ok := day(n.Value)
	if !ok {
		return "", &query.Error{At: n.At, Msg: n.Name + ": write a date as 2025-03-01, 2025-03 or 2025"}
	}
	if n.Name == "after" {
		return fmt.Sprintf("c.received_at >= %s", c.arg(start)), nil
	}
	return fmt.Sprintf("c.received_at < %s", c.arg(start)), nil
}

func (c *compiler) dateRange(n *query.Field) (string, error) {
	start, end, ok := day(n.Value)
	if !ok {
		return "", &query.Error{At: n.At, Msg: "date: write a date as 2025-03-01, 2025-03 or 2025"}
	}
	return fmt.Sprintf("(c.received_at >= %s and c.received_at < %s)", c.arg(start), c.arg(end)), nil
}

// age reads 30d, 3w, 6m or 2y: newer:30d is within the last 30 days, older:2y is more than two years ago.
func (c *compiler) age(n *query.Field) (string, error) {
	num, unit := splitUnit(n.Value)
	count, err := strconv.Atoi(num)
	if err != nil || count <= 0 {
		return "", &query.Error{At: n.At, Msg: n.Name + ": write an age as 30d, 3w, 6m or 2y"}
	}
	var at time.Time
	switch unit {
	case "d":
		at = c.now.AddDate(0, 0, -count)
	case "w":
		at = c.now.AddDate(0, 0, -7*count)
	case "m":
		at = c.now.AddDate(0, -count, 0)
	case "y":
		at = c.now.AddDate(-count, 0, 0)
	default:
		return "", &query.Error{At: n.At, Msg: n.Name + ": write an age as 30d, 3w, 6m or 2y"}
	}
	if n.Name == "newer" {
		return fmt.Sprintf("c.received_at >= %s", c.arg(at)), nil
	}
	return fmt.Sprintf("c.received_at < %s", c.arg(at)), nil
}

// size reads >5MB, <1KB, >=2048 and so on. Units are powers of 1024; a bare number is bytes.
func (c *compiler) size(n *query.Field) (string, error) {
	op := ""
	rest := n.Value
	for _, o := range []string{">=", "<=", ">", "<"} {
		if strings.HasPrefix(rest, o) {
			op, rest = o, rest[len(o):]
			break
		}
	}
	if op == "" {
		return "", &query.Error{At: n.At, Msg: "size: start with > or < , as in size:>5MB"}
	}
	num, unit := splitUnit(rest)
	count, err := strconv.ParseInt(num, 10, 64)
	mult := map[string]int64{"": 1, "b": 1, "kb": 1 << 10, "mb": 1 << 20, "gb": 1 << 30}[strings.ToLower(unit)]
	if err != nil || count < 0 || mult == 0 || count > (1<<40)/mult {
		return "", &query.Error{At: n.At, Msg: "size: write a size as 5MB, 800KB or 2048"}
	}
	return fmt.Sprintf("c.size_bytes %s %s", op, c.arg(count*mult)), nil
}

// splitUnit separates "30d" into "30" and "d" (and "5MB" into "5" and "MB").
func splitUnit(s string) (string, string) {
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9') {
		i++
	}
	return s[:i], strings.ToLower(s[i:])
}

// escapeLike makes a value safe inside an ILIKE pattern: %, _ and the escape itself match only themselves.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// keepLetters keeps the letters and digits of a word, for a prefix search, and drops the rest.
// MinPrefix is how many letters a word needs before it also matches the longer words that begin with it. Shorter words would
// match too much ("sign" is the start of "signature", "signal" and "signed").
const MinPrefix = 5

// isPrefixable reports whether a plain word is made of letters only and is long enough to be matched by its beginning. Numbers
// and references are left exact: "4471" is not the start of "44710".
func isPrefixable(s string) bool {
	n := 0
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
		n++
	}
	return n >= MinPrefix
}

func keepLetters(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// attachmentKinds are the types has: knows, each as a condition on one attachment (at). They are fixed text: nothing
// the person types is ever part of them.
var attachmentKinds = map[string]string{
	"pdf":   "(at.mime = 'application/pdf' or lower(at.filename) like '%.pdf')",
	"image": "(at.mime like 'image/%' or lower(at.filename) similar to '%.(png|jpe?g|gif|webp|bmp|tiff?|heic)')",
	"docx":  "(at.mime = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' or lower(at.filename) like '%.docx')",
	"xlsx":  "(at.mime = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' or lower(at.filename) like '%.xlsx')",
}

// has: whether the message has an attachment, or an attachment of a kind.
func (c *compiler) has(n *query.Field) (string, error) {
	v := strings.ToLower(n.Value)
	if v == "attachment" {
		return "c.has_attachments", nil
	}
	if v == "note" {
		return "exists (select 1 from notes nt where nt.content_id = c.id)", nil
	}
	if v == "case" {
		return "exists (select 1 from case_items ci where ci.content_id = c.id)", nil
	}
	if v == "tag" {
		return "exists (select 1 from content_tags ct where ct.content_id = c.id)", nil
	}
	if cond, ok := attachmentKinds[v]; ok {
		return "exists (select 1 from attachments at where at.content_id = c.id and " + cond + ")", nil
	}
	return "", &query.Error{At: n.At, Msg: "has: knows attachment, note, case, tag, pdf, image, docx and xlsx"}
}

// globToLike turns a file name pattern into an ILIKE pattern: * is any run of characters and ? is one. A name with
// neither is a substring, as the other text fields are. Everything else, % and _ included, is literal.
func globToLike(glob string) string {
	if !strings.ContainsAny(glob, "*?") {
		return "%" + escapeLike(glob) + "%"
	}
	p := escapeLike(glob)
	p = strings.ReplaceAll(p, "*", "%")
	return strings.ReplaceAll(p, "?", "_")
}

// tag matches the messages that carry a tag, by name (not case-sensitive). A name ending in /* matches the tag and everything
// under it: tag:Clients/* is Clients and Clients/Acme (docs/spec/06 §1).
func (c *compiler) tag(n *query.Field) (string, error) {
	name := strings.TrimSpace(n.Value)
	if name == "" {
		return "", &query.Error{At: n.At, Msg: "tag: write the name of a tag"}
	}
	if base, ok := strings.CutSuffix(name, "/*"); ok && base != "" {
		like := escapeLike(base) + "/%"
		return fmt.Sprintf("exists (select 1 from content_tags ct join tags t on t.id = ct.tag_id where ct.content_id = c.id and "+
			"(lower(t.name) = lower(%s) or t.name ilike %s))", c.arg(base), c.arg(like)), nil
	}
	return fmt.Sprintf("exists (select 1 from content_tags ct join tags t on t.id = ct.tag_id where ct.content_id = c.id and lower(t.name) = lower(%s))", c.arg(name)), nil
}

// compileSelection plans the messages a query selects, as one statement that returns their ids: what the search would list
// (the same visibility, the same folders), with nothing about how to show them. Further parameters go after the returned ones.
func compileSelection(q query.Query, now time.Time, sc scope) (string, []any, error) {
	where, c, err := whereOf(q.Root, now, sc, viewOf(q.Root))
	if err != nil {
		return "", nil, err
	}
	sql := "select c.id from contents c where " + where + " and exists (select 1 from message_locations l join mailboxes m on m.id = l.mailbox_id " +
		"where l.content_id = c.id and l.expunged_at is null and not m.excluded)"
	return sql, c.args, nil
}

// attachmentTextCond is the condition, on an attachment (aliased at), that a word or phrase is in the text read from it (PDF, Office
// files, text, OCR of a scan) or in its name, in the same stemmers as a bare word (docs/spec/05 §1). It is the row condition of the
// shelf and the file browser, and, inside exists, the message condition of attachment:word.
func (c *compiler) attachmentTextCond(n *query.Field) (string, error) {
	v := strings.TrimSpace(n.Value)
	if v == "" {
		return "", &query.Error{At: n.At, Msg: "attachment: write a word or a \"phrase\" to look for inside attachments"}
	}
	names := fmt.Sprintf("at.filename ilike %s", c.arg("%"+escapeLike(strings.TrimSuffix(v, "*"))+"%"))
	if !n.Quoted && strings.HasSuffix(v, "*") {
		stem := keepLetters(strings.TrimSuffix(v, "*"))
		if stem == "" {
			return "", &query.Error{At: n.At, Msg: "a prefix needs at least one letter or digit before the *"}
		}
		return fmt.Sprintf("(exists (select 1 from attachment_texts t where t.content_id = at.content_id and t.idx = at.idx and t.tsv_exact @@ to_tsquery('simple', unaccent(%s) || ':*')) or %s)", c.arg(stem), names), nil
	}
	value := v
	if n.Quoted {
		value = `"` + strings.ReplaceAll(value, `"`, "") + `"`
	}
	a := "frk_fold(" + c.arg(value) + ")"
	cond := fmt.Sprintf("t.tsv @@ websearch_to_tsquery('english', %[1]s) or t.tsv_nl @@ websearch_to_tsquery('dutch', %[1]s) or "+
		"t.tsv_fr @@ websearch_to_tsquery('french', %[1]s) or t.tsv_exact @@ websearch_to_tsquery('simple', unaccent(%[1]s))", a)
	if !n.Quoted && isPrefixable(v) {
		cond += fmt.Sprintf(" or t.tsv_exact @@ to_tsquery('simple', unaccent(%s) || ':*')", c.arg(strings.ToLower(v)))
	}
	return fmt.Sprintf("(exists (select 1 from attachment_texts t where t.content_id = at.content_id and t.idx = at.idx and (%s)) or %s)", cond, names), nil
}

// attachmentText is attachment:word for a message: it has an attachment with the word in its text or its name.
func (c *compiler) attachmentText(n *query.Field) (string, error) {
	cond, err := c.attachmentTextCond(n)
	if err != nil {
		return "", err
	}
	return "exists (select 1 from attachments at where at.content_id = c.id and " + cond + ")", nil
}
