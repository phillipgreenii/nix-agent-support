package manager

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// A reclaim whose unsaved-work check times out before any removal began
// leaves the worktree as it was, not broken, and every later reap (whose
// orphan step must not turn it broken) reclaims it again once git answers.
func TestReapReclaimTimeoutBeforeRemovalKeepsWorktree(t *testing.T) {
	for _, expired := range []bool{false, true} {
		name := "released"
		if expired {
			name = "lease expired"
		}
		t.Run(name, func(t *testing.T) {
			e := newFakeEnv(t)
			rec := e.mustLease(LeaseRequest{Name: "a", Owner: "o", Detach: true})
			if expired {
				e.seed(func(st *state.State) {
					past := e.now.Add(-time.Hour)
					st.Worktrees[0].Lease.Expiry = &past
				})
			} else if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
				t.Fatal(err)
			}
			before := e.state()
			calls := e.timeoutStatus()

			for i := 0; i < 2; i++ { // the second reap runs the orphan step on what the first left
				res := e.mustReap(ReapOptions{})
				if calls.Load() == 0 {
					t.Fatal("the unsaved-work check never ran")
				}
				got, ok := e.worktreeOf(rec.ID)
				if !ok || got.Status == state.Broken || got.Status == state.Reclaiming || got.RemovalStarted {
					t.Fatalf("reap %d: worktree = ok=%v %+v", i, ok, got)
				}
				if got.Effective(e.now) != before.Worktrees[0].Effective(e.now) || (got.Lease == nil) != (before.Worktrees[0].Lease == nil) {
					t.Fatalf("reap %d: state not restored: %+v, was %+v", i, got, before.Worktrees[0])
				}
				if len(res.Broken) != 0 || len(res.Removed) != 0 || res.Outcome != ReapCompleted {
					t.Fatalf("reap %d: res = %+v", i, res)
				}
				if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "later") {
					t.Errorf("reap %d: warnings = %v", i, res.Warnings)
				}
			}
			ev := e.events()
			if strings.Contains(ev, `"kind":"broken"`) || !strings.Contains(ev, `"kind":"reclaim-retry"`) {
				t.Errorf("events:\n%s", ev)
			}
			if n := len(e.state().Tombstones); n != len(before.Tombstones) {
				t.Errorf("tombstones = %d, want %d", n, len(before.Tombstones))
			}

			e.fake.timeoutStatus.Store(false)
			res := e.mustReap(ReapOptions{})
			if _, ok := e.worktreeOf(rec.ID); ok || len(res.Removed) != 1 {
				t.Errorf("not reclaimed once git answered: res=%+v", res)
			}
		})
	}
}

// A lease that has to reclaim (at max) and meets a git timeout gets the
// retry-later refusal, and the worktree is not broken.
func TestLeaseReclaimTimeoutIsNotBroken(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Max = ptr(1) })
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	e.timeoutStatus()
	if _, err := e.lease(LeaseRequest{Name: "b", Detach: true}); err == nil || !isGitSlow(err) {
		t.Fatalf("err = %v, want the git-slow refusal", err)
	}
	if got, ok := e.worktreeOf(rec.ID); !ok || got.Status != state.Released {
		t.Fatalf("worktree = ok=%v %+v", ok, got)
	}
}

// A reclaim timeout after the removal began still records broken with
// RemovalStarted, so the retry path finishes it.
func TestReapReclaimTimeoutAfterRemovalStartedIsBroken(t *testing.T) {
	e := newFakeEnv(t)
	e.commitFile("tracked.txt", "one\n")
	kr := &killedRemove{Provisioner: e.m.Prov}
	e.m.Prov = kr
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	kr.on.Store(true)
	res := e.mustReap(ReapOptions{})
	got, ok := e.worktreeOf(rec.ID)
	if !ok || got.Status != state.Broken || !got.RemovalStarted || len(res.Broken) != 1 {
		t.Fatalf("worktree = ok=%v %+v res=%+v", ok, got, res)
	}
}

// A reap with less deadline left than the create floor starts no standby
// create and warns once; the next reap, with a fresh deadline, creates it.
func TestReapSkipsStandbyCreateBelowFloor(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	e.m.CreateFloor = 2 * time.Minute
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(30 * time.Second)})
	if len(res.Created) != 0 || len(res.Broken) != 0 || e.count(state.Broken) != 0 || len(e.state().Worktrees) != 0 {
		t.Fatalf("a create started: res=%+v states=%+v", res, e.state().Worktrees)
	}
	want := "standby create skipped: 30 s of the reap deadline left, need 120 s"
	if len(res.Warnings) != 1 || res.Warnings[0] != want {
		t.Errorf("warnings = %q, want one %q", res.Warnings, want)
	}
	if res.Outcome != ReapDeadline {
		t.Errorf("outcome = %s", res.Outcome)
	}

	res = e.mustReap(ReapOptions{Deadline: e.now.Add(10 * time.Minute)})
	if len(res.Created) != 1 || e.count(state.Available) != 1 || len(res.Warnings) != 0 {
		t.Errorf("next reap: res=%+v", res)
	}
}

// A standby create that waits for the create hold past the point where less
// than the floor is left does not start git, and leaves no broken worktree.
func TestReapSkipsStandbyCreateWhenHoldWaitUsedTheFloor(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	e.m.CreateFloor = 2 * time.Minute
	var late atomic.Bool
	e.m.Now = func() time.Time {
		if late.Load() {
			return e.now.Add(4 * time.Minute)
		}
		return e.now
	}
	hold, err := e.m.Store.HoldCreate(t.Context(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	type out struct {
		res ReapResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, err := e.m.Reap(t.Context(), ReapOptions{Deadline: e.now.Add(5 * time.Minute)})
		done <- out{res, err}
	}()
	for deadline := time.Now().Add(10 * time.Second); len(e.state().Worktrees) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the reap never reserved a standby")
		}
		time.Sleep(10 * time.Millisecond)
	}
	late.Store(true)
	hold()
	o := <-done
	if o.err != nil {
		t.Fatal(o.err)
	}
	if len(o.res.Created) != 0 || len(o.res.Broken) != 0 || len(e.state().Worktrees) != 0 {
		t.Fatalf("a create started or left a record: res=%+v states=%+v", o.res, e.state().Worktrees)
	}
	if o.res.Outcome != ReapDeadline {
		t.Errorf("outcome = %s", o.res.Outcome)
	}
}

// A standby create that starts with the floor left but runs past the reap
// deadline is stopped, leaves no broken worktree and no half-made directory,
// and the next reap creates it.
func TestReapStandbyCreatePastDeadlineIsRetriedNotBroken(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	e.m.CreateFloor = 10 * time.Millisecond
	e.fake.blockCreate.Store(true)
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(300 * time.Millisecond)})
	if len(res.Created) != 0 || len(res.Broken) != 0 || e.count(state.Broken) != 0 || len(e.state().Worktrees) != 0 {
		t.Fatalf("the stopped create left a record: res=%+v states=%+v", res, e.state().Worktrees)
	}
	if res.Outcome != ReapDeadline {
		t.Errorf("outcome = %s", res.Outcome)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "next reap creates it again") {
		t.Errorf("warnings = %q", res.Warnings)
	}
	if ev := e.events(); strings.Contains(ev, `"kind":"broken"`) {
		t.Errorf("events:\n%s", ev)
	}
	if ents, _ := os.ReadDir(e.m.Cfg.WorktreeRoot); len(ents) != 0 {
		t.Errorf("half-made directory left: %v", ents)
	}

	e.fake.blockCreate.Store(false)
	res = e.mustReap(ReapOptions{Deadline: e.now.Add(10 * time.Minute)})
	if len(res.Created) != 1 || e.count(state.Available) != 1 {
		t.Errorf("next reap: res=%+v", res)
	}
}

// A reclaim whose preservation meets a held index.lock (git add -A exit 128)
// before any removal began leaves the worktree as it was, not broken, and is
// reclaimed once the lock clears.
func TestReapReclaimHeldIndexLockIsRetriedNotBroken(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Owner: "o", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	e.fake.statusCalls.Store(0)
	lockErr := error(fmt.Errorf("git add -A: %w", gitrun.ErrStaleLock))
	e.fake.statusErr.Store(&lockErr)

	for i := 0; i < 2; i++ {
		res := e.mustReap(ReapOptions{})
		if e.fake.statusCalls.Load() == 0 {
			t.Fatal("the unsaved-work check never ran")
		}
		got, ok := e.worktreeOf(rec.ID)
		if !ok || got.Status != state.Released || got.RemovalStarted {
			t.Fatalf("reap %d: worktree = ok=%v %+v", i, ok, got)
		}
		if len(res.Broken) != 0 || len(res.Removed) != 0 || res.Outcome != ReapCompleted {
			t.Fatalf("reap %d: res = %+v", i, res)
		}
	}
	ev := e.events()
	if strings.Contains(ev, `"kind":"broken"`) || !strings.Contains(ev, `"kind":"reclaim-retry"`) {
		t.Errorf("events:\n%s", ev)
	}

	e.fake.statusErr.Store(nil)
	res := e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || len(res.Removed) != 1 {
		t.Errorf("not reclaimed once the lock cleared: res=%+v", res)
	}
}
