package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainRenewCmd() *cobra.Command { return newDrainRenewCmdWith(drain.Deps{}) }

func newDrainRenewCmdWith(deps drain.Deps) *cobra.Command {
	var (
		bead, repo, isolation string
		asJSON                bool
	)
	cmd := &cobra.Command{
		Use:   "renew",
		Short: "Renew the bead's pg-gwm lease at a step boundary (a no-op on the legacy path)",
		Long: `Runs "pg-gwm renew --name drain/<bead>". Safe to call unconditionally.

First line: outcome=<renewed|none|lease-lost|busy|unavailable>
lease=<name> isolation=<pg-gwm|legacy> [ttl=<v>] [next=<isolate|retry>].

  not-found, lease-released   outcome=none isolation=legacy, exit 0
  lease-lost                  next=isolate, exit 25
  busy                        next=retry, exit 9
  broken                      exit 1 with the message
  pg-gwm not on PATH          outcome=none isolation=legacy exit 0, ONLY when
                              --isolation is absent or legacy; with
                              --isolation pg-gwm a lease exists, so a renewal
                              that did not happen is outcome=unavailable, exit 3

--isolation is the isolation= value "pb drain isolate" printed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !filepath.IsAbs(repo) {
				return usageErrorf("--repo must be an absolute path, got %q", repo)
			}
			if !strictBeadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore; no leading dash)", bead)
			}
			if isolation != "" && isolation != drain.IsolationGwm && isolation != drain.IsolationLegacy {
				return usageErrorf("--isolation %q: want %s or %s", isolation, drain.IsolationGwm, drain.IsolationLegacy)
			}
			res, err := drain.Renew(context.Background(), deps, drain.RenewParams{BeadID: bead, Repo: repo, Isolation: isolation})
			if res.Outcome != "" {
				out := cmd.OutOrStdout()
				if asJSON {
					_ = writeJSON(out, res)
				} else {
					fmt.Fprint(out, kvLine(
						[2]string{"outcome", res.Outcome}, [2]string{"lease", res.Lease},
						[2]string{"isolation", res.Isolation}, [2]string{"?ttl", res.TTL}, [2]string{"?next", res.Next},
					))
				}
			}
			switch {
			case errors.Is(err, drain.ErrRenewLeaseLost):
				return newExitError(exitLeaseLost, err)
			case errors.Is(err, drain.ErrRenewBusy):
				return newExitError(exitBusy, err)
			case errors.Is(err, drain.ErrRenewUnavailable):
				return newExitError(exitBD, err)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "bead id (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "absolute path to the canonical clone (required)")
	cmd.Flags().StringVar(&isolation, "isolation", "", "the isolation= value isolate printed: pg-gwm | legacy")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("bead")
	_ = cmd.MarkFlagRequired("repo")
	return cmd
}
