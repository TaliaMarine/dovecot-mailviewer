package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Bulk actions (docs/spec/06, 12 §7, 13): a selection and an action are staged first, with a preview; applying re-evaluates
// the selection and says how far it drifted from the preview; an applied batch can be undone for 24 hours. The rows an action
// changed are kept, so undo puts back exactly what was there. Nothing here writes to IMAP.

// Errors.
var (
	// ErrSelection means a selection must be a query or a list of up to MaxSelectionIDs ids, and not both.
	ErrSelection = errors.New("search: a selection is a query or a list of ids")
	// ErrBulkAction means the action is not one this knows.
	ErrBulkAction = errors.New("search: unknown bulk action")
	// ErrBatchNotFound means there is no such batch.
	ErrBatchNotFound = errors.New("search: there is no such batch")
	// ErrBatchState means the batch is not in a state the step needs: apply needs it staged, undo needs it applied.
	ErrBatchState = errors.New("search: the batch is not in the right state for that")
	// ErrBatchExpired means the batch can no longer be applied or undone.
	ErrBatchExpired = errors.New("search: the batch has expired")
)

// Bulk limits.
const (
	// MaxSelectionIDs is how many ids a selection may list. A bigger selection is sent as a query.
	MaxSelectionIDs = 10_000
	// UndoWindow is how long an applied batch can be undone.
	UndoWindow = 24 * time.Hour
	// Actions.
	TagAdd     = "tag.add"
	TagRemove  = "tag.remove"
	CaseAdd    = "case.add"
	CaseRemove = "case.remove"
)

// Selection is the messages an action is about: everything a query matches now (less ExcludeIDs), or a list of messages.
type Selection struct {
	Query      string  `json:"query,omitempty"`
	IDs        []int64 `json:"ids,omitempty"`
	ExcludeIDs []int64 `json:"exclude_ids,omitempty"`
}

// BulkAction is what to do to a selection.
type BulkAction struct {
	Kind string // TagAdd, TagRemove, CaseAdd or CaseRemove
	Tag  string // the name of an existing tag, for the tag actions
	Case string // the name of an existing case, for the case actions
	// Source says who asked: "user" (the default), "rule" for the backfill of a rule, or "mcp" for an access token.
	Source string
	// Actor and Rationale say who, by name, and why, for what an access token does. They are kept with every change.
	Actor, Rationale string
}

func (a BulkAction) forCase() bool { return a.Kind == CaseAdd || a.Kind == CaseRemove }
func (a BulkAction) adds() bool    { return a.Kind == TagAdd || a.Kind == CaseAdd }

// Sample is one message of a preview.
type Sample struct {
	ID         int64
	Subject    string
	FromName   string
	FromAddr   string
	ReceivedAt time.Time
	Mailbox    string
}

// BatchMailbox is how many messages of a selection are in a folder.
type BatchMailbox struct {
	Name  string
	Count int
}

// Batch is a staged, applied or undone bulk action.
type Batch struct {
	ID          int64
	Kind        string
	Tag         string // the tag the action is about, for the tag actions
	Case        string // the case the action is about, for the case actions
	Source      string // user, rule or mcp
	Actor       string // the name of the access token, for source mcp
	Rationale   string // why, as the token said
	State       string // staged, applied or undone
	Selection   Selection
	Matched     int // messages the selection matched when last counted
	WouldChange int // of those, the ones the action would change, when it was staged
	Changed     int // messages the action changed, once applied
	// Drift is, once applied, how many more messages the selection matched than the preview said (it can be negative).
	Drift     int
	CreatedAt time.Time
	AppliedAt *time.Time
	UndoneAt  *time.Time
	ExpiresAt time.Time
	// Samples and ByMailbox describe the selection when it was staged.
	Samples   []Sample
	ByMailbox []BatchMailbox
}

// selectionSQL turns a selection into a statement that returns the ids, and its parameters.
func (s *Service) selectionSQL(ctx context.Context, userID int64, sel Selection) (string, []any, error) {
	hasQuery := strings.TrimSpace(sel.Query) != ""
	if hasQuery == (len(sel.IDs) > 0) || len(sel.IDs) > MaxSelectionIDs {
		return "", nil, ErrSelection
	}
	var sql string
	var args []any
	if hasQuery {
		if len(sel.Query) > MaxQueryBytes {
			return "", nil, errTooLong
		}
		q, err := query.Parse(sel.Query)
		if err != nil {
			return "", nil, err
		}
		sc, err := s.scope(ctx, userID)
		if err != nil {
			return "", nil, err
		}
		if sql, args, err = compileSelection(q, s.clock(), sc); err != nil {
			return "", nil, err
		}
	} else if _, agent := agentOf(ctx); agent {
		// The ids of an agent come from outside: each is checked like a query is, restrictions and the Ignored view included.
		sc, err := s.scope(ctx, userID)
		if err != nil {
			return "", nil, err
		}
		if sql, args, err = compileSelection(query.Query{V: query.Version}, s.clock(), sc); err != nil {
			return "", nil, err
		}
		args = append(args, sel.IDs)
		sql += fmt.Sprintf(" and c.id = any($%d::bigint[])", len(args))
	} else {
		sql = "select c.id from contents c where c.id = any($1::bigint[]) and exists (select 1 from message_locations l join mailboxes m on m.id = l.mailbox_id " +
			"where l.content_id = c.id and l.expunged_at is null and not m.excluded)"
		args = []any{sel.IDs}
	}
	if len(sel.ExcludeIDs) > 0 {
		args = append(args, sel.ExcludeIDs)
		sql += fmt.Sprintf(" and c.id <> all($%d::bigint[])", len(args))
	}
	return sql, args, nil
}

// ErrSelectionTooLarge means a selection matches more messages than the caller allows.
var ErrSelectionTooLarge = errors.New("search: the selection is larger than allowed")

// SelectionIDs returns the ids of the messages a selection matches, oldest first, for jobs that go through them in order. A
// selection of more than max messages is refused with ErrSelectionTooLarge, without being read in full.
func (s *Service) SelectionIDs(ctx context.Context, userID int64, sel Selection, max int) ([]int64, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	selSQL, args, err := s.selectionSQL(ctx, userID, sel)
	if err != nil {
		return nil, err
	}
	args = append(args, max+1)
	rows, err := pool.Query(ctx, fmt.Sprintf("select s.id from (%s) s join contents c on c.id = s.id order by c.received_at, c.id limit $%d", selSQL, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) > max {
		return nil, ErrSelectionTooLarge
	}
	return ids, nil
}

// preferredCopy picks the copy of a message that is shown: the one in the inbox if there is one, else the newest.
const preferredCopy = `join lateral (select m.name as mailbox from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded order by m.name = 'INBOX' desc, l.internal_date desc limit 1) loc on true`

func (s *Service) tagID(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, name string) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `select id from tags where lower(name) = lower($1)`, strings.TrimSpace(name)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrTagNotFound
	}
	return id, err
}

// bulkTarget is the tag or the case an action is about.
type bulkTarget struct {
	isCase bool
	id     int64
}

func (s *Service) targetOf(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, act BulkAction) (bulkTarget, error) {
	switch act.Kind {
	case TagAdd, TagRemove:
		id, err := s.tagID(ctx, q, act.Tag)
		return bulkTarget{id: id}, err
	case CaseAdd, CaseRemove:
		id, err := s.caseID(ctx, q, act.Case)
		return bulkTarget{isCase: true, id: id}, err
	}
	return bulkTarget{}, ErrBulkAction
}

// StageBulk counts what an action would do and records it, without doing it. The tag or case must exist.
func (s *Service) StageBulk(ctx context.Context, userID int64, sel Selection, act BulkAction) (Batch, error) {
	switch act.Kind {
	case TagAdd, TagRemove, CaseAdd, CaseRemove:
	default:
		return Batch{}, ErrBulkAction
	}
	if act.Source == "" {
		act.Source = "user"
	}
	if act.Source != "user" && act.Source != "rule" && act.Source != "mcp" {
		return Batch{}, ErrBulkAction
	}
	if len(act.Actor) > 120 || len(act.Rationale) > 1000 {
		return Batch{}, ErrBulkAction
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return Batch{}, err
	}
	tgt, err := s.targetOf(ctx, pool, act)
	if err != nil {
		return Batch{}, err
	}
	selSQL, args, err := s.selectionSQL(ctx, userID, sel)
	if err != nil {
		return Batch{}, err
	}
	b := Batch{Kind: act.Kind, State: "staged", Selection: sel, Source: act.Source, Actor: act.Actor, Rationale: act.Rationale}
	if err := pool.QueryRow(ctx, "select count(*) from ("+selSQL+") s", args...).Scan(&b.Matched); err != nil {
		return Batch{}, err
	}
	tagArgs := append(append([]any{}, args...), tgt.id)
	have := "exists"
	if act.adds() {
		have = "not exists"
	}
	link := "content_tags ct where ct.content_id = s.id and ct.tag_id"
	if tgt.isCase {
		link = "case_items ct where ct.content_id = s.id and ct.case_id"
	}
	if err := pool.QueryRow(ctx, fmt.Sprintf("select count(*) from (%s) s where %s (select 1 from %s = $%d)",
		selSQL, have, link, len(tagArgs)), tagArgs...).Scan(&b.WouldChange); err != nil {
		return Batch{}, err
	}
	rows, err := pool.Query(ctx, "select c.id, c.subject, coalesce(c.from_name, ''), coalesce(c.from_addr, ''), c.received_at, loc.mailbox from ("+selSQL+
		") s join contents c on c.id = s.id "+preferredCopy+" order by c.received_at desc, c.id desc limit 5", args...)
	if err != nil {
		return Batch{}, err
	}
	for rows.Next() {
		var x Sample
		if err := rows.Scan(&x.ID, &x.Subject, &x.FromName, &x.FromAddr, &x.ReceivedAt, &x.Mailbox); err != nil {
			rows.Close()
			return Batch{}, err
		}
		b.Samples = append(b.Samples, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Batch{}, err
	}
	rows, err = pool.Query(ctx, "select loc.mailbox, count(*) from ("+selSQL+") s join contents c on c.id = s.id "+preferredCopy+" group by 1 order by 2 desc, 1 limit 8", args...)
	if err != nil {
		return Batch{}, err
	}
	for rows.Next() {
		var m BatchMailbox
		if err := rows.Scan(&m.Name, &m.Count); err != nil {
			rows.Close()
			return Batch{}, err
		}
		b.ByMailbox = append(b.ByMailbox, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Batch{}, err
	}
	raw, _ := json.Marshal(sel)
	// Old batches are cleared as new ones are made: a week after they expired nobody can use them.
	_, _ = pool.Exec(ctx, `delete from bulk_batches where expires_at < now() - interval '7 days'`)
	var tagID, caseID *int64
	if tgt.isCase {
		caseID = &tgt.id
	} else {
		tagID = &tgt.id
	}
	err = pool.QueryRow(ctx, `insert into bulk_batches (kind, tag_id, case_id, source, selection, matched, would_change, actor, rationale) values ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), nullif($9, ''))
returning id, created_at, expires_at`, act.Kind, tagID, caseID, act.Source, raw, b.Matched, b.WouldChange, act.Actor, act.Rationale).Scan(&b.ID, &b.CreatedAt, &b.ExpiresAt)
	if err != nil {
		return Batch{}, err
	}
	b.Tag, b.Case = act.Tag, act.Case
	return b, nil
}

// batchRow is a batch as stored.
type batchRow struct {
	b      Batch
	target bulkTarget
	raw    []byte
}

const batchCols = `b.id, b.kind, coalesce(t.name, ''), coalesce(k.name, ''), b.source, coalesce(b.actor, ''), coalesce(b.rationale, ''), b.selection, b.state, b.matched, b.would_change, b.changed,
b.created_at, b.applied_at, b.undone_at, b.expires_at`
const batchFrom = `from bulk_batches b left join tags t on t.id = b.tag_id left join cases k on k.id = b.case_id`

func (s *Service) loadBatch(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id int64, lock bool) (batchRow, error) {
	var r batchRow
	var tagID, caseID *int64
	stmt := `select ` + batchCols + `, b.tag_id, b.case_id ` + batchFrom + ` where b.id = $1`
	if lock {
		stmt += " for update of b"
	}
	err := q.QueryRow(ctx, stmt, id).Scan(&r.b.ID, &r.b.Kind, &r.b.Tag, &r.b.Case, &r.b.Source, &r.b.Actor, &r.b.Rationale, &r.raw, &r.b.State, &r.b.Matched, &r.b.WouldChange, &r.b.Changed,
		&r.b.CreatedAt, &r.b.AppliedAt, &r.b.UndoneAt, &r.b.ExpiresAt, &tagID, &caseID)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrBatchNotFound
	}
	if err != nil {
		return r, err
	}
	if caseID != nil {
		r.target = bulkTarget{isCase: true, id: *caseID}
	} else if tagID != nil {
		r.target = bulkTarget{id: *tagID}
	}
	return r, json.Unmarshal(r.raw, &r.b.Selection)
}

// GetBatch returns one batch.
func (s *Service) GetBatch(ctx context.Context, userID, id int64) (Batch, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return Batch{}, err
	}
	r, err := s.loadBatch(ctx, pool, id, false)
	return r.b, err
}

// ListBatches returns the most recent batches, newest first.
func (s *Service) ListBatches(ctx context.Context, userID int64, limit int) ([]Batch, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := pool.Query(ctx, `select `+batchCols+` `+batchFrom+` order by b.created_at desc, b.id desc limit $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Batch{}
	for rows.Next() {
		var b Batch
		var raw []byte
		if err := rows.Scan(&b.ID, &b.Kind, &b.Tag, &b.Case, &b.Source, &b.Actor, &b.Rationale, &raw, &b.State, &b.Matched, &b.WouldChange, &b.Changed, &b.CreatedAt, &b.AppliedAt, &b.UndoneAt, &b.ExpiresAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &b.Selection)
		out = append(out, b)
	}
	return out, rows.Err()
}

// ApplyBulk does a staged batch. The selection is evaluated again now: Drift says how many more (or fewer) messages it
// matched than the preview did. Everything happens in one transaction, so it is all done or none of it.
func (s *Service) ApplyBulk(ctx context.Context, userID, id int64) (Batch, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return Batch{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	r, err := s.loadBatch(ctx, tx, id, true)
	if err != nil {
		return Batch{}, err
	}
	if r.b.State != "staged" {
		return Batch{}, ErrBatchState
	}
	if time.Now().After(r.b.ExpiresAt) {
		return Batch{}, ErrBatchExpired
	}
	selSQL, args, err := s.selectionSQL(ctx, userID, r.b.Selection)
	if err != nil {
		return Batch{}, err
	}
	var matched int
	if err := tx.QueryRow(ctx, "select count(*) from ("+selSQL+") s", args...).Scan(&matched); err != nil {
		return Batch{}, err
	}
	full := append(append([]any{}, args...), r.target.id, id, r.b.Source, r.b.Actor, r.b.Rationale)
	tagP, batchP, srcP := fmt.Sprintf("$%d", len(args)+1), fmt.Sprintf("$%d", len(args)+2), fmt.Sprintf("$%d", len(args)+3)
	actP, ratP := fmt.Sprintf("nullif($%d::text, '')", len(args)+4), fmt.Sprintf("nullif($%d::text, '')", len(args)+5)
	var stmt string
	switch r.b.Kind {
	case TagAdd:
		stmt = fmt.Sprintf(`with sel as (%s), ins as (
  insert into content_tags (content_id, tag_id, stable_key, source, actor, rationale)
  select c.id, %s, c.stable_key, %s, %s, %s from contents c join sel on sel.id = c.id
  on conflict do nothing returning content_id)
insert into bulk_changes (batch_id, content_id) select %s, content_id from ins`, selSQL, tagP, srcP, actP, ratP, batchP)
	case TagRemove:
		stmt = fmt.Sprintf(`with sel as (%s), del as (
  delete from content_tags ct using sel where ct.content_id = sel.id and ct.tag_id = %s returning ct.content_id, ct.source, ct.created_at)
insert into bulk_changes (batch_id, content_id, prev_source, prev_created_at) select %s, content_id, source, created_at from del`, selSQL, tagP, batchP)
	case CaseAdd:
		stmt = fmt.Sprintf(`with sel as (%s), ins as (
  insert into case_items (case_id, content_id, stable_key, source, actor, rationale)
  select %s, c.id, c.stable_key, %s, %s, %s from contents c join sel on sel.id = c.id
  on conflict do nothing returning content_id)
insert into bulk_changes (batch_id, content_id) select %s, content_id from ins`, selSQL, tagP, srcP, actP, ratP, batchP)
	case CaseRemove:
		stmt = fmt.Sprintf(`with sel as (%s), del as (
  delete from case_items ci using sel where ci.content_id = sel.id and ci.case_id = %s returning ci.content_id, ci.source, ci.note, ci.added_at)
insert into bulk_changes (batch_id, content_id, prev_source, prev_note, prev_added_at) select %s, content_id, source, note, added_at from del`, selSQL, tagP, batchP)
	default:
		return Batch{}, ErrBulkAction
	}
	if r.b.Kind == TagRemove || r.b.Kind == CaseRemove {
		full = full[:len(full)-3] // these statements use neither the source nor who asked
	}
	tag, err := tx.Exec(ctx, stmt, full...)
	if err != nil {
		return Batch{}, err
	}
	changed := int(tag.RowsAffected())
	if r.target.isCase {
		if _, err := tx.Exec(ctx, `update cases set updated_at = now() where id = $1`, r.target.id); err != nil {
			return Batch{}, err
		}
	}
	err = tx.QueryRow(ctx, `update bulk_batches set state = 'applied', applied_at = now(), matched = $2, changed = $3, expires_at = now() + $4::interval
where id = $1 returning applied_at, expires_at`, id, matched, changed, fmt.Sprintf("%d seconds", int(UndoWindow.Seconds()))).Scan(&r.b.AppliedAt, &r.b.ExpiresAt)
	if err != nil {
		return Batch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Batch{}, err
	}
	r.b.Drift = matched - r.b.Matched
	r.b.State, r.b.Matched, r.b.Changed = "applied", matched, changed
	return r.b, nil
}

// UndoBulk puts back what an applied batch changed: an added tag (or case) is taken off the messages that got it from this batch,
// and a removed one is given back, with the source, the note and the time it had. It works for 24 hours after the batch was applied.
func (s *Service) UndoBulk(ctx context.Context, userID, id int64) (Batch, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return Batch{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	r, err := s.loadBatch(ctx, tx, id, true)
	if err != nil {
		return Batch{}, err
	}
	if r.b.State != "applied" {
		return Batch{}, ErrBatchState
	}
	if time.Now().After(r.b.ExpiresAt) {
		return Batch{}, ErrBatchExpired
	}
	switch r.b.Kind {
	case TagAdd:
		_, err = tx.Exec(ctx, `delete from content_tags ct using bulk_changes bc where bc.batch_id = $1 and ct.content_id = bc.content_id and ct.tag_id = $2`, id, r.target.id)
	case TagRemove:
		_, err = tx.Exec(ctx, `insert into content_tags (content_id, tag_id, stable_key, source, created_at)
select bc.content_id, $2, c.stable_key, coalesce(bc.prev_source, 'user'), coalesce(bc.prev_created_at, now())
from bulk_changes bc join contents c on c.id = bc.content_id where bc.batch_id = $1 on conflict do nothing`, id, r.target.id)
	case CaseAdd:
		_, err = tx.Exec(ctx, `delete from case_items ci using bulk_changes bc where bc.batch_id = $1 and ci.content_id = bc.content_id and ci.case_id = $2`, id, r.target.id)
	case CaseRemove:
		_, err = tx.Exec(ctx, `insert into case_items (case_id, content_id, stable_key, source, note, added_at)
select $2, bc.content_id, c.stable_key, coalesce(bc.prev_source, 'user'), coalesce(bc.prev_note, ''), coalesce(bc.prev_added_at, now())
from bulk_changes bc join contents c on c.id = bc.content_id where bc.batch_id = $1 on conflict do nothing`, id, r.target.id)
	}
	if err != nil {
		return Batch{}, err
	}
	if err := tx.QueryRow(ctx, `update bulk_batches set state = 'undone', undone_at = now() where id = $1 returning undone_at`, id).Scan(&r.b.UndoneAt); err != nil {
		return Batch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Batch{}, err
	}
	r.b.State = "undone"
	return r.b, nil
}
