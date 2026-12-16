package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/cancel"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
)

func newCancelWorkCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var bead, responder, reasonFile string
	cmd := &cobra.Command{
		Use:   "cancel-work",
		Short: "close a work bead together with the requests only it needed",
		Long: `cancel-work lists the bead's open support-request blockers, withdraws each that
blocks no other open bead, then closes the bead with the reason, forcing the close
only when a request that stays open still blocks it. The line names what was
withdrawn and what was kept. A re-run after an interruption skips requests that are
already closed and finishes the close. A bead that is already closed prints the
success line with empty lists and forced=no and writes nothing.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&bead, "bead", "", "the work bead to close")
	fl.StringVar(&responder, "responder", "", "agent|triager|operator")
	fl.StringVar(&reasonFile, "reason-file", "", "file holding the close reason (- for stdin)")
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
		if o := checkResponder(responder, responders); o != nil {
			return *o
		}
		reason, o := a.requiredText("reason-file", reasonFile)
		if o != nil {
			return *o
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		res, err := cancel.CancelWork(ctx, c, bead, responder, reason)
		if err != nil {
			if len(res.Closed) == 0 && len(res.Kept) == 0 {
				return responderOutcome(bead, err)
			}
			return failedOutcome("read", err)
		}
		pairs := []line.Pair{
			pair("bead", bead), pair("withdrawn", line.Csv(res.Closed)), pair("kept", line.Csv(res.Kept)),
		}
		forced := "no"
		if res.Forced {
			forced = "yes"
		}
		if !res.Complete() {
			word := "partial"
			if len(res.Closed) == 0 {
				word = "failed"
			}
			pairs = append(pairs, pair("stranded", line.Csv(res.Stranded)), pair("forced", "no"))
			return outcome{pairs: append([]line.Pair{pair("outcome", word)}, pairs...), exit: exitFailed}
		}
		return outcome{pairs: append(append([]line.Pair{pair("outcome", "cancelled")}, pairs...), pair("forced", forced))}
	})
	return cmd
}
