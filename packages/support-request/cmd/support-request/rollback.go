package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
)

func newRollbackCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var bead string
	var withdraw, unlink []string
	cmd := &cobra.Command{
		Use:   "rollback",
		Short: "undo a partly filed stop: withdraw requests and unlink edges",
		Long: `rollback is the best-effort routine file runs when a stop fails, as a verb. It closes
each --withdraw id that is still open as withdrawn, reports one a responder already
closed under kept (its response stands), and removes the edge from --bead to each
--unlink id. An id it could not withdraw or unlink is listed under stranded and the
line is outcome=partial.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&bead, "bead", "", "the bead the stop was filing for")
	fl.StringArrayVar(&withdraw, "withdraw", nil, "request to withdraw (repeatable)")
	fl.StringArrayVar(&unlink, "unlink", nil, "request whose edge from --bead to remove (repeatable)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		switch {
		case g.actor == "":
			return usageOutcome("--actor is required")
		case bead == "":
			return usageOutcome("--bead is required")
		}
		if m := token("bead", bead); m != "" {
			return usageOutcome(m)
		}
		for _, ids := range [][]string{withdraw, unlink} {
			for _, id := range ids {
				if m := token("id", id); m != "" {
					return usageOutcome(m)
				}
			}
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		r := filing.Rollback(ctx, c, bead, withdraw, unlink)
		if !r.Complete() {
			return outcome{pairs: append([]line.Pair{pair("outcome", "partial")}, rollbackPairs(r)...), exit: exitFailed}
		}
		return outcome{pairs: []line.Pair{
			pair("outcome", "rolled-back"), pair("withdrawn", line.Csv(r.Withdrawn)),
			pair("unlinked", line.Csv(r.Unlinked)), pair("kept", line.Csv(r.Kept)),
		}}
	})
	return cmd
}
