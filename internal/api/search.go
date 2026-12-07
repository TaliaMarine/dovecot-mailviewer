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
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// SearchService is what the search endpoint needs.
type SearchService interface {
	Search(ctx context.Context, userID int64, query string, limit int) ([]search.Hit, error)
}

// SearchPerson is a name and an address as the message gives them.
type SearchPerson struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
}

// SearchHit is one message that matches.
type SearchHit struct {
	ID             int64        `json:"id" doc:"The message in the index. Stable across folders, moves and rebuilds."`
	Subject        string       `json:"subject"`
	From           SearchPerson `json:"from"`
	SentAt         *time.Time   `json:"sent_at,omitempty" doc:"The Date header, when it is sane."`
	ReceivedAt     time.Time    `json:"received_at"`
	Snippet        string       `json:"snippet" doc:"The start of the text, without quotations. Empty until the text is read."`
	HasAttachments bool         `json:"has_attachments"`
	Mailbox        string       `json:"mailbox" example:"INBOX" doc:"The folder to open the message from."`
	UID            uint32       `json:"uid" doc:"The message's UID in that folder."`
	Rank           float32      `json:"rank" doc:"How well it matches. Higher is better."`
}

type searchInput struct {
	Query string `query:"q" required:"true" minLength:"1" maxLength:"500" doc:"What to look for, in the search language: words, \"phrases\", OR, -to-leave-out, and fields such as from:alice, subject:\"budget review\", in:INBOX, has:attachment, after:2025-03-01 or size:>5MB."`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200" doc:"How many messages to return at most."`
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
		hits, err := svc.Search(ctx, s.User.ID, in.Query, in.Limit)
		if err != nil {
			if errors.Is(err, search.ErrEmptyQuery) {
				return nil, huma.Error400BadRequest("Type something to search for.")
			}
			// A query that does not parse says where: the message carries the character, and never the whole query.
			var qe *query.Error
			if errors.As(err, &qe) {
				return nil, huma.Error400BadRequest(qe.Error())
			}
			return nil, mapError(log, err)
		}
		out := &searchOutput{}
		out.Body.Hits = make([]SearchHit, 0, len(hits))
		for _, h := range hits {
			out.Body.Hits = append(out.Body.Hits, SearchHit{
				ID: h.ID, Subject: h.Subject, From: SearchPerson{Name: h.FromName, Address: h.FromAddr}, SentAt: h.SentAt,
				ReceivedAt: h.ReceivedAt, Snippet: h.Snippet, HasAttachments: h.HasAttachments, Mailbox: h.Mailbox,
				UID: h.UID, Rank: h.Rank,
			})
		}
		return out, nil
	})
}
