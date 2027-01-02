// Package api defines the HTTP API with Huma (code-first, G-42). The OpenAPI
// document in api/openapi.yaml is generated from these definitions.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
)

// Prefix is the mount point of the versioned API.
const Prefix = "/api/v1"

// Build identifies the running binary. Set from main via -ldflags.
type Build struct {
	Version string `json:"version" doc:"Release version, or \"dev\"."`
	Commit  string `json:"commit,omitempty" doc:"Source revision."`
}

// Features tells the SPA which parts of the UI to show. A disabled feature is hidden completely (01 §5).
type Features struct {
	AI  bool `json:"ai" doc:"Local AI is configured and reachable."`
	MCP bool `json:"mcp" doc:"The MCP endpoint is enabled."`
}

// Options are the dependencies of the API.
type Options struct {
	// Auth protects every operation that is not marked public. Nil is only for generating the OpenAPI document.
	Auth     *auth.Service
	Features Features
	// Mail serves the mailbox endpoints. Nil leaves them out (generating the OpenAPI document needs a service,
	// see MailDocOnly).
	Mail *mailbox.Service
	// Sync reports on the search index and asks for a refresh. Nil leaves the endpoints out.
	Sync SyncService
	// Search finds messages in the index. Nil leaves the endpoint out.
	Search SearchService
	// Ignore holds and releases mail (rules, and single messages). Nil leaves the endpoints out.
	Ignore IgnoreService
	// Lenses are saved queries with live counts. Nil leaves the endpoints out.
	Lenses LensService
	// Tags are the person's own labels, and the bulk actions that apply them. Nil leaves the endpoints out.
	Tags TagService
	// Cases are the person's collections of messages for a matter. Nil leaves the endpoints out.
	Cases CaseService
	// Rules tag and collect new mail by a query. Nil leaves the endpoints out.
	Rules AutoRuleService
	// Tokens are the access tokens of the MCP endpoint. Nil leaves the endpoints out.
	Tokens TokenService
	// MCPURL is the address of the MCP endpoint that the token form shows to clients. Empty: the web address plus /mcp.
	MCPURL string
	// AttachmentTexts give the text that was read from an attachment. Nil leaves the endpoint out.
	AttachmentTexts AttachmentTextService
	// Exports write selections of messages to files. Nil leaves the endpoints out.
	Exports ExportService
	// Notes are the person's private notes on messages. Nil leaves the endpoints out.
	Notes NoteService
	// Bundles sort mail by intent, with corrections for senders. Nil leaves the endpoints out.
	Bundles BundleService
	// Read is the app's own read state. Nil leaves the endpoints out.
	Read ReadService
	// Correspondents are the people and organisations in the mail, and the VIP marks. Nil leaves the endpoints out.
	Correspondents CorrespondentService
	// Shelf lists every attachment, deduplicated by hash. Nil leaves the endpoints out.
	Shelf ShelfService
	// Files is the file browser: a virtual file system over the attachments. Nil leaves the endpoints out.
	Files FilesService
	Log   *slog.Logger
	// MailDocOnly registers the mailbox operations without a service, only so they appear in the document.
	MailDocOnly bool
}

type metaOutput struct {
	Body struct {
		Name  string `json:"name" example:"Franking"`
		Build Build  `json:"build"`
	}
}

type meOutput struct {
	Body Me
}

// Me is the signed-in user.
type Me struct {
	ID               string    `json:"id" example:"usr_12" doc:"Opaque user id."`
	Name             string    `json:"name,omitempty"`
	Email            string    `json:"email,omitempty"`
	Role             string    `json:"role" enum:"user,admin"`
	MailboxConnected bool      `json:"mailbox_connected" doc:"Whether a Dovecot mailbox has been connected (02 §3)."`
	CSRFToken        string    `json:"csrf_token" doc:"Send this in the X-CSRF-Token header on every POST, PUT, PATCH and DELETE."`
	SessionExpiresAt time.Time `json:"session_expires_at"`
	Features         Features  `json:"features"`
}

// New registers the API on mux and returns the Huma instance.
func New(mux *http.ServeMux, b Build, opt Options) huma.API {
	cfg := huma.DefaultConfig("Franking API", b.Version)
	cfg.Info.Description = "Franking: a read-only Dovecot mail archive explorer. Authentication is a session cookie; " +
		"state-changing requests also need the X-CSRF-Token header."
	cfg.Servers = []*huma.Server{{URL: Prefix}}
	cfg.OpenAPIPath = "/openapi"
	cfg.DocsPath = "" // no interactive docs UI in the app
	cfg.SchemasPath = ""
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"session": {Type: "apiKey", In: "cookie", Name: "frk_session", Description: "Opaque session cookie set by /auth/callback."},
	}
	// Huma serves Prefix+"/openapi.json|yaml" when the router is mounted under Prefix.
	api := humago.NewWithPrefix(mux, Prefix, cfg)
	if opt.Auth != nil {
		api.UseMiddleware(opt.Auth.Middleware())
	}

	huma.Register(api, huma.Operation{
		OperationID: "get-meta",
		Method:      http.MethodGet,
		Path:        "/meta",
		Summary:     "Application metadata",
		Description: "Public. Used by the SPA to check connectivity and show the version.",
		Tags:        []string{"meta"},
		Metadata:    map[string]any{auth.MetaPublic: true},
	}, func(context.Context, *struct{}) (*metaOutput, error) {
		out := &metaOutput{}
		out.Body.Name = "Franking"
		out.Body.Build = b
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-me",
		Method:      http.MethodGet,
		Path:        "/me",
		Summary:     "The signed-in user",
		Description: "Who the session belongs to, their role, and the CSRF token for this session. 401 when not signed in.",
		Tags:        []string{"auth"},
		Security:    []map[string][]string{{"session": {}}},
		Errors:      []int{http.StatusUnauthorized},
	}, func(ctx context.Context, _ *struct{}) (*meOutput, error) {
		sess, ok := auth.FromContext(ctx)
		if !ok { // the middleware guarantees this; never answer without a session
			return nil, huma.Error401Unauthorized("Sign in to continue.")
		}
		u := sess.User
		out := &meOutput{}
		out.Body = Me{
			ID: "usr_" + strconv.FormatInt(u.ID, 10), Role: u.Role, MailboxConnected: u.ImapLogin != nil,
			CSRFToken: sess.CSRF, SessionExpiresAt: sess.ExpiresAt, Features: opt.Features,
		}
		if u.DisplayName != nil {
			out.Body.Name = *u.DisplayName
		}
		if u.Email != nil {
			out.Body.Email = *u.Email
		}
		return out, nil
	})

	log := opt.Log
	if log == nil {
		log = slog.Default()
	}
	if opt.Mail != nil || opt.MailDocOnly {
		registerMail(api, opt.Mail, log)
	}
	if opt.Sync != nil || opt.MailDocOnly {
		registerSync(api, opt.Sync, log)
	}
	if opt.Search != nil || opt.MailDocOnly {
		registerSearch(api, opt.Search, log)
	}
	if opt.Ignore != nil || opt.MailDocOnly {
		registerIgnore(api, opt.Ignore, log)
	}
	if opt.Lenses != nil || opt.MailDocOnly {
		registerLenses(api, opt.Lenses, log)
	}
	if opt.Tags != nil || opt.MailDocOnly {
		registerTags(api, opt.Tags, log)
	}
	if opt.Cases != nil || opt.MailDocOnly {
		registerCases(api, opt.Cases, log)
	}
	if opt.Rules != nil || opt.MailDocOnly {
		registerAutoRules(api, opt.Rules, log)
	}
	if opt.Tokens != nil || opt.MailDocOnly {
		registerTokens(api, opt.Tokens, opt.Auth, opt.MCPURL, log)
	}
	if opt.AttachmentTexts != nil || opt.MailDocOnly {
		registerAttachmentText(api, opt.AttachmentTexts, log)
	}
	if opt.Notes != nil || opt.MailDocOnly {
		registerNotes(api, opt.Notes, log)
	}
	if opt.Exports != nil || opt.MailDocOnly {
		registerExports(api, opt.Exports, log)
	}
	if opt.Bundles != nil || opt.MailDocOnly {
		registerBundles(api, opt.Bundles, log)
	}
	if opt.Read != nil || opt.MailDocOnly {
		registerRead(api, opt.Read, log)
	}
	if opt.Correspondents != nil || opt.MailDocOnly {
		registerCorrespondents(api, opt.Correspondents, log)
	}
	if opt.Shelf != nil || opt.MailDocOnly {
		registerShelf(api, opt.Shelf, log)
	}
	if opt.Files != nil || opt.MailDocOnly {
		registerFiles(api, opt.Files, log)
	}

	return api
}
