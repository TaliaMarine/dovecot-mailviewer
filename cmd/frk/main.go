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
	"strings"
	"syscall"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/api"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/config"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/httpx"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imgproxy"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/jobs"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/telemetry"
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
  healthcheck    exit 0 if the local server answers (for the container HEALTHCHECK)
  version        print the version
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "frk:", err)
		os.Exit(1)
	}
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

	jobClient, err := jobs.NewClient(pool, jobs.Options{Log: log, Roles: cfg.HasRole})
	if err != nil {
		return err
	}
	if cfg.HasRole(config.RoleWorker) {
		if err := jobClient.Start(ctx); err != nil {
			return fmt.Errorf("start workers: %w", err)
		}
		defer func() {
			c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = jobClient.Stop(c)
		}()
	}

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

	var mailSvc *mailbox.Service
	if authSvc != nil {
		if cfg.IMAPAddr == "" {
			return errors.New("FRK_IMAP_ADDR is not set: the app needs the Dovecot IMAPS address, for example mail.example:993")
		}
		mailSvc = mailbox.New(pool, keys, mailbox.Config{
			IMAP:  imap.Config{Addr: cfg.IMAPAddr, CAFile: cfg.IMAPCAFile},
			Audit: authSvc.Audit,
			// Remote images load only through this proxy, which can reach public web servers and nothing else.
			Images: imgproxy.New(imgproxy.Options{}),
		}, log)
		mailSvc.Start(ctx)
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

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpx.NewHandler(httpx.Deps{
			Log:            log,
			Build:          api.Build{Version: version, Commit: commit},
			Telemetry:      tel,
			Ready:          pool.Ping,
			Auth:           authSvc,
			Mail:           mailSvc,
			Limiter:        httpx.NewLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst),
			AuthLimiter:    authLimiter, // sign-in is rare: a script hammering it is not a person
			TrustedProxies: proxies,
			Web:            web,
			HSTS:           strings.HasPrefix(cfg.BaseURL, "https://"),
		}),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr, "roles", cfg.Roles, "version", version)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err // failed to start, or stopped unexpectedly
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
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
