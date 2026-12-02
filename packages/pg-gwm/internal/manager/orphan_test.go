package manager

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// Time bounds the orphan test asserts, in seconds.
const (
	orphanGoneWithin = 10 // N: a reap stops an abandoned create's git within this
	entryGoneWithin  = 15 // M: and its record is removed within this
)

// breakAll marks every record broken with no lease, as a failed create does.
func (e *env) breakAll() {
	e.t.Helper()
	e.seed(func(st *state.State) {
		for i := range st.Worktrees {
			st.Worktrees[i].Status, st.Worktrees[i].Lease = state.Broken, nil
		}
	})
}

// A broken record nothing holds does not count toward max, so a lease at max
// proceeds; one a running command holds still counts, and the refusal no
// longer sends the operator to reap.
func TestBrokenCountsTowardMaxOnlyWhileHeld(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Max = ptr(1) })
	first := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	e.breakAll()

	rel, err := e.m.Store.HoldOp(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.lease(LeaseRequest{Name: "b", Owner: "o"})
	ce := wantErr(t, err, "max-reached", 20)
	if strings.Contains(ce.Hint, "pg-gwm reap") || !strings.Contains(ce.Hint, first.ID) {
		t.Errorf("hint = %q, want it to name the held broken worktree and not tell the operator to reap", ce.Hint)
	}
	rel()

	if _, err := e.lease(LeaseRequest{Name: "b", Owner: "o"}); err != nil {
		t.Fatalf("lease with only an unheld broken record at max: %v", err)
	}
}

// Reap removes a broken record whose creator is dead and leaves one a live
// command still holds.
func TestReapReclaimsBrokenOnlyWhenCreatorDead(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	e.breakAll()

	rel, err := e.m.Store.HoldOp(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); !ok || !exists(rec.WorktreePath) {
		t.Fatal("a broken worktree whose creator is alive was reclaimed")
	}
	rel()

	e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(rec.WorktreePath) {
		t.Fatal("a broken worktree whose creator is dead was not reclaimed")
	}
}

// slowRemove blocks the first Remove until its context ends.
type slowRemove struct {
	provision.Provisioner
	slowPath string
}

func (s slowRemove) Remove(ctx context.Context, dir string) error {
	if dir == s.slowPath {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.Provisioner.Remove(ctx, dir)
}

// One removal that outlasts reap-item-timeout is left for the next reap, and
// the reap moves on to the next worktree.
func TestReapMovesOnAfterSlowRemoval(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.ReapItemTimeout = config.Duration{D: 300 * time.Millisecond} })
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	b := e.mustLease(LeaseRequest{Name: "b", Owner: "o"})
	e.breakAll()
	e.m.Prov = slowRemove{Provisioner: e.m.Prov, slowPath: a.WorktreePath}

	start := time.Now()
	res := e.mustReap(ReapOptions{Deadline: time.Now().Add(time.Minute)})
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("reap took %s; the slow removal was not bounded", took)
	}
	if _, ok := e.worktreeOf(a.ID); !ok {
		t.Error("the slow worktree was dropped")
	}
	if _, ok := e.worktreeOf(b.ID); ok {
		t.Errorf("the worktree after the slow one was not removed: %+v", res)
	}
}

// A create whose lease client was killed leaves its git running with no owner.
// Reap stops that git, then removes the record; while a command still holds
// the record, reap touches neither.
func TestReapStopsOrphanedCreate(t *testing.T) {
	e := newEnv(t)
	hooks := t.TempDir()
	marker := filepath.Join(hooks, "started")
	script := "#!/bin/sh\ntouch '" + marker + "'\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(e.m.Cfg.WorktreeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(e.m.Cfg.WorktreeRoot, "orphan-wt")
	now := e.now
	e.seed(func(st *state.State) {
		st.Worktrees = append(st.Worktrees, state.Worktree{
			ID: "wt-orphan", Path: path, Branch: "orphan-b", Status: state.Preparing,
			CreatedAt: now, StatusSince: now,
			Lease: &state.Lease{ID: "lease-orphan", Name: "orphan", Owner: "o", Acquired: now, Metadata: map[string]string{}},
		})
	})
	// The creator: alive while it holds the operation hold.
	rel, err := e.m.Store.HoldOp(t.Context(), "wt-orphan")
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(context.WithoutCancel(t.Context()), "git", "-C", e.repo.Dir, "-c", "core.hooksPath="+hooks,
		"worktree", "add", "--lock", "--reason", "pg-gwm", "-b", "orphan-b", path)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, e.g.ExtraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL); <-done })
	answerProcTableIfDenied(t, pgid, cmd.Args)

	deadline := time.Now().Add(10 * time.Second)
	for !exists(marker) {
		if time.Now().After(deadline) {
			t.Fatal("the post-checkout hook never started")
		}
		time.Sleep(20 * time.Millisecond)
	}

	e.mustReap(ReapOptions{})
	if !groupAlive(pgid) {
		t.Fatal("reap stopped the git of a create whose creator is alive")
	}
	if _, ok := e.worktreeOf("wt-orphan"); !ok {
		t.Fatal("reap dropped the record of a create whose creator is alive")
	}

	rel() // the creator dies
	e.mustReap(ReapOptions{})
	waitFor(t, orphanGoneWithin*time.Second, "the orphaned git to stop", func() bool { return !groupAlive(pgid) })
	waitFor(t, entryGoneWithin*time.Second, "the record to be removed", func() bool {
		_, ok := e.worktreeOf("wt-orphan")
		return !ok
	})
	if exists(path) {
		t.Errorf("the half-made worktree directory %s remains", path)
	}
	// And it no longer counts toward max.
	if n := e.m.countedWorktrees(t.Context(), ptrState(e.state())); n != 0 {
		t.Errorf("counted worktrees = %d, want 0", n)
	}
}

// answerProcTableIfDenied keeps the test independent of the sandbox. Reap finds
// an orphaned git through the process table (ps), and a nix build sandbox
// denies ps ("Operation not permitted"), so there reap saw no git to stop and
// the test waited for one that nothing signalled. When the real table cannot be
// read, answer it with the one process group the test started; the signalling
// under test (SIGTERM to the group, then reaping) stays real. Where ps works the
// real table is used and so is the discovery.
func answerProcTableIfDenied(t *testing.T, pgid int, args []string) {
	t.Helper()
	if _, err := listProcs(t.Context()); err == nil {
		return
	}
	t.Log("process table unreadable (sandbox); answering it with the test's own git")
	orig := listProcs
	listProcs = func(context.Context) ([]procRow, error) {
		return []procRow{{pid: pgid, pgid: pgid, args: strings.Join(args, " ")}}, nil
	}
	t.Cleanup(func() { listProcs = orig })
}

func ptrState(s state.State) *state.State { return &s }

func waitFor(t *testing.T, within time.Duration, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(within)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("%s did not happen within %s", what, within)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
