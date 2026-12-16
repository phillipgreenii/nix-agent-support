package main

import (
	"context"
	"slices"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/fold"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

func newFoldCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var bead, request string
	cmd := &cobra.Command{
		Use:   "fold",
		Short: "record that a response was folded into a bead",
		Long: `fold adds the request's id to the bead's folded_requests and writes ONLY that key.
It reads the key back and, when the id is missing (another writer replaced the
key), repeats the read, add and write once. A request already recorded is
reported outcome=already with no write.`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&bead, "bead", "", "the bead the response was folded into")
	cmd.Flags().StringVar(&request, "request", "", "the request whose response was folded")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runFold(ctx, a, g, bead, request) })
	return cmd
}

func runFold(ctx context.Context, a *app, g *globals, bead, request string) outcome {
	switch {
	case g.actor == "":
		return usageOutcome("--actor is required")
	case bead == "":
		return usageOutcome("--bead is required")
	case request == "":
		return usageOutcome("--request is required")
	}
	for flag, v := range map[string]string{"bead": bead, "request": request} {
		if m := token(flag, v); m != "" {
			return usageOutcome(m)
		}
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
	b, err := c.ShowOne(ctx, bead)
	if err != nil {
		return readFailed(bead, err)
	}
	bl, err := c.Blockers(ctx, bead)
	if err != nil {
		return readFailed(bead, err)
	}
	if !slices.ContainsFunc(bl, func(x tracker.Blocker) bool { return x.ID == request }) {
		return refusedOutcome("not-a-blocker")
	}
	if req.Status != "closed" {
		return refusedOutcome("not-closed")
	}
	if res, _ := req.MetaString("resolution"); res == fold.Withdrawn {
		return refusedOutcome("withdrawn")
	}
	if slices.Contains(fold.Parse(b.Metadata["folded_requests"]), request) {
		return outcome{pairs: []line.Pair{pair("outcome", "already")}}
	}
	// Two writers can race on the key (bd metadata writes are last-writer-wins),
	// so the write is read back and repeated once when the id is missing.
	for attempt := 0; attempt < 2; attempt++ {
		cur := fold.Parse(b.Metadata["folded_requests"])
		if !slices.Contains(cur, request) {
			cur = append(slices.Clone(cur), request)
		}
		err := c.Update(ctx, bead, tracker.UpdateArgs{
			SetMetadata: [][2]string{{"folded_requests", fold.Text(cur)}},
		})
		if err != nil {
			return failedOutcome("metadata", err)
		}
		b, err = c.ShowOne(ctx, bead)
		if err != nil {
			return readFailed(bead, err)
		}
		if slices.Contains(fold.Parse(b.Metadata["folded_requests"]), request) {
			return outcome{pairs: []line.Pair{
				pair("outcome", "folded"), pair("bead", bead), pair("request", request),
			}}
		}
	}
	return outcome{
		pairs:  []line.Pair{pair("outcome", "mismatch"), pair("stage", "readback")},
		exit:   exitNotFound,
		detail: "folded_requests of " + bead + " lacks " + request + " after the repeat",
	}
}
