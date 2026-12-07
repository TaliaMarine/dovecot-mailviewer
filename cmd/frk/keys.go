package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/config"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/keyrotate"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

const keysUsage = `usage: frk keys <command>

  generate        print a new random master key
  status          count the stored data keys per master key
  rotate [-n]     re-wrap every data key under the master key in FRK_MASTER_KEY_FILE (-n: only report)
  verify          open every stored data key and mailbox password: proves a backup and the key are enough

rotate, status and verify read FRK_DATABASE_URL, FRK_MASTER_KEY_FILE and, during a rotation,
FRK_MASTER_KEY_PREVIOUS_FILES. They never print key material.
`

// runKeys implements `frk keys`.
func runKeys(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, keysUsage)
		return errors.New("missing keys command")
	}
	switch args[0] {
	case "generate":
		if len(args) != 1 {
			return errors.New("usage: frk keys generate")
		}
		k, err := crypto.NewKey()
		if err != nil {
			return err
		}
		// The key goes to stdout only, so it can be redirected into a file with mode 0600.
		fmt.Println(k.Encoded())
		fmt.Fprintln(os.Stderr, "Keep this secret and back it up: stored mailbox passwords cannot be decrypted without it.")
		return nil
	case "status", "rotate", "verify":
		return runKeysDB(args[0], args[1:], os.Stdout)
	case "help", "-h", "--help":
		fmt.Print(keysUsage)
		return nil
	default:
		fmt.Fprint(os.Stderr, keysUsage)
		return fmt.Errorf("unknown keys command %q", args[0])
	}
}

func runKeysDB(cmd string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("keys "+cmd, flag.ContinueOnError)
	dry := fs.Bool("n", false, "only report what would change")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dry && cmd != "rotate" {
		return fmt.Errorf("-n only applies to rotate")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	kr, err := loadKeyring(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	q := db.New(pool)

	var rep keyrotate.Report
	switch cmd {
	case "status":
		rep, err = keyrotate.Status(ctx, q, kr, keyrotate.Options{})
	case "rotate":
		rep, err = keyrotate.Rotate(ctx, q, kr, keyrotate.Options{DryRun: *dry})
	case "verify":
		rep, err = keyrotate.Verify(ctx, q, kr, keyrotate.Options{})
	}
	printReport(out, cmd, *dry, rep)
	return err
}

func printReport(w io.Writer, cmd string, dry bool, rep keyrotate.Report) {
	fmt.Fprintf(w, "%d users with stored data keys\n", rep.Total)
	for _, k := range rep.Keys {
		fmt.Fprintf(w, "  %-8s master key %s: %d\n", k.Role, k.ID, k.Count)
	}
	switch cmd {
	case "rotate":
		verb := "re-wrapped"
		if dry {
			verb = "would be re-wrapped"
		}
		fmt.Fprintf(w, "%d %s, %d already under the primary key", rep.Rewrapped, verb, rep.Current)
		if rep.Raced > 0 {
			fmt.Fprintf(w, ", %d changed while running (run it again)", rep.Raced)
		}
		fmt.Fprintln(w)
	case "verify":
		fmt.Fprintf(w, "%d data keys, %d stored mailbox passwords and %d database passwords opened\n", rep.Total-len(rep.Failures), rep.PasswordsChecked, rep.DatabasePasswordsChecked)
	}
	for _, f := range rep.Failures {
		fmt.Fprintf(w, "  user %d: %s\n", f.UserID, f.Reason)
	}
	if cmd == "status" {
		var previous, unknown int
		for _, k := range rep.Keys {
			switch k.Role {
			case "previous":
				previous += k.Count
			case "unknown":
				unknown += k.Count
			}
		}
		switch {
		case unknown > 0:
			// Never suggest removing a key while some data is under one this process does not have.
			fmt.Fprintf(w, "%d are under a master key this process does not have (or are damaged): check FRK_MASTER_KEY_FILE and FRK_MASTER_KEY_PREVIOUS_FILES.\n", unknown)
		case previous > 0:
			fmt.Fprintf(w, "%d are still under a previous key: run `frk keys rotate` before removing it.\n", previous)
		default:
			fmt.Fprintln(w, "Nothing is under a previous key: FRK_MASTER_KEY_PREVIOUS_FILES can be emptied.")
		}
	}
}
