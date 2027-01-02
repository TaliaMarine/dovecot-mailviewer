package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// FilesService is what the file browser endpoints need (docs/spec/15): the directory tree and the files of a directory.
type FilesService interface {
	Dirs(ctx context.Context, userID int64, root string, path []string, q string) ([]search.Dir, error)
	Files(ctx context.Context, userID int64, root string, path []string, p search.FilesParams) (search.FilesPage, error)
}

// FileDir is a directory of the file browser.
type FileDir struct {
	Name        string   `json:"name" doc:"The last part of the path, as it is shown. Directories are in natural order by name (2 before 10, not case-sensitive), and the pseudo directory \"(no label)\" is last."`
	Title       string   `json:"title,omitempty" doc:"A friendlier name when there is one: the sender's name for an address in the person root."`
	Path        []string `json:"path" nullable:"false" doc:"The whole path of the directory in its root, one item for each level. Send it back as repeated path parameters to open the directory."`
	Files       int      `json:"files" doc:"Distinct files (by SHA-256) in the whole subtree, for the query on screen. A file that sits in two children counts once here, so the children do not add up to their parent."`
	Messages    int      `json:"messages" doc:"Distinct messages that carried those files."`
	HasChildren bool     `json:"has_children" doc:"There are directories below this one: open it with GET /files/dirs."`
	Pseudo      bool     `json:"pseudo,omitempty" doc:"Not part of the hierarchy itself: \"(no label)\", the files whose messages carry no tag."`
	Query       string   `json:"query" doc:"The search that selects the messages of this directory's whole subtree, for bulk actions, exports and \"search in this directory\": tag:\"Clients/Acme/*\", from:@acme.be, from:jan@acme.be, in:\"Projects/Q4\", date:2025-03. It selects the messages with or without attachments: add has:attachment for those that carry files. Empty when the directory cannot be written as a search (a folder named like a keyword of the language, or a search longer than 500 characters)."`
	QueryExact  bool     `json:"query_exact" doc:"The query selects exactly the messages of the directory. False for the directories of the type root, whose query is as near as the search language goes to the way files are sorted into kinds, and where the query is empty."`
}

// FileLocation is a directory that a file is in, for "show in folder".
type FileLocation struct {
	Root string   `json:"root" doc:"One of the roots: label, person, folder, date or type."`
	Path []string `json:"path" nullable:"false" doc:"The directory, as GET /files/dirs and GET /files take it."`
}

// FileEntry is one file: the same file however many messages carried it.
type FileEntry struct {
	SHA256   string         `json:"sha256" doc:"The SHA-256 of the file's bytes, in hex. It names the file."`
	Filename string         `json:"filename" doc:"The name on the newest message that carried it, in this directory and for this query."`
	Names    []string       `json:"other_names" nullable:"false" doc:"Up to five other names the same file was sent under."`
	Mime     string         `json:"mime" doc:"The type the message declared."`
	Kind     string         `json:"kind" enum:"image,pdf,document,spreadsheet,presentation,archive,media,other"`
	Ext      string         `json:"ext,omitempty" doc:"The extension, lower case, without the dot."`
	Size     int64          `json:"size_bytes"`
	Copies   int            `json:"copies" doc:"Messages that carried it, among the messages of this directory and this query."`
	Threads  int            `json:"threads" doc:"Conversations those messages are in."`
	FirstAt  time.Time      `json:"first_at"`
	LastAt   time.Time      `json:"last_at"`
	Latest   ShelfMessage   `json:"latest" doc:"The newest message that carried it: open it, or download the file with GET /messages/{message_id}/attachments/{attachment_index}."`
	Labels   []string       `json:"labels" nullable:"false" doc:"The tags on that newest message (a file has the labels of the messages that carried it)."`
	Preview  string         `json:"preview" enum:"image,pdf,text,none" doc:"How the file can be shown in place: image (an <img> may draw it), pdf, text (shown as text, never as markup), or none. Nothing that a browser could run is ever previewed: not SVG, HTML or scripts."`
	Paths    []FileLocation `json:"paths" nullable:"false" doc:"Where the newest message puts the file: one directory for each of its labels (or \"(no label)\"), and one in each other root. The file is in other directories too, through its other messages."`
}

type filesDirsInput struct {
	Root  string   `query:"root" required:"true" doc:"The hierarchy to walk: label (the tags, nested by their slashes, plus the pseudo directory \"(no label)\"), person (the sender's domain, then the sender's address), folder (the mailboxes, split by each one's delimiter), date (the year, then the month the mail arrived, UTC), or type (the kind of file, then its extension). Any other value is a 400." example:"label"`
	Path  []string `query:"path,explode" maxItems:"12" doc:"The directory whose children are wanted, one path parameter for each level, in order: ?path=Clients&path=Acme. Empty is the root of the hierarchy. Names are matched without regard to case. A path that is no directory has no children."`
	Query string   `query:"q" maxLength:"500" doc:"The search the person has on screen, in the search language; counts are for the messages and files it selects. Empty is all shown mail. Ignored mail is never counted, and is:ignored or in:ignored is a 400."`
}

type filesDirsOutput struct {
	Body struct {
		Root string    `json:"root"`
		Path []string  `json:"path" nullable:"false"`
		Dirs []FileDir `json:"dirs" nullable:"false" doc:"The child directories of the path."`
	}
}

type filesInput struct {
	Root      string   `query:"root" required:"true" doc:"The hierarchy: label, person, folder, date or type. See GET /files/dirs. Any other value is a 400." example:"label"`
	Path      []string `query:"path,explode" maxItems:"12" doc:"The directory, one path parameter for each level. Empty is the root of the hierarchy, which holds no files directly (use recursive)."`
	Recursive bool     `query:"recursive" doc:"Include the whole subtree. Without it only the files that sit directly in the directory are listed: for a label, the files of messages tagged exactly that tag; for an address, that sender's; for a folder, that folder and not its subfolders; for a month, that month; for an extension, that extension."`
	Query     string   `query:"q" maxLength:"500" doc:"The search the person has on screen. File terms at its top level (ext:, mime:, filename:, has:pdf) choose which files are listed, as in the shelf. Empty is all shown mail. Ignored mail is never listed."`
	Sort      string   `query:"sort" default:"recent" enum:"recent,size,copies"`
	Limit     int      `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor    string   `query:"cursor" maxLength:"200" doc:"The next_cursor of the page before."`
}

type filesOutput struct {
	Body struct {
		Root       string      `json:"root"`
		Path       []string    `json:"path" nullable:"false"`
		Recursive  bool        `json:"recursive"`
		Items      []FileEntry `json:"items" nullable:"false"`
		Total      int         `json:"total" doc:"Distinct files in the directory for this request, in all pages."`
		Pending    int         `json:"pending" doc:"Messages whose attachments are not read yet: their files are not listed until they are."`
		NextCursor string      `json:"next_cursor,omitempty"`
	}
}

func registerFiles(api huma.API, svc FilesService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	fail := func(err error) error {
		if qerr := queryError(err); qerr != nil {
			return qerr
		}
		switch {
		case errors.Is(err, search.ErrFileRoot):
			return huma.Error400BadRequest("That is not a root of the file browser: use label, person, folder, date or type.")
		case errors.Is(err, search.ErrFilePath):
			return huma.Error400BadRequest("That is not a path in the file browser: each part must be named, a label's parts cannot hold a slash, and a path is at most 12 parts.")
		case errors.Is(err, search.ErrFilesIgnored):
			return huma.Error400BadRequest("The file browser does not show ignored mail: take is:ignored or in:ignored out of the query.")
		case errors.Is(err, search.ErrShelfCursor):
			return huma.Error400BadRequest("That page cursor is not one the file browser gave. Start again from the first page.")
		case errors.Is(err, search.ErrShelfFilter):
			return huma.Error400BadRequest("That is not a sort the file browser has.")
		}
		return mapError(log, err)
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-file-dirs", Method: http.MethodGet, Path: "/files/dirs", Tags: []string{"files"}, Security: session,
		Summary: "The file browser: the child directories of a path, with how many files are in each",
		Description: "A virtual file system over the attachments of the person's mail. The same file appears in every directory its messages qualify for; nothing is copied. " +
			"Counts are distinct files of the whole subtree and are scoped by the query on screen, planned like a search, so ignored mail is in no count and an access token's restrictions apply. " +
			"Every directory carries the search that selects its messages (query), so selecting a directory for a bulk action or an export is selecting a query.",
	}, func(ctx context.Context, in *filesDirsInput) (*filesDirsOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		dirs, err := svc.Dirs(ctx, uid, in.Root, in.Path, in.Query)
		if err != nil {
			return nil, fail(err)
		}
		out := &filesDirsOutput{}
		out.Body.Root, out.Body.Path = in.Root, nonNil(in.Path)
		out.Body.Dirs = make([]FileDir, 0, len(dirs))
		for _, d := range dirs {
			out.Body.Dirs = append(out.Body.Dirs, FileDir{Name: d.Name, Title: d.Title, Path: nonNil(d.Path), Files: d.Files, Messages: d.Messages,
				HasChildren: d.HasChildren, Pseudo: d.Pseudo, Query: d.Query, QueryExact: d.QueryExact})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-files", Method: http.MethodGet, Path: "/files", Tags: []string{"files"}, Security: session,
		Summary: "The file browser: the files in a directory",
		Description: "The files that sit directly in a directory, or in its whole subtree with recursive, one item for each distinct file (by SHA-256) however many messages carried it, newest first by default, in pages. " +
			"Chosen by the same planner as a search. Each file carries the tags of its newest message, how it can be previewed, and where to open it in each root.",
	}, func(ctx context.Context, in *filesInput) (*filesOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		page, err := svc.Files(ctx, uid, in.Root, in.Path, search.FilesParams{Query: in.Query, Recursive: in.Recursive, Sort: in.Sort, Limit: in.Limit, Cursor: in.Cursor})
		if err != nil {
			return nil, fail(err)
		}
		out := &filesOutput{}
		out.Body.Root, out.Body.Path, out.Body.Recursive = in.Root, nonNil(in.Path), in.Recursive
		out.Body.Total, out.Body.Pending, out.Body.NextCursor = page.Total, page.Pending, page.Next
		out.Body.Items = make([]FileEntry, 0, len(page.Items))
		for _, it := range page.Items {
			paths := make([]FileLocation, len(it.Paths))
			for i, p := range it.Paths {
				paths[i] = FileLocation{Root: p.Root, Path: nonNil(p.Path)}
			}
			out.Body.Items = append(out.Body.Items, FileEntry{SHA256: it.SHA256, Filename: it.Filename, Names: nonNil(it.Names), Mime: it.Mime, Kind: it.Kind, Ext: it.Ext,
				Size: it.Size, Copies: it.Copies, Threads: it.Threads, FirstAt: it.FirstAt, LastAt: it.LastAt, Latest: shelfMessageOut(it.Latest),
				Labels: nonNil(it.Labels), Preview: it.Preview, Paths: paths})
		}
		return out, nil
	})
}

// nonNil makes a nil list an empty one, so that it is written as [] and not null.
func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
