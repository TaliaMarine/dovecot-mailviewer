package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/seed"
)

// runSeed implements `frk seed`: fill the dev Dovecot with a synthetic mailbox.
// Passwords come from the environment as DEV_IMAP_<USER> (deploy/dev/.env), never from flags.
func runSeed(args []string) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	addr := fs.String("imap", "localhost:1993", "Dovecot IMAPS address")
	ca := fs.String("ca", "deploy/dev/certs/tls.crt", "PEM certificate to trust (the dev stack is self-signed)")
	domain := fs.String("domain", "franking.test", "mail domain; logins are <user>@<domain>")
	users := fs.String("users", "alice=10000,bob=300", "comma-separated user=count pairs")
	seedVal := fs.Uint64("seed", 42, "random seed; the same seed and counts always give the same mailbox")
	force := fs.Bool("force", false, "load even if the mailbox already has messages (duplicates them)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	var targets []seed.Target
	for _, pair := range strings.Split(*users, ",") {
		name, n, ok := strings.Cut(strings.TrimSpace(pair), "=")
		count, err := strconv.Atoi(n)
		if !ok || name == "" || err != nil || count < 0 {
			return fmt.Errorf("bad -users entry %q, want user=count", pair)
		}
		envName := "DEV_IMAP_" + strings.ToUpper(name)
		pw := os.Getenv(envName)
		if pw == "" && count > 0 {
			return fmt.Errorf("%s is not set; run deploy/dev/setup.sh, then load deploy/dev/.env (task seed does this)", envName)
		}
		targets = append(targets, seed.Target{User: name, Count: count, Password: pw})
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	start := time.Now()
	last := time.Now()
	cfg := seed.Config{
		Addr: *addr, CAFile: *ca, Domain: *domain, Seed: *seedVal, Force: *force,
		Progress: func(user string, done, total int) {
			if done == total || time.Since(last) >= 2*time.Second {
				last = time.Now()
				fmt.Fprintf(os.Stderr, "\r%-8s %6d / %-6d  %s ", user, done, total, seed.Rate(done, start))
			}
			if done == total {
				fmt.Fprintln(os.Stderr)
			}
		},
	}
	if err := seed.Load(ctx, cfg, targets); err != nil {
		fmt.Fprintln(os.Stderr)
		return err
	}
	fmt.Printf("seeded in %s\n", time.Since(start).Round(time.Second))
	return nil
}
