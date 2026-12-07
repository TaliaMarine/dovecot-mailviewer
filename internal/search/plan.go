package search

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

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
}

// notYet names the fields of the language that the data model has but nothing fills yet. They are refused with a
// position, rather than matching nothing and looking like a search that found nothing.
var notYet = map[string]string{
	"bcc": "bcc:", "tag": "tag:", "cat": "cat:", "taxonomy": "taxonomy:", "bundle": "bundle:", "entity": "entity:",
	"amount": "amount:", "currency": "currency:", "lang": "lang:", "thread": "thread:", "case": "case:", "lens": "lens:",
	"near": "near:", "like": "like:", "dkim": "dkim:", "attachment": "attachment:", "filename": "filename:",
}

// specialUse are the folder kinds that in: accepts by name (05 §1).
var specialUse = map[string]bool{"sent": true, "archive": true, "trash": true, "junk": true, "drafts": true, "flagged": true, "all": true}

// compile plans a query: a statement that returns the matching messages, best match first, and at most limit of
// them. The limit is the last parameter.
func compile(q query.Query, now time.Time, limit int) (Plan, error) {
	where, c, err := whereOf(q.Root, now)
	if err != nil {
		return Plan{}, err
	}
	rank := "0::real"
	if len(c.words) > 0 {
		joined := c.arg(strings.Join(c.words, " "))
		rank = fmt.Sprintf("greatest(ts_rank_cd(c.tsv, websearch_to_tsquery('english', %s)), "+
			"ts_rank_cd(c.tsv_exact, websearch_to_tsquery('simple', unaccent(%s))))::real", joined, joined)
	}
	sql := fmt.Sprintf(`select c.id, c.subject, c.from_name, c.from_addr, c.sent_at, c.received_at, c.snippet, c.has_attachments,
  loc.mailbox, loc.uid, %s as rank
from contents c
join lateral (
  select m.name as mailbox, l.uid
  from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by m.name = 'INBOX' desc, l.internal_date desc
  limit 1
) loc on true
where %s
order by rank desc, c.received_at desc, c.id desc
limit %s`, rank, where, c.arg(int64(limit)))
	return Plan{SQL: sql, Args: c.args}, nil
}

// whereOf compiles the condition of a query over the candidate messages (aliased c). A nil root matches everything.
func whereOf(root query.Node, now time.Time) (string, *compiler, error) {
	c := &compiler{now: now}
	if root == nil {
		return "true", c, nil
	}
	where, err := c.node(root)
	return where, c, err
}

type compiler struct {
	now     time.Time
	args    []any
	words   []string // the positive text terms, for ranking
	negated int      // how deep the walk is inside a minus: words there do not rank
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
	if c.negated == 0 {
		c.words = append(c.words, value)
	}
	a := c.arg(value)
	return fmt.Sprintf("(c.tsv @@ websearch_to_tsquery('english', %s) or c.tsv_exact @@ websearch_to_tsquery('simple', unaccent(%s)))", a, a), nil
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
	case "is":
		return c.is(n)
	case "has":
		if strings.ToLower(n.Value) != "attachment" {
			return "", &query.Error{At: n.At, Msg: "has: only knows attachment yet"}
		}
		return "c.has_attachments", nil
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
	// A parameter is only made for the condition that uses it: an unused one cannot be typed by Postgres.
	var cond string
	if specialUse[v] {
		cond = fmt.Sprintf("m2.special_use = %s", c.arg(v))
	} else {
		cond = fmt.Sprintf("upper(m2.name) = upper(%s)", c.arg(n.Value))
	}
	return fmt.Sprintf("exists (select 1 from message_locations l2 join mailboxes m2 on m2.id = l2.mailbox_id "+
		"where l2.content_id = c.id and l2.expunged_at is null and not m2.excluded and %s)", cond), nil
}

// is: the states the server knows. Read state is the app's own (G-03a) and is not built, so is:unread is refused.
func (c *compiler) is(n *query.Field) (string, error) {
	v := strings.ToLower(n.Value)
	if v == "unread" || v == "read" {
		return "", &query.Error{At: n.At, Msg: "is:" + v + " needs the app's own read state, which is not built yet"}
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
func keepLetters(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
