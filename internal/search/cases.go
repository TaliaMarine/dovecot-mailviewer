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
)

// Cases (docs/spec/06 §4): the person's own collections of messages, for a matter they are working on. A case lives in the
// person's database and is never written to IMAP. Messages are put in and taken out with the bulk actions (case.add and
// case.remove: a preview first, and exact undo), so the case has no way of its own to change its items, except the note on each.

// Errors.
var (
	// ErrCaseName means a case needs a name of 1 to 80 characters, without control characters.
	ErrCaseName = errors.New("search: a case needs a name of 1 to 80 characters")
	// ErrCaseExists means another case has that name (names are not case-sensitive).
	ErrCaseExists = errors.New("search: a case with that name exists already")
	// ErrCaseNotFound means there is no such case.
	ErrCaseNotFound = errors.New("search: there is no such case")
	// ErrCaseStatus means a case is open or closed.
	ErrCaseStatus = errors.New("search: a case is open or closed")
	// ErrCaseItem means the message is not in the case.
	ErrCaseItem = errors.New("search: that message is not in the case")
	// ErrCaseText means a description or a note is too long.
	ErrCaseText = errors.New("search: that text is too long")
)

// Case limits.
const (
	MaxCaseName = 80
	MaxCaseText = 5000
	// CaseTimelineMax is how many items a timeline returns at most.
	CaseTimelineMax = 2000
	// DefaultGapDays is how long a silence in a case must be to be shown as a gap.
	DefaultGapDays = 14
)

// CaseInfo is a case with how many messages it holds.
type CaseInfo struct {
	ID          int64
	Name        string
	Description string
	Status      string // open or closed
	Count       int    // messages in it, tombstones included
	FirstAt     *time.Time
	LastAt      *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func cleanCaseName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxCaseName {
		return "", ErrCaseName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrCaseName
		}
	}
	return name, nil
}

const caseCols = `k.id, k.name, k.description, k.status, k.created_at, k.updated_at,
  (select count(*) from case_items ci where ci.case_id = k.id),
  (select min(c.received_at) from case_items ci join contents c on c.id = ci.content_id where ci.case_id = k.id),
  (select max(c.received_at) from case_items ci join contents c on c.id = ci.content_id where ci.case_id = k.id)`

func scanCase(row pgx.Row) (CaseInfo, error) {
	var k CaseInfo
	err := row.Scan(&k.ID, &k.Name, &k.Description, &k.Status, &k.CreatedAt, &k.UpdatedAt, &k.Count, &k.FirstAt, &k.LastAt)
	return k, err
}

func (s *Service) caseID(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, name string) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `select id from cases where lower(name) = lower($1)`, strings.TrimSpace(name)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrCaseNotFound
	}
	return id, err
}

// ListCases returns the person's cases, open ones first, then by name.
func (s *Service) ListCases(ctx context.Context, userID int64) ([]CaseInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `select `+caseCols+` from cases k order by k.status = 'closed', lower(k.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CaseInfo{}
	for rows.Next() {
		k, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// GetCase returns one case.
func (s *Service) GetCase(ctx context.Context, userID, id int64) (CaseInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return CaseInfo{}, err
	}
	return s.getCase(ctx, pool, id)
}

func (s *Service) getCase(ctx context.Context, pool *pgxpool.Pool, id int64) (CaseInfo, error) {
	k, err := scanCase(pool.QueryRow(ctx, `select `+caseCols+` from cases k where k.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return CaseInfo{}, ErrCaseNotFound
	}
	return k, err
}

// CreateCase makes an open case.
func (s *Service) CreateCase(ctx context.Context, userID int64, name, description string) (CaseInfo, error) {
	name, err := cleanCaseName(name)
	if err != nil {
		return CaseInfo{}, err
	}
	if utf8.RuneCountInString(description) > MaxCaseText {
		return CaseInfo{}, ErrCaseText
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return CaseInfo{}, err
	}
	var id int64
	err = pool.QueryRow(ctx, `insert into cases (name, description) values ($1, $2) returning id`, name, description).Scan(&id)
	if isUnique(err) {
		return CaseInfo{}, ErrCaseExists
	}
	if err != nil {
		return CaseInfo{}, err
	}
	return s.getCase(ctx, pool, id)
}

// UpdateCase renames a case, changes its description or opens or closes it. Nil leaves a field as it is.
func (s *Service) UpdateCase(ctx context.Context, userID, id int64, name, description, status *string) (CaseInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return CaseInfo{}, err
	}
	var newName *string
	if name != nil {
		n, err := cleanCaseName(*name)
		if err != nil {
			return CaseInfo{}, err
		}
		newName = &n
	}
	if description != nil && utf8.RuneCountInString(*description) > MaxCaseText {
		return CaseInfo{}, ErrCaseText
	}
	if status != nil && *status != "open" && *status != "closed" {
		return CaseInfo{}, ErrCaseStatus
	}
	tag, err := pool.Exec(ctx, `update cases set name = coalesce($2, name), description = coalesce($3, description), status = coalesce($4, status), updated_at = now() where id = $1`,
		id, newName, description, status)
	switch {
	case isUnique(err):
		return CaseInfo{}, ErrCaseExists
	case err != nil:
		return CaseInfo{}, err
	case tag.RowsAffected() == 0:
		return CaseInfo{}, ErrCaseNotFound
	}
	return s.getCase(ctx, pool, id)
}

// DeleteCase removes a case and what it holds of the person's own (the notes on its items). The messages are not touched.
func (s *Service) DeleteCase(ctx context.Context, userID, id int64) error {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, `delete from cases where id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCaseNotFound
	}
	return nil
}

// CaseItem is one message of a case, for the timeline.
type CaseItem struct {
	ID             int64 // the id of the search results, and of bulk selections
	Subject        string
	FromName       string
	FromAddr       string
	ReceivedAt     time.Time
	HasAttachments bool
	Mailbox        string // where the message is now; empty for a tombstone
	// Removed says the message is gone from the server: what is shown is what the index remembers of it (G-17).
	Removed bool
	Note    string
	Source  string
	AddedAt time.Time
}

// CaseGap is a stretch of a case's timeline with no messages in it.
type CaseGap struct {
	From, To time.Time
	Days     int
}

// CaseTimeline is a case laid out in time.
type CaseTimeline struct {
	Case  CaseInfo
	Items []CaseItem
	Gaps  []CaseGap
	// Hidden is how many of the case's messages are not shown because they are ignored.
	Hidden int
	// Truncated says the case holds more than CaseTimelineMax shown items.
	Truncated bool
}

// CaseTimeline lists the messages of a case oldest first, with the silences between them of at least gapDays days. What the
// person has ignored is left out, as everywhere; a message that has left the server is shown as a tombstone.
func (s *Service) CaseTimeline(ctx context.Context, userID, id int64, gapDays int) (CaseTimeline, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return CaseTimeline{}, err
	}
	k, err := s.getCase(ctx, pool, id)
	if err != nil {
		return CaseTimeline{}, err
	}
	if gapDays <= 0 {
		gapDays = DefaultGapDays
	}
	selSQL, args, err := s.selectionSQL(ctx, userID, Selection{Query: "case:" + quoteName(k.Name)})
	if err != nil {
		return CaseTimeline{}, err
	}
	args = append(args, id)
	idP := fmt.Sprintf("$%d", len(args))
	join := `from case_items ci join contents c on c.id = ci.content_id`
	where := fmt.Sprintf(`where ci.case_id = %s and (c.state = 'removed' or c.id in (%s))`, idP, selSQL)
	tl := CaseTimeline{Case: k}
	rows, err := pool.Query(ctx, fmt.Sprintf(`select c.id, c.subject, coalesce(c.from_name, ''), coalesce(c.from_addr, ''), c.received_at, c.has_attachments,
  coalesce(loc.mailbox, ''), c.state = 'removed', ci.note, ci.source, ci.added_at %s
  left join lateral (select m.name as mailbox from message_locations l join mailboxes m on m.id = l.mailbox_id where l.content_id = c.id and l.expunged_at is null
    and not m.excluded order by m.name = 'INBOX' desc, l.internal_date desc limit 1) loc on true
  %s order by c.received_at, c.id limit %d`, join, where, CaseTimelineMax+1), args...)
	if err != nil {
		return CaseTimeline{}, err
	}
	for rows.Next() {
		var it CaseItem
		if err := rows.Scan(&it.ID, &it.Subject, &it.FromName, &it.FromAddr, &it.ReceivedAt, &it.HasAttachments, &it.Mailbox, &it.Removed, &it.Note, &it.Source, &it.AddedAt); err != nil {
			rows.Close()
			return CaseTimeline{}, err
		}
		tl.Items = append(tl.Items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return CaseTimeline{}, err
	}
	if len(tl.Items) > CaseTimelineMax {
		tl.Items, tl.Truncated = tl.Items[:CaseTimelineMax], true
	}
	for i := 1; i < len(tl.Items); i++ {
		a, b := tl.Items[i-1].ReceivedAt, tl.Items[i].ReceivedAt
		if d := int(b.Sub(a).Hours() / 24); d >= gapDays {
			tl.Gaps = append(tl.Gaps, CaseGap{From: a, To: b, Days: d})
		}
	}
	var shown int
	if err := pool.QueryRow(ctx, `select count(*) `+join+` `+where, args...).Scan(&shown); err != nil {
		return CaseTimeline{}, err
	}
	tl.Hidden = k.Count - shown
	return tl, nil
}

// SetCaseItemNote writes the note on one message of a case ("" takes it away).
func (s *Service) SetCaseItemNote(ctx context.Context, userID, caseID, contentID int64, note string) error {
	if utf8.RuneCountInString(note) > MaxCaseText {
		return ErrCaseText
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, `update case_items set note = $3 where case_id = $1 and content_id = $2`, caseID, contentID, note)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCaseItem
	}
	_, err = pool.Exec(ctx, `update cases set updated_at = now() where id = $1`, caseID)
	return err
}

// quoteName quotes a name for the search language when it needs it.
func quoteName(name string) string {
	if strings.ContainsAny(name, " \t\n()\"\\") || name == "" {
		return `"` + strings.ReplaceAll(strings.ReplaceAll(name, `\`, `\\`), `"`, `\"`) + `"`
	}
	return name
}

// loadCases fills the Cases of the hits: the names of the cases each message is in.
func loadCases(ctx context.Context, pool *pgxpool.Pool, hits []Hit) error {
	if len(hits) == 0 {
		return nil
	}
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	rows, err := pool.Query(ctx, `select ci.content_id, array_agg(k.name order by lower(k.name))
from case_items ci join cases k on k.id = ci.case_id where ci.content_id = any($1::bigint[]) group by ci.content_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[int64][]string{}
	for rows.Next() {
		var id int64
		var names []string
		if err := rows.Scan(&id, &names); err != nil {
			return err
		}
		byID[id] = names
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range hits {
		hits[i].Cases = byID[hits[i].ID]
	}
	return nil
}
