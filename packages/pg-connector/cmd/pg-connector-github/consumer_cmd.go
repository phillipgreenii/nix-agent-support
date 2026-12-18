package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/store"
	"github.com/phillipgreenii/x/exitcode"
)

// defaultRetireIdle is how long a consumer cursor must have gone unpolled
// before `consumer-retire` drops it without --force. A live consumer polls
// within its poll interval (seconds to minutes), so an hour of silence marks a
// cursor nobody reads; it is deliberately far below consumer_stale_after (7d),
// the point where the daemon prunes the cursor by itself.
const defaultRetireIdle = time.Hour

// runConsumerRetire is `consumer-retire <consumer> [--force] [--idle <dur>]`:
// it drops one consumer cursor through the store's own API, so retiring a
// renamed or abandoned consumer needs no hand-written SQL. A cursor polled
// within --idle is refused (exit 11) unless --force is given, because dropping
// a live consumer's cursor makes its next poll start again at the feed tail.
// An unknown consumer exits 4.
func runConsumerRetire(args []string, cfg *config.Config, stdout, stderr io.Writer) int {
	return retireConsumer(args, filepath.Join(cfg.StateDir, config.StoreFileName), time.Now, stdout, stderr)
}

func retireConsumer(args []string, storePath string, now func() time.Time, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("consumer-retire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	force := fs.Bool("force", false, "drop the cursor even when it was polled within --idle")
	idle := fs.Duration("idle", defaultRetireIdle, "refuse a cursor polled more recently than this")
	// Accept the consumer name before or after the flags.
	var names []string
	rest := args
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return exitUsage
		}
		rest = fs.Args()
		if len(rest) > 0 {
			names = append(names, rest[0])
			rest = rest[1:]
		}
	}
	if len(names) != 1 || names[0] == "" {
		fmt.Fprintf(stderr, "pg-connector-github consumer-retire: exactly one consumer name is required\n\n%s", usage)
		return exitUsage
	}
	name := names[0]

	ctx := context.Background()
	st, _, err := store.OpenCtx(ctx, storePath, store.Options{})
	if err != nil {
		fmt.Fprintf(stderr, "pg-connector-github consumer-retire: %v\n", err)
		return exitcode.Error
	}
	defer func() { _ = st.Close() }()

	row, ok, err := st.GetConsumer(ctx, name)
	if err != nil {
		fmt.Fprintf(stderr, "pg-connector-github consumer-retire: %v\n", err)
		return exitcode.Error
	}
	if !ok {
		fmt.Fprintf(stderr, "pg-connector-github consumer-retire: no consumer %q\n", name)
		return exitcode.NotFound
	}
	age := now().Sub(row.SeenAt)
	if age < *idle && !*force {
		fmt.Fprintf(stderr, "pg-connector-github consumer-retire: consumer %q was polled %s ago (within --idle %s); "+
			"refusing; pass --force to drop it anyway\n", name, age.Round(time.Second), *idle)
		return exitcode.Conflict
	}
	if err := st.DeleteConsumer(ctx, name); err != nil {
		fmt.Fprintf(stderr, "pg-connector-github consumer-retire: %v\n", err)
		return exitcode.Error
	}
	fmt.Fprintf(stdout, "retired consumer %q (view %s, acked_seq %d, last polled %s ago)\n",
		name, row.View, row.AckedSeq, age.Round(time.Second))
	return exitOK
}
