package search

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// pooler is what the shelf needs of a connection pool.
type pooler interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// The attachment shelf (docs/spec/06 §7): every attachment of the messages a query selects, the same file shown once however many
// times it was sent ("this PDF was sent 7 times in 4 threads"). Files are the same when the SHA-256 of their bytes is (migration
// 00017; the text pass computes it, and never stores the bytes). Which messages count comes from the planner, so ignored mail never
// shows: the shelf selects messages with the same conditions as a search and only then looks at their attachments.

// Errors.
var (
	// ErrShelfCursor means a page cursor that this shelf did not give out.
	ErrShelfCursor = errors.New("search: that page cursor is not one the shelf gave")
	// ErrShelfFilter means a filter value that the shelf does not know.
	ErrShelfFilter = errors.New("search: unknown shelf filter")
	// ErrShelfSHA means something that is not the SHA-256 of a file, as 64 hexadecimal characters.
	ErrShelfSHA = errors.New("search: a file is named by its SHA-256, 64 hexadecimal characters")
)

// The kinds the shelf sorts files into, and the size classes. They are fixed words: the interface translates them.
var (
	ShelfKinds = []string{"image", "pdf", "document", "spreadsheet", "presentation", "archive", "media", "other"}
	ShelfSizes = []string{"tiny", "small", "medium", "large"} // under 100 KB, under 1 MB, under 10 MB, more
)

// extOf is the lower-case extension of a file name, or null.
const extOf = `lower(substring(at.filename from '\.([A-Za-z0-9]{1,10})$'))`

// kindOf is the kind of a file, from its type and its extension (ext is the column of the lateral join below).
const kindOf = `case
  when at.mime ilike 'image/%' or e.ext in ('png','jpg','jpeg','gif','webp','bmp','tif','tiff','heic','svg') then 'image'
  when at.mime = 'application/pdf' or e.ext = 'pdf' then 'pdf'
  when e.ext in ('xls','xlsx','xlsm','ods','csv','tsv') then 'spreadsheet'
  when e.ext in ('ppt','pptx','odp','key') then 'presentation'
  when e.ext in ('doc','docx','odt','rtf','txt','md','pages','epub') or at.mime = 'text/plain' then 'document'
  when e.ext in ('zip','gz','tgz','7z','rar','tar','bz2','xz') or at.mime ilike '%zip%' then 'archive'
  when at.mime ilike 'audio/%' or at.mime ilike 'video/%' then 'media'
  else 'other' end`

// sizeClass is the size class of a file.
const sizeClass = `case when at.size_bytes < 102400 then 'tiny' when at.size_bytes < 1048576 then 'small' when at.size_bytes < 10485760 then 'medium' else 'large' end`

// ShelfFilter narrows the shelf by what its facets show. Empty fields filter nothing.
type ShelfFilter struct {
	Kind   string // one of ShelfKinds
	Ext    string // an extension, without the dot
	Size   string // one of ShelfSizes
	Sender string // an address
	Year   int    // the year the carrying message arrived (UTC)
	Name   string // part of the file name

	// Set by the file browser only: files with no extension (its "(none)" directory), and files of messages that have a copy in one of
	// these folders, by exact name.
	noExt     bool
	mailboxes string // exact folder names, joined by \x1f (a string, so that a filter stays comparable)
}

// ShelfParams is a request for the shelf.
type ShelfParams struct {
	Query  string // which messages, in the search language; empty is all of them
	Filter ShelfFilter
	Sort   string // "recent" (default), "size" or "copies"
	Limit  int    // 1 to 200, default 50
	Cursor string // the Next of the page before
}

// ShelfMessage is a message that carried a file.
type ShelfMessage struct {
	ID          int64
	ThreadID    int64
	Subject     string
	FromName    string
	FromAddr    string
	ReceivedAt  time.Time
	Index       int    // the attachment's number in the message: GET /messages/{id}/attachments/{index}
	Filename    string // what this message called it
	Mailbox     string
	UID         uint32
	UIDValidity uint32
}

// ShelfItem is one file, however many times it was sent.
type ShelfItem struct {
	SHA256   string // hex
	Filename string // the name on the newest copy
	Names    []string
	Mime     string
	Kind     string
	Ext      string
	Size     int64
	Copies   int // messages that carried it
	Threads  int // conversations those messages are in
	FirstAt  time.Time
	LastAt   time.Time
	Latest   ShelfMessage // the newest message that carried it
}

// FacetValue is a value of a facet and how many files have it.
type FacetValue struct {
	Key   string
	Count int
}

// ShelfFacets count the files of the shelf by what a person can filter on. Each counts the files as if its own filter were off.
type ShelfFacets struct {
	Kinds   []FacetValue
	Exts    []FacetValue
	Sizes   []FacetValue
	Senders []FacetValue
	Years   []FacetValue
}

// ShelfPage is a page of the shelf.
type ShelfPage struct {
	Items   []ShelfItem
	Total   int // files (not copies) the shelf holds for this request
	Pending int // messages whose attachments are still to be read, and so not on the shelf yet
	Facets  ShelfFacets
	Next    string // the cursor of the next page; empty at the end
}

// shelfSorts are the orders of the shelf: the aggregate that orders, and how its cursor value is read.
var shelfSorts = map[string]struct {
	expr string
	time bool
}{
	"recent": {"max(r.received_at)", true},
	"size":   {"max(r.size_bytes)", false},
	"copies": {"count(distinct r.content_id)", false},
}

// rowsCTE is the CTE of the files of the selected messages. The conditions come from the query and the filter, except the facet
// being counted, which counts with its own filter off (omit).
func (s *Service) rowsCTE(ctx context.Context, userID int64, root query.Node, f ShelfFilter, omit string) (string, *compiler, error) {
	return s.rowsCTEd(ctx, userID, root, f, omit, true)
}

// rowsCTEd is rowsCTE that says whether the rows carry their kind, extension and size class (ext, kind and size_class). Working them
// out costs more than all the rest of the statement, so a caller that does not filter or count by them leaves them out.
func (s *Service) rowsCTEd(ctx context.Context, userID int64, root query.Node, f ShelfFilter, omit string, derived bool) (string, *compiler, error) {
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	where, c, err := whereOf(root, s.clock(), sc, viewOf(root))
	if err != nil {
		return "", nil, err
	}
	conds, err := c.rowTerms(root)
	if err != nil {
		return "", nil, err
	}
	if f.Kind != "" && omit != "kind" {
		conds = append(conds, "x.kind = "+c.arg(f.Kind))
	}
	if f.Ext != "" && omit != "ext" {
		conds = append(conds, "e.ext = "+c.arg(f.Ext))
	}
	if f.noExt && omit != "ext" {
		conds = append(conds, "e.ext is null")
	}
	if f.mailboxes != "" {
		conds = append(conds, "s.id in (select l.content_id from message_locations l join mailboxes m on m.id = l.mailbox_id "+
			"where l.expunged_at is null and not m.excluded and m.name = any(string_to_array("+c.arg(f.mailboxes)+"::text, E'\\x1f')))")
	}
	if f.Size != "" && omit != "size" {
		conds = append(conds, "x.size_class = "+c.arg(f.Size))
	}
	if f.Sender != "" && omit != "sender" {
		conds = append(conds, "lower(s.from_addr) = "+c.arg(strings.ToLower(f.Sender)))
	}
	if f.Year != 0 && omit != "year" {
		conds = append(conds, "extract(year from s.received_at at time zone 'UTC') = "+c.arg(int64(f.Year)))
	}
	if f.Name != "" {
		conds = append(conds, "at.filename ilike "+c.arg("%"+escapeLike(f.Name)+"%"))
	}
	extra := ""
	for _, cond := range conds {
		extra += " and (" + cond + ")"
	}
	derivedCols, laterals := "", ""
	if derived {
		// offset 0 keeps the planner from writing the extension into the kind at every place it is read
		derivedCols = ", x.kind, e.ext, x.size_class"
		laterals = fmt.Sprintf(`
  cross join lateral (select %s as ext offset 0) e
  cross join lateral (select %s as kind, %s as size_class offset 0) x`, extOf, kindOf, sizeClass)
	}
	cte := fmt.Sprintf(`sel as (
  select c.id, coalesce(c.thread_id, -c.id) as tk, c.received_at, c.from_addr, c.from_domain
  from contents c where c.has_attachments and %s and %s
),
-- materialized: whoever reads the rows decides nothing about how they are found, so that a join of theirs cannot be planned into the middle of it
r as materialized (
  select at.sha256, at.content_id, at.idx, at.filename, at.size_bytes, s.tk, s.received_at, s.from_addr, s.from_domain%s
  from attachments at join sel s on s.id = at.content_id%s
  where at.sha256 is not null%s
)`, where, visible, derivedCols, laterals, extra)
	return cte, c, nil
}

// derived says the filter reads the kind, extension or size class of the files.
func (f ShelfFilter) derived() bool { return f.Kind != "" || f.Ext != "" || f.Size != "" || f.noExt }

func (f ShelfFilter) check() error {
	if f.Kind != "" && !inList(ShelfKinds, f.Kind) || f.Size != "" && !inList(ShelfSizes, f.Size) {
		return ErrShelfFilter
	}
	if f.Ext != "" && (len(f.Ext) > 10 || strings.Trim(strings.ToLower(f.Ext), "abcdefghijklmnopqrstuvwxyz0123456789") != "") {
		return ErrShelfFilter
	}
	return nil
}

func inList(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// cursorOf writes the cursor of the file after which the next page starts.
func cursorOf(sortName string, sortValue int64, sha string) string {
	return sortName + "." + strconv.FormatInt(sortValue, 10) + "." + sha
}

// readCursor reads a cursor made by cursorOf for this sort.
func readCursor(sortName, cur string) (int64, []byte, error) {
	parts := strings.Split(cur, ".")
	if len(parts) != 3 || parts[0] != sortName {
		return 0, nil, ErrShelfCursor
	}
	v, err := strconv.ParseInt(parts[1], 10, 64)
	sha, err2 := hex.DecodeString(parts[2])
	if err != nil || err2 != nil || len(sha) != 32 {
		return 0, nil, ErrShelfCursor
	}
	return v, sha, nil
}

// Shelf lists the files of the messages a query selects, newest first by default. Files that were hashed are listed once, with how
// many messages and conversations carried them.
func (s *Service) Shelf(ctx context.Context, userID int64, p ShelfParams) (ShelfPage, error) {
	root, err := s.parseOptional(p.Query)
	if err != nil {
		return ShelfPage{}, err
	}
	return s.shelfOf(ctx, userID, root, p, true)
}

// shelfOf is Shelf for a query that is parsed already (p.Query is not read), with or without the facets. The file browser builds its
// query as a tree, so that the terms of the person's own query keep their meaning at the top level.
func (s *Service) shelfOf(ctx context.Context, userID int64, root query.Node, p ShelfParams, facets bool) (ShelfPage, error) {
	var out ShelfPage
	if err := p.Filter.check(); err != nil {
		return out, err
	}
	p.Filter.Ext = strings.ToLower(strings.TrimPrefix(p.Filter.Ext, "."))
	if p.Sort == "" {
		p.Sort = "recent"
	}
	so, ok := shelfSorts[p.Sort]
	if !ok {
		return out, ErrShelfFilter
	}
	if p.Limit <= 0 || p.Limit > 200 {
		p.Limit = 50
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return out, err
	}

	// The page.
	cte, c, err := s.rowsCTEd(ctx, userID, root, p.Filter, "", facets || p.Filter.derived())
	if err != nil {
		return out, err
	}
	having := ""
	if p.Cursor != "" {
		v, sha, err := readCursor(p.Sort, p.Cursor)
		if err != nil {
			return out, err
		}
		if so.time {
			having = fmt.Sprintf("having (%s, r.sha256) < (%s, %s)", so.expr, c.arg(time.UnixMicro(v).UTC()), c.arg(sha))
		} else {
			having = fmt.Sprintf("having (%s, r.sha256) < (%s, %s)", so.expr, c.arg(v), c.arg(sha))
		}
	}
	sortVal := so.expr
	if so.time {
		sortVal = "(extract(epoch from " + so.expr + ") * 1000000)::bigint"
	}
	// One pass over the rows: each file's group gives, besides its counts, which copy is the newest (the one that names it and opens it) and
	// the names it went by. The newest copy is then read by its key, so that nothing but the hundred files of the page is looked at twice.
	// The total is counted in the same statement, so that the rows are found once and not twice.
	sql := fmt.Sprintf(`with %s,
g as (
  select r.sha256, %s as sortval, count(distinct r.content_id) as copies, count(distinct r.tk) as threads,
    min(r.received_at) as first_at, max(r.received_at) as last_at, max(r.size_bytes) as size_bytes,
    (array_agg(r.content_id order by r.received_at desc, r.content_id desc, r.idx))[1] as rc,
    (array_agg(r.idx order by r.received_at desc, r.content_id desc, r.idx))[1] as ri,
    array_agg(distinct r.filename) as names
  from r group by r.sha256 %s
  order by %s desc, r.sha256 desc limit %s
)
select g.sha256, g.sortval, g.copies, g.threads, g.first_at, g.last_at, g.size_bytes,
  c.id, at.idx, at.filename, at.mime, x.kind, coalesce(e.ext, ''), c.subject, coalesce(c.from_name, ''), coalesce(c.from_addr, ''), c.received_at,
  coalesce(loc.mailbox, ''), coalesce(loc.uid, 0), coalesce(loc.uidvalidity, 0),
  (select coalesce(array_agg(n order by n), '{}') from (select n from unnest(g.names) n where n <> at.filename order by n limit 5) z),
  c.thread_id,
  (select count(distinct r3.sha256) from r r3)
from g join attachments at on at.content_id = g.rc and at.idx = g.ri
join contents c on c.id = g.rc
cross join lateral (select %s as ext) e
cross join lateral (select %s as kind) x
left join lateral (
  select m.name as mailbox, l.uid, l.uidvalidity
  from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by m.name = 'INBOX' desc, l.internal_date desc limit 1
) loc on true
order by g.sortval desc, g.sha256 desc`, cte, sortVal, having, sortVal, c.arg(int64(p.Limit+1)), extOf, kindOf)
	rows, err := pool.Query(ctx, sql, c.args...)
	if err != nil {
		return out, err
	}
	out.Items = []ShelfItem{}
	var sortVals []int64
	counted := false // the statement gave the total, which it does for every row
	for rows.Next() {
		var it ShelfItem
		var sha []byte
		var sortv int64
		var thread *int64
		var uid, validity int64
		var size int64
		if err := rows.Scan(&sha, &sortv, &it.Copies, &it.Threads, &it.FirstAt, &it.LastAt, &size,
			&it.Latest.ID, &it.Latest.Index, &it.Filename, &it.Mime, &it.Kind, &it.Ext, &it.Latest.Subject, &it.Latest.FromName, &it.Latest.FromAddr, &it.Latest.ReceivedAt,
			&it.Latest.Mailbox, &uid, &validity, &it.Names, &thread, &out.Total); err != nil {
			rows.Close()
			return out, err
		}
		it.SHA256, it.Size, it.Latest.Filename = hex.EncodeToString(sha), size, it.Filename
		it.Latest.UID, it.Latest.UIDValidity = uint32(uid), uint32(validity)
		if thread != nil {
			it.Latest.ThreadID = *thread
		}
		counted = true
		out.Items = append(out.Items, it)
		sortVals = append(sortVals, sortv)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > p.Limit {
		out.Items = out.Items[:p.Limit]
		out.Next = cursorOf(p.Sort, sortVals[p.Limit-1], out.Items[p.Limit-1].SHA256)
	}

	// The totals and the facets are separate statements over the same rows. They run side by side: each one is short, and together they
	// would be a long wait.
	var wg sync.WaitGroup
	errs := make([]error, 7)
	run := func(i int, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = fn()
		}()
	}
	if !counted && p.Cursor != "" { // a page past the last one has no rows to carry the total: count it by itself
		run(0, func() (err error) { out.Total, err = s.shelfCount(ctx, userID, pool, root, p.Filter); return })
	}
	run(1, func() (err error) { out.Pending, err = s.shelfPending(ctx, userID, pool, root); return })
	if facets {
		s.shelfFacets(ctx, userID, pool, root, p.Filter, &out.Facets, run, 2)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return ShelfPage{}, err
		}
	}
	return out, nil
}

// shelfCount is how many files the shelf holds for a request.
func (s *Service) shelfCount(ctx context.Context, userID int64, pool pooler, root query.Node, f ShelfFilter) (int, error) {
	cte, c, err := s.rowsCTEd(ctx, userID, root, f, "", f.derived())
	if err != nil {
		return 0, err
	}
	var n int
	err = pool.QueryRow(ctx, "with "+cte+" select count(distinct sha256) from r", c.args...).Scan(&n)
	return n, err
}

// shelfPending is how many of the selected messages have attachments that are not read yet.
func (s *Service) shelfPending(ctx context.Context, userID int64, pool pooler, root query.Node) (int, error) {
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return 0, err
	}
	where, c, err := whereOf(root, s.clock(), sc, viewOf(root))
	if err != nil {
		return 0, err
	}
	var n int
	err = pool.QueryRow(ctx, "select count(*) from contents c where "+where+" and "+visible+" and c.has_attachments and not c.attachments_read", c.args...).Scan(&n)
	return n, err
}

// shelfFacets counts the files of the shelf by kind, extension, size, sender and year. Each count is started with run, in slots first
// to first+4 of the caller's list of errors.
func (s *Service) shelfFacets(ctx context.Context, userID int64, pool pooler, root query.Node, f ShelfFilter, out *ShelfFacets, run func(int, func() error), first int) {
	each := []struct {
		name  string
		key   string
		order string
		limit int
		into  *[]FacetValue
	}{
		{"kind", "r.kind", "2 desc, 1", 10, &out.Kinds},
		{"ext", "r.ext", "2 desc, 1", 12, &out.Exts},
		{"size", "r.size_class", "2 desc, 1", 10, &out.Sizes},
		{"sender", "lower(r.from_addr)", "2 desc, 1", 10, &out.Senders},
		{"year", "extract(year from r.received_at at time zone 'UTC')::int::text", "1 desc", 30, &out.Years},
	}
	for i, e := range each {
		run(first+i, func() error {
			cte, c, err := s.rowsCTE(ctx, userID, root, f, e.name)
			if err != nil {
				return err
			}
			rows, err := pool.Query(ctx, fmt.Sprintf("with %s select %s as k, count(distinct r.sha256) from r where %s is not null group by 1 order by %s limit %d",
				cte, e.key, e.key, e.order, e.limit), c.args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			vals := []FacetValue{}
			for rows.Next() {
				var v FacetValue
				if err := rows.Scan(&v.Key, &v.Count); err != nil {
					return err
				}
				vals = append(vals, v)
			}
			*e.into = vals
			return rows.Err()
		})
	}
}

// CleanSHA checks the name of a file and returns it as bytes.
func CleanSHA(h string) ([]byte, error) {
	b, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(h)))
	if err != nil || len(b) != 32 {
		return nil, ErrShelfSHA
	}
	return b, nil
}

// ShelfMessages lists the messages that carried a file, newest first: every copy of it that is shown (ignored mail is left out). The
// cursor is the Next of the page before.
func (s *Service) ShelfMessages(ctx context.Context, userID int64, sha string, limit int, cursor string) ([]ShelfMessage, string, error) {
	sum, err := CleanSHA(sha)
	if err != nil {
		return nil, "", err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	where, c, err := whereOf(nil, s.clock(), sc, viewShown)
	if err != nil {
		return nil, "", err
	}
	shaArg := c.arg(sum)
	keyset := ""
	if cursor != "" {
		parts := strings.SplitN(cursor, ".", 2)
		us, err1 := strconv.ParseInt(parts[0], 10, 64)
		id := int64(0)
		var err2 error
		if len(parts) == 2 {
			id, err2 = strconv.ParseInt(parts[1], 10, 64)
		}
		if len(parts) != 2 || err1 != nil || err2 != nil {
			return nil, "", ErrShelfCursor
		}
		keyset = fmt.Sprintf("and (c.received_at, c.id) < (%s, %s)", c.arg(time.UnixMicro(us).UTC()), c.arg(id))
	}
	rows, err := pool.Query(ctx, fmt.Sprintf(`
select c.id, coalesce(c.thread_id, 0), c.subject, coalesce(c.from_name, ''), coalesce(c.from_addr, ''), c.received_at, at.idx, at.filename,
  coalesce(loc.mailbox, ''), coalesce(loc.uid, 0), coalesce(loc.uidvalidity, 0)
from attachments at join contents c on c.id = at.content_id
left join lateral (
  select m.name as mailbox, l.uid, l.uidvalidity from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded order by m.name = 'INBOX' desc, l.internal_date desc limit 1
) loc on true
where at.sha256 = %s and %s and %s %s
order by c.received_at desc, c.id desc, at.idx limit %s`, shaArg, where, visible, keyset, c.arg(int64(limit+1))), c.args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []ShelfMessage{}
	for rows.Next() {
		var m ShelfMessage
		var uid, validity int64
		if err := rows.Scan(&m.ID, &m.ThreadID, &m.Subject, &m.FromName, &m.FromAddr, &m.ReceivedAt, &m.Index, &m.Filename, &m.Mailbox, &uid, &validity); err != nil {
			return nil, "", err
		}
		m.UID, m.UIDValidity = uint32(uid), uint32(validity)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = strconv.FormatInt(last.ReceivedAt.UnixMicro(), 10) + "." + strconv.FormatInt(last.ID, 10)
	}
	return out, next, nil
}
