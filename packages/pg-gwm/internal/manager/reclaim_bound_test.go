package manager

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// slowUnlock blocks Unlock of one path until its context ends, which is
// before the removal has deleted anything.
type slowUnlock struct {
	provision.Provisioner
	slowPath string
}

func (s slowUnlock) Unlock(ctx context.Context, dir string) error {
	if dir == s.slowPath {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.Provisioner.Unlock(ctx, dir)
}

func releaseNamed(t *testing.T, e *env, name string) Record {
	t.Helper()
	rec := e.mustLease(LeaseRequest{Name: name, Owner: "o"})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	return rec
}

func anyWarning(res ReapResult, sub string) bool {
	for _, w := range res.Warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

// A reclaim removal that outlasts reap-item-timeout is left for a later reap
// (broken, the removal recorded as started) and the reap moves on to the next
// released worktree.
func TestReapReclaimBoundedByItemTimeout(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.ReapItemTimeout = config.Duration{D: 300 * time.Millisecond} })
	a := releaseNamed(t, e, "a")
	b := releaseNamed(t, e, "b")
	e.m.Prov = slowRemove{Provisioner: e.m.Prov, slowPath: a.WorktreePath}

	start := time.Now()
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(time.Minute)})
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("reap took %s; the slow reclaim was not bounded", took)
	}
	w, ok := e.worktreeOf(a.ID)
	if !ok || w.Status != state.Broken || !w.RemovalStarted {
		t.Errorf("slow worktree = %+v (recorded %v), want broken with the removal started", w, ok)
	}
	if _, ok := e.worktreeOf(b.ID); ok {
		t.Errorf("the worktree after the slow one was not reclaimed: %+v", res)
	}
	if !anyWarning(res, "reap-item-timeout") {
		t.Errorf("warnings = %v, want one naming reap-item-timeout", res.Warnings)
	}
	if res.Outcome == ReapDeadline {
		t.Errorf("outcome = %s; the item bound is not the run deadline", res.Outcome)
	}
}

// A reclaim that times out before the removal began returns the worktree to
// its prior status.
func TestReapReclaimTimeoutBeforeRemovalKeepsStatus(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.ReapItemTimeout = config.Duration{D: 300 * time.Millisecond} })
	a := releaseNamed(t, e, "a")
	e.m.Prov = slowUnlock{Provisioner: e.m.Prov, slowPath: a.WorktreePath}

	res := e.mustReap(ReapOptions{Deadline: e.now.Add(time.Minute)})
	w, ok := e.worktreeOf(a.ID)
	if !ok || w.Status != state.Released || w.RemovalStarted {
		t.Errorf("worktree = %+v (recorded %v), want released and not started", w, ok)
	}
	if !anyWarning(res, "reap-item-timeout") {
		t.Errorf("warnings = %v, want one naming reap-item-timeout", res.Warnings)
	}
}

// A reclaim removal that outlasts the run deadline returns at the deadline,
// leaves the record for the next reap and ends the repository's reap as
// deadline, so the repositories after it are not delayed.
func TestReapReclaimBoundedByDeadline(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.ReapItemTimeout = config.Duration{None: true} })
	a := releaseNamed(t, e, "a")
	b := releaseNamed(t, e, "b")
	e.m.Prov = slowRemove{Provisioner: e.m.Prov, slowPath: a.WorktreePath}

	// The fake clock stands still; the reap deadline needs one that runs.
	e.m.Now = time.Now
	start := time.Now()
	res := e.mustReap(ReapOptions{Deadline: time.Now().Add(500 * time.Millisecond)})
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("reap took %s; the slow reclaim outlasted the deadline", took)
	}
	if res.Outcome != ReapDeadline {
		t.Errorf("outcome = %s, want %s", res.Outcome, ReapDeadline)
	}
	w, ok := e.worktreeOf(a.ID)
	if !ok || w.Status != state.Broken || !w.RemovalStarted {
		t.Errorf("slow worktree = %+v (recorded %v), want broken with the removal started", w, ok)
	}
	if _, ok := e.worktreeOf(b.ID); !ok {
		t.Error("the worktree after the slow one was reclaimed past the deadline")
	}
	if !anyWarning(res, "reap deadline") {
		t.Errorf("warnings = %v, want one naming the reap deadline", res.Warnings)
	}
}
