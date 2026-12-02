package executor

import "fmt"

// LowFreeSpaceError is a free-space refusal that satisfies errors.Is(err,
// ErrLowDisk), so it takes the same busy decline (reason low-disk) as a
// pg-gwm low-disk refusal. This handler no longer measures free space itself:
// pg-gwm owns the disk floor for the checkouts it leases (ADR 0126), so only
// the wire mapping still recognises the type.
type LowFreeSpaceError struct {
	Path  string // directory whose volume was measured
	Free  uint64 // bytes available to unprivileged writers
	Floor uint64 // the configured floor
}

func (e *LowFreeSpaceError) Error() string {
	return fmt.Sprintf("worktree: low disk space: %d bytes free on the volume of %s, below the floor of %d bytes; no worktree created", e.Free, e.Path, e.Floor)
}

// Is makes the error match the existing low-disk sentinel.
func (e *LowFreeSpaceError) Is(target error) bool { return target == ErrLowDisk }
