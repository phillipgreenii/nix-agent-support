package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
)

func newBlocksCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request string
	cmd := &cobra.Command{
		Use:   "blocks",
		Short: "list the beads a request blocks",
		Long: `blocks reads the request's blocks edges in the up direction
(bd dep list --direction=up) and prints one line per bead it blocks.`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&request, "request", "", "the request whose blocked beads are listed")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runBlocks(ctx, a, g, request) })
	return cmd
}

func runBlocks(ctx context.Context, a *app, g *globals, request string) outcome {
	if request == "" {
		return usageOutcome("--request is required")
	}
	if m := token("request", request); m != "" {
		return usageOutcome(m)
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	req, err := c.ShowOne(ctx, request)
	if err != nil {
		return readFailed(request, err)
	}
	if req.Type != filing.RequestType {
		return refusedOutcome("not-a-request")
	}
	deps, err := c.Dependents(ctx, request)
	if err != nil {
		return readFailed(request, err)
	}
	ids := make([]string, 0, len(deps))
	for _, d := range deps {
		ids = append(ids, d.ID)
	}
	beads, err := showAll(ctx, c, ids)
	if err != nil {
		return readFailed(request, err)
	}
	o := outcome{pairs: []line.Pair{pair("outcome", "ok"), pair("count", line.Itoa(len(beads)))}}
	o.items = [][]line.Pair{}
	for _, b := range beads {
		o.items = append(o.items, []line.Pair{
			pair("id", b.ID), pair("type", b.Type), pair("status", b.Status), pair("title", b.Title),
		})
	}
	return o
}
