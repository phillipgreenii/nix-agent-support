package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/spf13/cobra"
)

// beadIDRe: the id lands in a filesystem path and a branch ref. Dots are legal
// (live ids like pg2-4dz88.2.3); separators are not.
var beadIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func newDrainIsolateCmd() *cobra.Command {
	var (
		bead, repo, actor, session, isolation string
		asJSON                                bool
		gitTimeout                            time.Duration
	)
	cmd := &cobra.Command{
		Use:   "isolate",
		Short: "Create or reuse the bead's worktree (.worktrees/<bead> on drain/<bead>); report the hook-bundle state",
		Long: `Idempotent isolation for one bead: reuses an existing worktree or parked
branch, otherwise branches off the repo's primary branch.

It then reports the clone's hook-bundle state in the precommit field
(bundle|stale|missing|broken|n/a, the PRECOMMIT vocabulary of
integrate-branch-support --facts, from "pg-hooks status --porcelain") and
writes NO file into the worktree: git runs the bundle's hooks from the shared
common dir. It reads the hooks= key first (n/a means pg-hooks does not apply to the clone)
and falls back to the state name for an older pg-hooks. An absent pg-hooks or an
unrecognized state reports missing.

Exit codes: 0 isolated (created or reused); 1 generic failure; 2 usage error; 11 conflicting
isolation state (the worktree path holds another branch, or drain/<bead> is
checked out elsewhere) — never forced; route the bead to STUCK.

Isolation mode (--isolation auto|pg-gwm|legacy, default auto): when pg-gwm's
config names the repo, "pg-gwm config check" passes and the worktree-root is
writable, the worktree is LEASED from pg-gwm (lease and branch drain/<bead>,
owner --actor, metadata bead/session/role=drain, ttl 4h; a redispatch renews the
lease) and pb never runs wtdone or "git worktree remove" for it. Otherwise the
legacy .worktrees/<bead> path is used. The output carries isolation=pg-gwm|legacy
and, for pg-gwm, lease=<name> lease_id=<id>. pg-gwm refusals: max-reached is
retried once with --wait 10m, then exit 12 (transient: defer the bead);
name-held and branch-in-use are exit 11; any other refusal is exit 1.

Hang bound: every git call runs with core.fsmonitor forced off for that call only
(per-call GIT_CONFIG_COUNT environment; no git config is ever changed — fsmonitor
stays on in the repos), and each call is killed (whole process group) if it
exceeds --git-timeout (default 5m0s). On a timeout pb removes ONLY the worktree
(and the branch, when it created that too) that this call created — any
pre-existing isolation is left alone — prints an error naming fsmonitor/fseventsd
contention, and exits 1.

Read-only canonical-clone diagnosis: if the canonical .git/config carries a
stray core.worktree (or git's toplevel disagrees with --repo), a
"pb: warning: core.worktree set in canonical config ..." line is printed to
stderr (and a "warning" field added to --json). Isolation still succeeds
(exit 0); the key is never cleared by pb (R-3) — it is the operator's to unset.
Without the warning, git's lie surfaces only later as a phantom dirty tree
halting the land at FF-0a.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !filepath.IsAbs(repo) {
				return usageErrorf("--repo must be an absolute path, got %q", repo)
			}
			if bead == "." || bead == ".." || !beadIDRe.MatchString(bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore)", bead)
			}
			if gitTimeout <= 0 {
				return usageErrorf("--git-timeout must be positive, got %s", gitTimeout)
			}
			switch isolation {
			case drain.IsolationAuto, drain.IsolationGwm, drain.IsolationLegacy:
			default:
				return usageErrorf("--isolation %q: want auto, pg-gwm or legacy", isolation)
			}
			if actor == "" {
				actor = os.Getenv("BEADS_ACTOR")
			}
			out, err := drain.Isolate(context.Background(), run.CLIRunner{},
				drain.Params{
					RepoPath: repo, BeadID: bead, GitTimeout: gitTimeout,
					Isolation: isolation, Actor: actor, Session: session,
				})
			if err != nil {
				os.Exit(isolateRefusal(cmd, err, asJSON))
			}
			if out.Warning != "" {
				// Exit stays 0 (the bead IS isolated) but the diagnosis is loud on
				// stderr, before the land step would trip over it (pg2-4c4nv).
				fmt.Fprintln(cmd.ErrOrStderr(), "pb: warning:", out.Warning)
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "worktree=%s branch=%s reused=%s precommit=%s isolation=%s",
				out.Worktree, out.Branch, out.Reused, out.Precommit, out.Isolation)
			if out.LeaseName != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " lease=%s lease_id=%s", out.LeaseName, out.LeaseID)
			}
			fmt.Fprintln(cmd.OutOrStdout())
			return nil
		},
	}
	cmd.Flags().StringVar(&bead, "bead", "", "bead id (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "absolute path to the canonical clone (required)")
	cmd.Flags().StringVar(&actor, "actor", "", "pg-gwm lease owner (default $BEADS_ACTOR; required in pg-gwm mode)")
	cmd.Flags().StringVar(&session, "session", "", "pg-gwm session metadata (default --actor)")
	cmd.Flags().StringVar(&isolation, "isolation", drain.IsolationAuto, "auto | pg-gwm | legacy")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	cmd.Flags().DurationVar(&gitTimeout, "git-timeout", drain.DefaultGitTimeout,
		"upper bound for EACH git call; on expiry its process group is killed and only what this call created is cleaned up")
	_ = cmd.MarkFlagRequired("bead")
	_ = cmd.MarkFlagRequired("repo")
	return cmd
}

// isolateRefusal reports a refused isolate (the refusal line on stdout, the
// message on stderr) and returns the process exit code. Exit codes are not
// renumbered by the refusal line.
func isolateRefusal(cmd *cobra.Command, err error, asJSON bool) int {
	printRefusal(cmd.OutOrStdout(), err, asJSON)
	fmt.Fprintln(cmd.ErrOrStderr(), "pb:", err)
	switch {
	case errors.Is(err, drain.ErrGwmMaxReached):
		return exitGwmMaxReached
	case errors.Is(err, drain.ErrConflict):
		return exitConflict
	}
	return 1
}
