package manager

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// WithGitHooks returns a copy of g that cleans up after a git it had to
// SIGKILL and counts git timeouts and kills for this repository. Pass the
// returned value to the provisioner too, so its calls are covered.
func (m *Manager) WithGitHooks(g gitrun.Git) gitrun.Git {
	g.KillLocks = m.killLocks
	g.OnKill = m.onGitKill
	g.OnTimeout = m.onGitTimeout
	return g
}

// killLocks is the set of lock files pg-gwm may remove after killing git -C
// dir args: only the index and HEAD locks of a managed worktree under the
// repository's worktree-root that is not the main checkout and carries no
// lease. A live lease is excluded because its holder's own git may have made
// the lock; the main checkout shares its git directory with the operator's
// own checkout, so a lock there cannot be proven pg-gwm's.
func (m *Manager) killLocks(dir string, args []string) []string {
	d := realPath(dir)
	if d == realPath(m.Repo.Main) {
		return nil
	}
	root := realPath(m.Cfg.WorktreeRoot)
	if !strings.HasPrefix(d, root+string(filepath.Separator)) {
		return nil
	}
	st, err := m.Store.ReadUnlocked()
	if err != nil {
		return nil
	}
	for _, w := range st.Worktrees {
		if realPath(w.Path) == d {
			if w.Lease != nil {
				return nil
			}
			return provision.KillLockPaths(dir, args)
		}
	}
	return nil
}

func (m *Manager) onGitKill(dir string, args []string, removed []string) {
	if removed == nil {
		removed = []string{}
	}
	m.event(state.Event{Kind: "git-killed", Outcome: "killed", Details: map[string]any{
		"args": args, "dir": dir, "removed_locks": removed,
	}})
	if m.Counters.Path != "" {
		m.Counters.GitKill(context.Background(), m.Repo.Label)
	}
}

func (m *Manager) onGitTimeout(string, []string) {
	if m.Counters.Path != "" {
		m.Counters.GitCancel(context.Background(), m.Repo.Label)
	}
}
