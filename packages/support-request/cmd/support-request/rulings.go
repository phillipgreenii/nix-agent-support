package main

import (
	"context"
	"time"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// rulingType and rulingLabel select an agent ruling: a closed bead of bd's
// built-in decision type that carries the ruling label.
const (
	rulingType  = "decision"
	rulingLabel = "ruling"
)

func newRulingsCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var since string
	cmd := &cobra.Command{
		Use:   "rulings",
		Short: "list the agent rulings and the agent or triager answers since a date",
		Long: `rulings is the read-only review of the ruling record. It prints, for the tracker
--bd-dir names, two lists: the closed decision beads labelled ruling created
since the date (list=ruling), and the support-request beads closed since the
date whose responder is agent or triager (list=answered). A request answered by
the operator is not listed. The date is YYYY-MM-DD; the boundary is the one bd
list's --created-after and --closed-after make. It reads with bd list only and
writes nothing.`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&since, "since", "", "the date the lists start at, YYYY-MM-DD")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runRulings(ctx, a, g, since) })
	return cmd
}

func runRulings(ctx context.Context, a *app, g *globals, since string) outcome {
	if since == "" {
		return usageOutcome("--since is required")
	}
	if _, err := time.Parse(time.DateOnly, since); err != nil {
		return usageOutcome("--since must be a date written YYYY-MM-DD")
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	rulings, err := c.List(ctx, "--type", rulingType, "--label", rulingLabel, "--status", "closed", "--created-after", since)
	if err != nil {
		return failedOutcome("read", err)
	}
	var answered []tracker.Issue
	for _, responder := range []string{"agent", "triager"} {
		got, err := c.List(ctx, "--type", filing.RequestType, "--status", "closed", "--closed-after", since,
			"--metadata-field", "responder="+responder)
		if err != nil {
			return failedOutcome("read", err)
		}
		answered = append(answered, got...)
	}
	o := outcome{pairs: []line.Pair{
		pair("outcome", "ok"), pair("since", since),
		pair("rulings", line.Itoa(len(rulings))), pair("answered", line.Itoa(len(answered))),
	}}
	o.items = [][]line.Pair{}
	for _, r := range rulings {
		o.items = append(o.items, []line.Pair{
			pair("list", "ruling"), pair("id", r.ID), pair("title", r.Title),
		})
	}
	for _, r := range answered {
		o.items = append(o.items, []line.Pair{
			pair("list", "answered"), pair("id", r.ID), pair("responder", metaOr(r, "responder")),
			pair("resolution", metaOr(r, "resolution")), pair("title", r.Title),
		})
	}
	return o
}
