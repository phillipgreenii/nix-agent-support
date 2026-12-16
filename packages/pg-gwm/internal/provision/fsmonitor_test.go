package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun/gitruntest"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
	"github.com/phillipgreenii/x/gitfixture"
	"github.com/phillipgreenii/x/gittest"
)

// noIndexCalls are the git calls that read no index and so carry no
// core.fsmonitor override; every other provisioner call MUST carry it.
var noIndexCalls = []string{"rev-list", "rev-parse", "worktree prune", "fsmonitor--daemon"}

// subcommand returns the arguments after git's -C dir and the leading
// -c overrides.
func subcommand(c cmdrun.Call) []string {
	args := c.Args[2:] // -C dir
	for len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	return args
}

func hasOverride(c cmdrun.Call) bool {
	return len(c.Args) >= 5 && c.Args[2] == "-c" && c.Args[3] == "core.fsmonitor=false"
}

// Every provisioner call except the named no-index ones overrides
// core.fsmonitor before the subcommand, for every exported method, so a call
// added later that skips the override fails here.
func TestEveryCallOverridesFSMonitorExceptNoIndexCalls(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("git")).Respond(func(c cmdrun.Call) cmdrun.Result {
		if slices.Contains(c.Args, "--porcelain") { // Preserve's pending check
			return cmdruntest.Out("M f")
		}
		return cmdruntest.Out("")
	})
	w := NewWorktree("/repo", gitrun.Git{Run: f.Runner()}, time.Minute, time.Minute)
	ctx := t.Context()
	wt := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(w.Create(ctx, wt, BranchSpec{Detach: true}, "pg-gwm w-x"))
	must(w.Switch(ctx, wt, BranchSpec{Branch: "b"}, true))
	must(w.Switch(ctx, wt, BranchSpec{Branch: "b"}, false))
	must(w.Clean(ctx, wt, []string{".flox"}))
	_, err := w.Unsaved(ctx, wt)
	must(err)
	must(w.Preserve(ctx, wt, "keep", "body"))
	must(w.Unlock(ctx, wt))
	must(w.Remove(ctx, wt))
	must(w.Prune(ctx))
	must(w.StopFSMonitor(ctx, wt))

	seen := map[string]bool{}
	for _, c := range f.Calls() {
		sub := strings.Join(subcommand(c), " ")
		exempt := false
		for _, n := range noIndexCalls {
			if strings.HasPrefix(sub, n) {
				exempt = true
			}
		}
		seen[strings.Fields(sub)[0]] = true
		switch {
		case exempt && hasOverride(c):
			t.Errorf("%q reads no index and must not carry the override", gitArgs(c))
		case !exempt && !hasOverride(c):
			t.Errorf("%q lacks -c core.fsmonitor=false before the subcommand", gitArgs(c))
		}
	}
	for _, want := range []string{"worktree", "switch", "reset", "clean", "status", "add", "commit", "var", "rev-list", "rev-parse", "fsmonitor--daemon"} {
		if !seen[want] {
			t.Errorf("the method sweep never ran git %s; the test no longer covers it", want)
		}
	}
}

// Create's git worktree add has its own bound; the clean and the removal keep
// the create timeout.
func TestCreateUsesCreateGitTimeout(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("git")).Return(cmdruntest.Out(""))
	w := NewWorktree("/repo", gitrun.Git{Run: f.Runner()}, time.Minute, time.Hour).WithCreateGitTimeout(5 * time.Minute)
	if err := w.Create(t.Context(), t.TempDir(), BranchSpec{Detach: true}, "r"); err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(t.Context(), "/wt"); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	if got := calls[0].Timeout; got != 5*time.Minute {
		t.Errorf("worktree add bound = %v, want 5m", got)
	}
	if got := calls[len(calls)-1].Timeout; got != time.Hour {
		t.Errorf("remove bound = %v, want the create timeout 1h", got)
	}
	if w2 := NewWorktree("/repo", gitrun.Git{}, time.Minute, time.Hour).WithCreateGitTimeout(0); w2.createGitTimeout != time.Hour {
		t.Errorf("a zero create git timeout must keep the create timeout, got %v", w2.createGitTimeout)
	}
}

// A Create that was killed or timed out still stops the worktree's daemon,
// when the worktree has a .git link; with none, no daemon call is made.
func TestCreateStopsFSMonitorAfterTimeout(t *testing.T) {
	for _, linked := range []bool{true, false} {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("git")).Respond(func(c cmdrun.Call) cmdrun.Result {
			if slices.Contains(c.Args, "add") {
				return cmdrun.Result{TimedOut: true, Code: -1}
			}
			return cmdruntest.Out("")
		})
		w := NewWorktree("/repo", gitrun.Git{Run: f.Runner()}, time.Minute, time.Hour)
		dir := t.TempDir()
		if linked {
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		err := w.Create(t.Context(), dir, BranchSpec{Detach: true}, "r")
		if !errors.Is(err, gitrun.ErrTimedOut) {
			t.Fatalf("err = %v, want ErrTimedOut", err)
		}
		stops := 0
		for _, c := range f.Calls() {
			if slices.Contains(c.Args, "fsmonitor--daemon") {
				stops++
				if c.Args[1] != dir {
					t.Errorf("stop ran in %q, want %q", c.Args[1], dir)
				}
			}
		}
		if want := map[bool]int{true: 1, false: 0}[linked]; stops != want {
			t.Errorf("linked=%v: %d stop calls, want %d", linked, stops, want)
		}
	}
}

// createTimeoutBound is generous on purpose: the stub git must get scheduled
// and write its pidfile before the bound fires, and under heavy host load a
// sub-second bound can kill it first. The test asserts the kill, not the speed.
const createTimeoutBound = 5 * time.Second

// A Create that outlasts its bound returns the timeout error at the bound and
// kills the whole process group, including a child standing in for the
// daemon.
func TestCreateTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "child.pid")
	bin := filepath.Join(dir, "git")
	script := "#!/bin/sh\ncase \"$*\" in *fsmonitor--daemon*) echo 'fsmonitor--daemon is not running' >&2; exit 1;; esac\nsleep 60 &\necho $! > \"$PIDFILE.tmp\"\nmv \"$PIDFILE.tmp\" \"$PIDFILE\"\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	g := gitrun.Git{Bin: bin, ExtraEnv: []string{"PIDFILE=" + pidfile}}
	w := NewWorktree(dir, g, time.Minute, time.Hour).WithCreateGitTimeout(createTimeoutBound)
	start := time.Now()
	err := w.Create(t.Context(), filepath.Join(dir, "wt"), BranchSpec{Detach: true}, "r")
	if !errors.Is(err, gitrun.ErrTimedOut) {
		t.Fatalf("err = %v, want ErrTimedOut", err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("Create took %v, want it near the bound, not the hour", took)
	}
	b, rerr := os.ReadFile(pidfile)
	if rerr != nil {
		t.Fatal(rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(b)))
	if perr != nil {
		t.Fatal(perr)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Errorf("child %d (the daemon stand-in) survived the timeout", pid)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// fsmonitorFixture is a real repository whose core.fsmonitor is a stub hook:
// a git that consults it appends to marker and then sleeps.
type fsmonitorFixture struct {
	repo   *gitfixture.Repo
	g      gitrun.Git
	marker string
	config string
}

func newFSMonitorFixture(t *testing.T) *fsmonitorFixture {
	t.Helper()
	repo := gittest.New(t, gitfixture.RepoOptions{Suite: "provision", InitialCommit: true})
	marker := filepath.Join(t.TempDir(), "marker")
	hook := filepath.Join(t.TempDir(), "fsmonitor-hook")
	body := "#!/bin/sh\necho invoked >> '" + marker + "'\nsleep 20\n"
	if err := os.WriteFile(hook, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Client.Run(t.Context(), "config", "--local", "core.fsmonitor", hook); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(repo.Dir, ".git", "config")
	return &fsmonitorFixture{repo: repo, g: gitruntest.New(t, repo), marker: marker, config: cfg}
}

func (f *fsmonitorFixture) markerPresent() bool {
	_, err := os.Stat(f.marker)
	return err == nil
}

func (f *fsmonitorFixture) configBytes(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.config)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// With the override a create never consults the fsmonitor hook and returns at
// once; the control, the same command without the override, shows the hook
// would have run, so the test cannot pass vacuously.
func TestRealGitOverrideSkipsFSMonitorHook(t *testing.T) {
	f := newFSMonitorFixture(t)
	ctx := t.Context()

	// Control: no override, so the hook runs (and is cut off by the bound).
	_, err := f.g.Exec(ctx, f.repo.Dir, 3*time.Second, "status")
	if !errors.Is(err, gitrun.ErrTimedOut) {
		t.Fatalf("control status err = %v, want a timeout in the sleeping hook", err)
	}
	if !f.markerPresent() {
		t.Fatal("control: the fsmonitor hook never ran, so this test proves nothing")
	}
	if err := os.Remove(f.marker); err != nil {
		t.Fatal(err)
	}

	before := f.configBytes(t)
	w := NewWorktree(f.repo.Dir, f.g, time.Minute, time.Minute)
	dir, err := f.repo.RootPath("wt")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := w.Create(ctx, dir, BranchSpec{Branch: "wt", Create: true}, "pg-gwm w-x"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("Create took %v, well over the hook-free time", took)
	}
	if f.markerPresent() {
		t.Fatal("Create consulted the fsmonitor hook")
	}
	if err := os.WriteFile(filepath.Join(dir, "scratch.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Switch(ctx, dir, BranchSpec{Branch: "wt2", Create: true}, false); err != nil {
		t.Fatal(err)
	}
	if err := w.Clean(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Unsaved(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if f.markerPresent() {
		t.Fatal("Switch, Clean or Unsaved consulted the fsmonitor hook")
	}
	// The repository's core.fsmonitor is never written (INV-GWM-27).
	if after := f.configBytes(t); after != before {
		t.Errorf("repository config changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	// No pg-gwm-started daemon remains: status exits non-zero when none runs
	// (or the platform has none).
	if _, err := f.g.Exec(ctx, dir, time.Minute, "-c", "core.fsmonitor=false", "fsmonitor--daemon", "status"); err == nil {
		t.Error("an fsmonitor daemon is running for the new worktree after Create")
	}
	_ = context.Background
}
