package manager

import (
	"path/filepath"
	"testing"
)

// releaseWith releases the lease named name, asking to remove a landed branch
// when remove is set.
func (e *env) releaseWith(name string, remove bool) Record {
	e.t.Helper()
	rec, err := e.m.ReleaseWith(e.t.Context(), LeaseKey{Name: name}, ReleaseOptions{RemoveLandedBranch: remove})
	if err != nil {
		e.t.Fatalf("release %s: %v", name, err)
	}
	return rec
}

// hasBranch reports whether the repository has the local branch b.
func (e *env) hasBranch(b string) bool {
	e.t.Helper()
	return e.git(e.repo.Dir, "branch", "--list", b) != ""
}

// wantKept requires the release to have kept the branch for reason.
func wantKept(t *testing.T, e *env, rec Record, b, reason string) {
	t.Helper()
	if rec.BranchRemoved == nil || *rec.BranchRemoved || rec.BranchKeptReason != reason {
		t.Errorf("branch_removed = %v, reason %q; want false, %q", rec.BranchRemoved, rec.BranchKeptReason, reason)
	}
	if !e.hasBranch(b) {
		t.Errorf("branch %s was deleted", b)
	}
	if rec.Status != "released" {
		t.Errorf("status = %s", rec.Status)
	}
}

func TestReleaseRemovesAncestorBranch(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "anc", Branch: "feature/anc", Create: true})
	e.write(rec.WorktreePath, "anc.txt", "work\n")
	e.git(rec.WorktreePath, "add", "anc.txt")
	e.git(rec.WorktreePath, "commit", "-m", "work")
	e.git(e.repo.Dir, "merge", "--ff-only", "feature/anc")

	got := e.releaseWith("anc", true)
	if got.BranchRemoved == nil || !*got.BranchRemoved || got.BranchKeptReason != "" {
		t.Fatalf("branch_removed = %v, reason %q", got.BranchRemoved, got.BranchKeptReason)
	}
	if got.Branch == nil || *got.Branch != "feature/anc" || got.Status != "released" {
		t.Errorf("record = %+v", got)
	}
	if e.hasBranch("feature/anc") {
		t.Error("the landed branch is still there")
	}
	st := e.state()
	if w, ok := e.worktreeOf(got.ID); !ok || w.Branch != "" {
		t.Errorf("state keeps the removed branch: %+v", st.Worktrees)
	}
	// The worktree stays leasable.
	e.mustLease(LeaseRequest{Name: "next", Branch: "feature/next", Create: true})
}

func TestReleaseRemovesPatchEquivalentBranch(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "peq", Branch: "feature/peq", Create: true})
	e.write(rec.WorktreePath, "peq.txt", "work\n")
	e.git(rec.WorktreePath, "add", "peq.txt")
	e.git(rec.WorktreePath, "commit", "-m", "work")
	// The same change lands on the primary branch as a different commit.
	e.commitFile("peq.txt", "work\n")

	got := e.releaseWith("peq", true)
	if got.BranchRemoved == nil || !*got.BranchRemoved {
		t.Fatalf("branch_removed = %v, reason %q", got.BranchRemoved, got.BranchKeptReason)
	}
	if e.hasBranch("feature/peq") {
		t.Error("the landed branch is still there")
	}
}

func TestReleaseKeepsUnlandedBranch(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "unl", Branch: "feature/unl", Create: true})
	e.write(rec.WorktreePath, "unl.txt", "work\n")
	e.git(rec.WorktreePath, "add", "unl.txt")
	e.git(rec.WorktreePath, "commit", "-m", "work")

	got := e.releaseWith("unl", true)
	wantKept(t, e, got, "feature/unl", "not-landed")
	if w, _ := e.worktreeOf(got.ID); w.Branch != "feature/unl" {
		t.Errorf("state branch = %q", w.Branch)
	}
}

func TestReleaseWithoutFlagKeepsBranch(t *testing.T) {
	e := newEnv(t)
	e.mustLease(LeaseRequest{Name: "nof", Branch: "feature/nof", Create: true})
	// Landed (it has no commits of its own), yet kept: the flag was not given.
	got := e.releaseWith("nof", false)
	wantKept(t, e, got, "feature/nof", "flag-not-given")

	e.mustLease(LeaseRequest{Name: "plain", Branch: "feature/plain", Create: true})
	rec, err := e.m.Release(t.Context(), LeaseKey{Name: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	wantKept(t, e, rec, "feature/plain", "flag-not-given")
}

func TestReleaseDetachedHasNoBranchToRemove(t *testing.T) {
	e := newEnv(t)
	e.mustLease(LeaseRequest{Name: "det", Detach: true})
	got := e.releaseWith("det", true)
	if got.BranchRemoved == nil || *got.BranchRemoved || got.BranchKeptReason != "no-branch" {
		t.Errorf("branch_removed = %v, reason %q", got.BranchRemoved, got.BranchKeptReason)
	}
}

func TestReleaseKeepsBranchTheWorktreeGaveUp(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "else", Branch: "feature/else", Create: true})
	// The lease's worktree gave the branch up and another worktree took it:
	// the worktree has no branch checked out now, so release has none to remove.
	e.git(rec.WorktreePath, "checkout", "--detach")
	other := filepath.Join(t.TempDir(), "other")
	e.git(e.repo.Dir, "worktree", "add", other, "feature/else")

	got := e.releaseWith("else", true)
	wantKept(t, e, got, "feature/else", "no-branch")
}

func TestDropBranchAtKeepsMovedBranch(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "mov", Branch: "feature/mov", Create: true})
	stale := e.git(rec.WorktreePath, "rev-parse", "HEAD")
	e.write(rec.WorktreePath, "mov.txt", "more\n")
	e.git(rec.WorktreePath, "add", "mov.txt")
	e.git(rec.WorktreePath, "commit", "-m", "more")
	tip := e.git(rec.WorktreePath, "rev-parse", "HEAD")

	// The branch moved after the tip was read: nothing is deleted and the
	// worktree is back on the branch.
	if e.m.dropBranchAt(t.Context(), rec.WorktreePath, "feature/mov", stale) {
		t.Fatal("deleted a branch that moved")
	}
	if got := e.git(rec.WorktreePath, "branch", "--show-current"); got != "feature/mov" {
		t.Errorf("worktree is on %q", got)
	}
	if got := e.git(e.repo.Dir, "rev-parse", "refs/heads/feature/mov"); got != tip {
		t.Errorf("branch at %s, want %s", got, tip)
	}
	if !e.m.dropBranchAt(t.Context(), rec.WorktreePath, "feature/mov", tip) {
		t.Fatal("did not delete the branch at its tip")
	}
	if e.hasBranch("feature/mov") {
		t.Error("branch is still there")
	}
}

func TestReleaseActsOnBranchSwitchedInsideLease(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "sw", Branch: "feature/a", Create: true})
	e.git(rec.WorktreePath, "switch", "-c", "feature/b")
	e.write(rec.WorktreePath, "b.txt", "work\n")
	e.git(rec.WorktreePath, "add", "b.txt")
	e.git(rec.WorktreePath, "commit", "-m", "work")
	e.git(e.repo.Dir, "merge", "--ff-only", "feature/b")

	got := e.releaseWith("sw", true)
	if got.Branch == nil || *got.Branch != "feature/b" {
		t.Fatalf("branch = %v, want feature/b", got.Branch)
	}
	if got.BranchRemoved == nil || !*got.BranchRemoved {
		t.Fatalf("branch_removed = %v, reason %q", got.BranchRemoved, got.BranchKeptReason)
	}
	if e.hasBranch("feature/b") {
		t.Error("the switched-to landed branch is still there")
	}
	if !e.hasBranch("feature/a") {
		t.Error("the branch the lease was given was deleted")
	}
}
