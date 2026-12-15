package manager

import (
	"context"
	"strings"

	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// ReleaseOptions are the choices a release takes.
type ReleaseOptions struct {
	// RemoveLandedBranch deletes the released branch when it is landed: an
	// ancestor of the primary branch, or patch-equivalent to it.
	RemoveLandedBranch bool
}

// Reasons a release kept its branch.
const (
	keptFlagNotGiven = "flag-not-given"
	keptNotLanded    = "not-landed"
	keptElsewhere    = "checked-out-elsewhere"
	keptTipMoved     = "tip-moved"
	keptNoBranch     = "no-branch"
)

// removeLandedBranch deletes w's branch after its release when o asks for it
// and the branch is landed, under the lock lk the caller holds. It reports
// whether the branch was deleted and, when not, why. Keeping the branch is
// never an error.
func (m *Manager) removeLandedBranch(ctx context.Context, lk *state.Locked, w *state.Worktree, o ReleaseOptions) (bool, string) {
	b := w.Branch
	switch {
	case b == "":
		return false, keptNoBranch
	case !o.RemoveLandedBranch:
		return false, keptFlagNotGiven
	}
	tip, err := m.git(ctx, m.Repo.Main, "rev-parse", "--verify", "-q", "refs/heads/"+b)
	if err != nil {
		return false, keptNotLanded
	}
	tip = strings.TrimSpace(tip)
	if !m.landed(ctx, b) {
		return false, keptNotLanded
	}
	gws, err := m.gitWorktrees(ctx)
	if err != nil {
		return false, keptElsewhere
	}
	for _, g := range gws {
		if g.Branch == b && realPath(g.Path) != realPath(w.Path) {
			return false, keptElsewhere
		}
	}
	if !m.dropBranchAt(ctx, w.Path, b, tip) {
		return false, keptTipMoved
	}
	w.Branch = ""
	// The branch is gone whether or not the record is saved; a failed save
	// leaves the stale name, which the next lease of the worktree replaces.
	_ = lk.Commit()
	return true, ""
}

// landed reports whether branch b is an ancestor of the primary branch or
// patch-equivalent to it. On doubt it reads false.
func (m *Manager) landed(ctx context.Context, b string) bool {
	primary := m.primaryBranch(ctx)
	if primary == "" || primary == b {
		return false
	}
	if _, err := m.git(ctx, m.Repo.Main, "merge-base", "--is-ancestor", "refs/heads/"+b, "refs/heads/"+primary); err == nil {
		return true
	}
	return m.patchContained(ctx, b, primary)
}

// dropBranchAt deletes branch b only while it still points at tip (a
// compare-and-swap, never a bare delete). The released worktree at dir still
// has b checked out, so its HEAD is detached at tip first (no files change)
// and attached again when the delete is refused. It reports whether b was
// deleted.
func (m *Manager) dropBranchAt(ctx context.Context, dir, b, tip string) bool {
	if _, err := m.git(ctx, dir, "update-ref", "--no-deref", "HEAD", tip); err != nil {
		return false
	}
	if _, err := m.git(ctx, m.Repo.Main, "update-ref", "-d", "refs/heads/"+b, tip); err != nil {
		_, _ = m.git(ctx, dir, "symbolic-ref", "HEAD", "refs/heads/"+b)
		return false
	}
	return true
}
