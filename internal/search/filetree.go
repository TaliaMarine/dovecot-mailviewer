package search

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// The file browser (docs/spec/15): a virtual file system over the attachments of the person's mail. A directory is never a row of its own:
// it is a path in one of several roots, and every directory is also a search (its Query), so that selecting "this directory" for a bulk
// action or an export is selecting a query. Both the directory tree and the files in a directory are computed by the same planner as a
// search, with the person's own query composed in, so the Ignore choke point and an agent token's restrictions hold without new code.
//
// Slice 1: labels are the existing tags, put on messages; a file is in the directory of every tag on any message that carried it.

// The roots of the file browser.
const (
	RootLabel  = "label"  // the tag hierarchy: Clients, then Clients/Acme
	RootPerson = "person" // the sender's domain, then the sender's address
	RootFolder = "folder" // the mailbox hierarchy
	RootDate   = "date"   // the year, then the month the message arrived (UTC)
	RootType   = "type"   // the kind of file, then its extension
)

// FileRoots lists the roots in the order a screen shows them.
var FileRoots = []string{RootLabel, RootPerson, RootFolder, RootDate, RootType}

// The pseudo directories. They are reserved words of the tree, not tags and not folders.
const (
	NoLabelDir = "(no label)" // label root: files whose messages carry no tag
	NoExtDir   = "(none)"     // type root: files whose name has no extension
)

// maxFilePath is how deep a path may be. Tags nest 6 deep (TAG-1); folders may nest deeper.
const maxFilePath = 12

// Errors.
var (
	// ErrFileRoot means a root that the file browser does not have.
	ErrFileRoot = errors.New("search: the file browser has no such root")
	// ErrFilePath means a path that cannot be a directory: empty parts, a part with a slash in a label path, or too deep.
	ErrFilePath = errors.New("search: that is not a path in the file browser")
	// ErrFilesIgnored means the query asked for the Ignored view, which the file browser never shows.
	ErrFilesIgnored = errors.New("search: the file browser does not show ignored mail")
)

// Dir is a directory of the file browser: a child of the path that was asked for.
type Dir struct {
	Name  string   // the last part of the path, as it is shown
	Title string   // a friendlier name when there is one (the sender's name for an address), else empty
	Path  []string // the whole path, root not included
	// Files are the distinct files (by SHA-256) in the whole subtree, and Messages the distinct messages that carried them, both for the
	// query the person has on screen.
	Files       int
	Messages    int
	HasChildren bool
	// Pseudo is a directory that is not part of the hierarchy itself: "(no label)".
	Pseudo bool
	// Query is the search that selects the messages of the subtree: tag:"Clients/Acme/*", from:@acme.be, in:"Projects/Q4", date:2025-03.
	// It is empty for a directory that cannot be written as a search. It selects the messages of the directory, with or without
	// attachments (add has:attachment for those that carry files).
	Query string
	// QueryExact says the Query selects exactly the messages of the directory. It is false where the directory is a kind of file, which the
	// search language says by type and extension terms that are close to, but not the same as, the way files are sorted into kinds.
	QueryExact bool
}

// FilePath is where a file is in one root: a path that "show in folder" can open.
type FilePath struct {
	Root string
	Path []string
}

// FileItem is one file of a directory: the shelf's item and what the file browser adds to it.
type FileItem struct {
	ShelfItem
	// Labels are the tags of the newest message that carried the file.
	Labels []string
	// Preview is how the file can be shown in place: "image", "pdf", "text" or "none".
	Preview string
	// Paths are the directories the newest message that carried the file puts it in, for "show in folder": one per label, and one in each other
	// root. The file is in other directories too, by its other messages.
	Paths []FilePath
}

// FilesParams is a request for the files of a directory.
type FilesParams struct {
	Query     string // which messages, in the search language; empty is all shown mail
	Recursive bool   // include the whole subtree and not only the files that sit directly in the directory
	Sort      string // "recent" (default), "size" or "copies"
	Limit     int    // 1 to 200, default 50
	Cursor    string // the Next of the page before
}

// FilesPage is a page of files.
type FilesPage struct {
	Items   []FileItem
	Total   int // distinct files in the directory for this request, in all pages
	Pending int // messages whose attachments are still to be read, and so not listed yet
	Next    string
}

func validFileRoot(root string) error {
	for _, r := range FileRoots {
		if r == root {
			return nil
		}
	}
	return ErrFileRoot
}

func cleanFilePath(root string, path []string) error {
	if len(path) > maxFilePath {
		return ErrFilePath
	}
	for _, p := range path {
		if p == "" || len(p) > 512 || root == RootLabel && strings.Contains(p, "/") {
			return ErrFilePath
		}
	}
	return nil
}

// fileScope reads the query the person has on screen. The file browser never shows the Ignored view.
func (s *Service) fileScope(text string) (query.Node, error) {
	root, err := s.parseOptional(text)
	if err != nil {
		return nil, err
	}
	if mentionsIgnored(root, true) {
		return nil, ErrFilesIgnored
	}
	return root, nil
}

// both is the person's query and a directory's predicate together, as one AND. The terms of the person's query stay at the top level
// (so ext:pdf still chooses which files are listed, as in the shelf), and a query that is an OR or a group is one operand.
func both(root query.Node, extra query.Node) query.Node {
	switch {
	case root == nil:
		return extra
	case extra == nil:
		return root
	}
	if and, ok := root.(*query.And); ok {
		kids := append(append([]query.Node{}, and.Children...), extra)
		return &query.And{Children: kids, At: and.At}
	}
	return &query.And{Children: []query.Node{root, extra}}
}

func field(name, value string, quoted bool) *query.Field {
	return &query.Field{Name: name, Value: value, Quoted: quoted}
}

// text writes a predicate as a search, or "" when there is none.
func text(n query.Node) string {
	if n == nil {
		return ""
	}
	return query.Query{V: query.Version, Root: n}.String()
}

// dirSel is which rows of the shelf a directory holds: a predicate on the messages, and a filter on the files.
type dirSel struct {
	node   query.Node
	filter ShelfFilter
	none   bool // nothing can sit here (a directory that only holds directories)
}

var noFiles = dirSel{none: true}

// mailboxRef is a folder of the person's, split into its parts.
type mailboxRef struct {
	name  string
	parts []string
}

func (s *Service) mailboxRefs(ctx context.Context, pool pooler) ([]mailboxRef, error) {
	rows, err := pool.Query(ctx, `select name, coalesce(nullif(delimiter, ''), '/') from mailboxes where not excluded order by name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mailboxRef
	for rows.Next() {
		var name, delim string
		if err := rows.Scan(&name, &delim); err != nil {
			return nil, err
		}
		out = append(out, mailboxRef{name: name, parts: strings.Split(name, delim)})
	}
	return out, rows.Err()
}

// folderNames are the folders at a path (recursive: and below it), by name. With forQuery, the folders that the language reads as
// something else (in:any, in:ignored) are left out: they cannot be named by a search, and in:ignored would open the Ignored view.
func folderNames(refs []mailboxRef, path []string, recursive, forQuery bool) []string {
	var out []string
	for _, m := range refs {
		if len(m.parts) < len(path) || !recursive && len(m.parts) != len(path) {
			continue
		}
		ok := true
		for i, p := range path {
			if !strings.EqualFold(m.parts[i], p) {
				ok = false
				break
			}
		}
		if lower := strings.ToLower(m.name); ok && (!forQuery || lower != "any" && lower != "ignored") {
			out = append(out, m.name)
		}
	}
	return out
}

// foldersNode writes a set of folders as one predicate: in:"A" OR in:"A/B". It is the Query of a folder directory.
func foldersNode(names []string) query.Node {
	switch len(names) {
	case 0:
		return nil
	case 1:
		return field("in", names[0], true)
	}
	kids := make([]query.Node, len(names))
	for i, n := range names {
		kids[i] = field("in", n, true)
	}
	return &query.Group{Child: &query.Or{Children: kids}}
}

// selector says which rows of the shelf a directory holds. Recursive takes the whole subtree; otherwise only what sits directly in it.
func (s *Service) selector(ctx context.Context, pool pooler, root string, path []string, recursive bool) (dirSel, error) {
	everything := dirSel{}
	if len(path) == 0 {
		if recursive {
			return everything, nil
		}
		return noFiles, nil
	}
	switch root {
	case RootLabel:
		if len(path) == 1 && path[0] == NoLabelDir {
			return dirSel{node: &query.Not{Child: field("has", "tag", false)}}, nil
		}
		name := strings.Join(path, "/")
		if recursive {
			return dirSel{node: field("tag", name+"/*", true)}, nil
		}
		return dirSel{node: field("tag", name, true)}, nil
	case RootPerson:
		switch {
		case len(path) == 1 && recursive:
			return dirSel{node: field("from", "@"+strings.ToLower(path[0]), false)}, nil
		case len(path) == 2:
			return dirSel{node: field("from", strings.ToLower(path[1]), false)}, nil
		}
		return noFiles, nil
	case RootDate:
		period := path[0]
		if len(path) == 2 {
			period += "-" + path[1]
		} else if len(path) > 2 || !recursive {
			return noFiles, nil
		}
		if _, _, ok := day(period); !ok || len(path[0]) != 4 || len(path) == 2 && len(path[1]) != 2 {
			return noFiles, nil
		}
		return dirSel{node: field("date", period, false)}, nil
	case RootType:
		kind := path[0]
		if !inList(ShelfKinds, kind) || len(path) > 2 || len(path) == 1 && !recursive {
			return noFiles, nil
		}
		f := ShelfFilter{Kind: kind}
		if len(path) == 2 {
			if path[1] == NoExtDir {
				f.noExt = true
			} else if f.Ext = strings.ToLower(path[1]); f.check() != nil {
				return noFiles, nil
			}
		}
		return dirSel{filter: f}, nil
	case RootFolder:
		refs, err := s.mailboxRefs(ctx, pool)
		if err != nil {
			return dirSel{}, err
		}
		// The folders are a filter on the files' messages and not a search: one lookup of the folders' messages, and not one for each of them.
		names := folderNames(refs, path, recursive, false)
		if len(names) == 0 {
			return noFiles, nil
		}
		return dirSel{filter: ShelfFilter{mailboxes: strings.Join(names, "\x1f")}}, nil
	}
	return dirSel{}, ErrFileRoot
}

// dirRow is one child directory as the database counts it.
type dirRow struct {
	key, title string
	files      int
	messages   int
	deeper     bool
}

// Dirs lists the child directories of a path in a root, each with how many distinct files are in its whole subtree. The counts are for the
// query the person has on screen (empty: all shown mail), planned like a search, so ignored mail is in no count and a token's
// restrictions apply. The children are in natural order by name, with "(no label)" last.
func (s *Service) Dirs(ctx context.Context, userID int64, root string, path []string, q string) ([]Dir, error) {
	if err := validFileRoot(root); err != nil {
		return nil, err
	}
	if err := cleanFilePath(root, path); err != nil {
		return nil, err
	}
	node, err := s.fileScope(q)
	if err != nil {
		return nil, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	cte, c, err := s.rowsCTEd(ctx, userID, node, ShelfFilter{}, "", root == RootType)
	if err != nil {
		return nil, err
	}
	var refs []mailboxRef
	if root == RootFolder {
		if refs, err = s.mailboxRefs(ctx, pool); err != nil {
			return nil, err
		}
	}

	var stmt string
	switch root {
	case RootLabel:
		cond, start := "true", "1"
		if len(path) > 0 {
			prefix := strings.Join(path, "/")
			cond = "lower(t.name) like lower(" + c.arg(escapeLike(prefix)+"/%") + ")"
			start = "char_length(" + c.arg(prefix) + ") + 2"
		}
		stmt = fmt.Sprintf(`with %s,
s as (
  select r.sha256, r.content_id, x.rest
  from r join content_tags ct on ct.content_id = r.content_id join tags t on t.id = ct.tag_id
  cross join lateral (select substr(t.name, %s) as rest) x
  where %s
)
select lower(split_part(rest, '/', 1)), min(split_part(rest, '/', 1)), '', count(distinct sha256), count(distinct content_id), bool_or(position('/' in rest) > 0)
from s where rest <> '' group by 1`, cte, start, cond)
	case RootPerson:
		switch len(path) {
		case 0:
			stmt = fmt.Sprintf(`with %s
select r.from_domain, r.from_domain, '', count(distinct r.sha256), count(distinct r.content_id), true
from r where coalesce(r.from_domain, '') <> '' group by 1`, cte)
		case 1:
			stmt = fmt.Sprintf(`with %s
select lower(r.from_addr), lower(r.from_addr),
  coalesce((select n.from_name from contents n where n.id = (array_agg(r.content_id order by r.received_at desc, r.content_id desc))[1]), ''),
  count(distinct r.sha256), count(distinct r.content_id), false
from r where r.from_domain = lower(%s) and coalesce(r.from_addr, '') <> '' group by 1`, cte, c.arg(path[0]))
		}
	case RootDate:
		switch len(path) {
		case 0:
			stmt = fmt.Sprintf(`with %s
select to_char(r.received_at at time zone 'UTC', 'YYYY'), to_char(r.received_at at time zone 'UTC', 'YYYY'), '', count(distinct r.sha256), count(distinct r.content_id), true
from r group by 1`, cte)
		case 1:
			stmt = fmt.Sprintf(`with %s
select to_char(r.received_at at time zone 'UTC', 'MM'), to_char(r.received_at at time zone 'UTC', 'MM'), '', count(distinct r.sha256), count(distinct r.content_id), false
from r where to_char(r.received_at at time zone 'UTC', 'YYYY') = %s group by 1`, cte, c.arg(path[0]))
		}
	case RootType:
		switch len(path) {
		case 0:
			stmt = fmt.Sprintf(`with %s
select r.kind, r.kind, '', count(distinct r.sha256), count(distinct r.content_id), true from r group by 1`, cte)
		case 1:
			stmt = fmt.Sprintf(`with %s
select coalesce(r.ext, ''), coalesce(r.ext, ''), '', count(distinct r.sha256), count(distinct r.content_id), false
from r where r.kind = %s group by 1`, cte, c.arg(path[0]))
		}
	case RootFolder:
		// A copy of the message in each folder puts its files in each of them; the folder's own parts are split by its delimiter.
		n := len(path)
		stmt = fmt.Sprintf(`with %s,
f as (
  select r.sha256, r.content_id, string_to_array(m.name, coalesce(nullif(m.delimiter, ''), '/')) as a
  from r join message_locations l on l.content_id = r.content_id and l.expunged_at is null
  join mailboxes m on m.id = l.mailbox_id and not m.excluded
)
select lower(a[%[2]d + 1]), min(a[%[2]d + 1]), '', count(distinct sha256), count(distinct content_id), bool_or(cardinality(a) > %[2]d + 1)
from f where cardinality(a) > %[2]d and lower(array_to_string(a[1:%[2]d], E'\x1f')) = lower(%[3]s) group by 1`, cte, n, c.arg(strings.Join(path, "\x1f")))
	}
	var rows []dirRow
	if stmt != "" {
		res, err := pool.Query(ctx, stmt, c.args...)
		if err != nil {
			return nil, err
		}
		defer res.Close()
		for res.Next() {
			var lowerKey string
			var r dirRow
			if err := res.Scan(&lowerKey, &r.key, &r.title, &r.files, &r.messages, &r.deeper); err != nil {
				return nil, err
			}
			rows = append(rows, r)
		}
		if err := res.Err(); err != nil {
			return nil, err
		}
	}

	dirs := make([]Dir, 0, len(rows)+1)
	for _, r := range rows {
		if r.key == "" && root != RootType {
			continue
		}
		d := Dir{Name: r.key, Title: r.title, Files: r.files, Messages: r.messages, HasChildren: r.deeper}
		d.Path = append(append([]string{}, path...), d.Name)
		if root == RootType && r.key == "" {
			d.Name, d.Path[len(d.Path)-1] = NoExtDir, NoExtDir
		}
		s.dirQuery(&d, root, refs)
		dirs = append(dirs, d)
	}
	if root == RootLabel && len(path) == 0 {
		var files, msgs int
		err := pool.QueryRow(ctx, "with "+cte+" select count(distinct r.sha256), count(distinct r.content_id) from r where not exists "+
			"(select 1 from content_tags ct where ct.content_id = r.content_id)", c.args...).Scan(&files, &msgs)
		if err != nil {
			return nil, err
		}
		if files > 0 {
			dirs = append(dirs, Dir{Name: NoLabelDir, Path: []string{NoLabelDir}, Files: files, Messages: msgs, Pseudo: true,
				Query: text(&query.Not{Child: field("has", "tag", false)}), QueryExact: true})
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool {
		if dirs[i].Pseudo != dirs[j].Pseudo {
			return dirs[j].Pseudo
		}
		return naturalLess(dirs[i].Name, dirs[j].Name)
	})
	return dirs, nil
}

// kindQueries say a kind of file in the language, as near as it goes: the language sorts by type and extension terms, the shelf by a rule
// that also puts the first match first. They select the messages that have a file of the kind.
var kindQueries = map[string][]query.Node{
	"pdf":          {field("has", "pdf", false)},
	"image":        {field("has", "image", false)},
	"spreadsheet":  exts("xls", "xlsx", "xlsm", "ods", "csv", "tsv"),
	"presentation": exts("ppt", "pptx", "odp", "key"),
	"document":     append(exts("doc", "docx", "odt", "rtf", "txt", "md", "pages", "epub"), field("mime", "text/plain", false)),
	"archive":      append(exts("zip", "gz", "tgz", "7z", "rar", "tar", "bz2", "xz"), field("mime", "*/*zip*", false)),
	"media":        {field("mime", "audio/*", false), field("mime", "video/*", false)},
	"other":        {field("has", "attachment", false)},
}

func exts(list ...string) []query.Node {
	out := make([]query.Node, len(list))
	for i, e := range list {
		out[i] = field("ext", e, false)
	}
	return out
}

// dirQuery writes the search that selects the messages of a directory's subtree.
func (s *Service) dirQuery(d *Dir, root string, refs []mailboxRef) {
	d.QueryExact = true
	switch root {
	case RootLabel:
		d.Query = text(field("tag", strings.Join(d.Path, "/")+"/*", true))
	case RootPerson:
		if len(d.Path) == 1 {
			d.Query = text(field("from", "@"+strings.ToLower(d.Path[0]), false))
		} else {
			d.Query = text(field("from", strings.ToLower(d.Path[1]), false))
		}
	case RootDate:
		d.Query = text(field("date", strings.Join(d.Path, "-"), false))
	case RootFolder:
		d.Query = text(foldersNode(folderNames(refs, d.Path, true, true)))
		d.QueryExact = d.Query != ""
	case RootType:
		d.QueryExact = false
		if len(d.Path) == 2 {
			if d.Path[1] != NoExtDir {
				d.Query = text(field("ext", d.Path[1], false))
			}
			return
		}
		kids := kindQueries[d.Path[0]]
		switch len(kids) {
		case 0:
		case 1:
			d.Query = text(kids[0])
		default:
			d.Query = text(&query.Group{Child: &query.Or{Children: kids}})
		}
	}
	if len(d.Query) > MaxQueryBytes {
		d.Query, d.QueryExact = "", false // a search this long is not one a person may run or stage
	}
}

// Files lists the files that sit directly in a directory, or in its whole subtree with Recursive, newest first by default. The files are
// the shelf's: one item for each distinct file (by SHA-256), however many messages carried it, chosen by the same planner as a search, so
// ignored mail and a token's restrictions hold. A path that is no directory has no files.
func (s *Service) Files(ctx context.Context, userID int64, root string, path []string, p FilesParams) (FilesPage, error) {
	out := FilesPage{Items: []FileItem{}}
	if err := validFileRoot(root); err != nil {
		return out, err
	}
	if err := cleanFilePath(root, path); err != nil {
		return out, err
	}
	qroot, err := s.fileScope(p.Query)
	if err != nil {
		return out, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return out, err
	}
	dir, err := s.selector(ctx, pool, root, path, p.Recursive)
	if err != nil {
		return out, err
	}
	if dir.none {
		if _, ok := shelfSorts[orDefault(p.Sort, "recent")]; !ok {
			return out, ErrShelfFilter
		}
		return out, nil
	}
	node := both(qroot, dir.node)
	if mentionsIgnored(node, true) {
		return out, ErrFilesIgnored
	}
	page, err := s.shelfOf(ctx, userID, node, ShelfParams{Filter: dir.filter, Sort: p.Sort, Limit: p.Limit, Cursor: p.Cursor}, false)
	if err != nil {
		return out, err
	}
	out.Total, out.Pending, out.Next = page.Total, page.Pending, page.Next
	out.Items = make([]FileItem, len(page.Items))
	for i, it := range page.Items {
		out.Items[i] = FileItem{ShelfItem: it, Preview: PreviewKind(it.Mime, it.Ext), Labels: []string{}}
	}
	if err := s.fileHints(ctx, pool, out.Items); err != nil {
		return FilesPage{}, err
	}
	return out, nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// fileHints fills the labels of the newest message of each file, and where that message puts the file in each root.
func (s *Service) fileHints(ctx context.Context, pool pooler, items []FileItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, len(items))
	boxes := make([]string, 0, len(items))
	for i, it := range items {
		ids[i] = it.Latest.ID
		if it.Latest.Mailbox != "" {
			boxes = append(boxes, it.Latest.Mailbox)
		}
	}
	rows, err := pool.Query(ctx, `select ct.content_id, array_agg(t.name order by lower(t.name))
from content_tags ct join tags t on t.id = ct.tag_id where ct.content_id = any($1::bigint[]) group by ct.content_id`, ids)
	if err != nil {
		return err
	}
	labels := map[int64][]string{}
	for rows.Next() {
		var id int64
		var names []string
		if err := rows.Scan(&id, &names); err != nil {
			rows.Close()
			return err
		}
		labels[id] = names
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	delims := map[string]string{}
	drows, err := pool.Query(ctx, `select name, coalesce(nullif(delimiter, ''), '/') from mailboxes where name = any($1::text[])`, boxes)
	if err != nil {
		return err
	}
	defer drows.Close()
	for drows.Next() {
		var name, delim string
		if err := drows.Scan(&name, &delim); err != nil {
			return err
		}
		delims[name] = delim
	}
	if err := drows.Err(); err != nil {
		return err
	}

	for i := range items {
		it := &items[i]
		if l := labels[it.Latest.ID]; len(l) > 0 {
			it.Labels = l
		}
		var paths []FilePath
		for _, l := range it.Labels {
			paths = append(paths, FilePath{RootLabel, strings.Split(l, "/")})
		}
		if len(it.Labels) == 0 {
			paths = append(paths, FilePath{RootLabel, []string{NoLabelDir}})
		}
		if at := strings.LastIndexByte(it.Latest.FromAddr, '@'); at > 0 && at < len(it.Latest.FromAddr)-1 {
			paths = append(paths, FilePath{RootPerson, []string{strings.ToLower(it.Latest.FromAddr[at+1:]), strings.ToLower(it.Latest.FromAddr)}})
		}
		if box := it.Latest.Mailbox; box != "" {
			d := delims[box]
			if d == "" {
				d = "/"
			}
			paths = append(paths, FilePath{RootFolder, strings.Split(box, d)})
		}
		at := it.Latest.ReceivedAt.UTC()
		paths = append(paths, FilePath{RootDate, []string{at.Format("2006"), at.Format("01")}})
		ext := it.Ext
		if ext == "" {
			ext = NoExtDir
		}
		paths = append(paths, FilePath{RootType, []string{it.Kind, ext}})
		it.Paths = paths
	}
	return nil
}

// PreviewKind says how a file can be shown in place, from its type and extension as the mail declared them: "image" (a picture an <img> may
// draw), "pdf", "text" (shown as text, never as markup), or "none". Nothing that a browser could run is ever shown: not SVG, HTML or a script.
func PreviewKind(mime, ext string) string {
	mime = strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	ext = strings.ToLower(ext)
	if noPreview[ext] {
		return "none"
	}
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return "image"
	case "application/pdf":
		return "pdf"
	case "text/plain", "text/csv", "text/tab-separated-values", "text/markdown", "text/x-markdown", "application/json", "application/xml", "text/xml",
		"application/x-yaml", "application/yaml", "text/yaml", "application/toml":
		return "text"
	}
	switch ext {
	case "png", "jpg", "jpeg", "gif", "webp", "bmp":
		if mime == "" || mime == "application/octet-stream" || strings.HasPrefix(mime, "image/") {
			return "image"
		}
	case "pdf":
		if mime == "" || mime == "application/octet-stream" || mime == "application/x-pdf" {
			return "pdf"
		}
	case "txt", "csv", "tsv", "json", "xml", "md", "markdown", "log", "yaml", "yml", "toml", "ini", "cfg", "conf", "sql", "sh", "go", "py", "rb", "java", "c", "h", "cpp", "hpp",
		"cs", "rs", "ts", "tsx", "jsx", "php", "pl", "swift", "kt", "css", "tex", "ics", "vcf", "eml":
		if mime == "" || mime == "application/octet-stream" || strings.HasPrefix(mime, "text/") {
			return "text"
		}
	}
	return "none"
}

// noPreview are the extensions of what runs, or may run, and is never previewed (docs/spec/15 §6.1): programs, scripts and macro-enabled
// documents, and the markup a browser would run.
var noPreview = map[string]bool{
	"exe": true, "dll": true, "msi": true, "js": true, "mjs": true, "vbs": true, "bat": true, "cmd": true, "ps1": true, "lnk": true, "scr": true,
	"docm": true, "xlsm": true, "pptm": true, "jar": true, "com": true, "html": true, "htm": true, "xhtml": true, "svg": true, "svgz": true, "hta": true,
}

// naturalLess orders names as a person does: not case-sensitive, and a run of digits by its value (2 before 10).
func naturalLess(a, b string) bool {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na, nb := strings.TrimLeft(string(ra[si:i]), "0"), strings.TrimLeft(string(rb[sj:j]), "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		if ra[i] != rb[j] {
			return ra[i] < rb[j]
		}
		i++
		j++
	}
	if len(ra)-i != len(rb)-j {
		return len(ra)-i < len(rb)-j
	}
	return a < b
}
