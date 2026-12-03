package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainContainerHitCmd() *cobra.Command { return newDrainContainerHitCmdWith(drain.Deps{}) }

func newDrainContainerHitCmdWith(deps drain.Deps) *cobra.Command {
	var (
		bead, actor, scratchpad, dir string
		asJSON                       bool
	)
	cmd := &cobra.Command{
		Use:   "container-hit",
		Short: "The whole container-guard response for a claimed container bead: budgeted release, then demotion",
		Long: `Run when a claim turned out to be a container (claim-next or show --probe
reported outcome=container-hit). Counts consecutive hits in
<scratchpad>/container-hits.<actor>.json (the scratchpad is validated as in
"pb drain start"; claim-next --scratchpad clears the actor's file on any other
outcome):

  hits 1 to 3   release the claim in ONE bd update (--if-assignee guarded):
                outcome=reclaim reason=budget.
  hit 4         demote the container below its live (non-closed) children,
                never raising its priority, and release it in the SAME update,
                then comment: outcome=reclaim reason=demoted. A comment that
                fails adds comment=failed and blocks nothing.
  otherwise     outcome=stuck, claim HELD, exit 26, evidence lines follow:
                reason=post-demotion (already demoted once) or
                reason=no-demotion-possible (no live child, or none at a
                numerically larger priority).

An --if-assignee mismatch re-reads the bead: unassigned and open reads
outcome=reclaim reason=already-released (a crashed earlier run), anything else
outcome=not-mine, exit 11.

First line: outcome=<reclaim|stuck|not-mine> id=<id> hits=<k> reason=<r>
priority=<P> child_priority=<n|none> claim=<released|held> [comment=failed].

Exit: 0 reclaim; 26 stuck (claim held); 11 not-mine; 4 not found; 3 bd
unavailable; 2 usage.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !strictBeadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore; no leading dash)", bead)
			}
			if actor == "" {
				actor = os.Getenv("BEADS_ACTOR")
			}
			if !strictBeadIDRe.MatchString(actor) {
				return usageErrorf("--actor %q is required (or set BEADS_ACTOR): a plain token", actor)
			}
			res, err := drain.ContainerHit(context.Background(), deps, drain.ContainerHitParams{
				Dir: dir, Bead: bead, Actor: actor, Scratchpad: scratchpad,
			})
			if res.Outcome != "" {
				out := cmd.OutOrStdout()
				if asJSON {
					_ = writeJSON(out, res)
				} else {
					comment := ""
					if res.CommentFailed {
						comment = "failed"
					}
					fmt.Fprint(out, kvLine(
						[2]string{"outcome", res.Outcome}, [2]string{"id", res.ID}, [2]string{"hits", strconv.Itoa(res.Hits)},
						[2]string{"reason", res.Reason}, [2]string{"priority", strconv.Itoa(res.Priority)},
						[2]string{"child_priority", res.ChildPriority}, [2]string{"claim", res.Claim},
						[2]string{"?comment", comment},
					))
					for _, e := range res.Evidence {
						fmt.Fprintln(out, e)
					}
				}
			}
			switch {
			case errors.Is(err, drain.ErrScratchpad):
				return usageErrorf("%v", err)
			case errors.Is(err, drain.ErrHitStuck):
				return newExitError(exitContainerStuck, err)
			case errors.Is(err, drain.ErrHitNotMine):
				return newExitError(exitConflict, err)
			case errors.Is(err, drain.ErrNotFound):
				return newExitError(exitNotFound, err)
			case errors.Is(err, drain.ErrBDUnavailable):
				return newExitError(exitBD, err)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "the container bead id (required)")
	cmd.Flags().StringVar(&actor, "actor", "", "the claiming actor (default $BEADS_ACTOR)")
	cmd.Flags().StringVar(&scratchpad, "scratchpad", "", "the session's own directory (absolute; must carry the session id) (required)")
	cmd.Flags().StringVar(&dir, "dir", "", "bd -C target directory (default: bd's own resolution from the cwd)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("bead")
	_ = cmd.MarkFlagRequired("scratchpad")
	return cmd
}
