package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/syncer"
)

// SyncService is what the sync endpoints need from the sync engine.
type SyncService interface {
	Status(ctx context.Context, userID int64) ([]syncer.MailboxStatus, error)
	// Refresh queues a pass over every folder of the user, now.
	Refresh(ctx context.Context, userID int64) error
}

// SyncMailbox is how far the index of one folder is.
type SyncMailbox struct {
	Name         string     `json:"name" example:"INBOX"`
	SpecialUse   string     `json:"special_use,omitempty" enum:"archive,sent,trash,junk,drafts,flagged,all"`
	State        string     `json:"state" enum:"new,syncing,ready,error" doc:"new: not looked at yet. syncing: a pass is running. ready: up to date as of last_synced_at. error: the last pass failed and will be tried again."`
	Indexed      int        `json:"indexed" doc:"Messages the index holds."`
	OnServer     int        `json:"on_server" doc:"Messages the mail server held when last looked at."`
	Pending      int        `json:"pending" doc:"Messages still to fetch in the running pass."`
	TextPending  int        `json:"text_pending" doc:"Messages whose subject and people are indexed but whose text is not read yet. They are not found by their words yet."`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	Failing      bool       `json:"failing" doc:"The last pass failed. Details are in the server's log, never here."`
	Excluded     bool       `json:"excluded" doc:"Left out of the index by the user: still readable live."`
}

type syncOutput struct {
	Body struct {
		Indexing  bool          `json:"indexing" doc:"Some folder is not fully indexed yet, so search results may be missing mail."`
		Mailboxes []SyncMailbox `json:"mailboxes" nullable:"false"`
	}
}

func registerSync(api huma.API, svc SyncService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	userID := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "get-sync", Method: http.MethodGet, Path: "/sync", Tags: []string{"sync"}, Security: session,
		Summary:     "How far the search index of each folder is",
		Description: "Reads the index only: it never contacts the mail server.",
	}, func(ctx context.Context, _ *struct{}) (*syncOutput, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		list, err := svc.Status(ctx, uid)
		if err != nil {
			return nil, mapError(log, err)
		}
		out := &syncOutput{}
		out.Body.Mailboxes = []SyncMailbox{}
		for _, m := range list {
			out.Body.Mailboxes = append(out.Body.Mailboxes, SyncMailbox{
				Name: m.Name, SpecialUse: m.SpecialUse, State: m.State, Indexed: m.Indexed, OnServer: m.OnServer, Pending: m.Pending,
				TextPending:  m.TextPending,
				LastSyncedAt: m.LastSyncedAt, Failing: m.Failing, Excluded: m.Excluded,
			})
			if !m.Excluded && (m.State == "new" || m.State == "syncing" || m.Pending > 0 || m.TextPending > 0) {
				out.Body.Indexing = true
			}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "refresh-sync", Method: http.MethodPost, Path: "/sync", Tags: []string{"sync"}, Security: session,
		Summary: "Look at the mail server again now", Description: "Queues a pass and returns at once. Repeating it while one waits changes nothing.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
		uid, err := userID(ctx)
		if err != nil {
			return nil, err
		}
		return nil, mapError(log, svc.Refresh(ctx, uid))
	})
}
