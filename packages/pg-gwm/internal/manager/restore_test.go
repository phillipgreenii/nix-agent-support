package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// reapDirty leases name on a new branch with wip.txt left unsaved, lets the
// lease expire and has a lease at max reclaim it, then releases that other
// lease. It returns the branch's tip at the reap.
func reapDirty(t *testing.T, e *env, name, branch string) string {
	t.Helper()
	rec := e.mustLease(LeaseRequest{Name: name, Branch: branch, Create: true, TTL: ptr(dur(t, "1h"))})
	tip := e.git(rec.WorktreePath, "rev-parse", "HEAD")
	e.write(rec.WorktreePath, "wip.txt", "work\n")
	e.write(rec.WorktreePath, "README", "changed\n")
	e.now = e.now.Add(2 * time.Hour)
	other := e.mustLease(LeaseRequest{Name: "other-" + name, Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(other.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	return tip
}

func preservedBranches(e *env) string {
	return e.git(e.repo.Dir, "branch", "--list", "pg-gwm/dirty-reaped-*")
}

func TestLeaseRestoresSavedWork(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Max = ptr(1) })
	e.commitFile("README", "orig\n")
	reapDirty(t, e, "potato", "feature/x")
	if preservedBranches(e) == "" || len(e.state().Preserved) != 1 {
		t.Fatalf("setup: branches %q, records %+v", preservedBranches(e), e.state().Preserved)
	}
	if p := e.state().Preserved[0]; p.OriginalBranch != "feature/x" || p.Parent == "" {
		t.Fatalf("record lacks the original branch and parent: %+v", p)
	}

	rec := e.mustLease(LeaseRequest{Name: "again", CommitIsh: "feature/x"})
	if rec.Restored == nil || len(rec.Restored.Removed) != 1 || len(rec.PreservedUnrestored) != 0 {
		t.Fatalf("record restored = %+v, unrestored = %+v", rec.Restored, rec.PreservedUnrestored)
	}
	if got := e.git(rec.WorktreePath, "status", "--porcelain"); got != "M  README\nA  wip.txt" {
		t.Errorf("status = %q, want the saved work staged", got)
	}
	if b, _ := os.ReadFile(filepath.Join(rec.WorktreePath, "wip.txt")); string(b) != "work\n" {
		t.Errorf("wip.txt = %q", b)
	}
	if got := e.git(rec.WorktreePath, "log", "-1", "--format=%s"); strings.Contains(got, "dirty WIP") {
		t.Errorf("HEAD is the preserved commit: %q", got)
	}
	if preservedBranches(e) != "" || len(e.state().Preserved) != 0 {
		t.Errorf("preserved leftovers: %q, %+v", preservedBranches(e), e.state().Preserved)
	}
	if !strings.Contains(e.events(), `"kind":"restore"`) {
		t.Errorf("no restore event:\n%s", e.events())
	}
}

func TestLeaseListsUnrestoredWhenBranchMoved(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Max = ptr(1) })
	e.commitFile("README", "orig\n")
	base := reapDirty(t, e, "potato", "feature/x")
	pb := strings.TrimSpace(strings.TrimPrefix(preservedBranches(e), "*"))
	// The branch moves two commits on after the reap.
	tree := e.git(e.repo.Dir, "rev-parse", "feature/x^{tree}")
	c1 := e.git(e.repo.Dir, "commit-tree", tree, "-p", base, "-m", "one")
	c2 := e.git(e.repo.Dir, "commit-tree", tree, "-p", c1, "-m", "two")
	e.git(e.repo.Dir, "branch", "-f", "feature/x", c2)

	rec := e.mustLease(LeaseRequest{Name: "again", CommitIsh: "feature/x"})
	if rec.Restored != nil {
		t.Fatalf("restored although the branch moved: %+v", rec.Restored)
	}
	if got := e.git(rec.WorktreePath, "status", "--porcelain"); got != "" {
		t.Errorf("worktree not clean: %q", got)
	}
	if len(rec.PreservedUnrestored) != 1 {
		t.Fatalf("unrestored = %+v", rec.PreservedUnrestored)
	}
	u := rec.PreservedUnrestored[0]
	if u.Branch != pb || u.Name != "potato" || u.Commits != 1 || u.Ahead == nil || *u.Ahead != 2 || u.Behind == nil || *u.Behind != 0 {
		t.Errorf("context = %+v (base %s)", u, base)
	}
	if strings.Join(u.Files, ",") != "README,wip.txt" {
		t.Errorf("files = %v", u.Files)
	}
	if preservedBranches(e) == "" || len(e.state().Preserved) != 1 {
		t.Error("the preserved branch was removed")
	}
}

func TestLeaseRestoreRemovesIdenticalDuplicates(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Max = ptr(1) })
	e.commitFile("README", "orig\n")
	reapDirty(t, e, "potato", "feature/x")
	// The same work reaped again, after a resume that made no progress: put
	// the saved work back by hand and let it expire a second time.
	rec := e.mustLease(LeaseRequest{Name: "resume", CommitIsh: "feature/x", TTL: ptr(dur(t, "1h"))})
	if rec.Restored == nil {
		t.Fatal("first resume did not restore")
	}
	e.now = e.now.Add(2 * time.Hour)
	other := e.mustLease(LeaseRequest{Name: "other2", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(other.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	if n := len(e.state().Preserved); n != 1 {
		t.Fatalf("setup: %d records", n)
	}
	// Plant a second identical branch the way the old behaviour left one.
	first := e.state().Preserved[0]
	e.git(e.repo.Dir, "branch", "pg-gwm/dirty-reaped-20200101T000000Z-feature-x-dup", first.Branch)
	e.seed(func(st *state.State) {
		dup := first
		dup.Branch = "pg-gwm/dirty-reaped-20200101T000000Z-feature-x-dup"
		dup.At = dup.At.Add(-time.Hour)
		st.Preserved = append(st.Preserved, dup)
	})

	got := e.mustLease(LeaseRequest{Name: "again", CommitIsh: "feature/x"})
	if got.Restored == nil || len(got.Restored.Removed) != 2 {
		t.Fatalf("restored = %+v", got.Restored)
	}
	if preservedBranches(e) != "" || len(e.state().Preserved) != 0 {
		t.Errorf("left: %q, %+v", preservedBranches(e), e.state().Preserved)
	}
}

func TestPreservedPruneRemovesPatchEquivalent(t *testing.T) {
	e := newEnv(t, func(c *config.RepoConfig) { c.Max = ptr(1) })
	e.commitFile("README", "orig\n")
	rec := e.mustLease(LeaseRequest{Name: "potato", Branch: "feature/x", Create: true, TTL: ptr(dur(t, "1h"))})
	e.write(rec.WorktreePath, "wip.txt", "work\n")
	e.now = e.now.Add(2 * time.Hour)
	other := e.mustLease(LeaseRequest{Name: "other", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(other.LeaseID)}); err != nil {
		t.Fatal(err)
	}

	// Not on the primary branch yet: prune keeps it.
	if got, err := e.m.PreservedPrune(t.Context(), nil, true); err != nil || len(got) != 0 {
		t.Fatalf("dry run before landing = %v, %v", got, err)
	}
	// The same change lands on the primary branch as a different commit.
	e.commitFile("wip.txt", "work\n")
	got, err := e.m.PreservedPrune(t.Context(), nil, false)
	if err != nil || len(got) != 1 {
		t.Fatalf("prune = %v, %v", got, err)
	}
	if preservedBranches(e) != "" || len(e.state().Preserved) != 0 {
		t.Errorf("left: %q, %+v", preservedBranches(e), e.state().Preserved)
	}
}
