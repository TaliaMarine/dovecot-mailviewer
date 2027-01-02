package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Agents (docs/spec/10 §5): an access token reads the person's mail through this package like the person does, with two differences
// that are enforced in the planner, at the one place that says which messages may be shown (visibility), so that no tool has to
// remember them:
//
//   - what the token may see is narrowed by its restrictions, written as a search that is added to every condition;
//   - the Ignored view is closed to it, and the ids of messages that it names are checked like a query is.

type agentKey struct{}

// WithAgent marks a context as a call on behalf of an access token. restriction is the token's restrictions as a search (may be
// empty: the token may see what the person sees, minus the Ignored view).
func WithAgent(ctx context.Context, restriction string) context.Context {
	return context.WithValue(ctx, agentKey{}, strings.TrimSpace(restriction))
}

// agentOf says the call is an agent's, and what its restrictions are.
func agentOf(ctx context.Context) (restriction string, ok bool) {
	r, ok := ctx.Value(agentKey{}).(string)
	return r, ok
}

// agentScope reads the restriction into the scope. A restriction that does not parse is an error, not "no restriction": a token
// whose restriction cannot be read sees nothing.
func agentScope(ctx context.Context, sc *scope) error {
	text, ok := agentOf(ctx)
	if !ok {
		return nil
	}
	sc.agent = true
	if text == "" {
		return nil
	}
	q, err := query.Parse(text)
	if err != nil {
		return fmt.Errorf("search: the token's restrictions cannot be read: %w", err)
	}
	if mentionsIgnored(q.Root, false) {
		return fmt.Errorf("search: a token's restrictions cannot ask for the Ignored view")
	}
	sc.restrict = q.Root
	return nil
}

// agentVisibility is the condition an agent's call adds to the visibility of a view: nothing for the person's own calls.
func (c *compiler) agentVisibility() (string, error) {
	if !c.sc.agent {
		return "", nil
	}
	if c.view == viewIgnored {
		return "false", nil // the Ignored view is the person's, not an agent's
	}
	if c.sc.restrict == nil {
		return "", nil
	}
	c.quiet++ // what a restriction matches does not rank the results
	defer func() { c.quiet-- }()
	w, err := c.node(c.sc.restrict)
	if err != nil {
		return "", fmt.Errorf("the token's restrictions do not work: %w", err)
	}
	return "(" + w + ")", nil
}

// VisibleIDs returns which of these messages (by id in the index) the caller may see: those that the planner shows, in a folder
// that is indexed. For an agent this includes its restrictions. Use it on any id that came from outside.
func (s *Service) VisibleIDs(ctx context.Context, userID int64, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, err
	}
	sql, args, err := compileSelection(query.Query{V: query.Version}, s.clock(), sc)
	if err != nil {
		return nil, err
	}
	args = append(args, ids)
	rows, err := pool.Query(ctx, fmt.Sprintf("select s.id from (%s) s where s.id = any($%d::bigint[])", sql, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// TagCount is a tag with how many of the messages the caller may see carry it.
type TagCount struct {
	ID    int64
	Name  string
	Color string
	Count int
	// Created says who made the tag: "user" or "mcp".
	CreatedAt time.Time
}

// TagCounts lists every tag with how many visible messages carry it. Unlike ListTags it counts only what the caller may see, so an
// agent with restrictions learns nothing about the size of what lies outside them.
func (s *Service) TagCounts(ctx context.Context, userID int64) ([]TagCount, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, err
	}
	sql, args, err := compileSelection(query.Query{V: query.Version}, s.clock(), sc)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, fmt.Sprintf(`select t.id, t.name, coalesce(t.color, ''), t.created_at, coalesce(x.n, 0)
from tags t left join (select ct.tag_id, count(*) n from content_tags ct join (%s) s on s.id = ct.content_id group by 1) x on x.tag_id = t.id
order by lower(t.name)`, sql), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var t TagCount
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.CreatedAt, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ThreadOf returns the conversation a message is in (0 when it is in none). Check the message is visible first (VisibleIDs).
func (s *Service) ThreadOf(ctx context.Context, userID, contentID int64) (int64, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return 0, err
	}
	var id *int64
	if err := pool.QueryRow(ctx, `select thread_id from contents where id = $1`, contentID).Scan(&id); err != nil {
		return 0, err
	}
	if id == nil {
		return 0, nil
	}
	return *id, nil
}

// ErrNoAttachment means the message has no attachment with that number.
var ErrNoAttachment = errors.New("search: there is no such attachment")

// AttachmentTextInfo is one attachment with the text that was read from it.
type AttachmentTextInfo struct {
	Filename string
	Mime     string
	Size     int64
	// Text is what pdftotext, the Office readers or OCR made of it. Empty when there is none; Note then says why.
	Text string
	// Source is how the text was read: "extract" or "ocr".
	Source string
	// Note is why there is no text ("waiting for OCR", "no text in it", "too large"...), or empty.
	Note string
}

// AttachmentText returns the text read from one attachment of a message. The caller must have checked that the message may be seen
// (VisibleIDs, or a session's own mail): this reads the attachment of an id in the index.
func (s *Service) AttachmentText(ctx context.Context, userID, contentID int64, idx int) (AttachmentTextInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return AttachmentTextInfo{}, err
	}
	var out AttachmentTextInfo
	var text, source, note *string
	err = pool.QueryRow(ctx, `select a.filename, a.mime, a.size_bytes, t.body, t.source, a.text_note from attachments a
left join attachment_texts t on t.content_id = a.content_id and t.idx = a.idx where a.content_id = $1 and a.idx = $2`, contentID, idx).
		Scan(&out.Filename, &out.Mime, &out.Size, &text, &source, &note)
	if errors.Is(err, pgx.ErrNoRows) {
		return AttachmentTextInfo{}, ErrNoAttachment
	}
	if err != nil {
		return AttachmentTextInfo{}, err
	}
	if text != nil {
		out.Text, out.Source = *text, *source
	}
	if note != nil {
		out.Note = *note
	}
	if out.Text == "" && out.Note == "" {
		out.Note = "no text was read from it"
	}
	return out, nil
}
