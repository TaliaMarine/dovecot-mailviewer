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

// CorrespondentService is what the people endpoints need (docs/spec/06 §5).
type CorrespondentService interface {
	Correspondents(ctx context.Context, userID int64, p search.CorrespondentParams) (search.CorrespondentPage, error)
	Organisations(ctx context.Context, userID int64, p search.CorrespondentParams) (search.OrganisationPage, error)
	Correspondent(ctx context.Context, userID int64, address string) (search.CorrespondentCard, error)
	SetVIP(ctx context.Context, userID int64, address string, vip bool) error
}

// Correspondent is a person in the list.
type Correspondent struct {
	Address    string    `json:"address" doc:"Lower case. People are merged by address."`
	Name       string    `json:"name,omitempty" doc:"A name used with the address."`
	Domain     string    `json:"domain" doc:"The organisation: what follows the @."`
	Received   int       `json:"received" doc:"Messages from them."`
	Sent       int       `json:"sent" doc:"Messages from you to them, in To or Cc."`
	FirstAt    time.Time `json:"first_at"`
	LastAt     time.Time `json:"last_at"`
	VIP        bool      `json:"vip"`
	FromSearch string    `json:"from_search" doc:"The search that lists what they wrote: from:address."`
	ToSearch   string    `json:"to_search" doc:"The search that lists what you wrote to them: to:address."`
}

// Organisation is a domain and the people at it.
type Organisation struct {
	Domain     string    `json:"domain"`
	People     int       `json:"people"`
	Received   int       `json:"received"`
	Sent       int       `json:"sent"`
	VIPs       int       `json:"vips" doc:"How many of the people are VIPs."`
	FirstAt    time.Time `json:"first_at"`
	LastAt     time.Time `json:"last_at"`
	FromSearch string    `json:"from_search" doc:"The search that lists everything they wrote: from:@domain."`
}

// CorrespondentName is a name seen with an address.
type CorrespondentName struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// CorrespondentMonth is the mail of one month, both ways.
type CorrespondentMonth struct {
	Month    string `json:"month" example:"2025-03" doc:"yyyy-mm, in UTC."`
	Received int    `json:"received"`
	Sent     int    `json:"sent"`
}

// CorrespondentCard is the person card.
type CorrespondentCard struct {
	Address           string               `json:"address"`
	Domain            string               `json:"domain"`
	Names             []CorrespondentName  `json:"names" nullable:"false" doc:"The names seen with the address, the most used first."`
	Aliases           []string             `json:"aliases" nullable:"false" doc:"Other addresses that wrote under one of those names. Likely the same person; this app does not merge them."`
	Received          int                  `json:"received"`
	Sent              int                  `json:"sent"`
	FirstAt           time.Time            `json:"first_at"`
	LastAt            time.Time            `json:"last_at"`
	Threads           int                  `json:"threads" doc:"Conversations the two of you share."`
	Monthly           []CorrespondentMonth `json:"monthly" nullable:"false" doc:"The last 60 months that have mail, oldest first."`
	SharedFiles       int                  `json:"shared_files" doc:"Different files (by SHA-256) that travelled between the two of you."`
	SharedAttachments int                  `json:"shared_attachments" doc:"Attachments in the mail between the two of you, counting a file each time it was sent."`
	MyReplySecs       *float64             `json:"my_reply_secs,omitempty" doc:"The median time you take to answer them, in seconds. Replies after 90 days are not counted."`
	TheirReplySecs    *float64             `json:"their_reply_secs,omitempty" doc:"The median time they take to answer you, in seconds."`
	VIP               bool                 `json:"vip"`
	FromSearch        string               `json:"from_search"`
	ToSearch          string               `json:"to_search"`
}

type correspondentsInput struct {
	Query  string `query:"q" maxLength:"500" doc:"Which mail counts, in the search language. Empty is all shown mail."`
	Search string `query:"search" maxLength:"100" doc:"Part of a name or an address."`
	Org    string `query:"org" maxLength:"255" doc:"Only people at this domain."`
	VIP    bool   `query:"vip" doc:"Only VIPs."`
	Sort   string `query:"sort" default:"volume" enum:"volume,recent,name"`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor string `query:"cursor" maxLength:"500" doc:"The next_cursor of the page before."`
}

type correspondentsOutput struct {
	Body struct {
		Correspondents []Correspondent `json:"correspondents" nullable:"false"`
		Total          int             `json:"total" doc:"People that match, in all pages."`
		NextCursor     string          `json:"next_cursor,omitempty"`
	}
}

type organisationsInput struct {
	Query  string `query:"q" maxLength:"500"`
	Search string `query:"search" maxLength:"100" doc:"Part of a name or an address of a person at the organisation."`
	VIP    bool   `query:"vip" doc:"Only organisations of VIPs, counting those people only."`
	Sort   string `query:"sort" default:"volume" enum:"volume,recent,name"`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor string `query:"cursor" maxLength:"500"`
}

type organisationsOutput struct {
	Body struct {
		Organisations []Organisation `json:"organisations" nullable:"false"`
		Total         int            `json:"total"`
		NextCursor    string         `json:"next_cursor,omitempty"`
	}
}

type correspondentInput struct {
	Address string `path:"address" maxLength:"254" doc:"An address, in any case of letters."`
}

type correspondentOutput struct{ Body CorrespondentCard }

func correspondentErr(log *slog.Logger) func(error) error {
	return func(err error) error {
		if qerr := queryError(err); qerr != nil {
			return qerr
		}
		switch {
		case errors.Is(err, search.ErrAddress):
			return huma.Error400BadRequest("Write an address such as alice@example.test.")
		case errors.Is(err, search.ErrNoCorrespondent):
			return huma.Error404NotFound("Nobody by that address wrote to you, or was written to by you, in the mail that is shown.")
		case errors.Is(err, search.ErrCorrespondentSort):
			return huma.Error400BadRequest("Sort by volume, recent or name.")
		case errors.Is(err, search.ErrCorrespondentCursor):
			return huma.Error400BadRequest("That page cursor is not one this list gave. Start again from the first page.")
		}
		return mapError(log, err)
	}
}

func registerCorrespondents(api huma.API, svc CorrespondentService, log *slog.Logger) {
	session := []map[string][]string{{"session": {}}}
	signedIn := func(ctx context.Context) (int64, error) {
		s, ok := auth.FromContext(ctx)
		if !ok {
			return 0, huma.Error401Unauthorized("Sign in to continue.")
		}
		return s.User.ID, nil
	}
	fail := correspondentErr(log)

	huma.Register(api, huma.Operation{
		OperationID: "list-correspondents", Method: http.MethodGet, Path: "/correspondents", Tags: []string{"correspondents"}, Security: session,
		Summary: "The people you wrote to or heard from",
		Description: "Derived from the mail that is shown (ignored mail does not count), merged by address. A message from you counts for each person it " +
			"was sent to; people on the To or Cc line of mail that others wrote are not counted. Your own addresses are the one you signed in with " +
			"and every address that wrote in the Sent folder.",
	}, func(ctx context.Context, in *correspondentsInput) (*correspondentsOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		page, err := svc.Correspondents(ctx, uid, search.CorrespondentParams{Query: in.Query, Search: in.Search, Org: in.Org, VIP: in.VIP, Sort: in.Sort, Limit: in.Limit, Cursor: in.Cursor})
		if err != nil {
			return nil, fail(err)
		}
		out := &correspondentsOutput{}
		out.Body.Total, out.Body.NextCursor = page.Total, page.Next
		out.Body.Correspondents = make([]Correspondent, 0, len(page.Items))
		for _, c := range page.Items {
			out.Body.Correspondents = append(out.Body.Correspondents, Correspondent{Address: c.Address, Name: c.Name, Domain: c.Domain, Received: c.Received,
				Sent: c.Sent, FirstAt: c.FirstAt, LastAt: c.LastAt, VIP: c.VIP, FromSearch: "from:" + c.Address, ToSearch: "to:" + c.Address})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-correspondent", Method: http.MethodGet, Path: "/correspondents/{address}", Tags: []string{"correspondents"}, Security: session,
		Summary:     "The card of one person",
		Description: "Names seen, first and last contact, monthly volume both ways, shared files, median reply times, and other addresses used under the same name.",
		Errors:      []int{http.StatusNotFound},
	}, func(ctx context.Context, in *correspondentInput) (*correspondentOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		c, err := svc.Correspondent(ctx, uid, in.Address)
		if err != nil {
			return nil, fail(err)
		}
		out := &correspondentOutput{Body: CorrespondentCard{
			Address: c.Address, Domain: c.Domain, Aliases: c.Aliases, Received: c.Received, Sent: c.Sent, FirstAt: c.FirstAt, LastAt: c.LastAt, Threads: c.Threads,
			SharedFiles: c.SharedFiles, SharedAttachments: c.SharedAttachments, MyReplySecs: c.MyReplySecs, TheirReplySecs: c.TheirReplySecs, VIP: c.VIP,
			FromSearch: "from:" + c.Address, ToSearch: "to:" + c.Address,
			Names: make([]CorrespondentName, 0, len(c.Names)), Monthly: make([]CorrespondentMonth, 0, len(c.Monthly)),
		}}
		for _, n := range c.Names {
			out.Body.Names = append(out.Body.Names, CorrespondentName{Name: n.Name, Count: n.Count})
		}
		for _, m := range c.Monthly {
			out.Body.Monthly = append(out.Body.Monthly, CorrespondentMonth{Month: m.Month, Received: m.Received, Sent: m.Sent})
		}
		if out.Body.Aliases == nil {
			out.Body.Aliases = []string{}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-vip", Method: http.MethodPut, Path: "/correspondents/{address}/vip", Tags: []string{"correspondents"}, Security: session,
		Summary:       "Mark an address as a VIP",
		Description:   "The mark is the person's own and is never written to the mail server. It makes is:vip match what the address sent. Marking twice changes nothing.",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *correspondentInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fail(svc.SetVIP(ctx, uid, in.Address, true))
	})

	huma.Register(api, huma.Operation{
		OperationID: "clear-vip", Method: http.MethodDelete, Path: "/correspondents/{address}/vip", Tags: []string{"correspondents"}, Security: session,
		Summary: "Take the VIP mark off an address", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *correspondentInput) (*struct{}, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fail(svc.SetVIP(ctx, uid, in.Address, false))
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-organisations", Method: http.MethodGet, Path: "/organisations", Tags: []string{"correspondents"}, Security: session,
		Summary:     "People grouped by the domain of their address",
		Description: "The same counts as the people list, added up for each domain.",
	}, func(ctx context.Context, in *organisationsInput) (*organisationsOutput, error) {
		uid, err := signedIn(ctx)
		if err != nil {
			return nil, err
		}
		page, err := svc.Organisations(ctx, uid, search.CorrespondentParams{Query: in.Query, Search: in.Search, VIP: in.VIP, Sort: in.Sort, Limit: in.Limit, Cursor: in.Cursor})
		if err != nil {
			return nil, fail(err)
		}
		out := &organisationsOutput{}
		out.Body.Total, out.Body.NextCursor = page.Total, page.Next
		out.Body.Organisations = make([]Organisation, 0, len(page.Items))
		for _, o := range page.Items {
			out.Body.Organisations = append(out.Body.Organisations, Organisation{Domain: o.Domain, People: o.People, Received: o.Received, Sent: o.Sent, VIPs: o.VIPs,
				FirstAt: o.FirstAt, LastAt: o.LastAt, FromSearch: "from:@" + o.Domain})
		}
		return out, nil
	})
}
