// Package search finds messages in a user's index: it parses the query language (package query, docs/spec/05 §1),
// plans it into one statement (plan.go) and runs that statement in the user's own database.
//
// Every query runs in the user's own database, so the results can only ever be that user's messages.
package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
)

// MaxQueryBytes bounds what a person can type. A longer query is refused rather than cut.
const MaxQueryBytes = 500

// ErrEmptyQuery means there was nothing to search for.
var ErrEmptyQuery = errors.New("search: the query is empty")

var errTooLong = errors.New("search: the query is too long")

// Hit is one message that matches. Mailbox and UID say where to open it: the copy that is shown is the one in the
// inbox if there is one, else the newest.
type Hit struct {
	ID             int64
	Subject        string
	FromName       string
	FromAddr       string
	SentAt         *time.Time
	ReceivedAt     time.Time
	Snippet        string
	HasAttachments bool
	Mailbox        string
	UID            uint32
	UIDValidity    uint32
	// The copy's state, as the server last reported it.
	Seen, Flagged, Answered bool
	// Read is the app's own read state (G-03a), not the server's \Seen.
	Read bool
	// ThreadID is the conversation the message is in: thread:<ThreadID> lists all of it.
	ThreadID int64
	// Why the message is hidden, for the Ignored view: by hand, and the names of the rules that match it.
	IgnoredByHand bool
	IgnoredBy     []string
	Rank          float32
	// GroupCount is how many messages of the group match, for results grouped by conversation or sender. 1 otherwise.
	GroupCount int
	// SubjectParts and SnippetParts are the subject and the snippet cut at the words searched for. Empty when none of
	// them is in it; the plain Subject and Snippet are then all there is.
	SubjectParts, SnippetParts []Part
	// Tags are the names of the person's tags on the message.
	Tags []string
	// Cases are the names of the person's cases the message is in.
	Cases []string
	// HasNote says the person wrote a note on the message.
	HasNote bool
}

// Service searches the indexes of users.
type Service struct {
	Users *userdb.Manager
	// Now is the reference for newer: and older:. Nil uses the clock.
	Now func() time.Time
	// RankNorm is the normalization flag given to ts_rank_cd: 0 ignores the length of a message, 1 divides by 1 + the log of it, 2
	// by the length, and the flags add (PostgreSQL's documentation lists them). With 0, a long document that says a word often
	// outranks a short mail about it.
	RankNorm int
	// Accounts gives the addresses the person signs in with (their e-mail address and their IMAP login), which count as their
	// own for the follow-up radar and the correspondents. Nil knows none: the addresses that wrote in the Sent folder still count.
	Accounts func(ctx context.Context, userID int64) []string
}

// Search runs a query for one user: the best matches first, then the newest. Messages that have no copy left on the
// server, and messages that live only in folders the user has left out of the index, are never returned.
//
// A query that cannot be parsed or planned returns a *query.Error that says where the problem is.
func (s *Service) Search(ctx context.Context, userID int64, text string, limit int) ([]Hit, error) {
	return s.SearchBy(ctx, userID, text, limit, GroupNone)
}

// SearchBy is Search with the results grouped: one row for each conversation or sender, the best match of each.
func (s *Service) SearchBy(ctx context.Context, userID int64, text string, limit int, group Group) ([]Hit, error) {
	if !group.Valid() {
		return nil, ErrGroup
	}
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmptyQuery
	}
	if len(text) > MaxQueryBytes {
		return nil, errTooLong
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q, err := query.Parse(text)
	if err != nil {
		return nil, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, err
	}
	plan, err := compile(q, s.clock(), limit, sc, group, s.RankNorm)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, plan.SQL, plan.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	for rows.Next() {
		var h Hit
		var uid, validity int64
		var fromName, fromAddr, snippet *string
		var flags []string
		var thread *int64
		if err := rows.Scan(&h.ID, &h.Subject, &fromName, &fromAddr, &h.SentAt, &h.ReceivedAt, &snippet, &h.HasAttachments,
			&h.Mailbox, &uid, &validity, &flags, &h.Rank, &h.Read, &thread, &h.GroupCount); err != nil {
			return nil, err
		}
		h.UID, h.UIDValidity = uint32(uid), uint32(validity)
		if thread != nil {
			h.ThreadID = *thread
		}
		h.Seen = slices.Contains(flags, `\Seen`)
		h.Flagged = slices.Contains(flags, `\Flagged`)
		h.Answered = slices.Contains(flags, `\Answered`)
		if fromName != nil {
			h.FromName = *fromName
		}
		if fromAddr != nil {
			h.FromAddr = *fromAddr
		}
		if snippet != nil {
			h.Snippet = *snippet
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := highlight(ctx, pool, out, plan.Words); err != nil {
		return nil, err
	}
	if err := loadCases(ctx, pool, out); err != nil {
		return nil, err
	}
	if err := loadTags(ctx, pool, out); err != nil {
		return nil, err
	}
	// The Ignored view says why each message is hidden. Shown mail has no reasons to give.
	if viewOf(q.Root) == viewIgnored && len(out) > 0 {
		ids := make([]int64, len(out))
		for i, h := range out {
			ids[i] = h.ID
		}
		why, err := s.reasons(ctx, pool, sc.rules, ids)
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].IgnoredByHand = why[out[i].ID].Manual
			out[i].IgnoredBy = why[out[i].ID].Rules
		}
	}
	return out, nil
}
