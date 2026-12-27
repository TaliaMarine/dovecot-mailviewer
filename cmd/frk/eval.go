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

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/config"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/eval"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/userdb"
)

const evalUsage = `usage: frk eval <command> -user <email or id> [options]

commands:
  search   run the search quality questions (docs/spec/05 §8) and say whether the gate is passed
  list     list the first results of a search with their stable keys, to write the expected messages of a question
  why      show how one message is indexed (its state, attachments and notes, text lengths, and which words are in which
           vector): the answer to "why is this not found?"

options:
  -user    the user whose index is searched: their email or their id (required)
  -file    the questions (default testdata/eval/search/questions.yaml)       [search]
  -out     also write the report to this file (default testdata/eval/search/results.txt) [search]
  -query   the search to list; for why, the words to look for                [list, why]
  -key     the stable key of the message (mid:...)                           [why]
  -rank-norm  try a ranking length normalization (0, 1, 2, 4, 8, 16, 32 and sums) [search, list]
`

// runEval implements `frk eval`: it reads the database named by the usual configuration, so run it where the app runs.
func runEval(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(evalUsage)
		return nil
	}
	cmd := args[0]
	if cmd != "search" && cmd != "list" && cmd != "why" {
		fmt.Fprint(os.Stderr, evalUsage)
		return fmt.Errorf("unknown eval command %q", cmd)
	}
	fs := flag.NewFlagSet("eval "+cmd, flag.ContinueOnError)
	who := fs.String("user", "", "the user's email or id")
	file := fs.String("file", "testdata/eval/search/questions.yaml", "the questions")
	out := fs.String("out", "testdata/eval/search/results.txt", "where to write the report")
	q := fs.String("query", "", "the search to list, or the words to look for")
	key := fs.String("key", "", "the stable key of the message")
	norm := fs.Int("rank-norm", 0, "ranking length normalization to try: 0 ignores the length of a message, 1 divides by 1+log of it (see PostgreSQL ts_rank_cd)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *who == "" {
		return errors.New("-user is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	keys, err := loadKeyring(cfg)
	if err != nil {
		return err
	}
	control, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer control.Close()
	users, err := userdb.NewManager(control, keys, userdb.Config{
		ControlURL: cfg.DatabaseURL, Prefix: cfg.UserDBPrefix, MaxConns: 2, RevokeSharedDatabases: cfg.UserDBRevokeShared, Template: cfg.UserDBTemplate, BackupRole: cfg.UserDBBackupRole,
	})
	if err != nil {
		return err
	}
	defer users.Close()
	id, err := resolveUser(ctx, control, *who)
	if err != nil {
		return err
	}
	svc := &search.Service{Users: users, RankNorm: *norm}
	pool, err := users.For(ctx, id)
	if err != nil {
		return err
	}

	if cmd == "why" {
		if *key == "" {
			return errors.New("-key is required")
		}
		return eval.Why(ctx, os.Stdout, pool, *key, *q)
	}

	if cmd == "list" {
		if strings.TrimSpace(*q) == "" {
			return errors.New("-query is required")
		}
		hits, err := svc.Search(ctx, id, *q, 20)
		if err != nil {
			return err
		}
		ids := make([]int64, len(hits))
		for i, h := range hits {
			ids[i] = h.ID
		}
		stable, err := eval.PoolKeys(pool)(ctx, ids)
		if err != nil {
			return err
		}
		for i, h := range hits {
			fmt.Printf("%2d  %s  %-28.28s  %-48.48s  %s\n", i+1, h.ReceivedAt.Format("2006-01-02"), h.FromName+" <"+h.FromAddr+">", h.Subject, stable[h.ID])
		}
		if len(hits) == 0 {
			fmt.Println("no results")
		}
		return nil
	}

	set, err := eval.Load(*file)
	if err != nil {
		return err
	}
	report, err := eval.Run(ctx, svc, eval.PoolKeys(pool), id, set)
	if err != nil {
		return err
	}
	text := report.String()
	fmt.Print(text)
	if *out != "" {
		if err := os.WriteFile(*out, []byte(text), 0o600); err != nil {
			return fmt.Errorf("writing the report: %w", err)
		}
	}
	if !report.Pass {
		return errors.New("the search quality gate is not passed")
	}
	return nil
}

// resolveUser finds a user by id or by email.
func resolveUser(ctx context.Context, control *pgxpool.Pool, who string) (int64, error) {
	if id, err := strconv.ParseInt(who, 10, 64); err == nil {
		return id, nil
	}
	var id int64
	err := control.QueryRow(ctx, "select id from users where lower(email) = lower($1)", who).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("no user with the email %q", who)
	}
	return id, nil
}
