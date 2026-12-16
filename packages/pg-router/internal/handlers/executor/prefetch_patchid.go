package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/gitenv"
	"github.com/phillipgreenii/pg-router/internal/handlers/prompt"
	"github.com/phillipgreenii/x/cmdrun"
)

// Rebase-only detection for review dispatches.
//
// A force-push that only rebases a PR onto a newer base is a new head, so the
// decider creates a full review item for it. The decider is a pure function of
// the PR view and has no git, so the handler pre-fetch (which already runs git
// in a worktree of the canonical clone) compares the whole-diff patch-id of the
// new head against that of the head the PR's most recent closed review item
// reviewed. When they are equal the manifest carries rebase_only_of_item and the
// review prompt closes the bead without reviewing. Whole-diff, not per commit,
// because the monorepo squash-merges, so commit shape does not matter.
//
// Never skip on doubt: every failure here leaves RebaseOnlyOfItem empty, and a
// stale local base only changes a patch-id, which costs a full review.

// PatchIDFunc computes `git patch-id --stable` of the diff on stdin, run in
// dir. It returns the patch-id, or an error when git fails or the diff yields
// none (an empty diff has no patch-id).
type PatchIDFunc func(ctx context.Context, dir string, diff []byte) (string, error)

// osPatchID is the production PatchIDFunc (gitenv-hermetic, through x/cmdrun).
func osPatchID(ctx context.Context, dir string, diff []byte) (string, error) {
	call := gitenv.Call(dir, "patch-id", "--stable")
	call.Stdin = diff
	call.TermGrace = prefetchGitWaitDelay
	call.Timeout = prefetchGitBackstop
	res := cmdrun.Exec(ctx, call)
	if err := gitenv.ResultErr(res); err != nil {
		return "", fmt.Errorf("git patch-id --stable: %w", err)
	}
	f := strings.Fields(string(res.Stdout))
	if len(f) == 0 {
		return "", errors.New("git patch-id --stable: empty diff, no patch-id")
	}
	return f[0], nil
}

func (d Deps) patchID() PatchIDFunc {
	if d.PatchID != nil {
		return d.PatchID
	}
	return osPatchID
}

// fetchDiffBase refreshes the PR's base branch so the merge base (and the diff
// files) are not computed against a stale clone. Only a base of the form
// "<remote>/<branch>" can be fetched; anything else is left alone. Best effort:
// a failure is logged, and a stale base only costs a full review.
func (r *ccpoolRun) fetchDiffBase(ctx context.Context, git GitRun, wt string, d DispatchContext, remote, base string) {
	branch, ok := strings.CutPrefix(base, remote+"/")
	if !ok || branch == "" || r.guardSkipsFetch(ctx, wt, d) {
		return
	}
	if err := git(ctx, wt, io.Discard, "fetch", "--no-tags", remote, branch); err != nil {
		slog.Warn("dispatch: worktree pre-fetch: base fetch failed; the base may be stale",
			"role", d.Role.Name, "bead", d.Item.ID, "base", base, "err", err)
	}
}

// wholeDiffPatchID is the whole-diff patch-id of rev against its merge base with
// base.
func (r *ccpoolRun) wholeDiffPatchID(ctx context.Context, git GitRun, wt, base, rev string) (string, error) {
	var mb bytes.Buffer
	if err := git(ctx, wt, &mb, "merge-base", base, rev); err != nil {
		return "", err
	}
	mergeBase := strings.TrimSpace(mb.String())
	if !hexRev.MatchString(mergeBase) {
		return "", fmt.Errorf("merge-base %s %s printed %q", base, rev, mergeBase)
	}
	var diff bytes.Buffer
	if err := git(ctx, wt, &diff, "diff", "--no-ext-diff", "--no-color", mergeBase+".."+rev); err != nil {
		return "", err
	}
	return r.deps.patchID()(ctx, wt, diff.Bytes())
}

// recordPatchID writes the new head's whole-diff patch-id into info and, when an
// earlier closed review item of the same PR reviewed a change with the same
// patch-id, the id of that item. Best effort: it never fails the pre-fetch.
func (r *ccpoolRun) recordPatchID(ctx context.Context, git GitRun, wt string, d DispatchContext, info *prompt.PrefetchInfo, remote, refspec, base, rev string) {
	id, err := r.wholeDiffPatchID(ctx, git, wt, base, rev)
	if err != nil {
		slog.Warn("dispatch: worktree pre-fetch: patch-id failed; no rebase-only check",
			"role", d.Role.Name, "bead", d.Item.ID, "err", err)
		return
	}
	info.DiffPatchID = id

	prev, ok := r.previousReviewedItem(ctx, d)
	if !ok {
		return
	}
	old, _ := prev.Metadata["diff_patch_id"].(string)
	if old == "" {
		old = r.oldHeadPatchID(ctx, git, wt, d, remote, base, prev)
	}
	if old != "" && old == id {
		info.RebaseOnlyOfItem = prev.ID
	}
}

// oldHeadPatchID recomputes the patch-id of an item closed before diff_patch_id
// was recorded, from its head when that is local or fetchable by id. "" when it
// cannot be had.
func (r *ccpoolRun) oldHeadPatchID(ctx context.Context, git GitRun, wt string, d DispatchContext, remote, base string, prev beads.Issue) string {
	head, _ := prev.Metadata["head_sha"].(string)
	if !hexRev.MatchString(head) {
		return ""
	}
	have := func() bool {
		return git(ctx, wt, io.Discard, "rev-parse", "--verify", "--quiet", head+"^{commit}") == nil
	}
	if !have() {
		if r.guardSkipsFetch(ctx, wt, d) {
			return ""
		}
		if err := git(ctx, wt, io.Discard, "fetch", "--no-tags", remote, head); err != nil || !have() {
			return ""
		}
	}
	id, err := r.wholeDiffPatchID(ctx, git, wt, base, head)
	if err != nil {
		return ""
	}
	return id
}

// previousReviewedItem is the most recent closed review item of d's PR (other
// than d itself) that reviewed a head: closed, carrying a head_sha, and not
// closed as superseded (a superseded item reviewed nothing). ok is false when
// there is none or the lookup fails.
func (r *ccpoolRun) previousReviewedItem(ctx context.Context, d DispatchContext) (beads.Issue, bool) {
	if r.deps.BD == nil {
		return beads.Issue{}, false
	}
	pr, ok := prIDFor(d.Item)
	if !ok {
		return beads.Issue{}, false
	}
	repo, num, _ := strings.Cut(pr, "#")
	items, err := beads.List(ctx, r.deps.BD, "--all", "--status", "closed",
		"--metadata-field", "repo="+repo, "--metadata-field", "pr_number="+num,
		"--title-contains", "review-pr:")
	if err != nil {
		slog.Warn("dispatch: worktree pre-fetch: cannot list earlier review items; no rebase-only check",
			"role", d.Role.Name, "bead", d.Item.ID, "err", err)
		return beads.Issue{}, false
	}
	return latestReviewedItem(items, d.Item.ID)
}

// latestReviewedItem picks, from items, the closed review item with the latest
// closed_at that reviewed a head. An item with no parseable closed_at never
// wins over one that has it.
func latestReviewedItem(items []beads.Issue, selfID string) (beads.Issue, bool) {
	var best beads.Issue
	var bestAt time.Time
	found := false
	for _, it := range items {
		if it.ID == selfID || it.Status != "closed" || strings.HasPrefix(strings.ToLower(it.CloseReason), "superseded") {
			continue
		}
		if h, _ := it.Metadata["head_sha"].(string); h == "" {
			continue
		}
		at, _ := time.Parse(time.RFC3339, it.ClosedAt)
		if !found || at.After(bestAt) {
			best, bestAt, found = it, at, true
		}
	}
	return best, found
}
