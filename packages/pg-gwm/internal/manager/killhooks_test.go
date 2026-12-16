package manager

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/state"
)

func TestKillLocksScope(t *testing.T) {
	e := newFakeEnv(t)
	root := e.m.Cfg.WorktreeRoot
	mk := func(dir string) string {
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	released, leased, outside := mk(filepath.Join(root, "w-rel")), mk(filepath.Join(root, "w-live")), mk(t.TempDir())
	e.seed(func(st *state.State) {
		st.Worktrees = append(
			st.Worktrees,
			state.Worktree{ID: "w-rel", Path: released, Status: state.Released, CreatedAt: e.now, StatusSince: e.now},
			state.Worktree{ID: "w-live", Path: leased, Status: state.Leased, Lease: &state.Lease{ID: "l", Name: "n", Owner: "o"}, CreatedAt: e.now, StatusSince: e.now},
			state.Worktree{ID: "w-out", Path: outside, Status: state.Released, CreatedAt: e.now, StatusSince: e.now},
		)
	})
	want := []string{filepath.Join(released, ".git", "index.lock"), filepath.Join(released, ".git", "HEAD.lock")}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "core.fsmonitor=false", "add", "-A"}, {"--no-pager", "-c", "x=y", "commit", "-m", "m"}} {
		if got := e.m.killLocks(released, args); !slices.Equal(got, want) {
			t.Errorf("killLocks(released, %v) = %v, want %v", args, got, want)
		}
	}
	for name, c := range map[string]struct {
		dir  string
		args []string
	}{
		"status":           {released, []string{"-c", "core.fsmonitor=false", "status", "--porcelain"}},
		"live lease":       {leased, []string{"add", "-A"}},
		"main checkout":    {e.m.Repo.Main, []string{"update-ref", "x", "y"}},
		"outside the root": {outside, []string{"add", "-A"}},
	} {
		if got := e.m.killLocks(c.dir, c.args); len(got) != 0 {
			t.Errorf("%s: killLocks = %v, want none", name, got)
		}
	}
}
