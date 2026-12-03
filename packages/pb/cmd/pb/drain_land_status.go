package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainLandStatusCmd() *cobra.Command { return newDrainLandStatusCmdWith(drain.Deps{}) }

func newDrainLandStatusCmdWith(deps drain.Deps) *cobra.Command {
	var (
		bead, repo, branch string
		asJSON             bool
	)
	cmd := &cobra.Command{
		Use:   "land-status",
		Short: "Report whether pg-git-lander holds a stopped land for the work branch, with the tool's own resume commands",
		Long: `Runs "pg-git-lander status <branch> --json --repo <repo>" (default branch
drain/<bead>) and prints what it reports. The "next:" lines are the tool's own
resume and abort commands, printed as given; this verb never composes them. A
lock held by a running land is information (busy=yes), not a stopped land.

First line: stopped=none busy=<yes|no>, or stopped=yes op=<id> operation=<land|
rebase> branch=<b> stage=<s> reason="..." followed by one "next: <entry>" line
per next[] entry.

Exit: 0 none; 31 stopped; 3 pg-git-lander unavailable; 2 usage.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !strictBeadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore; no leading dash)", bead)
			}
			if !filepath.IsAbs(repo) {
				return usageErrorf("--repo %q must be an absolute path", repo)
			}
			if branch == "" {
				branch = "drain/" + bead
			}
			if !drain.ValidBranchShape(branch) {
				return usageErrorf("--branch %q: not a plain branch name", branch)
			}
			res, err := drain.LandStatus(context.Background(), deps, drain.LandStatusParams{Repo: repo, Branch: branch})
			if err == nil || errors.Is(err, drain.ErrLandStopped) {
				out := cmd.OutOrStdout()
				switch {
				case asJSON:
					_ = writeJSON(out, res)
				case res.Stopped == "none":
					fmt.Fprint(out, kvLine([2]string{"stopped", "none"}, [2]string{"busy", res.Busy}))
				default:
					for _, e := range res.Entries {
						fmt.Fprint(out, kvLine([2]string{"stopped", "yes"}, [2]string{"op", e.OpID}, [2]string{"operation", e.Operation},
							[2]string{"branch", e.Branch}, [2]string{"stage", e.Stage}, [2]string{"reason", e.Reason}))
						for _, n := range e.Next {
							fmt.Fprintf(out, "next: %s\n", n)
						}
					}
				}
			}
			switch {
			case errors.Is(err, drain.ErrLandStopped):
				return newExitError(exitLandStopped, err)
			case errors.Is(err, drain.ErrToolUnavailable):
				return newExitError(exitBD, err)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "bead id (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "absolute path of the canonical clone (required)")
	cmd.Flags().StringVar(&branch, "branch", "", "work branch (default drain/<bead>)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("bead")
	_ = cmd.MarkFlagRequired("repo")
	return cmd
}
