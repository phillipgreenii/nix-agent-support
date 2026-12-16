package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// hookCalls installs a post-checkout hook that appends a line to a marker file
// and returns the marker's line count reader.
func (e *env) hookCalls() func() int {
	e.t.Helper()
	marker := filepath.Join(e.t.TempDir(), "calls")
	hooks := filepath.Join(e.repo.Dir, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		e.t.Fatal(err)
	}
	script := "#!/bin/sh\necho x >> " + marker + "\n"
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(script), 0o755); err != nil {
		e.t.Fatal(err)
	}
	return func() int {
		b, _ := os.ReadFile(marker)
		return strings.Count(string(b), "\n")
	}
}

func TestLeaseSameBranchAfterReleaseKeepsIgnoredFiles(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Clean = true, true })
	e.commitFile(".gitignore", "*.log\n")
	calls := e.hookCalls()
	first := e.mustLease(LeaseRequest{Name: "w", Branch: "feature/w", Create: true})
	e.write(first.WorktreePath, "build.log", "ignored\n")
	e.releaseWith("w", false)
	before := calls()

	second := e.mustLease(LeaseRequest{Name: "w2", CommitIsh: "feature/w"})
	if second.ID != first.ID || second.WorktreePath != first.WorktreePath {
		t.Fatalf("not the released worktree: %+v", second)
	}
	if second.Branch == nil || *second.Branch != "feature/w" {
		t.Errorf("branch = %v", second.Branch)
	}
	if ref := e.headRef(second.WorktreePath); ref != "refs/heads/feature/w" {
		t.Errorf("HEAD = %q, want the branch re-attached", ref)
	}
	if _, err := os.Stat(filepath.Join(second.WorktreePath, "build.log")); err != nil {
		t.Errorf("the ignored file is gone: %v", err)
	}
	if after := calls(); after != before {
		t.Errorf("a hook ran: %d calls before, %d after", before, after)
	}
	if w, _ := e.worktreeOf(second.ID); w.LastBranch != "" || w.ReleasedHead != "" {
		t.Errorf("the lease kept the release record: %+v", w)
	}
}

func TestLeaseSameBranchAfterReleaseTakesSameWorktreeReuseOff(t *testing.T) {
	e := newEnv(t)
	first := e.mustLease(LeaseRequest{Name: "w", Branch: "feature/w", Create: true})
	e.releaseWith("w", false)

	second := e.mustLease(LeaseRequest{Name: "w2", CommitIsh: "feature/w"})
	if second.ID != first.ID || second.WorktreePath != first.WorktreePath {
		t.Fatalf("not the released worktree: %+v", second)
	}
	if ref := e.headRef(second.WorktreePath); ref != "refs/heads/feature/w" {
		t.Errorf("HEAD = %q", ref)
	}
}

func TestLeaseSameBranchAfterBranchMovedTakesNormalPath(t *testing.T) {
	e := newEnv(t)
	first := e.mustLease(LeaseRequest{Name: "w", Branch: "feature/w", Create: true})
	e.releaseWith("w", false)
	e.commitFile("moved.txt", "moved\n")
	e.git(e.repo.Dir, "update-ref", "refs/heads/feature/w", e.git(e.repo.Dir, "rev-parse", "HEAD"))

	second := e.mustLease(LeaseRequest{Name: "w2", CommitIsh: "feature/w"})
	if second.ID == first.ID {
		t.Fatalf("took the released worktree although the branch moved: %+v", second)
	}
	if ref := e.headRef(first.WorktreePath); ref != "" {
		t.Errorf("the released worktree was touched: HEAD = %q", ref)
	}
	if w, _ := e.worktreeOf(first.ID); w.Status != state.Released {
		t.Errorf("released worktree is %s", w.Status)
	}
}

func TestLeaseResetAfterReleaseIsRefused(t *testing.T) {
	e := newEnv(t)
	first := e.mustLease(LeaseRequest{Name: "w", Branch: "feature/w", Create: true})
	e.releaseWith("w", false)
	main := e.git(e.repo.Dir, "rev-parse", "HEAD")
	tip := e.git(e.repo.Dir, "rev-parse", "feature/w")

	_, err := e.lease(LeaseRequest{Name: "r", Branch: "feature/w", Reset: true, CommitIsh: main})
	ee := wantErr(t, err, "branch-in-use", 22)
	if p, _ := ee.Details["path"].(string); realPath(p) != realPath(first.WorktreePath) {
		t.Errorf("details = %v, want the released worktree %s", ee.Details, first.WorktreePath)
	}

	rec := e.mustLease(LeaseRequest{Name: "r2", Branch: "feature/w", Reset: true})
	if rec.ID != first.ID {
		t.Errorf("took %s, want the released worktree %s", rec.ID, first.ID)
	}
	if got := e.git(e.repo.Dir, "rev-parse", "feature/w"); got != tip {
		t.Errorf("the tip moved to %s", got)
	}
}

func TestReleasedHeadIsNotPreservedAfterBranchRebased(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		e := newEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
		rec := e.mustLease(LeaseRequest{Name: "r", Branch: "feature/r", Create: true})
		e.commitIn(rec.WorktreePath, "r.txt")
		e.releaseWith("r", false)
		// The branch is rebased elsewhere: the released HEAD is unreachable.
		e.git(e.repo.Dir, "branch", "-f", "feature/r", "main")
		if dirty {
			e.write(rec.WorktreePath, "wip.txt", "work\n")
		}
		e.mustReap(ReapOptions{})
		preserved := e.git(e.repo.Dir, "branch", "--list", "pg-gwm/dirty-reaped-*") != ""
		if preserved != dirty {
			t.Errorf("dirty=%v: preserved branch present = %v", dirty, preserved)
		}
		if !dirty && e.count(state.Available) != 1 {
			t.Errorf("worktree not available: %s", e.rawState())
		}
	}
}

func TestReleasePatchEquivalentRemovalIsNotPreserved(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Reuse = true })
	rec := e.mustLease(LeaseRequest{Name: "peq", Branch: "feature/peq", Create: true})
	e.write(rec.WorktreePath, "peq.txt", "work\n")
	e.git(rec.WorktreePath, "add", "peq.txt")
	e.git(rec.WorktreePath, "commit", "-m", "work")
	e.commitFile("peq.txt", "work\n")

	got := e.releaseWith("peq", true)
	if got.BranchRemoved == nil || !*got.BranchRemoved || got.BranchFreed == nil || !*got.BranchFreed {
		t.Fatalf("removed %v freed %v", got.BranchRemoved, got.BranchFreed)
	}
	e.mustReap(ReapOptions{})
	if e.git(e.repo.Dir, "branch", "--list", "pg-gwm/dirty-reaped-*") != "" {
		t.Error("the removed branch's commit was preserved")
	}
}

func TestReattachAtUndoesWhenBranchCheckedOutElsewhere(t *testing.T) {
	e := newEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "w", Branch: "feature/w", Create: true})
	e.releaseWith("w", false)
	w, _ := e.worktreeOf(rec.ID)
	if w.ReleasedHead == "" {
		t.Fatal("no released head recorded")
	}
	e.git(e.repo.Dir, "switch", "feature/w")

	if e.m.reattachAt(t.Context(), rec.WorktreePath, "feature/w", w.ReleasedHead) {
		t.Fatal("re-attached a branch another worktree holds")
	}
	if ref := e.headRef(rec.WorktreePath); ref != "" {
		t.Errorf("HEAD = %q, want detached", ref)
	}
	if got := e.git(rec.WorktreePath, "rev-parse", "HEAD"); got != w.ReleasedHead {
		t.Errorf("HEAD = %s, want %s", got, w.ReleasedHead)
	}
}
