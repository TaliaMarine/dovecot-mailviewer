// Command frk is the Franking server and its admin subcommands.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/config"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/httpx"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/jobs"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mcpserver"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/syncer"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/telemetry"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/webui"
)

// Set with -ldflags "-X main.version=… -X main.commit=…".
var (
	version = "dev"
	commit  = ""
)

const usage = `usage: frk <command>

commands:
  serve          run the HTTP API and workers (see FRK_ROLES)
  migrate        apply pending database migrations
  config print   print the effective configuration, secrets redacted
  openapi        write the OpenAPI document (YAML) to stdout
  keys           generate, status, rotate and verify master keys (frk keys help)
  seed           fill the dev Dovecot with a synthetic mailbox (see -h)
  eval           measure search quality against your own questions (frk eval help)
  healthcheck    exit 0 if the local server answers (for the container HEALTHCHECK)
  version        print the version
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "frk:", err)
		os.Exit(1)
	}
}

// watchDial adapts the mailbox service to the watcher.
type watchDial struct{ svc *mailbox.Service }

func (d watchDial) Watch(ctx context.Context, userID int64, onChange func()) (syncer.Idler, error) {
	sess, err := d.svc.Watch(ctx, userID, onChange)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("missing command")
	}
	switch args[0] {
	case "version":
		fmt.Println(version, commit)
		return nil
	case "openapi":
		return printOpenAPI()
	case "config":
		if len(args) != 2 || args[1] != "print" {
			return errors.New("usage: frk config print")
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		b, err := cfg.Redacted()
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	case "migrate":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := store.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return err
		}
		fmt.Println("migrations applied")
		return nil
	case "keys":
		return runKeys(args[1:])
	case "seed":
		return runSeed(args[1:])
	case "eval":
		return runEval(args[1:])
	case "serve":
		return serve()
	case "healthcheck":
		return runHealthcheck(args[1:])
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.SlogLevel()}
	if cfg.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The master key first: a missing or unsafe key is a mistake in the setup, and must stop the server before it
	// connects to anything or changes the database.
	keys, err := loadKeyring(cfg)
	if err != nil {
		return err
	}

	if cfg.AutoMigrate {
		if err := store.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return err
		}
	}
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	tel, err := telemetry.New(ctx, telemetry.Options{ServiceVersion: version})
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(c)
	}()
	proxies, err := cfg.TrustedProxyPrefixes()
	if err != nil {
		return err
	}

	var authSvc *auth.Service
	if cfg.HasRole(config.RoleAPI) {
		ac, err := authConfig(cfg)
		if err != nil {
			return err
		}
		authSvc, err = auth.NewService(ac, pool, keys, log, auth.Options{
			ClientIP:  func(r *http.Request) string { return httpx.ClientIP(r, proxies) },
			RequestID: httpx.RequestID,
		})
		if err != nil {
			return err
		}
	}

	authLimiter := httpx.NewLimiter(cfg.AuthRateLimitRPS, cfg.AuthRateLimitBurst)
	authLimiter.OnLimit = httpx.RedirectNavigations("/slow-down")

	// Each user's own database. It is made the first time it is needed.
	users, err := userdb.NewManager(pool, keys, userdb.Config{
		ControlURL: cfg.DatabaseURL, Prefix: cfg.UserDBPrefix, MaxConns: int32(cfg.UserDBMaxConns),
		RevokeSharedDatabases: cfg.UserDBRevokeShared, Template: cfg.UserDBTemplate, BackupRole: cfg.UserDBBackupRole, Log: log,
	})
	if err != nil {
		return err
	}
	defer users.Close()

	// The mailbox service reads mail for the API (clicks) and, on its own connections, for the sync (background). The
	// workers need it too, so it exists whenever either role runs.
	var jobClient *river.Client[pgx.Tx] // made below; the callback below uses it once it exists
	var mailSvc *mailbox.Service
	var syncControl api.SyncService
	var searchSvc api.SearchService
	var ignoreSvc api.IgnoreService
	var lensSvc api.LensService
	var tagSvc api.TagService
	var caseSvc api.CaseService
	var attachTextSvc api.AttachmentTextService
	var tokenSvc *tokens.Service // nil unless the MCP endpoint is on
	var tokenAPI api.TokenService
	var mcpExports *syncer.Exports
	var mcpHandler http.Handler
	var ruleSvc api.AutoRuleService
	var exportSvc api.ExportService
	var noteSvc api.NoteService
	var bundleSvc api.BundleService
	var readSvc api.ReadService
	var correspondentSvc api.CorrespondentService
	var shelfSvc api.ShelfService
	var filesSvc api.FilesService
	if cfg.HasRole(config.RoleAPI) || cfg.HasRole(config.RoleWorker) {
		if cfg.IMAPAddr == "" {
			return errors.New("FRK_IMAP_ADDR is not set: the app needs the Dovecot IMAPS address, for example mail.example:993")
		}
		mc := mailbox.Config{
			IMAP: imap.Config{Addr: cfg.IMAPAddr, CAFile: cfg.IMAPCAFile},
			// Remote images load only through this proxy, which can reach public web servers and nothing else.
			Images: imgproxy.New(imgproxy.Options{}),
			UserDB: users,
			// A mailbox that was just connected is indexed now, not at the next poll.
			OnConnected: func(ctx context.Context, userID int64) {
				if jobClient == nil {
					return
				}
				if err := syncer.Enqueue(context.WithoutCancel(ctx), jobClient, userID); err != nil {
					log.Warn("could not queue the first sync", "user", userID, "error", err)
				}
			},
		}
		if authSvc != nil {
			mc.Audit = authSvc.Audit
		}
		mailSvc = mailbox.New(pool, keys, mc, log)
		mailSvc.Start(ctx)
		defer mailSvc.Close()
	}

	// The sync engine and the job queue that runs it.
	jo := jobs.Options{Log: log, Roles: cfg.HasRole}
	var sy *syncer.Syncer
	if mailSvc != nil {
		sy = syncer.New(users, syncer.FromSessions(mailSvc.Background), syncer.Config{Log: log, Extractor: extract.New(cfg.PdfToText), OCR: ocrFor(cfg), OCRParallel: cfg.OCRParallel})
		sy.Install(&jo, db.New(pool), log)
		// Exports are written, and served, by the process that runs the export role: the files are on its disk.
		if cfg.HasRole(config.RoleAPI) || cfg.HasRole(config.RoleExport) {
			dir := cfg.ExportDir
			if dir == "" {
				dir = filepath.Join(os.TempDir(), "frk-exports")
			}
			ex := &syncer.Exports{
				Sy: sy, Dir: dir, TTL: cfg.ExportTTL, Max: cfg.ExportMax, Log: log,
				Enqueue: func(ctx context.Context, userID, exportID int64) error {
					return syncer.EnqueueExport(jobClient)(ctx, userID, exportID)
				},
			}
			if err := ex.Open(); err != nil {
				return fmt.Errorf("export directory %s: %w", dir, err)
			}
			defer ex.Close()
			if cfg.HasRole(config.RoleExport) {
				ex.InstallExport(&jo)
			}
			if authSvc != nil {
				exportSvc = ex
				mcpExports = ex
			}
		}
	}
	jobClient, err = jobs.NewClient(pool, jo)
	if err != nil {
		return err
	}
	if cfg.HasRole(config.RoleWorker) || cfg.HasRole(config.RoleExport) {
		if err := jobClient.Start(ctx); err != nil {
			return fmt.Errorf("start workers: %w", err)
		}
		defer jobs.Stop(jobClient, log, 15*time.Second, 10*time.Second) // both fit Kubernetes' default 30 s of grace
		// The watch: new mail in INBOX reaches the index within seconds (04 §3). Workers only: it queues the passes.
		if cfg.HasRole(config.RoleWorker) && sy != nil && mailSvc != nil {
			w := &syncer.Watcher{
				Folder: cfg.WatchFolder, // empty: the watch is off, and Run returns at once
				Dial:   watchDial{mailSvc},
				Users:  func(ctx context.Context) ([]int64, error) { return db.New(pool).ListSyncableUsers(ctx) },
				Queue: func(ctx context.Context, userID int64, mailbox string) error {
					return syncer.EnqueueMailbox(ctx, jobClient, userID, mailbox)
				},
				Log: log,
			}
			go w.Run(ctx)
		}
	}
	if sy != nil && authSvc != nil {
		syncControl = syncer.Control{Syncer: sy, Client: jobClient}
	}
	if authSvc != nil {
		ss := &search.Service{Users: users, Accounts: accountAddresses(pool)}
		searchSvc, ignoreSvc, lensSvc, readSvc, tagSvc, noteSvc = ss, ss, ss, ss, ss, ss
		caseSvc, ruleSvc, bundleSvc = ss, ss, ss
		attachTextSvc = ss
		if cfg.MCPEnabled {
			tokenSvc = tokens.New(pool, tokens.Config{MaxLifetime: time.Duration(cfg.MCPTokenMaxDays) * 24 * time.Hour, AllowNoExpiry: cfg.MCPTokenNoExpiry})
			tokenAPI = tokenSvc
			if mailSvc != nil && cfg.HasRole(config.RoleAPI) {
				md := mcpserver.Deps{Tokens: tokenSvc, Search: ss, Mail: mailSvc, Audit: authSvc.Audit, Log: log, Version: version,
					ClientIP: func(r *http.Request) string { return httpx.ClientIP(r, proxies) }}
				if mcpExports != nil {
					md.Exports = mcpExports
				}
				mcpHandler = mcpserver.New(md)
			}
		}
		correspondentSvc, shelfSvc, filesSvc = ss, ss, ss
	}

	var web *webui.Handler
	if cfg.HasRole(config.RoleAPI) {
		if fsys, ok := webui.Embedded(); ok {
			if web, err = webui.New(fsys); err != nil {
				return err
			}
		} else {
			log.Warn("this build has no web interface built in: only the API is served (task build makes a full one)")
		}
	}

	// /mcp is served on the web address, or on a listener of its own that can be kept off the public address (G-34).
	var mainMCP http.Handler
	if cfg.MCPAddr == "" {
		mainMCP = mcpHandler
	}
	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpx.NewHandler(httpx.Deps{
			Log:             log,
			Build:           api.Build{Version: version, Commit: commit},
			Telemetry:       tel,
			Ready:           pool.Ping,
			Auth:            authSvc,
			Mail:            mailSvc,
			Sync:            syncControl,
			Search:          searchSvc,
			Ignore:          ignoreSvc,
			Lenses:          lensSvc,
			Tags:            tagSvc,
			Cases:           caseSvc,
			Tokens:          tokenAPI,
			AttachmentTexts: attachTextSvc,
			MCP:             mainMCP,
			MCPURL:          cfg.MCPURL,
			Features:        api.Features{MCP: cfg.MCPEnabled},
			Rules:           ruleSvc,
			Exports:         exportSvc,
			Notes:           noteSvc,
			Bundles:         bundleSvc,
			Read:            readSvc,
			Correspondents:  correspondentSvc,
			Shelf:           shelfSvc,
			Files:           filesSvc,
			Limiter:         httpx.NewLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst),
			AuthLimiter:     authLimiter, // sign-in is rare: a script hammering it is not a person
			TrustedProxies:  proxies,
			Web:             web,
			HSTS:            strings.HasPrefix(cfg.BaseURL, "https://"),
		}),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errc := make(chan error, 2)
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr, "roles", cfg.Roles, "version", version)
		errc <- srv.ListenAndServe()
	}()
	var mcpSrv *http.Server
	if cfg.MCPAddr != "" && mcpHandler != nil {
		mcpSrv = &http.Server{Addr: cfg.MCPAddr, Handler: httpx.NewMCPHandler(log, mcpHandler), ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
		go func() {
			log.Info("listening for MCP", "addr", cfg.MCPAddr)
			errc <- mcpSrv.ListenAndServe()
		}()
	}

	select {
	case err := <-errc:
		return err // failed to start, or stopped unexpectedly
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if mcpSrv != nil {
		_ = mcpSrv.Shutdown(shutdownCtx)
	}
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// printOpenAPI writes the OpenAPI 3.1 document without needing a database.
func printOpenAPI() error {
	mux := http.NewServeMux()
	a := api.New(mux, api.Build{Version: version, Commit: commit}, api.Options{MailDocOnly: true})
	b, err := a.OpenAPI().YAML()
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(b)
	return err
}

// ocrFor makes the OCR reader the settings ask for: none when it is off or tesseract is not installed.
func ocrFor(cfg config.Config) *extract.OCR {
	if cfg.OCR == "off" {
		return nil
	}
	o := extract.NewOCR(cfg.Tesseract, cfg.PdfToPPM)
	if o != nil {
		o.Lang = cfg.OCRLang
	}
	return o
}
