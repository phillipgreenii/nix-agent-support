package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/x/gittest"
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
	// The kept branch is freed: the worktree is detached and remembers it.
	if w, _ := e.worktreeOf(got.ID); w.Branch != "" || w.LastBranch != "feature/unl" {
		t.Errorf("state branch = %q, last branch %q", w.Branch, w.LastBranch)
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

// commitIn commits a file named rel in the worktree at dir.
func (e *env) commitIn(dir, rel string) {
	e.t.Helper()
	e.write(dir, rel, rel+"\n")
	e.git(dir, "add", rel)
	e.git(dir, "commit", "-m", "add "+rel)
}

// headRef is what HEAD names in dir, or "" when it is detached.
func (e *env) headRef(dir string) string {
	e.t.Helper()
	c := e.repo.Client
	if dir != e.repo.Dir {
		c = gittest.ClientAt(e.t, e.repo, dir)
	}
	out, err := c.Run(e.t.Context(), "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestReleaseFreesBranch(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "f", Branch: "feature/f", Create: true})
	e.commitIn(rec.WorktreePath, "f.txt")

	got := e.releaseWith("f", false)
	if got.BranchFreed == nil || !*got.BranchFreed {
		t.Fatalf("branch_freed = %v", got.BranchFreed)
	}
	if got.Branch == nil || *got.Branch != "feature/f" {
		t.Errorf("branch = %v", got.Branch)
	}
	if !e.hasBranch("feature/f") {
		t.Fatal("the branch was deleted")
	}
	if ref := e.headRef(rec.WorktreePath); ref != "" {
		t.Errorf("HEAD is still attached to %s", ref)
	}
	if h, b := e.git(rec.WorktreePath, "rev-parse", "HEAD"), e.git(e.repo.Dir, "rev-parse", "feature/f"); h != b {
		t.Errorf("HEAD %s is not the branch tip %s", h, b)
	}
	// The branch is free for the main checkout.
	e.git(e.repo.Dir, "switch", "feature/f")
	e.git(e.repo.Dir, "switch", "-")
}

func TestDetachAtRefusesMovedHead(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "m", Branch: "feature/m", Create: true})
	tip := e.git(rec.WorktreePath, "rev-parse", "HEAD")
	e.commitIn(rec.WorktreePath, "m.txt")

	if e.m.detachAt(t.Context(), rec.WorktreePath, tip) {
		t.Fatal("detached a HEAD that is not at the commit")
	}
	if ref := e.headRef(rec.WorktreePath); ref != "refs/heads/feature/m" {
		t.Errorf("HEAD = %q", ref)
	}
}

func TestReleaseDetachFailureStillReleases(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Clean = true, true })
	rec := e.mustLease(LeaseRequest{Name: "lk", Branch: "feature/lk", Create: true})
	gitDir := e.git(rec.WorktreePath, "rev-parse", "--absolute-git-dir")
	lock := filepath.Join(gitDir, "HEAD.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	got := e.releaseWith("lk", false)
	if got.Status != "released" || got.BranchFreed == nil || *got.BranchFreed {
		t.Fatalf("status %s, branch_freed %v", got.Status, got.BranchFreed)
	}
	if ref := e.headRef(rec.WorktreePath); ref != "refs/heads/feature/lk" {
		t.Errorf("HEAD = %q, want the branch still checked out", ref)
	}
	if !strings.Contains(e.events(), "branch_free_error") {
		t.Errorf("the release event lacks branch_free_error: %s", e.events())
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	e.mustReap(ReapOptions{})
	e.git(e.repo.Dir, "switch", "feature/lk") // the reap freed the branch
}
