package syncer

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Threads (docs/spec/04 §3): the messages of one conversation, across every folder, so that a reply in Sent joins the
// thread of the message it answers. Built from Message-ID, In-Reply-To and References, the way JWZ threading builds
// its tree: every message is linked to the messages it names, a missing message is still a link (so a reply joins the
// conversation even when its parent is gone), and messages that name nothing are joined on their normalised subject
// when they are within 30 days of each other.
//
// The whole user's graph is rebuilt, which is cheap next to a sync pass; only the rows whose thread changed are
// written. A thread keeps its id (the lowest member id) as messages arrive.

// SubjectWindow is how close in time two messages with the same subject, and no references, must be to be joined.
const SubjectWindow = 30 * 24 * time.Hour

type threadMember struct {
	id        int64
	node      string // the message-id, normalised, or the stable key when there is none
	chain     []string
	subject   string
	date      time.Time
	hasChain  bool
	currentTh *int64
}

// unionFind joins nodes that name the same conversation.
type unionFind struct {
	index  map[string]int
	parent []int
}

func (u *unionFind) node(key string) int {
	if i, ok := u.index[key]; ok {
		return i
	}
	i := len(u.parent)
	u.index[key] = i
	u.parent = append(u.parent, i)
	return i
}

func (u *unionFind) find(i int) int {
	for u.parent[i] != i {
		u.parent[i] = u.parent[u.parent[i]]
		i = u.parent[i]
	}
	return i
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		if ra < rb {
			u.parent[rb] = ra
		} else {
			u.parent[ra] = rb
		}
	}
}

// RebuildThreads recomputes every thread of one user's index and writes what changed. It returns how many messages were
// given a different thread.
func RebuildThreads(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	// One rebuild at a time per user: passes of different folders may finish together.
	if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtext('frk-threads'))"); err != nil {
		return 0, err
	}

	members, err := loadMembers(ctx, tx)
	if err != nil {
		return 0, err
	}
	threadOf := computeThreads(members)

	// Write what changed: the threads that exist now, the messages whose thread differs, and the threads nothing is in.
	type thread struct {
		ID           int64     `json:"id"`
		SubjectNorm  string    `json:"subject_norm"`
		FirstAt      time.Time `json:"first_at"`
		LastAt       time.Time `json:"last_at"`
		MessageCount int       `json:"message_count"`
	}
	type change struct {
		ID     int64 `json:"id"`
		Thread int64 `json:"thread_id"`
	}
	byThread := map[int64]*thread{}
	var changes []change
	for _, m := range members {
		t := threadOf[m.id]
		th := byThread[t]
		if th == nil {
			th = &thread{ID: t, FirstAt: m.date, LastAt: m.date}
			byThread[t] = th
		}
		th.MessageCount++
		if m.date.Before(th.FirstAt) {
			th.FirstAt = m.date
			th.SubjectNorm = m.subject
		}
		if m.date.After(th.LastAt) {
			th.LastAt = m.date
		}
		if m.currentTh == nil || *m.currentTh != t {
			changes = append(changes, change{ID: m.id, Thread: t})
		}
	}
	// The subject of a thread is its earliest message's, whichever order the members came in.
	for _, m := range members {
		th := byThread[threadOf[m.id]]
		if m.date.Equal(th.FirstAt) {
			th.SubjectNorm = m.subject
		}
	}

	ids := make([]int64, 0, len(byThread))
	threads := make([]thread, 0, len(byThread))
	for id, th := range byThread {
		ids = append(ids, id)
		threads = append(threads, *th)
	}
	if len(changes) > 0 {
		tj, _ := json.Marshal(threads)
		if _, err := tx.Exec(ctx, `
insert into threads (id, subject_norm, first_at, last_at, message_count)
select x.id, x.subject_norm, x.first_at, x.last_at, x.message_count
from jsonb_to_recordset($1::jsonb) as x(id bigint, subject_norm text, first_at timestamptz, last_at timestamptz, message_count int)
on conflict (id) do update set subject_norm = excluded.subject_norm, first_at = excluded.first_at,
  last_at = excluded.last_at, message_count = excluded.message_count`, tj); err != nil {
			return 0, err
		}
		cj, _ := json.Marshal(changes)
		if _, err := tx.Exec(ctx, `
update contents c set thread_id = x.thread_id
from jsonb_to_recordset($1::jsonb) as x(id bigint, thread_id bigint)
where c.id = x.id`, cj); err != nil {
			return 0, err
		}
	} else if len(threads) == 0 {
		// Nothing in the index: nothing to write.
		return 0, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, "delete from threads where not (id = any($1::bigint[]))", ids); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(changes), nil
}

// loadMembers reads every message the index holds, with what threading needs of it: the messages it names, in order
// (its references, then the one it replies to), and the thread it is in now.
func loadMembers(ctx context.Context, tx pgx.Tx) ([]threadMember, error) {
	rows, err := tx.Query(ctx, `
select id, stable_key, message_id, in_reply_to, references_ids, subject_norm, coalesce(sent_at, received_at), thread_id
from contents order by id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []threadMember
	for rows.Next() {
		var m threadMember
		var stable string
		var mid *string
		var inReplyTo, refs []string
		if err := rows.Scan(&m.id, &stable, &mid, &inReplyTo, &refs, &m.subject, &m.date, &m.currentTh); err != nil {
			return nil, err
		}
		m.node = stable
		if mid != nil && normaliseID(*mid) != "" {
			m.node = normaliseID(*mid)
		}
		for _, r := range refs {
			if n := normaliseID(r); n != "" {
				m.chain = append(m.chain, n)
			}
		}
		if len(inReplyTo) > 0 {
			if n := normaliseID(inReplyTo[0]); n != "" && (len(m.chain) == 0 || m.chain[len(m.chain)-1] != n) {
				m.chain = append(m.chain, n)
			}
		}
		m.hasChain = len(m.chain) > 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// computeThreads returns the thread of each message, keyed by id. It does not touch the database.
func computeThreads(members []threadMember) map[int64]int64 {
	u := &unionFind{index: map[string]int{}}
	self := make([]int, len(members))
	for i, m := range members {
		self[i] = u.node(m.node)
		if len(m.chain) == 0 {
			continue
		}
		// The chain runs from the oldest message named to the newest; each link joins the two, and the last joins this
		// message. A message that is not in the index is a node of its own, which is what keeps the conversation together.
		prev := u.node(m.chain[0])
		for _, id := range m.chain[1:] {
			cur := u.node(id)
			u.union(prev, cur)
			prev = cur
		}
		u.union(prev, self[i])
	}
	// Messages that name nothing are joined on their subject when they are within the window of each other.
	bySubject := map[string][]int{}
	for i, m := range members {
		if !m.hasChain && m.subject != "" {
			bySubject[m.subject] = append(bySubject[m.subject], i)
		}
	}
	for _, group := range bySubject {
		sort.Slice(group, func(a, b int) bool { return members[group[a]].date.Before(members[group[b]].date) })
		for k := 1; k < len(group); k++ {
			a, b := group[k-1], group[k]
			if members[b].date.Sub(members[a].date) <= SubjectWindow {
				u.union(self[a], self[b])
			}
		}
	}
	// A thread is named by its lowest member id, so it is stable as messages come and go.
	lowest := map[int]int64{}
	for i, m := range members {
		r := u.find(self[i])
		if cur, ok := lowest[r]; !ok || m.id < cur {
			lowest[r] = m.id
		}
	}
	out := make(map[int64]int64, len(members))
	for i, m := range members {
		out[m.id] = lowest[u.find(self[i])]
	}
	return out
}

// normaliseID makes a message id comparable: no angle brackets, lower case.
func normaliseID(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), "<>"))
}
