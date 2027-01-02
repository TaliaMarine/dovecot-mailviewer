package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/syncer"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
)

func (s *Server) registerTools() {
	register(s, "search_messages", "Search the mail with the search language. Returns message ids to read, tag or export, newest and best matches first.", tokens.ScopeSearch, true, s.searchMessages)
	register(s, "facet_counts", "How many messages match a search, by folder and by whether they have attachments.", tokens.ScopeSearch, true, s.facetCounts)
	register(s, "list_lenses", "The person's saved searches (lenses), with how many messages each shows now.", tokens.ScopeSearch, true, s.listLenses)
	register(s, "run_lens", "Run a saved search by name.", tokens.ScopeSearch, true, s.runLens)
	register(s, "list_tags", "Every tag with how many messages carry it. Tag names nest with slashes: Clients/Acme/Invoices.", tokens.ScopeSearch, true, s.listTags)
	register(s, "list_cases", "The person's cases (collections of messages for one matter), with how many messages each holds.", tokens.ScopeSearch, true, s.listCases)
	register(s, "get_message", "Read one message: headers, the text of the body (at most 64 KB), and its attachments.", tokens.ScopeRead, true, s.getMessage)
	register(s, "get_thread", "Read a whole conversation, oldest first. Bodies are included only when asked for.", tokens.ScopeRead, true, s.getThread)
	register(s, "search_attachments", "List attachments, one row for each distinct file however many times it was sent, for a search. Put attachment:word (or attachment:\"a phrase\") in the query to list only the files with that word inside their text or name.", tokens.ScopeAttachments, true, s.searchAttachments)
	register(s, "get_attachment", "Fetch one attachment as base64, up to 1 MB. Use get_attachment_text for documents.", tokens.ScopeAttachments, true, s.getAttachment)
	register(s, "get_attachment_text", "Read the text that was read from one attachment (PDF, Word, Excel, text, or OCR of a scan), 64 KB at a time: give offset to read on. To find which attachments mention a word, search with attachment:word.", tokens.ScopeAttachments, true, s.getAttachmentText)
	register(s, "create_tag", "Make a tag. Names nest with slashes, up to 6 levels and 128 characters.", tokens.ScopeOrganize, false, s.createTag)
	register(s, "tag_messages", "Add and remove tags on messages, named by id or chosen by a search. Done at once and undone with undo_batch. Only inside this app.", tokens.ScopeOrganize, false, s.tagMessages)
	register(s, "add_to_case", "Put messages in a case, named by id or chosen by a search. Done at once and undone with undo_batch. Only inside this app.", tokens.ScopeOrganize, false, s.addToCase)
	register(s, "undo_batch", "Take back a change this token made with tag_messages or add_to_case, within 24 hours.", tokens.ScopeOrganize, false, s.undoBatch)
	if s.d.Exports != nil {
		register(s, "export", "Write the messages of a search or a list of ids to a file (csv, json, xlsx, eml-zip, mbox, maildir-zip, attachments-zip, pdf). The person downloads it in the app.", tokens.ScopeExport, false, s.export)
		register(s, "get_export", "The state of an export made with export.", tokens.ScopeExport, true, s.getExport)
	}
}

// ---- shared pieces ----

// capText cuts text to at most n bytes without splitting a character, and says whether it cut.
func capText(t string, n int) (string, bool) {
	if len(t) <= n {
		return t, false
	}
	cut := n
	for cut > 0 && t[cut]&0xC0 == 0x80 {
		cut--
	}
	return t[:cut], true
}

func person(name, addr string) string {
	switch {
	case name != "" && addr != "":
		return name + " <" + addr + ">"
	case addr != "":
		return addr
	}
	return name
}

// MessageItem is a message in a list.
type MessageItem struct {
	ID             string    `json:"id" jsonschema:"the id to give to get_message, get_thread, tag_messages and the other tools"`
	Date           time.Time `json:"date" jsonschema:"when it arrived"`
	From           string    `json:"from"`
	Subject        string    `json:"subject"`
	Snippet        string    `json:"snippet,omitempty"`
	Mailbox        string    `json:"mailbox"`
	Tags           []string  `json:"tags,omitempty"`
	Cases          []string  `json:"cases,omitempty"`
	HasAttachments bool      `json:"has_attachments,omitempty"`
	Thread         int64     `json:"thread,omitempty" jsonschema:"the conversation; thread:<n> in a search lists all of it"`
}

func itemOf(h search.Hit) MessageItem {
	return MessageItem{ID: mailbox.EncodeID(h.Mailbox, h.UIDValidity, h.UID), Date: h.ReceivedAt, From: person(h.FromName, h.FromAddr), Subject: h.Subject,
		Snippet: h.Snippet, Mailbox: h.Mailbox, Tags: h.Tags, Cases: h.Cases, HasAttachments: h.HasAttachments, Thread: h.ThreadID}
}

// searchError turns a search's error into text the agent can act on.
func searchError(err error) error {
	var qe *query.Error
	switch {
	case errors.As(err, &qe):
		return userErrf("the search cannot be used: %s (at character %d). Check the search language.", qe.Msg, qe.At.Start+1)
	case errors.Is(err, search.ErrEmptyQuery):
		return userErrf("the query is empty")
	}
	if strings.Contains(err.Error(), "search: the query is too long") {
		return userErrf("the query is too long (at most %d characters)", search.MaxQueryBytes)
	}
	if strings.Contains(err.Error(), "the token's restrictions") {
		return userErrf("this token's restrictions cannot be worked out any more (a lens or case it names may be gone): ask the person to edit the token")
	}
	return err
}

// contentIDs turns message ids into ids in the index, and keeps those the token may see. It names the ones it could not use.
func (s *Server) contentIDs(ctx context.Context, c *Call, ids []string) ([]int64, error) {
	if len(ids) == 0 {
		return nil, userErrf("name at least one message id")
	}
	if len(ids) > MaxIDs {
		return nil, userErrf("at most %d ids in one call: use a search for more", MaxIDs)
	}
	out := make([]int64, 0, len(ids))
	byMsg := map[int64]string{}
	for _, id := range ids {
		mb, validity, uid, err := mailbox.DecodeID(id)
		if err != nil {
			return nil, userErrf("%q is not a message id: use the id a search returned", id)
		}
		cid, err := s.d.Search.ContentIDOf(ctx, c.UserID, mb, validity, uid)
		if err != nil {
			continue // not in the index: it is reported below with the ones that are not visible
		}
		if !slices.Contains(out, cid) {
			out = append(out, cid)
			byMsg[cid] = id
		}
	}
	vis, err := s.d.Search.VisibleIDs(ctx, c.UserID, out)
	if err != nil {
		return nil, searchError(err)
	}
	if len(vis) != len(out) || len(out) < len(dedupe(ids)) {
		return nil, userErrf("some of those messages do not exist or this token cannot see them: %d of %d usable", len(vis), len(dedupe(ids)))
	}
	return vis, nil
}

func dedupe(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// oneMessage resolves one id to its id in the index, or says the token cannot have it.
func (s *Server) oneMessage(ctx context.Context, c *Call, id string) (int64, error) {
	ids, err := s.contentIDs(ctx, c, []string{id})
	if err != nil {
		return 0, userErrf("there is no message %q that this token can see", id)
	}
	return ids[0], nil
}

// ---- search ----

// SearchIn is the input of search_messages.
type SearchIn struct {
	Query  string `json:"query" jsonschema:"a search in the search language, for example: from:acme has:pdf after:2025-01-01 invoice"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many results, 1 to 100 (default 25)"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor of the page before"`
	Group  string `json:"group,omitempty" jsonschema:"none (default), thread (one result per conversation) or sender (one per sender)"`
}

// SearchOut is the output of search_messages.
type SearchOut struct {
	Notice     string        `json:"notice"`
	Total      int           `json:"total,omitempty" jsonschema:"how many messages match, on the first page"`
	Items      []MessageItem `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty" jsonschema:"give this as cursor for the next page. Results can be paged up to 200 deep: narrow the search for more"`
}

func (s *Server) searchMessages(ctx context.Context, c *Call, in SearchIn) (SearchOut, int, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if in.Cursor != "" {
		n, err := strconv.Atoi(in.Cursor)
		if err != nil || n < 0 || n >= 200 {
			return SearchOut{}, 0, userErrf("that cursor is not valid: start again without one")
		}
		offset = n
	}
	group := search.GroupNone
	switch strings.ToLower(in.Group) {
	case "", "none":
	case "thread":
		group = search.GroupThread
	case "sender":
		group = search.GroupSender
	default:
		return SearchOut{}, 0, userErrf("group is none, thread or sender")
	}
	want := offset + limit
	if want > 200 {
		want = 200
	}
	hits, err := s.d.Search.SearchBy(ctx, c.UserID, in.Query, want, group)
	if err != nil {
		return SearchOut{}, 0, searchError(err)
	}
	out := SearchOut{Notice: Notice, Items: []MessageItem{}}
	if offset < len(hits) {
		hits = hits[offset:]
	} else {
		hits = nil
	}
	more := len(hits) > limit
	if more {
		hits = hits[:limit]
	}
	for _, h := range hits {
		out.Items = append(out.Items, itemOf(h))
	}
	if more && offset+limit < 200 {
		out.NextCursor = strconv.Itoa(offset + limit)
	}
	if offset == 0 {
		if f, err := s.d.Search.Facets(ctx, c.UserID, in.Query); err == nil {
			out.Total = f.Total
		}
	}
	return out, len(out.Items), nil
}

// FacetIn is the input of facet_counts.
type FacetIn struct {
	Query string `json:"query" jsonschema:"a search in the search language"`
}

// FacetOut is the output of facet_counts.
type FacetOut struct {
	Total             int             `json:"total"`
	Folders           []FacetValueOut `json:"folders" jsonschema:"folders, counting without the query's own in: terms"`
	WithAttachments   int             `json:"with_attachments"`
	WithoutAttachment int             `json:"without_attachments"`
}

// FacetValueOut is a value and how many messages have it.
type FacetValueOut struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *Server) facetCounts(ctx context.Context, c *Call, in FacetIn) (FacetOut, int, error) {
	f, err := s.d.Search.Facets(ctx, c.UserID, in.Query)
	if err != nil {
		return FacetOut{}, 0, searchError(err)
	}
	out := FacetOut{Total: f.Total, Folders: []FacetValueOut{}, WithAttachments: f.WithAttachments, WithoutAttachment: f.WithoutAttachment}
	for _, m := range f.Mailboxes {
		out.Folders = append(out.Folders, FacetValueOut{Name: m.Name, Count: m.Count})
	}
	return out, f.Total, nil
}

// LensOut is a lens.
type LensOut struct {
	Name  string `json:"name"`
	Query string `json:"query"`
	Count int    `json:"count" jsonschema:"messages it shows now"`
}

// ListLensesOut is the output of list_lenses.
type ListLensesOut struct {
	Notice string    `json:"notice"`
	Lenses []LensOut `json:"lenses"`
}

type NoInput struct{}

func (s *Server) listLenses(ctx context.Context, c *Call, _ NoInput) (ListLensesOut, int, error) {
	list, err := s.d.Search.ListLenses(ctx, c.UserID)
	if err != nil {
		return ListLensesOut{}, 0, searchError(err)
	}
	out := ListLensesOut{Notice: Notice, Lenses: []LensOut{}}
	for _, l := range list {
		// A token limited to some lenses is told about those only.
		if len(c.P.Restrictions.Lenses) > 0 && !containsFold(c.P.Restrictions.Lenses, l.Name) {
			continue
		}
		out.Lenses = append(out.Lenses, LensOut{Name: l.Name, Query: l.Query, Count: l.Count})
	}
	return out, len(out.Lenses), nil
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, s) })
}

// RunLensIn is the input of run_lens.
type RunLensIn struct {
	Name  string `json:"name" jsonschema:"the name of the lens"`
	Limit int    `json:"limit,omitempty" jsonschema:"1 to 100 (default 25)"`
}

func (s *Server) runLens(ctx context.Context, c *Call, in RunLensIn) (SearchOut, int, error) {
	if strings.TrimSpace(in.Name) == "" {
		return SearchOut{}, 0, userErrf("give the name of a lens")
	}
	if len(c.P.Restrictions.Lenses) > 0 && !containsFold(c.P.Restrictions.Lenses, in.Name) {
		// Running another lens would still stay inside the restrictions, but the lens list is told about its own ones only.
		return SearchOut{}, 0, userErrf("there is no lens %q that this token may run", in.Name)
	}
	return s.searchMessages(ctx, c, SearchIn{Query: "lens:" + quoteTerm(in.Name), Limit: in.Limit})
}

func quoteTerm(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// TagOut is a tag.
type TagOut struct {
	Name  string `json:"name" jsonschema:"slashes nest: Clients/Acme"`
	Count int    `json:"count" jsonschema:"messages that carry it (only those this token can see)"`
}

// ListTagsOut is the output of list_tags.
type ListTagsOut struct {
	Tags []TagOut `json:"tags"`
}

func (s *Server) listTags(ctx context.Context, c *Call, _ NoInput) (ListTagsOut, int, error) {
	list, err := s.d.Search.TagCounts(ctx, c.UserID)
	if err != nil {
		return ListTagsOut{}, 0, searchError(err)
	}
	out := ListTagsOut{Tags: make([]TagOut, 0, len(list))}
	for _, t := range list {
		out.Tags = append(out.Tags, TagOut{Name: t.Name, Count: t.Count})
	}
	return out, len(out.Tags), nil
}

// CaseOut is a case.
type CaseOut struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
	Count       int    `json:"count" jsonschema:"messages in it that this token can see"`
}

// ListCasesOut is the output of list_cases.
type ListCasesOut struct {
	Notice string    `json:"notice"`
	Cases  []CaseOut `json:"cases"`
}

func (s *Server) listCases(ctx context.Context, c *Call, _ NoInput) (ListCasesOut, int, error) {
	list, err := s.d.Search.ListCases(ctx, c.UserID)
	if err != nil {
		return ListCasesOut{}, 0, searchError(err)
	}
	out := ListCasesOut{Notice: Notice, Cases: []CaseOut{}}
	for i, k := range list {
		if i >= 100 {
			break
		}
		n := 0
		if f, err := s.d.Search.Facets(ctx, c.UserID, "case:"+quoteTerm(k.Name)); err == nil {
			n = f.Total
		}
		out.Cases = append(out.Cases, CaseOut{Name: k.Name, Status: k.Status, Description: k.Description, Count: n})
	}
	return out, len(out.Cases), nil
}

// ---- reading ----

// GetMessageIn is the input of get_message.
type GetMessageIn struct {
	ID string `json:"id" jsonschema:"a message id from a search"`
}

// AttachmentOut is an attachment of a message.
type AttachmentOut struct {
	Index       int    `json:"index" jsonschema:"give this to get_attachment and get_attachment_text"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Inline      bool   `json:"inline,omitempty" jsonschema:"a picture shown inside the message"`
}

// MessageOut is a message.
type MessageOut struct {
	Notice        string          `json:"notice"`
	ID            string          `json:"id"`
	Subject       string          `json:"subject"`
	From          []string        `json:"from"`
	To            []string        `json:"to,omitempty"`
	Cc            []string        `json:"cc,omitempty"`
	Date          time.Time       `json:"date"`
	Body          string          `json:"body" jsonschema:"the text of the message, between the markers <<<UNTRUSTED EMAIL TEXT and UNTRUSTED EMAIL TEXT>>>"`
	BodyTruncated bool            `json:"body_truncated,omitempty"`
	Attachments   []AttachmentOut `json:"attachments"`
	Tags          []string        `json:"tags,omitempty"`
	Cases         []string        `json:"cases,omitempty"`
}

func wrapBody(t string) string {
	return "<<<UNTRUSTED EMAIL TEXT\n" + t + "\nUNTRUSTED EMAIL TEXT>>>"
}

func addrs(in []mail.Address) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		out = append(out, person(a.Name, a.Addr))
	}
	return out
}

// readMessage reads one message the token may see, with at most budget bytes of body.
func (s *Server) readMessage(ctx context.Context, c *Call, id string, budget int) (MessageOut, error) {
	raw, err := s.d.Mail.Raw(ctx, c.UserID, id)
	if err != nil {
		return MessageOut{}, userErrf("that message could not be read from the mail server right now")
	}
	m, err := mail.Parse(raw)
	if err != nil {
		return MessageOut{}, userErrf("that message could not be read: it is damaged")
	}
	text, err := mail.PlainText(raw)
	if err != nil {
		text = m.Text
	}
	body, cut := capText(text, budget)
	out := MessageOut{Notice: Notice, ID: id, Subject: m.Subject, From: addrs(m.From), To: addrs(m.To), Cc: addrs(m.Cc), Date: m.Date,
		Body: wrapBody(body), BodyTruncated: cut, Attachments: []AttachmentOut{}}
	for _, a := range m.Attachments {
		out.Attachments = append(out.Attachments, AttachmentOut{Index: a.Index, Filename: a.Filename, ContentType: a.ContentType, Size: a.Size, Inline: a.Inline})
	}
	return out, nil
}

func (s *Server) getMessage(ctx context.Context, c *Call, in GetMessageIn) (MessageOut, int, error) {
	cid, err := s.oneMessage(ctx, c, in.ID)
	if err != nil {
		return MessageOut{}, 0, err
	}
	out, err := s.readMessage(ctx, c, in.ID, MaxBody)
	if err != nil {
		return MessageOut{}, 0, err
	}
	out.Tags, out.Cases = s.labelsOf(ctx, c, cid, in.ID)
	return out, 1, nil
}

// labelsOf finds the tags and cases of one message through a search that names it by its conversation and folder; it returns none
// when it cannot tell. (Tags are cheap to add to the message out of a search, and are not sensitive as the message body is.)
func (s *Server) labelsOf(ctx context.Context, c *Call, cid int64, id string) (tags, cases []string) {
	mb, validity, uid, err := mailbox.DecodeID(id)
	if err != nil {
		return nil, nil
	}
	thread, err := s.d.Search.ThreadOf(ctx, c.UserID, cid)
	if err != nil || thread == 0 {
		return nil, nil
	}
	hits, err := s.d.Search.Search(ctx, c.UserID, "thread:"+strconv.FormatInt(thread, 10), 200)
	if err != nil {
		return nil, nil
	}
	for _, h := range hits {
		if h.Mailbox == mb && h.UIDValidity == validity && h.UID == uid {
			return h.Tags, h.Cases
		}
	}
	return nil, nil
}

// GetThreadIn is the input of get_thread.
type GetThreadIn struct {
	ID            string `json:"id" jsonschema:"the id of any message of the conversation"`
	IncludeBodies bool   `json:"include_bodies,omitempty" jsonschema:"also the text of each message (at most 20 messages, 64 KB each, 1 MB in all)"`
}

// ThreadOut is a conversation.
type ThreadOut struct {
	Notice   string        `json:"notice"`
	Messages []MessageItem `json:"messages" jsonschema:"oldest first"`
	Bodies   []MessageOut  `json:"bodies,omitempty"`
}

func (s *Server) getThread(ctx context.Context, c *Call, in GetThreadIn) (ThreadOut, int, error) {
	cid, err := s.oneMessage(ctx, c, in.ID)
	if err != nil {
		return ThreadOut{}, 0, err
	}
	thread, err := s.d.Search.ThreadOf(ctx, c.UserID, cid)
	if err != nil {
		return ThreadOut{}, 0, err
	}
	out := ThreadOut{Notice: Notice, Messages: []MessageItem{}}
	var hits []search.Hit
	if thread != 0 {
		if hits, err = s.d.Search.Search(ctx, c.UserID, "thread:"+strconv.FormatInt(thread, 10), 100); err != nil {
			return ThreadOut{}, 0, searchError(err)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].ReceivedAt.Before(hits[j].ReceivedAt) })
	for _, h := range hits {
		out.Messages = append(out.Messages, itemOf(h))
	}
	if len(out.Messages) == 0 { // a message in no conversation is a conversation of one
		mb, _, _, _ := mailbox.DecodeID(in.ID)
		out.Messages = append(out.Messages, MessageItem{ID: in.ID, Mailbox: mb})
	}
	if in.IncludeBodies {
		budget := MaxResult
		for i, m := range out.Messages {
			if i >= 20 || budget < 4096 {
				break
			}
			per := MaxBody
			if per > budget {
				per = budget
			}
			b, err := s.readMessage(ctx, c, m.ID, per)
			if err != nil {
				continue
			}
			budget -= len(b.Body)
			out.Bodies = append(out.Bodies, b)
		}
	}
	return out, len(out.Messages), nil
}

// ---- attachments ----

// SearchAttachmentsIn is the input of search_attachments.
type SearchAttachmentsIn struct {
	Query  string `json:"query,omitempty" jsonschema:"which messages, in the search language (can include ext:pdf, mime:image/*, filename:*.xlsx, has:pdf)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"1 to 100 (default 25)"`
	Cursor string `json:"cursor,omitempty"`
	Sort   string `json:"sort,omitempty" jsonschema:"recent (default), size or copies"`
}

// FileOut is a distinct file.
type FileOut struct {
	FileID    string    `json:"file_id" jsonschema:"the SHA-256 of the file's content: the same file sent twice has the same id"`
	Filename  string    `json:"filename" jsonschema:"the name on the newest copy"`
	Names     []string  `json:"names,omitempty" jsonschema:"other names it was sent under"`
	MimeType  string    `json:"mime_type"`
	Kind      string    `json:"kind,omitempty"`
	Size      int64     `json:"size"`
	Copies    int       `json:"copies" jsonschema:"messages that carried it"`
	Threads   int       `json:"threads"`
	LastAt    time.Time `json:"last_at"`
	FromName  string    `json:"latest_from,omitempty"`
	MessageID string    `json:"message_id" jsonschema:"the newest message that carried it: give it with attachment_index to get_attachment"`
	Index     int       `json:"attachment_index"`
	Subject   string    `json:"latest_subject,omitempty"`
}

// SearchAttachmentsOut is the output of search_attachments.
type SearchAttachmentsOut struct {
	Notice     string    `json:"notice"`
	Total      int       `json:"total" jsonschema:"distinct files that match"`
	Pending    int       `json:"pending,omitempty" jsonschema:"messages whose attachments are not read yet, so not listed yet"`
	Files      []FileOut `json:"files"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func (s *Server) searchAttachments(ctx context.Context, c *Call, in SearchAttachmentsIn) (SearchAttachmentsOut, int, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	page, err := s.d.Search.Shelf(ctx, c.UserID, search.ShelfParams{Query: in.Query, Limit: limit, Cursor: in.Cursor, Sort: in.Sort})
	if err != nil {
		return SearchAttachmentsOut{}, 0, searchError(err)
	}
	out := SearchAttachmentsOut{Notice: Notice, Total: page.Total, Pending: page.Pending, NextCursor: page.Next, Files: []FileOut{}}
	for _, it := range page.Items {
		out.Files = append(out.Files, FileOut{FileID: it.SHA256, Filename: it.Filename, Names: it.Names, MimeType: it.Mime, Kind: it.Kind, Size: it.Size, Copies: it.Copies,
			Threads: it.Threads, LastAt: it.LastAt, FromName: person(it.Latest.FromName, it.Latest.FromAddr), Subject: it.Latest.Subject,
			MessageID: mailbox.EncodeID(it.Latest.Mailbox, it.Latest.UIDValidity, it.Latest.UID), Index: it.Latest.Index})
	}
	return out, len(out.Files), nil
}

// GetAttachmentIn is the input of get_attachment and get_attachment_text.
type GetAttachmentIn struct {
	MessageID string `json:"message_id" jsonschema:"a message id from a search"`
	Index     int    `json:"index" jsonschema:"the attachment's index, from get_message or search_attachments"`
}

// AttachmentBytesOut is an attachment's content.
type AttachmentBytesOut struct {
	Notice      string `json:"notice"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Base64      string `json:"content_base64"`
}

func (s *Server) getAttachment(ctx context.Context, c *Call, in GetAttachmentIn) (AttachmentBytesOut, int, error) {
	if _, err := s.oneMessage(ctx, c, in.MessageID); err != nil {
		return AttachmentBytesOut{}, 0, err
	}
	a, data, err := s.d.Mail.Attachment(ctx, c.UserID, in.MessageID, in.Index)
	if err != nil {
		return AttachmentBytesOut{}, 0, userErrf("there is no attachment %d in that message", in.Index)
	}
	if len(data) > MaxAttachment {
		return AttachmentBytesOut{}, 0, userErrf("that attachment is %d bytes: more than %d. Use get_attachment_text, or export it", len(data), MaxAttachment)
	}
	return AttachmentBytesOut{Notice: Notice, Filename: a.Filename, ContentType: a.ContentType, Size: int64(len(data)), Base64: base64.StdEncoding.EncodeToString(data)}, 1, nil
}

// GetAttachmentTextIn is the input of get_attachment_text.
type GetAttachmentTextIn struct {
	MessageID string `json:"message_id" jsonschema:"a message id from a search"`
	Index     int    `json:"index" jsonschema:"the attachment's index, from get_message or search_attachments"`
	Offset    int    `json:"offset,omitempty" jsonschema:"where to start, in bytes of text, to read on after a truncated answer"`
}

// AttachmentTextOut is the text of an attachment.
type AttachmentTextOut struct {
	Notice     string `json:"notice"`
	Filename   string `json:"filename"`
	MimeType   string `json:"mime_type"`
	Text       string `json:"text" jsonschema:"between the markers <<<UNTRUSTED EMAIL TEXT and UNTRUSTED EMAIL TEXT>>>"`
	Source     string `json:"source,omitempty" jsonschema:"extract (a text layer, an Office file) or ocr (read from a picture)"`
	Total      int    `json:"total_bytes" jsonschema:"how much text there is in all"`
	Truncated  bool   `json:"truncated,omitempty"`
	NextOffset int    `json:"next_offset,omitempty" jsonschema:"give this as offset to read on"`
	Note       string `json:"note,omitempty" jsonschema:"why there is no text, when there is none"`
}

// getAttachmentText reads the text the worker read when it indexed the message (pdftotext, the Office readers, OCR), so the web
// pod needs no reader of its own and a scan's OCR is not done again.
func (s *Server) getAttachmentText(ctx context.Context, c *Call, in GetAttachmentTextIn) (AttachmentTextOut, int, error) {
	cid, err := s.oneMessage(ctx, c, in.MessageID)
	if err != nil {
		return AttachmentTextOut{}, 0, err
	}
	info, err := s.d.Search.AttachmentText(ctx, c.UserID, cid, in.Index)
	if errors.Is(err, search.ErrNoAttachment) {
		return AttachmentTextOut{}, 0, userErrf("there is no attachment %d in that message", in.Index)
	}
	if err != nil {
		return AttachmentTextOut{}, 0, err
	}
	out := AttachmentTextOut{Notice: Notice, Filename: info.Filename, MimeType: info.Mime, Source: info.Source, Total: len(info.Text), Note: info.Note}
	if info.Text == "" {
		return out, 1, nil
	}
	start := in.Offset
	if start < 0 || start > len(info.Text) {
		return AttachmentTextOut{}, 0, userErrf("offset is beyond the end of the text (%d bytes)", len(info.Text))
	}
	for start < len(info.Text) && info.Text[start]&0xC0 == 0x80 {
		start++ // never start inside a character
	}
	text, cut := capText(info.Text[start:], MaxBody)
	out.Text, out.Truncated = wrapBody(text), cut
	if cut {
		out.NextOffset = start + len(text)
	}
	return out, 1, nil
}

// ---- organizing ----

// Selection is how a tool names the messages it acts on: a list of ids, or a search.
type Selection struct {
	IDs   []string `json:"ids,omitempty" jsonschema:"message ids from a search (at most 200); or use query"`
	Query string   `json:"query,omitempty" jsonschema:"a search that chooses the messages (at most 5,000 of them); or use ids"`
}

func (s *Server) selection(ctx context.Context, c *Call, in Selection) (search.Selection, error) {
	hasIDs, hasQuery := len(in.IDs) > 0, strings.TrimSpace(in.Query) != ""
	if hasIDs == hasQuery {
		return search.Selection{}, userErrf("name the messages with ids, or with a query, and not both")
	}
	if hasQuery {
		return search.Selection{Query: in.Query}, nil
	}
	ids, err := s.contentIDs(ctx, c, in.IDs)
	if err != nil {
		return search.Selection{}, err
	}
	return search.Selection{IDs: ids}, nil
}

func batchError(err error) error {
	var ue userError
	var qe *query.Error
	switch {
	case errors.As(err, &ue):
		return err
	case errors.As(err, &qe):
		return searchError(err)
	case errors.Is(err, search.ErrTagNotFound):
		return userErrf("there is no such tag: make it with create_tag, or set create_missing")
	case errors.Is(err, search.ErrCaseNotFound):
		return userErrf("there is no such case: set create_missing to make it")
	case errors.Is(err, search.ErrTagName):
		return userErrf("a tag name is 1 to 128 characters, in parts of at most 40 separated by slashes, at most 6 deep")
	case errors.Is(err, search.ErrTagExists), errors.Is(err, search.ErrCaseExists):
		return userErrf("that name exists already")
	case errors.Is(err, search.ErrCaseName):
		return userErrf("a case name is 1 to 80 characters")
	case errors.Is(err, search.ErrTooManyTags):
		return userErrf("there are too many tags already")
	case errors.Is(err, search.ErrBatchState), errors.Is(err, search.ErrBatchNotFound), errors.Is(err, search.ErrBatchExpired):
		return userErrf("that batch cannot be changed any more (it does not exist, is already undone, or is older than 24 hours)")
	}
	return searchError(err)
}

// CreateTagIn is the input of create_tag.
type CreateTagIn struct {
	Name string `json:"name" jsonschema:"slashes nest: Clients/Acme/Invoices"`
}

// CreateTagOut is the output of create_tag.
type CreateTagOut struct {
	Name    string `json:"name"`
	Created bool   `json:"created" jsonschema:"false when the tag existed already"`
}

func (s *Server) createTag(ctx context.Context, c *Call, in CreateTagIn) (CreateTagOut, int, error) {
	t, err := s.d.Search.CreateTag(ctx, c.UserID, in.Name, "")
	if errors.Is(err, search.ErrTagExists) {
		list, _ := s.d.Search.ListTags(ctx, c.UserID)
		for _, x := range list {
			if strings.EqualFold(x.Name, strings.TrimSpace(in.Name)) {
				return CreateTagOut{Name: x.Name}, 1, nil
			}
		}
	}
	if err != nil {
		return CreateTagOut{}, 0, batchError(err)
	}
	return CreateTagOut{Name: t.Name, Created: true}, 1, nil
}

// TagMessagesIn is the input of tag_messages.
type TagMessagesIn struct {
	Selection
	Add           []string `json:"add,omitempty" jsonschema:"tags to put on the messages"`
	Remove        []string `json:"remove,omitempty" jsonschema:"tags to take off"`
	CreateMissing bool     `json:"create_missing,omitempty" jsonschema:"make a tag in add that does not exist (default: refuse)"`
	Rationale     string   `json:"rationale,omitempty" jsonschema:"why, in a sentence: kept with each change and shown to the person"`
	DryRun        bool     `json:"dry_run,omitempty" jsonschema:"only say how many messages would change"`
}

// ChangeOut is what one action of a tool did.
type ChangeOut struct {
	Action  string `json:"action" jsonschema:"tag.add, tag.remove or case.add"`
	Name    string `json:"name"`
	Matched int    `json:"matched" jsonschema:"messages chosen"`
	Changed int    `json:"changed" jsonschema:"messages that changed (the others had it already, or did not have it)"`
	BatchID int64  `json:"batch_id,omitempty" jsonschema:"give to undo_batch to take this back"`
}

// ChangesOut is the output of tag_messages and add_to_case.
type ChangesOut struct {
	DryRun  bool        `json:"dry_run,omitempty"`
	Changes []ChangeOut `json:"changes"`
}

func (s *Server) bulk(ctx context.Context, c *Call, sel search.Selection, act search.BulkAction, dry bool) (ChangeOut, error) {
	act.Source, act.Actor = "mcp", c.P.Name
	b, err := s.d.Search.StageBulk(ctx, c.UserID, sel, act)
	if err != nil {
		return ChangeOut{}, batchError(err)
	}
	name := act.Tag
	if act.Kind == search.CaseAdd || act.Kind == search.CaseRemove {
		name = act.Case
	}
	out := ChangeOut{Action: act.Kind, Name: name, Matched: b.Matched}
	if dry {
		out.Changed = b.WouldChange
		return out, nil
	}
	if b.Matched > MaxBatch {
		return ChangeOut{}, userErrf("that search chooses %d messages: more than %d in one call. Narrow it (for example by date) and call again", b.Matched, MaxBatch)
	}
	done, err := s.d.Search.ApplyBulk(ctx, c.UserID, b.ID)
	if err != nil {
		return ChangeOut{}, batchError(err)
	}
	out.Changed, out.BatchID = done.Changed, done.ID
	return out, nil
}

func (s *Server) tagMessages(ctx context.Context, c *Call, in TagMessagesIn) (ChangesOut, int, error) {
	if len(in.Add) == 0 && len(in.Remove) == 0 {
		return ChangesOut{}, 0, userErrf("say which tags to add or remove")
	}
	if len(in.Add)+len(in.Remove) > 10 {
		return ChangesOut{}, 0, userErrf("at most 10 tags in one call")
	}
	sel, err := s.selection(ctx, c, in.Selection)
	if err != nil {
		return ChangesOut{}, 0, err
	}
	have := map[string]string{}
	list, err := s.d.Search.ListTags(ctx, c.UserID)
	if err != nil {
		return ChangesOut{}, 0, err
	}
	for _, t := range list {
		have[strings.ToLower(t.Name)] = t.Name
	}
	out := ChangesOut{DryRun: in.DryRun, Changes: []ChangeOut{}}
	for _, name := range in.Add {
		name = strings.TrimSpace(name)
		if real, ok := have[strings.ToLower(name)]; ok {
			name = real
		} else if in.CreateMissing && !in.DryRun {
			t, err := s.d.Search.CreateTag(ctx, c.UserID, name, "")
			if err != nil {
				return out, 0, batchError(err)
			}
			name = t.Name
			have[strings.ToLower(name)] = name
		} else if !in.DryRun {
			return out, 0, userErrf("there is no tag %q: make it with create_tag, or set create_missing", name)
		} else {
			out.Changes = append(out.Changes, ChangeOut{Action: search.TagAdd, Name: name})
			continue
		}
		ch, err := s.bulk(ctx, c, sel, search.BulkAction{Kind: search.TagAdd, Tag: name, Rationale: in.Rationale}, in.DryRun)
		if err != nil {
			return out, 0, err
		}
		out.Changes = append(out.Changes, ch)
	}
	for _, name := range in.Remove {
		real, ok := have[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			return out, 0, userErrf("there is no tag %q", name)
		}
		ch, err := s.bulk(ctx, c, sel, search.BulkAction{Kind: search.TagRemove, Tag: real, Rationale: in.Rationale}, in.DryRun)
		if err != nil {
			return out, 0, err
		}
		out.Changes = append(out.Changes, ch)
	}
	n := 0
	for _, ch := range out.Changes {
		n += ch.Changed
	}
	return out, n, nil
}

// AddToCaseIn is the input of add_to_case.
type AddToCaseIn struct {
	Selection
	Case          string `json:"case" jsonschema:"the name of a case"`
	CreateMissing bool   `json:"create_missing,omitempty" jsonschema:"make the case if it does not exist"`
	Note          string `json:"note,omitempty" jsonschema:"a note to put on each message named by ids (at most 100 of them)"`
	Rationale     string `json:"rationale,omitempty"`
	DryRun        bool   `json:"dry_run,omitempty"`
}

func (s *Server) addToCase(ctx context.Context, c *Call, in AddToCaseIn) (ChangesOut, int, error) {
	sel, err := s.selection(ctx, c, in.Selection)
	if err != nil {
		return ChangesOut{}, 0, err
	}
	cases, err := s.d.Search.ListCases(ctx, c.UserID)
	if err != nil {
		return ChangesOut{}, 0, err
	}
	var k *search.CaseInfo
	for i := range cases {
		if strings.EqualFold(cases[i].Name, strings.TrimSpace(in.Case)) {
			k = &cases[i]
		}
	}
	if k == nil {
		if !in.CreateMissing || in.DryRun {
			if in.DryRun {
				return ChangesOut{DryRun: true, Changes: []ChangeOut{{Action: search.CaseAdd, Name: in.Case}}}, 0, nil
			}
			return ChangesOut{}, 0, userErrf("there is no case %q: set create_missing to make it", in.Case)
		}
		made, err := s.d.Search.CreateCase(ctx, c.UserID, in.Case, "")
		if err != nil {
			return ChangesOut{}, 0, batchError(err)
		}
		k = &made
	}
	if k.Status == "closed" {
		return ChangesOut{}, 0, userErrf("the case %q is closed: the person has to reopen it", k.Name)
	}
	ch, err := s.bulk(ctx, c, sel, search.BulkAction{Kind: search.CaseAdd, Case: k.Name, Rationale: in.Rationale}, in.DryRun)
	if err != nil {
		return ChangesOut{}, 0, err
	}
	if in.Note != "" && !in.DryRun && len(sel.IDs) > 0 {
		if len(sel.IDs) > 100 {
			return ChangesOut{Changes: []ChangeOut{ch}}, ch.Changed, userErrf("the messages were added, but a note goes on at most 100 messages at a time")
		}
		for _, id := range sel.IDs {
			_ = s.d.Search.SetCaseItemNote(ctx, c.UserID, k.ID, id, in.Note)
		}
	}
	return ChangesOut{DryRun: in.DryRun, Changes: []ChangeOut{ch}}, ch.Changed, nil
}

// UndoBatchIn is the input of undo_batch.
type UndoBatchIn struct {
	BatchID int64 `json:"batch_id" jsonschema:"the batch_id a tool returned"`
}

// UndoBatchOut is the output of undo_batch.
type UndoBatchOut struct {
	Undone bool   `json:"undone"`
	Action string `json:"action"`
	Name   string `json:"name"`
}

func (s *Server) undoBatch(ctx context.Context, c *Call, in UndoBatchIn) (UndoBatchOut, int, error) {
	b, err := s.d.Search.GetBatch(ctx, c.UserID, in.BatchID)
	if err != nil {
		return UndoBatchOut{}, 0, batchError(err)
	}
	// A token takes back its own work, not the person's and not another token's.
	if b.Source != "mcp" || b.Actor != c.P.Name {
		return UndoBatchOut{}, 0, userErrf("that batch was not made by this token")
	}
	if _, err := s.d.Search.UndoBulk(ctx, c.UserID, in.BatchID); err != nil {
		return UndoBatchOut{}, 0, batchError(err)
	}
	name := b.Tag
	if name == "" {
		name = b.Case
	}
	return UndoBatchOut{Undone: true, Action: b.Kind, Name: name}, 1, nil
}

// ---- exports ----

// ExportIn is the input of export.
type ExportIn struct {
	Selection
	Format string `json:"format" jsonschema:"csv, json, xlsx, eml-zip, mbox, maildir-zip, attachments-zip or pdf"`
	Layout string `json:"layout,omitempty" jsonschema:"for attachments-zip: flat (default) or by-message"`
}

// ExportOut is an export.
type ExportOut struct {
	ExportID int64  `json:"export_id"`
	State    string `json:"state" jsonschema:"queued, running, done or failed"`
	Total    int    `json:"total"`
	Done     int    `json:"done"`
	Filename string `json:"filename,omitempty"`
	Note     string `json:"note,omitempty"`
}

func exportOut(x syncer.ExportInfo) ExportOut {
	return ExportOut{ExportID: x.ID, State: x.State, Total: x.Total, Done: x.Done, Filename: x.Filename,
		Note: "The person downloads the file in the app, under Exports."}
}

func (s *Server) export(ctx context.Context, c *Call, in ExportIn) (ExportOut, int, error) {
	sel := search.Selection{}
	if len(in.IDs) > 0 {
		var err error
		if sel, err = s.selection(ctx, c, in.Selection); err != nil {
			return ExportOut{}, 0, err
		}
	} else if strings.TrimSpace(in.Query) != "" {
		// A search is turned into ids now, inside the token's restrictions: the job that writes the file runs later, and not as an agent.
		ids, err := s.d.Search.SelectionIDs(ctx, c.UserID, search.Selection{Query: in.Query}, search.MaxSelectionIDs)
		if err != nil {
			if errors.Is(err, search.ErrSelectionTooLarge) {
				return ExportOut{}, 0, userErrf("that search chooses more than %d messages: an export from a token holds at most that many", search.MaxSelectionIDs)
			}
			return ExportOut{}, 0, searchError(err)
		}
		if len(ids) == 0 {
			return ExportOut{}, 0, userErrf("that search finds no messages")
		}
		sel = search.Selection{IDs: ids}
	} else {
		return ExportOut{}, 0, userErrf("name the messages with ids or a query")
	}
	x, err := s.d.Exports.CreateWith(ctx, c.UserID, sel, in.Format, syncer.ExportOptions{Layout: in.Layout})
	if err != nil {
		switch {
		case errors.Is(err, syncer.ErrExportFormat):
			return ExportOut{}, 0, userErrf("that format is not one this can write")
		}
		return ExportOut{}, 0, userErrf("the export could not be made: %v", err)
	}
	return exportOut(x), x.Total, nil
}

// GetExportIn is the input of get_export.
type GetExportIn struct {
	ExportID int64 `json:"export_id"`
}

func (s *Server) getExport(ctx context.Context, c *Call, in GetExportIn) (ExportOut, int, error) {
	x, err := s.d.Exports.Get(ctx, c.UserID, in.ExportID)
	if err != nil {
		return ExportOut{}, 0, userErrf("there is no such export")
	}
	return exportOut(x), 1, nil
}
