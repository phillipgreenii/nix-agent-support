package manager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// startedRemoval marks every worktree as broken with its removal started, as a
// reclaim removal cut off by reap-item-timeout leaves it.
func (e *env) startedRemoval() {
	e.t.Helper()
	e.seed(func(st *state.State) {
		for i := range st.Worktrees {
			w := &st.Worktrees[i]
			w.Status, w.Lease, w.RemovalStarted = state.Broken, nil, true
		}
	})
}

// slowStop models a worktree whose removal steps are slow under host load: its
// file-system monitor stop spends the retry share of the reap deadline on the
// fake clock and then times out.
type slowStop struct {
	provision.Provisioner
	e        *env
	slowPath string
	step     time.Duration
}

func (s *slowStop) StopFSMonitor(ctx context.Context, dir string) error {
	if dir == s.slowPath {
		s.e.now = s.e.now.Add(s.step)
		return fmt.Errorf("stopping the monitor: %w", gitrun.ErrTimedOut)
	}
	return s.Provisioner.StopFSMonitor(ctx, dir)
}

// One slow removal-started worktree must not starve the other: the retry step
// tries the least recently tried one first, so the second reap reaches the
// worktree the first reap's share never got to.
func TestReapRetryRotatesAmongRemovalStartedWorktrees(t *testing.T) {
	e := newFakeEnv(t)
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	b := e.mustLease(LeaseRequest{Name: "b", Owner: "o"})
	e.startedRemoval()
	e.m.Prov = &slowStop{Provisioner: e.m.Prov, e: e, slowPath: a.WorktreePath, step: 6 * time.Minute}

	e.mustReap(ReapOptions{Deadline: e.now.Add(10 * time.Minute)})
	if _, ok := e.worktreeOf(a.ID); !ok {
		t.Fatal("the slow worktree was removed")
	}
	if _, ok := e.worktreeOf(b.ID); !ok {
		t.Fatal("the first reap already reached the second worktree; the test does not show the starvation")
	}

	e.mustReap(ReapOptions{Deadline: e.now.Add(10 * time.Minute)})
	if _, ok := e.worktreeOf(b.ID); ok {
		t.Error("the second reap did not retry the worktree the first reap left, so the slow one starves it")
	}
	if _, ok := e.worktreeOf(a.ID); !ok {
		t.Error("the slow worktree was removed")
	}
}

// A removal-started worktree whose git removal would outlast reap-item-timeout
// still leaves the pool within one reap, because the tree is renamed aside and
// deleted afterwards, outside the bound.
func TestReapRemovalStartedWorktreeLeavesPoolWithinOneReap(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.ReapItemTimeout = config.Duration{D: 300 * time.Millisecond} })
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	e.startedRemoval()
	e.m.Prov = slowRemove{Provisioner: e.m.Prov, slowPath: a.WorktreePath}

	// Check the rename and the delete separately.
	r := &reaper{m: e.m, ctx: t.Context()}
	w, _ := e.worktreeOf(a.ID)
	if err := r.preserveAndRemove(w); err != nil {
		t.Fatalf("removal: %v", err)
	}
	if exists(a.WorktreePath) {
		t.Fatalf("%s still exists after the removal", a.WorktreePath)
	}
	entries, err := os.ReadDir(e.m.trashDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("trash = %v, %v; want the renamed tree", entries, err)
	}

	start := time.Now()
	res := e.mustReap(ReapOptions{})
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("reap took %s; the removal was not bounded", took)
	}
	if _, ok := e.worktreeOf(a.ID); ok {
		t.Errorf("the worktree is still recorded: %+v", res)
	}
	if left, _ := os.ReadDir(e.m.trashDir()); len(left) != 0 {
		t.Errorf("trash after the deferred delete = %v, want empty", left)
	}
}

// The record is dropped and the directory gone in the same reap that retries
// a started removal, and the deferred delete of a tree an earlier reap left in
// the trash runs too.
func TestReapStartedRemovalDropsRecordAndSweepsTrash(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.ReapItemTimeout = config.Duration{D: 300 * time.Millisecond} })
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	e.startedRemoval()
	e.m.Prov = slowRemove{Provisioner: e.m.Prov, slowPath: a.WorktreePath}
	leftover := filepath.Join(e.m.trashDir(), "w-old-1")
	if err := os.MkdirAll(filepath.Join(leftover, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	res := e.mustReap(ReapOptions{Deadline: e.now.Add(time.Minute)})
	if _, ok := e.worktreeOf(a.ID); ok || len(res.Removed) != 1 {
		t.Errorf("the worktree was not removed in one reap: %+v", res)
	}
	if exists(a.WorktreePath) || exists(leftover) {
		t.Errorf("directories remain: worktree %v, trash leftover %v", exists(a.WorktreePath), exists(leftover))
	}
}
