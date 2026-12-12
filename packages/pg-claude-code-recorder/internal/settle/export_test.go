package settle

import (
	"context"
	"sort"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// ChangedSinceSettleFrom exposes changedSinceSettleFrom to the external
// settle_test package, which cannot build the unexported conversation type: the
// files are those of the session's conversation. It asks b alone, so a test
// needs no Settler and no store.
func ChangedSinceSettleFrom(b StageBook, session string, files []store.File) bool {
	return changedSinceSettleFrom(b, &conv{session: session, files: files})
}

// LockRunWait takes the run lock under op the way a request does and returns
// its release; the external settle_test package cannot reach the unexported
// lock.
func LockRunWait(s *Settler, op string) func() {
	unlock, _ := s.lockRunWait(op)
	return unlock
}

// SetSlowRunLockWait sets the wait above which a run-lock wait is logged and
// returns the value it replaced.
func SetSlowRunLockWait(d time.Duration) time.Duration {
	old := slowRunLockWait
	slowRunLockWait = d
	return old
}

// SetYieldSlice sets how long a yielding holder keeps the run lock.
func SetYieldSlice(s *Settler, d time.Duration) { s.yieldSlice = d }

// AddWaiters adds n to the count of callers queued for the run lock.
func AddWaiters(s *Settler, n int32) { s.waiters.Add(n) }

// Groups brings the kept file-to-Conversation map up to date the way a pass
// does and returns the session ids it holds.
func Groups(s *Settler) ([]string, error) {
	m, err := s.groups(context.Background())
	if err != nil {
		return nil, err
	}
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// TakeDirtyWait is TakeDirty that also returns the time the group rebuild
// queued for the run lock.
func TakeDirtyWait(s *Settler) (map[string]int64, time.Duration) { return s.takeDirty() }

// YieldRun reports whether the holder handed the run lock to a queued caller.
func YieldRun(s *Settler) bool { return s.yieldRun() }

// AddKeptCount adds n to the kept count of a stage, corrupting it the way a
// missed transition would, so a test can watch the reconciliation heal it.
func AddKeptCount(s *Settler, stage string, n int) {
	s.mu.Lock()
	s.gauges.n[stage] += n
	s.mu.Unlock()
}

// KeptCounts returns a copy of the kept stage counts.
func KeptCounts(s *Settler) map[string]int { return s.keptCounts() }
