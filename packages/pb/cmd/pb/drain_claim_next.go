package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/spf13/cobra"
)

func newDrainClaimNextCmd() *cobra.Command {
	var (
		dir, actor string
		readyArgs  []string
		skip       []string
		retries    int
		asJSON     bool
	)
	cmd := &cobra.Command{
		Use:   "claim-next",
		Short: "Select, claim and probe the next ready bead; print the compact understand projection",
		Long: `The drain CLAIM step in one call: preview "bd ready" with the drain filters
(excluding the escalated and human label sets, refactor-campaign and epics),
skip templates (a claimed template can never be released) and --skip ids,
claim the first survivor with --actor, then run the container probe
(container-note check, then the children-existence probe for a non-epic).

The first output line is outcome=<claimed|container-hit|empty> id=<id> ...:
  claimed        the bead is claimed; the compact understand projection follows
                 (header, labels, deps, design length, description, acceptance
                 criteria, notes, every comment), so no separate "bd show" read
                 is needed. Exit 0.
  container-hit  claimed but it is a container; you STILL HOLD the claim. The
                 line carries check=note|children and the evidence follows (the
                 notes verbatim, or one child per line). The caller owns the
                 release, the hit budget and the demotion. Exit 0.
  empty          no non-template candidate. Exit 0.

A failed claim (a peer claimed the candidate first, or a transient bd error)
restarts the whole list+claim sequence, up to --retries attempts, with a short
backoff; after that the verb exits 1. Never re-run it unchanged in a tight
loop: back off first.

--ready-arg adds NARROWING "bd ready" flags only (e.g. --ready-arg=--label=x);
it never removes the built-in exclusions.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if actor == "" {
				actor = os.Getenv("BEADS_ACTOR")
			}
			if actor == "" {
				return usageErrorf("--actor is required (or set BEADS_ACTOR)")
			}
			if retries <= 0 {
				return usageErrorf("--retries must be positive, got %d", retries)
			}
			res, err := drain.ClaimNext(context.Background(), run.CLIRunner{}, drain.ClaimParams{
				Dir: dir, Actor: actor, ReadyArgs: readyArgs, Skip: skip,
				Retries: retries, Backoff: time.Second,
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(out).Encode(res)
			}
			fmt.Fprintf(out, "outcome=%s", res.Outcome)
			if res.ID != "" {
				fmt.Fprintf(out, " id=%s type=%s priority=%d", res.ID, res.Type, res.Priority)
			}
			if res.Check != "" {
				fmt.Fprintf(out, " check=%s", res.Check)
			}
			fmt.Fprintf(out, " attempts=%d\n", res.Attempts)
			switch {
			case res.Bead != nil:
				fmt.Fprint(out, "\n"+drain.Projection(*res.Bead))
			case res.Check == "note":
				fmt.Fprintf(out, "note: %s\n", strings.TrimSpace(res.Note))
			case res.Check == "children":
				for _, k := range res.Children {
					fmt.Fprintf(out, "child %s %s P%d\n", k.ID, k.Status, k.Priority)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "bd -C target directory (default: bd's own resolution from the cwd)")
	cmd.Flags().StringVar(&actor, "actor", "", "claim actor (default $BEADS_ACTOR)")
	cmd.Flags().StringArrayVar(&readyArgs, "ready-arg", nil, "extra NARROWING bd ready flag (repeatable)")
	cmd.Flags().StringArrayVar(&skip, "skip", nil, "bead id not to claim, e.g. released earlier this session (repeatable)")
	cmd.Flags().IntVar(&retries, "retries", 3, "attempts of the list+claim sequence")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	return cmd
}
