package search

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Tags (docs/spec/06 §1): the person's own labels for messages. They live in the person's database and are never written to
// IMAP. A name may nest with slashes (Clients/Acme), for display; tag:Clients/* matches the whole branch.

// Errors.
var (
	// ErrTagName means a tag needs a name of 1 to 128 characters, without control characters.
	ErrTagName = errors.New("search: a tag needs a name of 1 to 128 characters, in parts of at most 40 separated by slashes, at most 6 deep")
	// ErrTagExists means another tag has that name (names are not case-sensitive).
	ErrTagExists = errors.New("search: a tag with that name exists already")
	// ErrTagNotFound means there is no such tag.
	ErrTagNotFound = errors.New("search: there is no such tag")
)

// Tag names nest with slashes (Clients/Acme/Invoices): up to MaxTagName characters in all, MaxTagSegment in each part, MaxTagDepth
// parts (docs/spec/15, FB-A4). MaxTags is how many tags a person may have, so that nothing makes them without end.
const (
	MaxTagName    = 128
	MaxTagSegment = 40
	MaxTagDepth   = 6
	MaxTags       = 5000
)

// ErrTooManyTags means the person has MaxTags tags already.
var ErrTooManyTags = errors.New("search: there are too many tags")

// ErrTagColor means the colour is not one of the ten the theme has (hue-1 to hue-10).
var ErrTagColor = errors.New("search: a tag colour is hue-1 to hue-10, or none")

// cleanTagColor checks a colour: one of the theme's ten hues, by slot, or none. Colours are slots, not values, so that a tag
// keeps its hue in both themes.
func cleanTagColor(c string) (string, error) {
	c = strings.TrimSpace(c)
	if c == "" {
		return "", nil
	}
	for i := 1; i <= 10; i++ {
		if c == "hue-"+strconv.Itoa(i) {
			return c, nil
		}
	}
	return "", ErrTagColor
}

// TagInfo is a tag with how many messages carry it.
type TagInfo struct {
	ID        int64
	Name      string
	Color     string
	Count     int
	CreatedAt time.Time
}

// cleanTagName trims a name and checks it.
func cleanTagName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxTagName {
		return "", ErrTagName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrTagName
		}
	}
	parts := strings.Split(name, "/")
	if len(parts) > MaxTagDepth {
		return "", ErrTagName
	}
	for _, p := range parts {
		if strings.TrimSpace(p) == "" || utf8.RuneCountInString(p) > MaxTagSegment {
			return "", ErrTagName
		}
	}
	return name, nil
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ListTags returns the person's tags, by name, with how many messages carry each.
func (s *Service) ListTags(ctx context.Context, userID int64) ([]TagInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `
select t.id, t.name, coalesce(t.color, ''), t.created_at,
  (select count(*) from content_tags ct join contents c on c.id = ct.content_id where ct.tag_id = t.id and c.state <> 'removed')
from tags t order by lower(t.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagInfo{}
	for rows.Next() {
		var t TagInfo
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.CreatedAt, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreateTag makes a tag.
func (s *Service) CreateTag(ctx context.Context, userID int64, name, color string) (TagInfo, error) {
	name, err := cleanTagName(name)
	if err != nil {
		return TagInfo{}, err
	}
	color, err = cleanTagColor(color)
	if err != nil {
		return TagInfo{}, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return TagInfo{}, err
	}
	var have int
	if err := pool.QueryRow(ctx, `select count(*) from tags`).Scan(&have); err != nil {
		return TagInfo{}, err
	}
	if have >= MaxTags {
		return TagInfo{}, ErrTooManyTags
	}
	var t TagInfo
	err = pool.QueryRow(ctx, `insert into tags (name, color) values ($1, nullif($2, '')) returning id, name, coalesce(color, ''), created_at`, name, color).
		Scan(&t.ID, &t.Name, &t.Color, &t.CreatedAt)
	if isUnique(err) {
		return TagInfo{}, ErrTagExists
	}
	return t, err
}

// UpdateTag renames a tag or changes its colour. Nil leaves a field as it is.
func (s *Service) UpdateTag(ctx context.Context, userID, id int64, name, color *string) (TagInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return TagInfo{}, err
	}
	if color != nil {
		c, err := cleanTagColor(*color)
		if err != nil {
			return TagInfo{}, err
		}
		color = &c
	}
	var newName *string
	if name != nil {
		n, err := cleanTagName(*name)
		if err != nil {
			return TagInfo{}, err
		}
		newName = &n
	}
	var t TagInfo
	err = pool.QueryRow(ctx, `update tags set name = coalesce($2, name), color = case when $3::text is null then color else nullif($3, '') end where id = $1
returning id, name, coalesce(color, ''), created_at`, id, newName, color).Scan(&t.ID, &t.Name, &t.Color, &t.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return TagInfo{}, ErrTagNotFound
	case isUnique(err):
		return TagInfo{}, ErrTagExists
	case err != nil:
		return TagInfo{}, err
	}
	err = pool.QueryRow(ctx, `select count(*) from content_tags ct join contents c on c.id = ct.content_id where ct.tag_id = $1 and c.state <> 'removed'`, id).Scan(&t.Count)
	return t, err
}

// DeleteTag removes a tag and takes it off every message. It cannot be undone, which is why the interface asks first.
func (s *Service) DeleteTag(ctx context.Context, userID, id int64) error {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, `delete from tags where id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTagNotFound
	}
	return nil
}

// loadTags fills the Tags of the hits: the names of the tags each carries.
func loadTags(ctx context.Context, pool *pgxpool.Pool, hits []Hit) error {
	if len(hits) == 0 {
		return nil
	}
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	rows, err := pool.Query(ctx, `select ct.content_id, array_agg(t.name order by lower(t.name))
from content_tags ct join tags t on t.id = ct.tag_id where ct.content_id = any($1::bigint[]) group by ct.content_id`, ids)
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
	noted, err := pool.Query(ctx, `select content_id from notes where content_id = any($1::bigint[])`, ids)
	if err != nil {
		return err
	}
	defer noted.Close()
	hasNote := map[int64]bool{}
	for noted.Next() {
		var id int64
		if err := noted.Scan(&id); err != nil {
			return err
		}
		hasNote[id] = true
	}
	if err := noted.Err(); err != nil {
		return err
	}
	for i := range hits {
		hits[i].Tags = byID[hits[i].ID]
		hits[i].HasNote = hasNote[hits[i].ID]
	}
	return nil
}
