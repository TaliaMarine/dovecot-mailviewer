// Package search finds messages in a user's index: it parses the query language (package query, docs/spec/05 §1),
// plans it into one statement (plan.go) and runs that statement in the user's own database.
//
// Every query runs in the user's own database, so the results can only ever be that user's messages.
package search

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
)

// MaxQueryBytes bounds what a person can type. A longer query is refused rather than cut.
const MaxQueryBytes = 500

// ErrEmptyQuery means there was nothing to search for.
var ErrEmptyQuery = errors.New("search: the query is empty")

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
	Rank           float32
}

// Service searches the indexes of users.
type Service struct {
	Users *userdb.Manager
	// Now is the reference for newer: and older:. Nil uses the clock.
	Now func() time.Time
}

// Search runs a query for one user: the best matches first, then the newest. Messages that have no copy left on the
// server, and messages that live only in folders the user has left out of the index, are never returned.
//
// A query that cannot be parsed or planned returns a *query.Error that says where the problem is.
func (s *Service) Search(ctx context.Context, userID int64, text string, limit int) ([]Hit, error) {
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmptyQuery
	}
	if len(text) > MaxQueryBytes {
		return nil, errors.New("search: the query is too long")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q, err := query.Parse(text)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	plan, err := compile(q, now, limit)
	if err != nil {
		return nil, err
	}
	pool, err := s.Users.For(ctx, userID)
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
		var uid int64
		var fromName, fromAddr, snippet *string
		if err := rows.Scan(&h.ID, &h.Subject, &fromName, &fromAddr, &h.SentAt, &h.ReceivedAt, &snippet, &h.HasAttachments,
			&h.Mailbox, &uid, &h.Rank); err != nil {
			return nil, err
		}
		h.UID = uint32(uid)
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
	return out, rows.Err()
}
