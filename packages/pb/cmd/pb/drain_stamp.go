package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func stampErr(err error) error {
	switch {
	case errors.Is(err, drain.ErrStampRefused):
		return newExitError(exitStampRefused, err)
	case errors.Is(err, drain.ErrStampIncomplete):
		return newExitError(exitStampIncomplete, err)
	case errors.Is(err, drain.ErrNotMine):
		return newExitError(exitConflict, err)
	case errors.Is(err, drain.ErrNotFound):
		return newExitError(exitNotFound, err)
	case errors.Is(err, drain.ErrBDUnavailable):
		return newExitError(exitBD, err)
	}
	return err
}

func newDrainStampCheckCmd() *cobra.Command { return newDrainStampCheckCmdWith(drain.Deps{}) }

func newDrainStampCheckCmdWith(deps drain.Deps) *cobra.Command {
	var (
		bead, dir string
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "stamp-check",
		Short: "Read-only: is a plan-decompose packet's curation stamp current against its docket",
		Long: `Reads metadata.pd_curated_rev of the bead (a number or a string of digits; a
float, an object or a non-numeric string is "malformed"; null or absent means
not curated), then the parent docket's pd_rev, and compares them as NUMBERS (10
is newer than 9). pd_stale on the packet also refuses.

First line: curated=no | curated=yes stamp=current pd_curated_rev=<n> pd_rev=<R>
docket=<id> | curated=yes stamp=refused reason=<mismatch|stale|malformed|
no-docket> pd_curated_rev=<n|?> pd_rev=<R|?> docket=<id|?> pd_stale=<set|unset>.

Exit: 0 not curated or current; 29 refused; 4 bead not found; 3 bd unavailable;
2 usage.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !strictBeadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore; no leading dash)", bead)
			}
			if dir != "" && !filepath.IsAbs(dir) {
				return usageErrorf("--dir %q must be an absolute path", dir)
			}
			res, err := drain.StampCheck(context.Background(), deps, drain.StampCheckParams{Dir: dir, Bead: bead})
			if res.Curated != "" {
				out := cmd.OutOrStdout()
				switch {
				case asJSON:
					_ = writeJSON(out, res)
				case res.Curated == "no":
					fmt.Fprint(out, kvLine([2]string{"curated", "no"}))
				case res.Stamp == "current":
					fmt.Fprint(out, kvLine([2]string{"curated", "yes"}, [2]string{"stamp", "current"},
						[2]string{"pd_curated_rev", res.PdCuratedRev}, [2]string{"pd_rev", res.PdRev}, [2]string{"docket", res.Docket}))
				default:
					fmt.Fprint(out, kvLine([2]string{"curated", "yes"}, [2]string{"stamp", "refused"}, [2]string{"reason", res.Reason},
						[2]string{"pd_curated_rev", res.PdCuratedRev}, [2]string{"pd_rev", res.PdRev},
						[2]string{"docket", res.Docket}, [2]string{"pd_stale", res.PdStale}))
				}
			}
			return stampErr(err)
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "bead id (required)")
	cmd.Flags().StringVar(&dir, "dir", "", "bd -C target directory (default: bd's own resolution from the cwd)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("bead")
	return cmd
}

func newDrainStampRefuseCmd() *cobra.Command { return newDrainStampRefuseCmdWith(drain.Deps{}) }

func newDrainStampRefuseCmdWith(deps drain.Deps) *cobra.Command {
	var (
		bead, repo, actor, branch, docketComment, dir string
		asJSON                                        bool
	)
	cmd := &cobra.Command{
		Use:   "stamp-refuse",
		Short: "Park a packet whose stamp check refused: reclaim, defer and release in one update, note the docket",
		Long: `Ownership guard first: a bead assigned to anyone but --actor (or nobody) exits
11 and nothing is written. Then, in order: (1) the worktree is reclaimed as
"pb drain reclaim" does (a reclaim failure never blocks the park); (2) ONE bd
update sets --status deferred (never open) with the assignee cleared, guarded by
--if-assignee, and metadata pd_stale=<docket pd_rev> only when unset; (3) the
docket gets the comment "stamp check refused <id> (pd_curated_rev=<n>,
pd_rev=<R>): reconcile owed (...)" unless --docket-comment skip or an identical
comment is already there. No docket: skip pd_stale and the comment, still defer
and release, exit 30 (the comment text is printed).

First line: outcome=deferred reclaim=<removed|none|kept-dirty|kept-commits|
commented|failed> pd_stale=<set|kept|skipped> docket_comment=<posted|already|
skipped|failed|no-docket> released=<yes|no>. Re-running is safe.

Exit: 0 all done; 30 deferred and released but the docket record is incomplete;
11 not mine; 1 the defer failed (released=no); 4 not found; 3 bd unavailable.`,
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
			if !filepath.IsAbs(repo) {
				return usageErrorf("--repo %q must be an absolute path", repo)
			}
			if dir != "" && !filepath.IsAbs(dir) {
				return usageErrorf("--dir %q must be an absolute path", dir)
			}
			if branch != "" && !drain.ValidBranchShape(branch) {
				return usageErrorf("--branch %q: not a plain branch name", branch)
			}
			if docketComment != "auto" && docketComment != "skip" {
				return usageErrorf("--docket-comment %q: want auto or skip", docketComment)
			}
			res, err := drain.StampRefuse(context.Background(), deps, drain.StampRefuseParams{
				Dir: dir, Bead: bead, Repo: repo, Actor: actor, Branch: branch, DocketComment: docketComment,
			})
			if res.Outcome != "" {
				out := cmd.OutOrStdout()
				if asJSON {
					_ = writeJSON(out, res)
				} else {
					fmt.Fprint(out, kvLine([2]string{"outcome", res.Outcome}, [2]string{"reclaim", res.Reclaim},
						[2]string{"pd_stale", res.PdStale}, [2]string{"docket_comment", res.DocketComment},
						[2]string{"released", res.Released}))
					if errors.Is(err, drain.ErrStampIncomplete) && res.CommentText != "" {
						fmt.Fprintf(out, "comment: %s\n", res.CommentText)
					}
				}
			}
			return stampErr(err)
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "the packet bead id (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "absolute path of the canonical clone (required)")
	cmd.Flags().StringVar(&actor, "actor", "", "the claiming actor (default $BEADS_ACTOR)")
	cmd.Flags().StringVar(&branch, "branch", "", "work branch (default drain/<bead>)")
	cmd.Flags().StringVar(&docketComment, "docket-comment", "auto", "auto (post, deduplicated) or skip")
	cmd.Flags().StringVar(&dir, "dir", "", "bd -C target directory (default: bd's own resolution from the cwd)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("bead")
	_ = cmd.MarkFlagRequired("repo")
	return cmd
}
