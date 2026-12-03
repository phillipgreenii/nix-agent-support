package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/spf13/cobra"
)

func newDrainReclaimCmd() *cobra.Command {
	var (
		bead, repo, branch, actor, dir, reason string
		commentOnly                            bool
		asJSON                                 bool
		gitTimeout                             time.Duration
	)
	cmd := &cobra.Command{
		Use:   "reclaim",
		Short: "Remove the bead's isolation worktree when it holds nothing (clean tree, zero commits) and note the bead",
		Long: `Run by a drain session that is ending a bead WITHOUT landing it (park, defer,
dependency wiring, release), BEFORE the claim is released.

The bead's worktree (the one that has --branch checked out, default
drain/<bead>) is reclaimed only when BOTH hold at the instant they are read:
"git status --porcelain" in it is empty, and the branch has zero commits the
primary branch lacks ("git rev-list --count <primary>..<branch>" is 0). It is
then removed with wtdone (never forced; wtdone also deletes the zero-commit
branch with a plain "git branch -d"), and a clean-up note is added to the bead
with "bd comment --actor <actor>". A dirty worktree, a branch with commits, or
no worktree at all is left exactly as found and the bead gets NO note.

pg-gwm worktrees (pg-gwm info --path says managed) are never removed by pb: a
clean zero-commit worktree is given back with "pg-gwm release" (then the
zero-commit branch is deleted with git branch -d); a dirty worktree or a branch
with commits is left in place and its lease is ended with "pg-gwm expire" (never
release), so the reaper frees the slot and preserves unsaved work on a
pg-gwm/dirty-reaped-* branch after its next reap. wtdone and git worktree remove
are not run on this path.

Exit codes: 0 handled (removed, or left alone: see the outcome field); 1 failure,
worktree left in place and NO note written (for example wtdone refused because a
process is anchored in the worktree); 2 usage error; 20 the worktree WAS removed but the bead
note could not be written (post the note field's text yourself).

Output: outcome=<removed|none|kept-dirty|kept-commits|commented> worktree=<abs>
branch=<b> tree=<clean|dirty|none> commits=<n|unknown> [reason=...]. A failure
to reclaim never blocks the park: leave the worktree in place and carry on.

--reason <halt|pinned|max-reached|persistent-bd|off-primary> writes ONE bead
comment on every outcome (on removed it is prepended to the clean-up note, never
a second comment): "released by <actor>: <reason>; branch <b> holds <n> commits
ahead of <primary>; tree <clean|dirty>; worktree <path|none>". --comment-only
(needs --reason) NEVER removes, releases or expires anything: it only writes
that comment (outcome=commented), for halt and pinned-release sites that want
the worktree kept. Every bd call carries -C <--dir>, default --repo.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !filepath.IsAbs(repo) {
				return usageErrorf("--repo must be an absolute path, got %q", repo)
			}
			if bead == "." || bead == ".." || !beadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore)", bead)
			}
			if strings.TrimSpace(actor) == "" {
				return usageErrorf("--actor must not be empty")
			}
			if gitTimeout <= 0 {
				return usageErrorf("--git-timeout must be positive, got %s", gitTimeout)
			}
			if dir != "" && !filepath.IsAbs(dir) {
				return usageErrorf("--dir must be an absolute path, got %q", dir)
			}
			if commentOnly && reason == "" {
				return usageErrorf("--comment-only needs --reason")
			}
			if reason != "" && !slices.Contains(drain.ReclaimReasons, reason) {
				return usageErrorf("--reason %q: want one of %s", reason, strings.Join(drain.ReclaimReasons, ", "))
			}
			out, err := drain.Reclaim(context.Background(), run.CLIRunner{},
				drain.ReclaimParams{
					RepoPath: repo, BeadID: bead, Branch: branch, Actor: actor, Dir: dir,
					Reason: reason, CommentOnly: commentOnly, GitTimeout: gitTimeout,
				})
			if out.Outcome != "" {
				if asJSON {
					_ = json.NewEncoder(cmd.OutOrStdout()).Encode(out)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "outcome=%s worktree=%s branch=%s isolation=%s", out.Outcome, out.Worktree, out.Branch, out.Isolation)
					commits := "unknown"
					if out.Ahead >= 0 {
						commits = strconv.Itoa(out.Ahead)
					}
					fmt.Fprintf(cmd.OutOrStdout(), " tree=%s commits=%s", out.Tree, commits)
					if out.Lease != "" {
						fmt.Fprintf(cmd.OutOrStdout(), " lease=%s", out.Lease)
					}
					if out.Reason != "" {
						fmt.Fprintf(cmd.OutOrStdout(), " reason=%q", out.Reason)
					}
					fmt.Fprintln(cmd.OutOrStdout())
				}
			}
			if errors.Is(err, drain.ErrNoteFailed) {
				return newExitError(exitNoteFailed, fmt.Errorf("%w; post this note yourself: %s", err, out.Note))
			}
			if err != nil {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "bead id (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "absolute path to the canonical clone (required)")
	cmd.Flags().StringVar(&branch, "branch", "", "work branch (default drain/<bead>)")
	cmd.Flags().StringVar(&actor, "actor", "", "actor id for the bd comment (required)")
	cmd.Flags().StringVar(&dir, "dir", "", "beads tracker root for bd -C (default --repo)")
	cmd.Flags().StringVar(&reason, "reason", "", "write ONE bead comment on every outcome: halt|pinned|max-reached|persistent-bd|off-primary")
	cmd.Flags().BoolVar(&commentOnly, "comment-only", false, "only write the --reason comment; remove, release and expire nothing")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	cmd.Flags().DurationVar(&gitTimeout, "git-timeout", drain.DefaultGitTimeout,
		"upper bound for EACH git call; on expiry its process group is killed")
	_ = cmd.MarkFlagRequired("bead")
	_ = cmd.MarkFlagRequired("repo")
	_ = cmd.MarkFlagRequired("actor")
	return cmd
}
