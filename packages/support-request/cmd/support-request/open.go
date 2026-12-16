package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

func newOpenCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var rung string
	cmd := &cobra.Command{
		Use:   "open",
		Short: "list the open requests of the tracker, or those waiting on one rung",
		Long: `open without --rung lists every open request in the tracker (bd list). With --rung
it lists what waits on that rung through bd ready, which hides a request that
is blocked or deferred.`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&rung, "rung", "", "none|escalated|human (absent: every open request)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runOpen(ctx, a, g, rung) })
	return cmd
}

func runOpen(ctx context.Context, a *app, g *globals, rung string) outcome {
	var ready []string
	switch rung {
	case "":
	case filing.RungHuman:
		ready = []string{"--label", "human"}
	case filing.RungEscalated:
		ready = []string{"--label", "escalated", "--exclude-label", "human"}
	case filing.RungNone:
		ready = []string{"--exclude-label", "escalated,human"}
	default:
		return usageOutcome("--rung must be none, escalated or human")
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	var reqs []tracker.Issue
	var err error
	if rung == "" {
		reqs, err = c.List(ctx, "--type", filing.RequestType, "--status", "open")
	} else {
		reqs, err = c.Ready(ctx, append([]string{"--type", filing.RequestType}, ready...)...)
	}
	if err != nil {
		return failedOutcome("read", err)
	}
	return listing(reqs, false)
}
