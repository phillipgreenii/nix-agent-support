package gitrun_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun/gitruntest"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
	"github.com/phillipgreenii/x/gitfixture"
	"github.com/phillipgreenii/x/gittest"
)

func TestExecDropsAmbientGitDir(t *testing.T) {
	a := gittest.New(t, gitfixture.RepoOptions{InitialCommit: true})
	b := gittest.New(t, gitfixture.RepoOptions{InitialCommit: true})
	t.Setenv("GIT_DIR", b.Dir+"/.git")
	t.Setenv("GIT_WORK_TREE", b.Dir)
	g := gitruntest.New(t, a)
	out, err := g.Exec(context.Background(), a.Dir, time.Minute, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out); got != a.Dir {
		t.Fatalf("toplevel = %q, want %q", got, a.Dir)
	}
}

func TestExecCallShape(t *testing.T) {
	t.Setenv("GIT_INDEX_FILE", "/nowhere")
	t.Setenv("PG_GWM_KEEP", "1")
	fake := cmdruntest.New(t)
	fake.On(cmdruntest.Any).Return(cmdruntest.Out("ok"))
	g := gitrun.Git{Run: fake.Runner(), Bin: "gitbin", ExtraEnv: []string{"X=1"}}
	if _, err := g.Exec(context.Background(), "/d", 7*time.Second, "status"); err != nil {
		t.Fatal(err)
	}
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	c := calls[0]
	if c.Name != "gitbin" || !slices.Equal(c.Args, []string{"-C", "/d", "status"}) {
		t.Fatalf("call = %+v", c)
	}
	if !c.OwnProcGroup || c.TermGrace != 30*time.Second || c.Timeout != 7*time.Second || c.EnvMode != cmdrun.EnvExact {
		t.Fatalf("call = %+v", c)
	}
	for _, kv := range c.Env {
		if strings.HasPrefix(kv, "GIT_") && !slices.Contains([]string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_OPTIONAL_LOCKS=0"}, kv) {
			t.Fatalf("inherited %s", kv)
		}
	}
	if !slices.Contains(c.Env, "PG_GWM_KEEP=1") {
		t.Fatal("parent env not kept")
	}
	tail := c.Env[len(c.Env)-5:]
	want := []string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "X=1"}
	if !slices.Equal(tail, want) {
		t.Fatalf("env tail = %v, want %v", tail, want)
	}
	_ = os.Environ
}

func TestExecTimeoutReturnsErrTimedOut(t *testing.T) {
	fake := cmdruntest.New(t)
	fake.On(cmdruntest.Any).Return(cmdrun.Result{Code: -1, Signal: "terminated", TimedOut: true, CtxErr: context.DeadlineExceeded})
	g := gitrun.Git{Run: fake.Runner()}
	_, err := g.Exec(context.Background(), "/d", time.Second, "fetch")
	if !errors.Is(err, gitrun.ErrTimedOut) {
		t.Fatalf("err = %v", err)
	}
}

func TestExecFailureShapes(t *testing.T) {
	fake := cmdruntest.New(t)
	fake.On(cmdruntest.Match("git", "-C", "/d", "a")).Return(cmdruntest.Fail(128, "fatal: nope"))
	fake.On(cmdruntest.Match("git", "-C", "/d", "b")).Return(cmdruntest.Fail(128, "fatal: Unable to create '/x/index.lock': File exists."))
	g := gitrun.Git{Run: fake.Runner()}
	_, err := g.Exec(context.Background(), "/d", time.Second, "a")
	var ge *gitrun.GitError
	if !errors.As(err, &ge) || ge.Code != 128 || ge.Stderr != "fatal: nope" || errors.Is(err, gitrun.ErrStaleLock) {
		t.Fatalf("err = %v", err)
	}
	_, err = g.Exec(context.Background(), "/d", time.Second, "b")
	if !errors.Is(err, gitrun.ErrStaleLock) || !errors.As(err, &ge) {
		t.Fatalf("err = %v", err)
	}
}

// killedGit is a Git whose fake run creates <dir>/index.lock (when create is
// set) and answers res, with KillLocks naming index.lock and HEAD.lock.
func killedGit(t *testing.T, create bool, res cmdrun.Result) (g gitrun.Git, dir string, removed *[][]string, timeouts *int) {
	t.Helper()
	dir = t.TempDir()
	fake := cmdruntest.New(t)
	fake.On(cmdruntest.Any).Respond(func(cmdrun.Call) cmdrun.Result {
		if create {
			if err := os.WriteFile(dir+"/index.lock", nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return res
	})
	removed, timeouts = new([][]string), new(int)
	g = gitrun.Git{
		Run:       fake.Runner(),
		KillLocks: func(string, []string) []string { return []string{dir + "/index.lock", dir + "/HEAD.lock"} },
		OnKill:    func(_ string, _ []string, r []string) { *removed = append(*removed, r) },
		OnTimeout: func(string, []string) { *timeouts++ },
	}
	return g, dir, removed, timeouts
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestExecKilledRemovesNewLocks(t *testing.T) {
	g, dir, removed, _ := killedGit(t, true, cmdrun.Result{Code: -1, Signal: "killed", TimedOut: true, CtxErr: context.DeadlineExceeded})
	_, err := g.Exec(context.Background(), dir, time.Second, "add", "-A")
	if !errors.Is(err, gitrun.ErrTimedOut) || !errors.Is(err, gitrun.ErrKilled) {
		t.Fatalf("err = %v", err)
	}
	if exists(dir + "/index.lock") {
		t.Fatal("index.lock survived the kill")
	}
	if len(*removed) != 1 || !slices.Equal((*removed)[0], []string{dir + "/index.lock"}) {
		t.Fatalf("removed = %v", *removed)
	}
}

func TestExecKilledKeepsPreexistingLock(t *testing.T) {
	g, dir, removed, _ := killedGit(t, false, cmdrun.Result{Code: -1, Signal: "killed", TimedOut: true})
	if err := os.WriteFile(dir+"/index.lock", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := g.Exec(context.Background(), dir, time.Second, "add", "-A")
	if !errors.Is(err, gitrun.ErrKilled) {
		t.Fatalf("err = %v", err)
	}
	if !exists(dir + "/index.lock") {
		t.Fatal("a lock that predates the call was removed")
	}
	if len(*removed) != 1 || len((*removed)[0]) != 0 {
		t.Fatalf("removed = %v", *removed)
	}
}

func TestExecTerminatedRemovesNothing(t *testing.T) {
	g, dir, removed, timeouts := killedGit(t, true, cmdrun.Result{Code: -1, Signal: "terminated", TimedOut: true})
	_, err := g.Exec(context.Background(), dir, time.Second, "add", "-A")
	if !errors.Is(err, gitrun.ErrTimedOut) || errors.Is(err, gitrun.ErrKilled) {
		t.Fatalf("err = %v", err)
	}
	if !exists(dir + "/index.lock") {
		t.Fatal("a lock was removed after SIGTERM")
	}
	if len(*removed) != 0 || *timeouts != 1 {
		t.Fatalf("OnKill calls = %d, OnTimeout calls = %d", len(*removed), *timeouts)
	}
}

func TestExecKilledAfterCallerCancelKeepsCtxError(t *testing.T) {
	g, dir, _, timeouts := killedGit(t, true, cmdrun.Result{Code: -1, Signal: "killed", CtxErr: context.DeadlineExceeded})
	_, err := g.Exec(context.Background(), dir, time.Hour, "add", "-A")
	if !errors.Is(err, gitrun.ErrKilled) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, gitrun.ErrTimedOut) {
		t.Fatalf("err = %v", err)
	}
	if exists(dir+"/index.lock") || *timeouts != 1 {
		t.Fatalf("lock exists = %v, OnTimeout calls = %d", exists(dir+"/index.lock"), *timeouts)
	}
}
