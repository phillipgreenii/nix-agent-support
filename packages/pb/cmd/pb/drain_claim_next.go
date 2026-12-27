package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/spf13/cobra"
)

func newDrainClaimNextCmd() *cobra.Command {
	var (
		dir, actor                                    string
		readyArgs                                     []string
		skip                                          []string
		retries                                       int
		asJSON                                        bool
		descendant, parent, typ, scratchpad, priority string
		labels                                        []string
	)
	cmd := &cobra.Command{
		Use:   "claim-next",
		Short: "Select, claim and probe the next ready bead; print the compact understand projection",
		Long: `The drain CLAIM step in one call: preview "bd ready" with the drain filters
(excluding the escalated and human label sets, refactor-campaign, no-drain and epics),
skip templates (a claimed template can never be released) and --skip ids,
claim the first survivor with --actor, then run the container probe
(container-note check, then the children-existence probe for a non-epic).

The first output line is outcome=<claimed|container-hit|empty> id=<id> ...:
  claimed        the bead is claimed; the compact understand projection follows
                 (header, labels, deps, design length, description, acceptance
                 criteria, notes, every comment), so no separate "bd show" read
                 is needed. The line ends in fold=<n|unknown>: the responses
                 waiting to be folded into the bead. Exit 0.
  container-hit  claimed but it is a container; you STILL HOLD the claim. The
                 line carries check=note|children and the evidence follows (the
                 notes verbatim, or one child per line). The caller owns the
                 release, the hit budget and the demotion. Exit 0.
  empty          no non-template candidate. Exit 0.
  claimed-unprobed  the claim succeeded but the probe read failed: you HOLD
                 the claim, release it. Printed BEFORE the exit-1 failure.

--descendant-of <epic> claims a descendant of an epic this actor holds, probes
it, then releases the epic (--if-assignee guarded): outcome=claimed|container-hit
id=<d> epic=<E> epic_released=yes; outcome=none epic=<E> epic_released=yes when
no candidate remains (do not re-claim the epic this pass); outcome=never-decomposed
id=<E> when the epic has no children at all (epic still held; implement it
directly); outcome=not-mine (exit 11) when the epic is not held by --actor;
outcome=error epic_released=no id=<E> before an exit-1 failure. It cannot be
combined with --parent.

--label (repeatable, AND), --priority, --parent and --type are typed narrowing
filters (--type epic is a usage error: epics are always excluded). --scratchpad
names the session's own directory: the actor's container-hit state there is
cleared on any outcome other than container-hit.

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
			for _, v := range append([]string{descendant, parent}, labels...) {
				if v != "" && !strictBeadIDRe.MatchString(v) {
					return usageErrorf("%q: want a plain token (letters, digits, dot, dash, underscore; no leading dash)", v)
				}
			}
			if descendant != "" && parent != "" {
				return usageErrorf("--descendant-of cannot be combined with --parent")
			}
			if typ == "epic" {
				return usageErrorf("--type epic contradicts the standing epic exclusion")
			}
			if typ != "" && !strictBeadIDRe.MatchString(typ) {
				return usageErrorf("--type %q: want a plain token", typ)
			}
			if priority != "" {
				if n, perr := strconv.Atoi(priority); perr != nil || n < 0 || n > 4 {
					return usageErrorf("--priority %q: want 0 to 4", priority)
				}
			}
			if scratchpad != "" {
				if cerr := drain.CheckScratchpad(scratchpad, os.Getenv); cerr != nil {
					return usageErrorf("%v", cerr)
				}
			}
			res, err := drain.ClaimNext(context.Background(), run.CLIRunner{}, drain.ClaimParams{
				Dir: dir, Actor: actor, ReadyArgs: readyArgs, Skip: skip,
				Retries: retries, Backoff: time.Second,
				Labels: labels, Priority: priority, Parent: parent, Type: typ,
				Descendant: descendant, Scratchpad: scratchpad,
			})
			out := cmd.OutOrStdout()
			if err != nil {
				// A refusal line goes out BEFORE the non-zero exit, so the caller
				// knows whether it holds a claim (claimed-unprobed) or the epic.
				if res.Outcome != "" {
					if asJSON {
						_ = json.NewEncoder(out).Encode(res)
					} else {
						printClaimLine(out, res)
					}
				}
				if errors.Is(err, drain.ErrNotMine) {
					return newExitError(exitConflict, err)
				}
				return err
			}
			if asJSON {
				return json.NewEncoder(out).Encode(res)
			}
			printClaimLine(out, res)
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
	cmd.Flags().StringVar(&descendant, "descendant-of", "", "claim a descendant of this epic (which --actor must hold); releases the epic")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "only beads with this label (repeatable, AND)")
	cmd.Flags().StringVar(&priority, "priority", "", "only beads of this priority (0 to 4)")
	cmd.Flags().StringVar(&parent, "parent", "", "only descendants of this bead")
	cmd.Flags().StringVar(&typ, "type", "", "only beads of this type (not epic)")
	cmd.Flags().StringVar(&scratchpad, "scratchpad", "", "the session's own directory; clears this actor's container-hit state")
	return cmd
}

// printClaimLine renders the first stdout line of a claim-next result, then its
// payload. Success output of a plain claim is unchanged.
func printClaimLine(out io.Writer, res drain.ClaimResult) {
	fmt.Fprintf(out, "outcome=%s", res.Outcome)
	if res.ID != "" {
		fmt.Fprintf(out, " id=%s", res.ID)
		if res.Outcome == drain.ClaimClaimed || res.Outcome == drain.ClaimContainerHit {
			fmt.Fprintf(out, " type=%s priority=%d", res.Type, res.Priority)
		}
	}
	if res.Check != "" {
		fmt.Fprintf(out, " check=%s", res.Check)
	}
	if res.Epic != "" && (res.ID != res.Epic || res.Outcome == drain.ClaimNone) {
		fmt.Fprintf(out, " epic=%s", res.Epic)
	}
	if res.EpicReleased != "" {
		fmt.Fprintf(out, " epic_released=%s", res.EpicReleased)
	}
	if res.Attempts > 0 {
		fmt.Fprintf(out, " attempts=%d", res.Attempts)
	}
	if res.Fold != "" {
		fmt.Fprintf(out, " fold=%s", res.Fold)
	}
	fmt.Fprintln(out)
}
