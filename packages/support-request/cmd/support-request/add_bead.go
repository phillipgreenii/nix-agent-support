package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/amend"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
)

func newAddBeadCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, bead, contextFile string
	var stopFiled, stopLinked []string
	cmd := &cobra.Command{
		Use:   "add-bead",
		Short: "join one more blocked bead to an open request",
		Long: `add-bead runs bd dep add <bead> <request> (skipped when the edge exists), reads the
edge back, raises the request's priority to the bead's when the bead's number is
lower, adds the Reference line when absent and appends the context when given. On
a failure it rolls back the --stop-filed and --stop-linked ids of the stop in
progress, and unlinks the edge this call added. A closed request is refused.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the open request to join")
	fl.StringVar(&bead, "bead", "", "the bead the request will block")
	fl.StringVar(&contextFile, "context-file", "", "file holding extra context (optional; - for stdin)")
	fl.StringArrayVar(&stopFiled, "stop-filed", nil, "request this stop already filed (repeatable)")
	fl.StringArrayVar(&stopLinked, "stop-linked", nil, "request this stop already linked (repeatable)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if bead == "" {
			return usageOutcome("--bead is required")
		}
		if m := token("bead", bead); m != "" {
			return usageOutcome(m)
		}
		for _, ids := range [][]string{stopFiled, stopLinked} {
			for _, id := range ids {
				if m := token("stop id", id); m != "" {
					return usageOutcome(m)
				}
			}
		}
		text := ""
		if contextFile != "" {
			t, o := a.requiredText("context-file", contextFile)
			if o != nil {
				return *o
			}
			text = t
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		res, err := amend.AddBead(ctx, c, amend.AddBeadInput{
			Request: request, Bead: bead, Context: text, StopFiled: stopFiled, StopLinked: stopLinked, Now: a.Now(),
		})
		if err != nil {
			return failureOrRefusal(request, err)
		}
		return outcome{pairs: []line.Pair{
			pair("outcome", "added"), pair("request", request), pair("bead", bead), pair("priority", line.Itoa(res.Priority)),
		}}
	})
	return cmd
}
