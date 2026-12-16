package main

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

func newReleaseCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var bead string
	cmd := &cobra.Command{
		Use:   "release",
		Short: "hand a bead back to the pool once it has an open blocker",
		Long: `release reads the bead's blockers. With one that is not closed it runs ONE guarded
bd update (status open, assignee cleared, only if this actor holds the bead) and
reads it back; with none it prints outcome=kept and writes nothing. A bead that is
already open and unassigned is reported released again without a write.`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&bead, "bead", "", "the bead to release")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runRelease(ctx, a, g, bead) })
	return cmd
}

func runRelease(ctx context.Context, a *app, g *globals, bead string) outcome {
	switch {
	case g.actor == "":
		return usageOutcome("--actor is required")
	case bead == "":
		return usageOutcome("--bead is required")
	}
	if m := token("bead", bead); m != "" {
		return usageOutcome(m)
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	res, err := filing.Release(ctx, c, bead, g.actor)
	switch {
	case err == nil && res.Outcome == filing.ReleaseKept:
		return outcome{pairs: []line.Pair{pair("outcome", "kept"), pair("reason", "no-open-blocker")}}
	case err == nil:
		return outcome{pairs: []line.Pair{
			pair("outcome", "released"), pair("bead", bead), pair("blockers", line.Itoa(res.Blockers)),
		}}
	case errors.Is(err, filing.ErrNotClaimant):
		return refusedOutcome("not-claimant")
	case errors.Is(err, filing.ErrReleaseMismatch):
		return outcome{
			pairs:  []line.Pair{pair("outcome", "mismatch"), pair("stage", "readback")},
			exit:   exitNotFound,
			detail: err.Error(),
		}
	case errors.Is(err, tracker.ErrNotFound):
		return notFoundOutcome(bead, err)
	}
	stage := "update"
	var se *filing.StageError
	if errors.As(err, &se) {
		stage = se.Stage
	}
	return failedOutcome(stage, err)
}
