package manager

import (
	"context"
	"errors"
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
	w.Branch, w.ReleasedHead = "", tip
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
	if !m.detachAt(ctx, dir, tip) {
		return false
	}
	if _, err := m.git(ctx, m.Repo.Main, "update-ref", "-d", "refs/heads/"+b, tip); err != nil {
		_, _ = m.git(ctx, dir, "symbolic-ref", "HEAD", "refs/heads/"+b)
		return false
	}
	return true
}

// detachAt detaches the HEAD of the worktree at dir at commit: a
// compare-and-swap that fails while HEAD resolves to anything else or its
// lock is held, and changes nothing on failure. No file changes and no hook
// runs.
func (m *Manager) detachAt(ctx context.Context, dir, commit string) bool {
	if commit == "" {
		return false
	}
	_, err := m.git(ctx, dir, "update-ref", "--no-deref", "HEAD", commit, commit)
	return err == nil
}

// reattachAt attaches the HEAD of the worktree at dir to refs/heads/branch,
// but only while HEAD is detached at commit and the branch tip is commit. The
// symbolic ref write skips git's guard against a branch checked out elsewhere,
// so the worktrees are listed again afterwards; when another one holds the
// branch HEAD is put back detached and the call reports false.
func (m *Manager) reattachAt(ctx context.Context, dir, branch, commit string) bool {
	if commit == "" || m.headOf(ctx, dir) != commit {
		return false
	}
	if cur, ok := m.liveBranch(ctx, dir); !ok || cur != "" {
		return false
	}
	tip, err := m.git(ctx, m.Repo.Main, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil || strings.TrimSpace(tip) != commit {
		return false
	}
	if _, err := m.git(ctx, dir, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
		return false
	}
	gws, err := m.gitWorktrees(ctx)
	if err == nil {
		for _, g := range gws {
			if g.Branch == branch && realPath(g.Path) != realPath(dir) {
				err = errBranchTaken
				break
			}
		}
	}
	if err != nil {
		m.detachAt(ctx, dir, commit)
		return false
	}
	return true
}

var errBranchTaken = errors.New("branch checked out in another worktree")
