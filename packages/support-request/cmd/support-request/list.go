package main

import (
	"context"
	"errors"
	"slices"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/fold"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// readFailed is the outcome of a bd read that failed: not-found for an id the
// tracker does not hold, failed stage=read otherwise.
func readFailed(id string, err error) outcome {
	if errors.Is(err, tracker.ErrNotFound) {
		return notFoundOutcome(id, err)
	}
	return failedOutcome("read", err)
}

// rungOf reads the rung a request's labels put it on; human wins.
func rungOf(labels []string) string {
	switch {
	case slices.Contains(labels, filing.RungHuman):
		return filing.RungHuman
	case slices.Contains(labels, filing.RungEscalated):
		return filing.RungEscalated
	}
	return filing.RungNone
}

// metaOr reads a string metadata value, or "-" when it is absent.
func metaOr(i tracker.Issue, key string) string {
	if v, ok := i.MetaString(key); ok && v != "" {
		return v
	}
	return "-"
}

// requestPairs is the line form of list, pending and open.
func requestPairs(i tracker.Issue) []line.Pair {
	return []line.Pair{
		pair("id", i.ID), pair("status", i.Status), pair("kind", metaOr(i, "kind")),
		pair("resolution", metaOr(i, "resolution")), pair("responder", metaOr(i, "responder")),
		pair("rung", rungOf(i.Labels)), pair("filed_by", metaOr(i, "filed_by")),
		pair("title", i.Title),
	}
}

// requestJSONPairs adds the description and the close reason, which only the
// --json items of list and pending carry.
func requestJSONPairs(i tracker.Issue) []line.Pair {
	return append(requestPairs(i), pair("body", i.Description), pair("response", i.CloseReason))
}

// listing builds the outcome of a listing of requests.
func listing(reqs []tracker.Issue, withBody bool) outcome {
	o := outcome{pairs: []line.Pair{pair("outcome", "ok"), pair("count", line.Itoa(len(reqs)))}}
	o.items = [][]line.Pair{}
	for _, r := range reqs {
		o.items = append(o.items, requestPairs(r))
	}
	if withBody {
		o.jsonItems = [][]line.Pair{}
		for _, r := range reqs {
			o.jsonItems = append(o.jsonItems, requestJSONPairs(r))
		}
	}
	return o
}

// showAll reads the beads with the given ids in that order (no call for none).
func showAll(ctx context.Context, c tracker.Client, ids []string) ([]tracker.Issue, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	got, err := c.Show(ctx, ids...)
	if err != nil {
		return nil, err
	}
	byID := map[string]tracker.Issue{}
	for _, i := range got {
		byID[i.ID] = i
	}
	out := make([]tracker.Issue, 0, len(ids))
	for _, id := range ids {
		i, ok := byID[id]
		if !ok {
			return nil, tracker.ErrNotFound
		}
		out = append(out, i)
	}
	return out, nil
}

// requestBlockers reads the support-request blockers of bead that keep accepts,
// with their metadata, in the order bd lists them.
func requestBlockers(ctx context.Context, c tracker.Client, bead string, keep func(tracker.Blocker) bool) ([]tracker.Issue, outcome, bool) {
	bl, err := c.Blockers(ctx, bead)
	if err != nil {
		return nil, readFailed(bead, err), false
	}
	var ids []string
	for _, b := range bl {
		if b.Type == filing.RequestType && keep(b) && !slices.Contains(ids, b.ID) {
			ids = append(ids, b.ID)
		}
	}
	reqs, err := showAll(ctx, c, ids)
	if err != nil {
		return nil, readFailed(bead, err), false
	}
	return reqs, outcome{}, true
}

var statusFilters = []string{"open", "closed", "all"}

func newListCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var bead, status, filedBy string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "list the support-request beads that block a bead, open and closed",
		Long: `list reads the bead's blocks edges and prints every support-request among its
blockers: open and closed ones, a withdrawn request with resolution=withdrawn.
--status limits it to the open (not closed) or closed ones; --filed-by keeps
those whose filed_by metadata has that value. --bead may itself name a request.`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&bead, "bead", "", "the bead whose requests are listed")
	cmd.Flags().StringVar(&status, "status", "all", "open|closed|all")
	cmd.Flags().StringVar(&filedBy, "filed-by", "", "keep requests whose filed_by is this value")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runList(ctx, a, g, bead, status, filedBy) })
	return cmd
}

func runList(ctx context.Context, a *app, g *globals, bead, status, filedBy string) outcome {
	if bead == "" {
		return usageOutcome("--bead is required")
	}
	if m := token("bead", bead); m != "" {
		return usageOutcome(m)
	}
	if !slices.Contains(statusFilters, status) {
		return usageOutcome("--status must be open, closed or all")
	}
	if filedBy != "" {
		if m := token("filed-by", filedBy); m != "" {
			return usageOutcome(m)
		}
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	reqs, o, ok := requestBlockers(ctx, c, bead, func(b tracker.Blocker) bool {
		return status == "all" || (status == "closed") == (b.Status == "closed")
	})
	if !ok {
		return o
	}
	if filedBy != "" {
		reqs = slices.DeleteFunc(reqs, func(i tracker.Issue) bool {
			v, _ := i.MetaString("filed_by")
			return v != filedBy
		})
	}
	return listing(reqs, true)
}

func newPendingCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var bead string
	cmd := &cobra.Command{
		Use:   "pending",
		Short: "list the responses waiting to be folded into a bead",
		Long: `pending prints the closed support-request blockers of the bead whose resolution is
not withdrawn (an absent one counts) and that are not in the bead's
folded_requests. An open request is never listed. --bead may itself name a
request (its context requests).`,
		Args: cobra.ArbitraryArgs,
	}
	cmd.Flags().StringVar(&bead, "bead", "", "the bead whose responses are listed")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runPending(ctx, a, g, bead) })
	return cmd
}

func runPending(ctx context.Context, a *app, g *globals, bead string) outcome {
	if bead == "" {
		return usageOutcome("--bead is required")
	}
	if m := token("bead", bead); m != "" {
		return usageOutcome(m)
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	b, err := c.ShowOne(ctx, bead)
	if err != nil {
		return readFailed(bead, err)
	}
	reqs, o, ok := requestBlockers(ctx, c, bead, func(b tracker.Blocker) bool { return b.Status == "closed" })
	if !ok {
		return o
	}
	closed := make([]fold.Closed, 0, len(reqs))
	for _, r := range reqs {
		res, _ := r.MetaString("resolution")
		closed = append(closed, fold.Closed{ID: r.ID, Type: r.Type, Status: r.Status, Resolution: res})
	}
	waiting := fold.Pending(closed, fold.Parse(b.Metadata["folded_requests"]))
	var out []tracker.Issue
	for _, r := range reqs {
		if slices.Contains(waiting, r.ID) {
			out = append(out, r)
		}
	}
	return listing(out, true)
}
