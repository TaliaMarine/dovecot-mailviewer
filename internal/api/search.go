package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// SearchService is what the search endpoints need.
type SearchService interface {
	SearchBy(ctx context.Context, userID int64, query string, limit int, group search.Group) ([]search.Hit, error)
	Facets(ctx context.Context, userID int64, query string) (search.Facets, error)
	Histogram(ctx context.Context, userID int64, query string) ([]search.Bucket, error)
	Suggest(ctx context.Context, userID int64, field, prefix string, limit int) ([]search.Suggestion, error)
}

// SuggestionItem is a value that could complete a term of the query.
type SuggestionItem struct {
	Value string `json:"value" doc:"What goes after the colon."`
	Label string `json:"label" doc:"How to show it: a name and an address, say."`
	Count int    `json:"count" doc:"How many shown messages it holds."`
}

type suggestInput struct {
	Field  string `query:"field" required:"true" enum:"from,to,cc,in" doc:"The field being typed."`
	Prefix string `query:"prefix" maxLength:"100" doc:"What has been typed after the colon."`
}

type suggestOutput struct {
	Body struct {
		Suggestions []SuggestionItem `json:"suggestions" nullable:"false"`
	}
}

// FacetMailbox is a folder and how many of the matching messages it holds.
type FacetMailbox struct {
	Name       string `json:"name"`
	SpecialUse string `json:"special_use,omitempty" enum:"archive,sent,trash,junk,drafts,flagged,all"`
	Count      int    `json:"count"`
}

// HistogramBucket is how many matching messages arrived in one month.
type HistogramBucket struct {
	Month string `json:"month" example:"2025-03" doc:"The month, yyyy-mm, in UTC."`
	Count int    `json:"count"`
}

type facetsInput struct {
	Query string `query:"q" maxLength:"500" doc:"The search so far. Empty means all mail."`
}

type facetsOutput struct {
	Body struct {
		Total       int            `json:"total" doc:"Messages that match the whole query."`
		Mailboxes   []FacetMailbox `json:"mailboxes" nullable:"false" doc:"Folders, counting as if the query had no in: terms, so that choosing one does not hide the others."`
		Attachments struct {
			With    int `json:"with" doc:"Matching messages with attachments, counting as if the query had no has: terms."`
			Without int `json:"without"`
		} `json:"attachments"`
	}
}

type histogramInput struct {
	Query string `query:"q" maxLength:"500" doc:"The search so far. Empty means all mail. Its own date terms are left out of the count."`
}

type histogramOutput struct {
	Body struct {
		Buckets []HistogramBucket `json:"buckets" nullable:"false" doc:"Oldest month first. Months with no matching mail are left out."`
	}
}

// queryError turns a query that cannot be read into a 400 that says where.
func queryError(err error) error {
	var qe *query.Error
	if errors.As(err, &qe) {
		return huma.Error400BadRequest(qe.Error())
	}
	return nil
}

// SearchPerson is a name and an address as the message gives them.
type SearchPerson struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
}

// QueryChip is one clause of a query: a unit that can be removed, negated or edited.
type QueryChip struct {
	Text    string `json:"text" doc:"The clause as written."`
	Kind    string `json:"kind" enum:"word,phrase,field,or,group"`
	Field   string `json:"field,omitempty" doc:"For a field term: the name before the colon."`
	Value   string `json:"value,omitempty" doc:"For a word, phrase or field term: its value, without quotes."`
	Negated bool   `json:"negated,omitempty" doc:"The clause has a minus in front of it."`
	From    int    `json:"from" doc:"Where the clause starts in the query, in UTF-16 code units (what a text input's selection counts)."`
	To      int    `json:"to" doc:"Where it ends."`
	Without string `json:"without" doc:"The query with this clause taken out."`
	Flipped string `json:"flipped,omitempty" doc:"The query with this clause negated, or its minus taken off. Absent for an OR or a group."`
}

type parseInput struct {
	Query string `query:"q" maxLength:"500" doc:"The query to cut into clauses."`
}

type parseOutput struct {
	Body struct {
		Chips []QueryChip `json:"chips" nullable:"false"`
	}
}

// SnippetPart is a stretch of the subject or of the text, and whether it is one of the words searched for.
type SnippetPart struct {
	Text  string `json:"text"`
	Match bool   `json:"match,omitempty" doc:"One of the words searched for."`
}

func partsOf(in []search.Part) []SnippetPart {
	if len(in) == 0 {
		return nil
	}
	out := make([]SnippetPart, len(in))
	for i, p := range in {
		out[i] = SnippetPart{Text: p.Text, Match: p.Match}
	}
	return out
}

// SearchHit is one message that matches.
type SearchHit struct {
	ID             int64         `json:"id" doc:"The message in the index. Stable across folders, moves and rebuilds."`
	Subject        string        `json:"subject"`
	From           SearchPerson  `json:"from"`
	SentAt         *time.Time    `json:"sent_at,omitempty" doc:"The Date header, when it is sane."`
	ReceivedAt     time.Time     `json:"received_at"`
	Snippet        string        `json:"snippet" doc:"The start of the text, without quotations. Empty until the text is read."`
	SnippetParts   []SnippetPart `json:"snippet_parts,omitempty" doc:"The snippet cut at the words searched for, when some of them are in the text (or in the attachments' text). Its text is the snippet."`
	SubjectParts   []SnippetPart `json:"subject_parts,omitempty" doc:"The subject cut at the words searched for, when some of them are in it."`
	Tags           []string      `json:"tags,omitempty" doc:"The names of the person's tags on the message."`
	Cases          []string      `json:"cases,omitempty" doc:"The names of the person's cases the message is in."`
	HasNote        bool          `json:"has_note,omitempty" doc:"The person wrote a note on the message."`
	HasAttachments bool          `json:"has_attachments"`
	Mailbox        string        `json:"mailbox" example:"INBOX" doc:"The folder to open the message from."`
	UID            uint32        `json:"uid" doc:"The message's UID in that folder."`
	MessageID      string        `json:"message_id" doc:"The id that GET /messages/{id} takes, to open the message."`
	Seen           bool          `json:"seen" doc:"The server's \\Seen flag. Reading in this app never changes it."`
	ThreadID       int64         `json:"thread_id,omitempty" doc:"The conversation the message is in. Search for thread:<id> to list all of it."`
	Read           bool          `json:"read" doc:"Read in this app: the app's own state, which is what the list shows as read."`
	Flagged        bool          `json:"flagged"`
	Answered       bool          `json:"answered"`
	IgnoredByHand  bool          `json:"ignored_by_hand,omitempty" doc:"Hidden by a manual ignore. Set only in the Ignored view."`
	IgnoredBy      []string      `json:"ignored_by,omitempty" doc:"Names of the rules that hide this message. Set only in the Ignored view."`
	Rank           float32       `json:"rank" doc:"How well it matches. Higher is better."`
	GroupCount     int           `json:"group_count" doc:"With group: how many messages of the conversation or sender match. Otherwise 1."`
}

type searchInput struct {
	Query string `query:"q" required:"true" minLength:"1" maxLength:"500" doc:"What to look for, in the search language: words, \"phrases\", OR, -to-leave-out, and fields such as from:alice, subject:\"budget review\", in:INBOX, has:attachment, after:2025-03-01 or size:>5MB."`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200" doc:"How many messages to return at most."`
	Group string `query:"group" enum:"thread,sender" doc:"Return one message for each conversation or each sender: the best match, with how many of its group match. Without it, every matching message is returned."`
}

type searchOutput struct {
	Body struct {
		Hits []SearchHit `json:"hits" nullable:"false"`
	}
}

func registerSearch(api huma.API, svc SearchService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	huma.Register(api, huma.Operation{
		OperationID: "search-messages", Method: http.MethodGet, Path: "/search", Tags: []string{"search"}, Security: session,
		Summary: "Search the messages in the index",
		Description: "Searches the subject, the people and the text of the messages that the index holds. A message is " +
			"found by its subject as soon as its metadata is indexed, and by its text once the text is read. Folders left out " +
			"of the index, and messages with no copy left on the server, are never returned.",
	}, func(ctx context.Context, in *searchInput) (*searchOutput, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		hits, err := svc.SearchBy(ctx, s.User.ID, in.Query, in.Limit, search.Group(in.Group))
		if err != nil {
			if errors.Is(err, search.ErrEmptyQuery) {
				return nil, huma.Error400BadRequest("Type something to search for.")
			}
			if qerr := queryError(err); qerr != nil {
				return nil, qerr
			}
			return nil, mapError(log, err)
		}
		out := &searchOutput{}
		out.Body.Hits = make([]SearchHit, 0, len(hits))
		for _, h := range hits {
			out.Body.Hits = append(out.Body.Hits, SearchHit{
				ID: h.ID, Subject: h.Subject, From: SearchPerson{Name: h.FromName, Address: h.FromAddr}, SentAt: h.SentAt,
				ReceivedAt: h.ReceivedAt, Snippet: h.Snippet, SnippetParts: partsOf(h.SnippetParts), SubjectParts: partsOf(h.SubjectParts), Tags: h.Tags, Cases: h.Cases, HasNote: h.HasNote, HasAttachments: h.HasAttachments, Mailbox: h.Mailbox,
				UID: h.UID, Rank: h.Rank, GroupCount: h.GroupCount,
				MessageID: mailbox.EncodeID(h.Mailbox, h.UIDValidity, h.UID),
				Seen:      h.Seen, Read: h.Read, ThreadID: h.ThreadID, Flagged: h.Flagged, Answered: h.Answered,
				IgnoredByHand: h.IgnoredByHand, IgnoredBy: h.IgnoredBy,
			})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "search-facets", Method: http.MethodGet, Path: "/search/facets", Tags: []string{"search"}, Security: session,
		Summary:     "Counts for the facet rail",
		Description: "How many messages match the query, by folder and by attachment. Each count leaves out the query's own filter for that facet.",
	}, func(ctx context.Context, in *facetsInput) (*facetsOutput, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		f, err := svc.Facets(ctx, s.User.ID, in.Query)
		if err != nil {
			if qerr := queryError(err); qerr != nil {
				return nil, qerr
			}
			return nil, mapError(log, err)
		}
		out := &facetsOutput{}
		out.Body.Total = f.Total
		out.Body.Mailboxes = make([]FacetMailbox, 0, len(f.Mailboxes))
		for _, m := range f.Mailboxes {
			out.Body.Mailboxes = append(out.Body.Mailboxes, FacetMailbox{Name: m.Name, SpecialUse: m.SpecialUse, Count: m.Count})
		}
		out.Body.Attachments.With = f.WithAttachments
		out.Body.Attachments.Without = f.WithoutAttachment
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "search-histogram", Method: http.MethodGet, Path: "/search/histogram", Tags: []string{"search"}, Security: session,
		Summary:     "How the matching mail is spread over time",
		Description: "The timeline's density: how many matching messages arrived in each month.",
	}, func(ctx context.Context, in *histogramInput) (*histogramOutput, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		b, err := svc.Histogram(ctx, s.User.ID, in.Query)
		if err != nil {
			if qerr := queryError(err); qerr != nil {
				return nil, qerr
			}
			return nil, mapError(log, err)
		}
		out := &histogramOutput{}
		out.Body.Buckets = make([]HistogramBucket, 0, len(b))
		for _, x := range b {
			out.Body.Buckets = append(out.Body.Buckets, HistogramBucket{Month: x.Month, Count: x.Count})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "search-parse", Method: http.MethodGet, Path: "/search/parse", Tags: []string{"search"}, Security: session,
		Summary:     "Cut a query into its clauses",
		Description: "Each clause of the query (a word, a phrase, a field term, an OR or a group) with where it is, and the query with it taken out or negated. A query that cannot be read is refused with the place it went wrong.",
	}, func(ctx context.Context, in *parseInput) (*parseOutput, error) {
		if _, ok := auth.FromContext(ctx); !ok {
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		chips, err := search.Chips(in.Query)
		if err != nil {
			if qerr := queryError(err); qerr != nil {
				return nil, qerr
			}
			return nil, mapError(log, err)
		}
		out := &parseOutput{}
		out.Body.Chips = make([]QueryChip, 0, len(chips))
		for _, c := range chips {
			out.Body.Chips = append(out.Body.Chips, QueryChip{Text: c.Text, Kind: c.Kind, Field: c.Field, Value: c.Value,
				Negated: c.Negated, From: c.From, To: c.To, Without: c.Without, Flipped: c.Flipped})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "search-suggest", Method: http.MethodGet, Path: "/search/suggest", Tags: []string{"search"}, Security: session,
		Summary:     "Values that complete a term being typed",
		Description: "The senders, recipients or folders that start with what was typed, most frequent first, with how many shown messages each holds. Ignored mail is neither suggested nor counted.",
	}, func(ctx context.Context, in *suggestInput) (*suggestOutput, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		list, err := svc.Suggest(ctx, s.User.ID, in.Field, in.Prefix, 8)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &suggestOutput{}
		out.Body.Suggestions = make([]SuggestionItem, 0, len(list))
		for _, x := range list {
			out.Body.Suggestions = append(out.Body.Suggestions, SuggestionItem{Value: x.Value, Label: x.Label, Count: x.Count})
		}
		return out, nil
	})
}
