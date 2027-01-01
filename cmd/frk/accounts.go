package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

// accountAddresses gives the search service the addresses a person signs in with: their e-mail address at the identity provider and their
// IMAP login. The follow-up radar and the correspondents treat these as the person's own (decision CORR-2); what they sent from other
// addresses is found in their Sent folder. A failed lookup returns none, and the Sent folder is then all there is to go on.
func accountAddresses(control *pgxpool.Pool) func(ctx context.Context, userID int64) []string {
	q := db.New(control)
	return func(ctx context.Context, userID int64) []string {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return nil
		}
		var out []string
		if u.Email != nil {
			out = append(out, *u.Email)
		}
		if u.ImapLogin != nil {
			out = append(out, *u.ImapLogin)
		}
		return out
	}
}
