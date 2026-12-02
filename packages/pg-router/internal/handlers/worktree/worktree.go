// Package worktree holds the git-worktree helpers pg-router's hygiene sweeps and
// teardown paths still use: the throttled opener and remover, the bounded
// removal helpers and the interrupted-checkout reclaim. It no longer creates
// worktrees: a role's checkout is leased from pg-gwm (ADR 0126), so the former
// per-bead creator (Ensure) and its creation-only helpers were deleted.
package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phillipgreenii/x/gitclient"
)

// Opener anchors a gitclient at dir, returning the WorktreeManager role the
// teardown helpers need. Production wires this to gitclient.New (through
// GitOpener); tests substitute a fake so they never touch a real repo.
type Opener func(ctx context.Context, dir string) (gitclient.WorktreeManager, error)

// StaleIndexLockAge is how old a zero-byte index.lock must be before it counts as
// the residue of a killed checkout rather than a git command still running.
const StaleIndexLockAge = 10 * time.Minute

// adminDir resolves a linked worktree's admin directory from its .git file.
func adminDir(path string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	admin := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(path, admin)
	}
	return filepath.Clean(admin), true
}
