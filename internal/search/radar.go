package search

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// The follow-up radar (docs/spec/06 §6): two questions asked of the structure of conversations, with no AI.
//
//	is:awaiting-reply    you sent the last message of a conversation, nobody answered for N days (default 3), and it asks something
//	is:unanswered-by-me  somebody asked you directly (you are in To) and you never wrote in that conversation afterwards
//
// The age is a parameter: awaiting:1w is awaiting-reply for at least a week, unanswered:1m is unanswered-by-me for at least a month.
// Ages are written as elsewhere (30d, 3w, 6m, 2y). Because they negate like any term, a bucket is a query: is:awaiting-reply -awaiting:1w.
//
// "You" is a set of addresses (selfAddresses). The conversation is the contents that share a thread_id (migration 00007). A
// message with no thread is a conversation of one.

// DefaultAwaiting is how long a question of yours may go unanswered before is:awaiting-reply shows it.
const DefaultAwaiting = 72 * time.Hour

// sentFolderNames are the names of the folders that hold what the person sent, for a server that does not say so with SPECIAL-USE.
var sentFolderNames = []string{"sent", "sent items", "sent mail", "sent messages", "verzonden", "verzonden items", "envoyés", "éléments envoyés", "gesendet"}

// selfAddresses says which addresses are the person's own: the address they signed in with and their IMAP login when it is an
// address, and every address that wrote a message in a folder of sent mail (which also finds the aliases they send from). It is
// lower case and sorted. A person whose sent mail is not indexed, and whose login is not an address, has none.
func (s *Service) selfAddresses(ctx context.Context, userID int64) ([]string, error) {
	set := map[string]bool{}
	if s.Accounts != nil {
		for _, a := range s.Accounts(ctx, userID) {
			if a = strings.ToLower(strings.TrimSpace(a)); strings.Contains(a, "@") {
				set[a] = true
			}
		}
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `
select distinct lower(c.from_addr)
from mailboxes m
join message_locations l on l.mailbox_id = m.id and l.expunged_at is null
join contents c on c.id = l.content_id
where (m.special_use = 'sent' or lower(m.name) = any($1::text[])) and not m.excluded and c.from_addr is not null and c.from_addr <> ''`, sentFolderNames)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		set[a] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out, nil
}

// SelfAddresses is selfAddresses for callers outside the package (the person card's header says whose mail this is).
func (s *Service) SelfAddresses(ctx context.Context, userID int64) ([]string, error) {
	return s.selfAddresses(ctx, userID)
}

// selfOf makes the lazy reader of the person's addresses that a scope carries: the addresses are looked up the first time a
// query needs them, and once for all the terms of that query.
func (s *Service) selfOf(ctx context.Context, userID int64) func() ([]string, error) {
	var once sync.Once
	var addrs []string
	var err error
	return func() ([]string, error) {
		once.Do(func() { addrs, err = s.selfAddresses(ctx, userID) })
		return addrs, err
	}
}

// selfArg adds the person's addresses to the statement as one parameter.
func (c *compiler) selfArg(n *query.Field) (string, error) {
	if c.sc.self == nil {
		return "", &query.Error{At: n.At, Msg: n.Name + ": needs to know which addresses are yours, which a saved rule does not"}
	}
	addrs, err := c.sc.self()
	if err != nil {
		return "", err
	}
	if addrs == nil {
		addrs = []string{}
	}
	return c.arg(addrs) + "::text[]", nil
}

// notAutomated leaves out the mail that nobody wrote to you personally: lists, and the senders that say they do not read replies.
// (w is the message.)
const notAutomated = `(w.list_id is null and coalesce(w.from_addr, '') !~* '(^|[^a-z])(no-?reply|do-?not-?reply|mailer-daemon|notifications?|bounce)')`

// notDraft is the condition that a message (aliased by id) is not in a folder of drafts, trash or junk. Those folders are found by their
// kind, and by their usual names on a server that does not say.
func notDraft(id string) string {
	return `not exists (select 1 from message_locations ls join mailboxes ms on ms.id = ls.mailbox_id where ls.content_id = ` + id +
		` and ls.expunged_at is null and (ms.special_use in ('drafts', 'trash', 'junk') or lower(ms.name) in ('drafts', 'trash', 'junk', 'spam')))`
}

// laterInThread is the condition that a message of the conversation came after w (the same order the reader uses).
const laterInThread = `c2.thread_id = w.thread_id and c2.state <> 'removed' and (c2.received_at, c2.id) > (w.received_at, w.id)`

// cutoff turns an age into the moment before which a message has to be, or says what is wrong with it.
func (c *compiler) cutoff(n *query.Field, v string) (time.Time, error) {
	num, unit := splitUnit(v)
	count, err := atoiPositive(num)
	if err != nil {
		return time.Time{}, &query.Error{At: n.At, Msg: n.Name + ": write an age as 3d, 1w, 1m or 1y"}
	}
	switch unit {
	case "d":
		return c.now.AddDate(0, 0, -count), nil
	case "w":
		return c.now.AddDate(0, 0, -7*count), nil
	case "m":
		return c.now.AddDate(0, -count, 0), nil
	case "y":
		return c.now.AddDate(-count, 0, 0), nil
	}
	return time.Time{}, &query.Error{At: n.At, Msg: n.Name + ": write an age as 3d, 1w, 1m or 1y"}
}

func atoiPositive(s string) (int, error) {
	n := 0
	if s == "" || len(s) > 4 {
		return 0, fmt.Errorf("not an age")
	}
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	if n <= 0 {
		return 0, fmt.Errorf("not an age")
	}
	return n, nil
}

// awaiting is the condition of is:awaiting-reply for messages at least as old as the cutoff. It is a subquery that names the messages (w)
// on its own, so that the database finds them once, from the index of messages that ask something, instead of testing every row of the
// query it is part of.
func (c *compiler) awaiting(n *query.Field, at time.Time) (string, error) {
	self, err := c.selfArg(n)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`c.id in (select w.id from contents w where w.has_question and lower(w.from_addr) = any(%[1]s) and w.received_at < %[2]s `+
		`and w.state <> 'removed' `+
		`and (w.thread_id is null or not exists (select 1 from contents c2 where %[3]s)) `+
		`and exists (select 1 from jsonb_array_elements(w.to_addrs || w.cc_addrs) ra where lower(ra->>'addr') <> all(%[1]s)) and %[4]s)`,
		self, c.arg(at), laterInThread, notDraft("w.id")), nil
}

// unanswered is the condition of is:unanswered-by-me for messages at least as old as the cutoff. The last message of yours in each
// conversation is found once for all of them (a join), which costs less than asking it of every message that asks something.
func (c *compiler) unanswered(n *query.Field, at time.Time) (string, error) {
	self, err := c.selfArg(n)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`c.id in (select w.id from contents w `+
		`left join (select c2.thread_id, max(c2.received_at) as t from contents c2 where lower(c2.from_addr) = any(%[1]s) and c2.state <> 'removed' and c2.thread_id is not null group by c2.thread_id) m on m.thread_id = w.thread_id `+
		`where w.has_question and w.received_at < %[2]s and w.state <> 'removed' and coalesce(lower(w.from_addr), '') <> all(%[1]s) and %[3]s `+
		`and (m.t is null or m.t <= w.received_at) `+
		`and exists (select 1 from jsonb_array_elements(w.to_addrs) ra where lower(ra->>'addr') = any(%[1]s)) and %[4]s)`,
		self, c.arg(at), notAutomated, notDraft("w.id")), nil
}

// radar compiles the radar's terms: is:awaiting-reply, is:unanswered-by-me, awaiting:<age> and unanswered:<age>. ok is false for
// a term that is not the radar's.
func (c *compiler) radar(n *query.Field) (cond string, ok bool, err error) {
	name, value := n.Name, strings.ToLower(n.Value)
	if name == "is" {
		switch value {
		case "awaiting-reply":
			name, value = "awaiting", ""
		case "unanswered-by-me":
			name, value = "unanswered", ""
		default:
			return "", false, nil
		}
	}
	switch name {
	case "awaiting":
		at := c.now.Add(-DefaultAwaiting)
		if value != "" {
			if at, err = c.cutoff(n, value); err != nil {
				return "", true, err
			}
		}
		cond, err = c.awaiting(n, at)
		return cond, true, err
	case "unanswered":
		at := c.now // any age: a question is unanswered as soon as it is asked
		if value != "" {
			if at, err = c.cutoff(n, value); err != nil {
				return "", true, err
			}
		}
		cond, err = c.unanswered(n, at)
		return cond, true, err
	}
	return "", false, nil
}

// radarTemplates are the lenses of the radar, offered with the others (05 §6).
func radarTemplates() []LensTemplate {
	return []LensTemplate{
		{Name: "Waiting on others", Query: "is:awaiting-reply"},
		{Name: "Needs reply", Query: "is:unanswered-by-me"},
		{Name: "VIPs", Query: "is:vip"},
	}
}
