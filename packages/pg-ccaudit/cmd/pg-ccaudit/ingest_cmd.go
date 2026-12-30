package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/phillipgreenii/pg-ccaudit/internal/ingest"
	"github.com/phillipgreenii/pg-ccaudit/internal/lock"
	"github.com/phillipgreenii/pg-ccaudit/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/client"
)

// defaultPageLimit keeps one page well inside the recorder's query deadline: a page
// of 1,000 tool records took up to 15 s of its 25 s on a cold store.
const defaultPageLimit = 250

func cmdIngest(ctx context.Context, args []string, stdout, stderr *os.File) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbPath := fs.String("db", "", "database path")
	socket := fs.String("socket", "", "recorder socket (default: $PG_CLAUDE_CODE_RECORDER_SOCKET, else the recorder's default path)")
	thinking := fs.Bool("thinking", false,
		"also index thinking blocks (DEFAULT OFF; no shipped query reads them)")
	pageLimit := fs.Int("page-limit", defaultPageLimit, "feed page size (0 = the recorder's default)")
	quiet := fs.Bool("quiet", false, "suppress the summary line when nothing was read")
	lockPath := fs.String("lock", "", "advisory lock path (default: alongside the database)")
	var poolLogs, handlerLogs prefixFlag
	fs.Var(&poolLogs, "router-pool-log", "ccpool pool event log (repeatable; numbered rotations are read too; default: every <state>/pg-router-ccpool*/events.jsonl except the handler's)")
	fs.Var(&handlerLogs, "router-handler-log", "pg-router ccpool handler event log (repeatable; rotations read too; default: <state>/pg-router-ccpool-handler/events.jsonl)")
	noRouter := fs.Bool("no-router", false, "skip the router-session join")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `pg-ccaudit ingest — index new tool calls and results from the recorder

Reads the recorder daemon's change feed through four subscriptions (the
transcript lines; tool calls and results without bodies; error bodies; user and
assistant text), each with its own cursor kept in the database. A new subscriber starts from a snapshot; an
expired cursor resyncs from a snapshot. Claude's own files are never read: with
the recorder down this prints "recorder offline" and exits 0, and the next tick
polls again.

Single-instance: a second concurrent ingest detects the advisory lock, does
nothing, and exits 0.

FLAGS
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}

	resolvedDB, err := resolveDB(*dbPath)
	if err != nil {
		return err
	}
	lp := *lockPath
	if lp == "" {
		lp = lock.DefaultPath(resolvedDB)
	}
	handle, err := lock.TryAcquire(lp)
	if err != nil {
		var held *lock.ErrHeld
		if errors.As(err, &held) {
			fmt.Fprintf(stdout, "ingest skipped: another ingest holds %s (single-instance writer)\n", lp)
			return nil
		}
		return err
	}
	defer func() {
		if err := handle.Release(); err != nil {
			fmt.Fprintf(stderr, "pg-ccaudit: release lock: %v\n", err)
		}
	}()

	c, err := client.Dial(ctx, client.Options{Socket: *socket, Name: "pg-ccaudit"})
	if err != nil {
		if errors.Is(err, client.ErrDown) {
			fmt.Fprintf(stdout, "ingest skipped: recorder offline (%v); will poll again later\n", err)
			return nil
		}
		return err
	}

	db, err := store.Open(ctx, resolvedDB, *thinking)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	fmt.Fprintf(stdout, "pg-ccaudit ingest: recorder feed db=%s thinking=%t\n", resolvedDB, *thinking)
	var progress *os.File
	if !*quiet {
		progress = stdout
	}
	// The router-session join never fails an ingest: a missing log is a warning
	// and any other problem is reported and skipped.
	ropt := ingest.RouterOptions{
		PoolLogs:    poolLogs,
		HandlerLogs: handlerLogs,
		Warn:        stderr,
	}
	if !*noRouter {
		if len(ropt.PoolLogs) == 0 || len(ropt.HandlerLogs) == 0 {
			p, h := defaultRouterLogs()
			if len(ropt.PoolLogs) == 0 {
				ropt.PoolLogs = p
			}
			if len(ropt.HandlerLogs) == 0 {
				ropt.HandlerLogs = h
			}
		}
		if rs, rerr := ingest.RunRouter(ctx, db, ropt); rerr != nil {
			fmt.Fprintf(stderr, "pg-ccaudit: router sessions skipped: %v\n", rerr)
		} else if rs.Changed > 0 && !*quiet {
			fmt.Fprintln(stdout, rs.Summary())
		}
	}
	opt := ingest.RecorderOptions{Client: c, Thinking: *thinking, PageLimit: *pageLimit}
	if progress != nil {
		opt.Progress = progress
	}
	stats, err := ingest.RunRecorder(ctx, db, opt)
	if err != nil {
		if errors.Is(err, client.ErrDown) || client.Retryable(err) || errors.Is(err, client.ErrBehind) {
			fmt.Fprintln(stdout, stoppedEarly(stats, err))
			return nil
		}
		return err
	}
	if progress == nil {
		fmt.Fprintln(stdout, stats.Summary())
	}
	return nil
}

// stoppedEarly is the line for a sweep the recorder cut short with a retryable
// error. The committed pages are kept, so it says how much this run saved for the
// subscription that failed: 0 pages, repeated for the same one, is a stuck load.
func stoppedEarly(stats ingest.RecorderStats, err error) string {
	return fmt.Sprintf("ingest INCOMPLETE: recorder not ready (%v); %d %q pages (%d entries) saved by this run, the next run continues from there", err, stats.FailedPages, stats.Failed, stats.FailedEntries)
}

// defaultRouterLogs resolves the default pool and handler event logs under
// $XDG_STATE_HOME (else ~/.local/state). The pool logs are every
// pg-router-ccpool*/events.jsonl that exists, minus the handler's own directory.
// When the state directory cannot be resolved both lists are empty and the
// ingest step reports nothing to read.
func defaultRouterLogs() (pool, handler []string) {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil
		}
		state = filepath.Join(home, ".local", "state")
	}
	const handlerDir = "pg-router-ccpool-handler"
	handler = []string{filepath.Join(state, handlerDir, "events.jsonl")}
	dirs, _ := filepath.Glob(filepath.Join(state, "pg-router-ccpool*"))
	sort.Strings(dirs)
	for _, d := range dirs {
		if filepath.Base(d) == handlerDir {
			continue
		}
		pool = append(pool, filepath.Join(d, "events.jsonl"))
	}
	if len(pool) == 0 {
		pool = []string{filepath.Join(state, "pg-router-ccpool", "events.jsonl")}
	}
	return pool, handler
}

func resolveDB(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	return store.DefaultDBPath()
}
