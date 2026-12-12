package manager

import (
	"sync"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
)

// hooksRecorder records the worktrees whose private pg-hooks bundle was
// removed.
type hooksRecorder struct {
	provision.Provisioner
	mu   sync.Mutex
	dirs []string
}

func (h *hooksRecorder) RemovePrivateHooks(dir string) (bool, error) {
	h.mu.Lock()
	h.dirs = append(h.dirs, dir)
	h.mu.Unlock()
	return h.Provisioner.RemovePrivateHooks(dir)
}

func (h *hooksRecorder) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.dirs)
}

// A release drops the private bundle, and a kept reclaim drops it again
// before the worktree reaches the next lease.
func TestPrivateHooksRemovedOnReleaseAndKeptReclaim(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
	h := &hooksRecorder{Provisioner: e.m.Prov}
	e.m.Prov = h
	first := e.mustLease(LeaseRequest{Name: "first", Detach: true})
	if h.count() != 0 {
		t.Fatalf("a lease removed a bundle: %v", h.dirs)
	}
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(first.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	if h.count() != 1 || h.dirs[0] != first.WorktreePath {
		t.Fatalf("after release: removed %v, want [%s]", h.dirs, first.WorktreePath)
	}
	e.mustReap(ReapOptions{})
	if h.count() != 2 {
		t.Fatalf("after the kept reclaim: removed %v, want two removals", h.dirs)
	}
	second := e.mustLease(LeaseRequest{Name: "second", Detach: true})
	if second.ID != first.ID {
		t.Fatal("the released worktree was not reused")
	}
	if h.count() != 3 {
		t.Fatalf("after the reuse: removed %v, want three removals", h.dirs)
	}
}
