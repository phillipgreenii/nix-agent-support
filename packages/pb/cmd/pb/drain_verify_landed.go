package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainVerifyLandedCmd() *cobra.Command { return newDrainVerifyLandedCmdWith(drain.Deps{}) }

func newDrainVerifyLandedCmdWith(deps drain.Deps) *cobra.Command {
	var (
		repo, sha, slug, branch string
		pr                      int
		asJSON                  bool
	)
	cmd := &cobra.Command{
		Use:   "verify-landed",
		Short: "Read-only check that a landing happened: a SHA on the primary branch, or an open draft PR",
		Long: `SHA mode:  pb drain verify-landed --repo <abs> --sha <sha>
PR mode:   pb drain verify-landed --pr <n> --slug <owner/repo> [--repo <abs>] [--branch <work-branch>]

SHA mode resolves the primary branch (git config
pgii-integrate-branch.primaryBranch, then origin/HEAD, then main) and proves the
commit is an ANCESTOR of it. This is ancestry only, not a content proof: a stale
SHA that is already on the primary branch verifies.

PR mode runs "gh pr view" and verifies only an OPEN, draft PR; with --repo and
--branch it also reports the local branch head (branch_head=).

First line: verified=landed sha=<full> primary=<b> | verified=pr number=<n>
state=OPEN draft=true head=<sha> | verified=no reason=<not-ancestor|unknown-sha|
pr-not-open|pr-not-draft> [next=convert-to-draft].

Exit: 0 verified; 27 not verified; 28 PR open but not a draft; 3 git or gh
unavailable; 2 usage.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			prMode := pr != 0 || slug != ""
			switch {
			case prMode && sha != "":
				return usageErrorf("--sha is SHA mode; --pr/--slug is PR mode: not both")
			case prMode && (pr <= 0 || slug == ""):
				return usageErrorf("PR mode needs --pr <n> and --slug <owner/repo>")
			case !prMode && (sha == "" || repo == ""):
				return usageErrorf("SHA mode needs --repo <abs> and --sha <sha>")
			}
			if sha != "" && !drain.ValidSHA(sha) {
				return usageErrorf("--sha %q: want 7 to 64 lowercase hex digits", sha)
			}
			if slug != "" && !drain.ValidSlug(slug) {
				return usageErrorf("--slug %q: want <owner>/<repo>", slug)
			}
			if repo != "" && !filepath.IsAbs(repo) {
				return usageErrorf("--repo %q must be an absolute path", repo)
			}
			if branch != "" && !drain.ValidBranchShape(branch) {
				return usageErrorf("--branch %q: not a plain branch name", branch)
			}
			res, err := drain.VerifyLanded(context.Background(), deps, drain.VerifyLandedParams{
				Repo: repo, SHA: sha, PR: pr, Slug: slug, Branch: branch,
			})
			out := cmd.OutOrStdout()
			if res.Verified != "" && (err == nil || errors.Is(err, drain.ErrNotVerified) || errors.Is(err, drain.ErrPRNotDraft)) {
				if asJSON {
					_ = writeJSON(out, res)
				} else {
					switch res.Verified {
					case drain.VerifiedLanded:
						fmt.Fprint(out, kvLine([2]string{"verified", "landed"}, [2]string{"sha", res.SHA}, [2]string{"primary", res.Primary}))
					case drain.VerifiedPR:
						fmt.Fprint(out, kvLine([2]string{"verified", "pr"}, [2]string{"number", strconv.Itoa(res.Number)},
							[2]string{"state", res.State}, [2]string{"draft", strconv.FormatBool(res.Draft)},
							[2]string{"head", res.Head}, [2]string{"?branch_head", res.BranchHead}))
					default:
						fmt.Fprint(out, kvLine([2]string{"verified", "no"}, [2]string{"reason", res.Reason}, [2]string{"?next", res.Next}))
					}
				}
			}
			switch {
			case errors.Is(err, drain.ErrNotVerified):
				return newExitError(exitNotVerified, err)
			case errors.Is(err, drain.ErrPRNotDraft):
				return newExitError(exitPRNotDraft, err)
			case errors.Is(err, drain.ErrToolUnavailable):
				return newExitError(exitBD, err)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&repo, "repo", "", "absolute path of the repository (canonical clone)")
	cmd.Flags().StringVar(&sha, "sha", "", "commit to verify (SHA mode)")
	cmd.Flags().IntVar(&pr, "pr", 0, "pull request number (PR mode)")
	cmd.Flags().StringVar(&slug, "slug", "", "owner/repo of the pull request (PR mode)")
	cmd.Flags().StringVar(&branch, "branch", "", "work branch whose local head is also reported (PR mode)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	return cmd
}

var _ = os.Getenv
