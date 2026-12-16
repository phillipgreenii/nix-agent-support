package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainShowCmd() *cobra.Command { return newDrainShowCmdWith(drain.Deps{}) }

func newDrainShowCmdWith(deps drain.Deps) *cobra.Command {
	var (
		bead, actor, dir string
		probe, design    bool
		asJSON           bool
	)
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the claim-next projection for a bead this session already holds (resume, id-targeted)",
		Long: `Read-only. Renders the same understand projection "pb drain claim-next" prints,
for a bead claimed another way, so no separate "bd show" read is needed.

First line: outcome=<claimed|container-hit|not-mine> id=<id> type=<t>
priority=<n> status=<s> assignee=<a> [check=note|children|never-decomposed]
[next=drill-down] curated=<yes|no> [fold=<n|unknown>]. "curated" reads metadata.pd_curated_rev;
"fold" (--probe, outcome=claimed only) counts the responses waiting to be folded.

  --probe   run the container probe (note check, then children for a non-epic).
  --design  also print the design field after the projection.

An epic is never plain "claimed": one WITH children prints next=drill-down; one
without any prints check=never-decomposed and no next= (implement it directly).

Exit: 0 claimed or container-hit; 11 not-mine (status not in_progress or
assignee not --actor); 4 not found; 3 bd unavailable; 2 usage.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !strictBeadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore; no leading dash)", bead)
			}
			if actor == "" {
				actor = os.Getenv("BEADS_ACTOR")
			}
			if actor == "" {
				return usageErrorf("--actor is required (or set BEADS_ACTOR)")
			}
			res, err := drain.Show(context.Background(), deps, drain.ShowParams{
				Dir: dir, Bead: bead, Actor: actor, Probe: probe, Design: design,
			})
			if res.Outcome != "" {
				out := cmd.OutOrStdout()
				if asJSON {
					if !design && res.Bead != nil {
						res.Bead.Design = ""
					}
					_ = writeJSON(out, res)
				} else {
					fmt.Fprint(out, kvLine(
						[2]string{"outcome", res.Outcome}, [2]string{"id", res.ID}, [2]string{"type", res.Type},
						[2]string{"priority", strconv.Itoa(res.Priority)}, [2]string{"status", res.Status},
						[2]string{"assignee", res.Assignee}, [2]string{"?check", res.Check},
						[2]string{"?next", res.Next}, [2]string{"curated", res.Curated}, [2]string{"?fold", res.Fold},
					))
					switch {
					case res.Check == "note":
						fmt.Fprintf(out, "\nnote: %s\n", strings.TrimSpace(res.Note))
					case res.Check == "children" || res.Next == "drill-down":
						fmt.Fprintln(out)
						for _, k := range res.Children {
							fmt.Fprintf(out, "child %s %s P%d\n", k.ID, k.Status, k.Priority)
						}
					case res.Bead != nil:
						fmt.Fprint(out, "\n"+drain.Projection(*res.Bead))
					}
					if design && res.Bead != nil {
						fmt.Fprintf(out, "\nDESIGN\n%s\n", res.Bead.Design)
					}
				}
			}
			switch {
			case errors.Is(err, drain.ErrNotMine):
				return newExitError(exitConflict, err)
			case errors.Is(err, drain.ErrNotFound):
				return newExitError(exitNotFound, err)
			case err != nil:
				return newExitError(exitBD, err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "bead id (required)")
	cmd.Flags().StringVar(&actor, "actor", "", "the claiming actor (default $BEADS_ACTOR)")
	cmd.Flags().BoolVar(&probe, "probe", false, "run the container probe")
	cmd.Flags().BoolVar(&design, "design", false, "also print the design field")
	cmd.Flags().StringVar(&dir, "dir", "", "bd -C target directory (default: bd's own resolution from the cwd)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("bead")
	return cmd
}
