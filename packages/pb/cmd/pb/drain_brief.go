package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainBriefCmd() *cobra.Command {
	var (
		p      drain.BriefParams
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "brief",
		Short: "Print the pointer brief of one drain dispatch, with the fixed version sentence and the installed agent path",
		Long: `Read-only and deterministic. Prints the brief for the implementer or the lander:
the bead id, repo root, worktree or set path, hook state, docs, the notes of
--note-file (the only free-text channel) and the fixed standing-constraints
sentence on ONE physical line, with the installed agent definition's absolute
path ($HOME expanded here).

If the agent definition is installed but lacks the current version line, skew=yes
is printed on STDERR and the brief is still produced (the sentence heals the
skew), exit 0. Output is the brief text only; --json prints
{brief, agent_file, version, skew}.

Exit: 0; 4 the agent definition is not installed; 2 usage.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if p.Role != drain.RoleImplementer && p.Role != drain.RoleLander {
				return usageErrorf("--role %q: want implementer or lander", p.Role)
			}
			if !strictBeadIDRe.MatchString(p.Bead) {
				return usageErrorf("--bead %q: want a bead id (letters, digits, dot, dash, underscore; no leading dash)", p.Bead)
			}
			for name, v := range map[string]string{"--repo": p.Repo, "--worktree": p.Worktree, "--note-file": p.NoteFile} {
				if v != "" && !filepath.IsAbs(v) {
					return usageErrorf("%s %q must be an absolute path", name, v)
				}
			}
			if p.Repo == "" || p.Worktree == "" {
				return usageErrorf("--repo and --worktree are required")
			}
			for _, d := range p.Docs {
				if !filepath.IsAbs(d) {
					return usageErrorf("--doc %q must be an absolute path", d)
				}
			}
			if p.Branch != "" && !drain.ValidBranchShape(p.Branch) {
				return usageErrorf("--branch %q: not a plain branch name", p.Branch)
			}
			if !inSet(p.Precommit, "", "bundle", "stale", "missing", "broken", "n/a") {
				return usageErrorf("--precommit %q: want bundle, stale, missing, broken or n/a", p.Precommit)
			}
			if !inSet(p.ReleasePolicy, "", "release", "park") {
				return usageErrorf("--release-policy %q: want release or park", p.ReleasePolicy)
			}
			if !inSet(p.PushAuthority, "", "none", "branch", "draft-pr") {
				return usageErrorf("--push-authority %q: want none, branch or draft-pr", p.PushAuthority)
			}
			res, err := drain.Brief(p)
			switch {
			case errors.Is(err, drain.ErrAgentFileAbsent):
				return newExitError(exitNotFound, err)
			case errors.Is(err, drain.ErrBriefNote):
				return usageErrorf("%v", err)
			case err != nil:
				return err
			}
			if res.Skew {
				fmt.Fprintln(os.Stderr, "skew=yes")
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), res)
			}
			fmt.Fprint(cmd.OutOrStdout(), res.Brief)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&p.Role, "role", "", "implementer or lander (required)")
	f.StringVar(&p.Bead, "bead", "", "bead id (required)")
	f.StringVar(&p.Repo, "repo", "", "absolute repo root (required)")
	f.StringVar(&p.Worktree, "worktree", "", "absolute worktree path, or set root with --set (required)")
	f.StringVar(&p.Branch, "branch", "", "work branch")
	f.StringArrayVar(&p.Docs, "doc", nil, "absolute path of a doc the bead references (repeatable)")
	f.StringVar(&p.Precommit, "precommit", "", "isolate's hook state: bundle, stale, missing, broken or n/a")
	f.BoolVar(&p.Leased, "leased", false, "the worktree is leased and owned by pg-gwm")
	f.BoolVar(&p.Set, "set", false, "the path is a coordinated workforest set root")
	f.StringVar(&p.NoteFile, "note-file", "", "absolute path of a file whose text is added as notes")
	f.BoolVar(&p.TriagerAnswer, "triager-answer", false, "a TRIAGER-ANSWER comment on the bead is binding")
	f.StringVar(&p.ReleasePolicy, "release-policy", "", "lander: release or park")
	f.StringVar(&p.PushAuthority, "push-authority", "", "lander: none, branch or draft-pr")
	f.BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("role")
	_ = cmd.MarkFlagRequired("bead")
	return cmd
}

func inSet(v string, ok ...string) bool {
	for _, o := range ok {
		if v == o {
			return true
		}
	}
	return false
}
