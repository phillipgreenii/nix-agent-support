package manager

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// A reused worktree whose Clean (reset --hard) or Switch meets a held lock
// file or a git timeout is declined with the retry-later refusal, back in its
// prior status and not broken; once the lock clears the next lease reuses it.
// Any other failure at those steps still marks it broken.
func TestLeaseReuseGitFailureAtCleanAndSwitch(t *testing.T) {
	lock := func() error { return fmt.Errorf("git reset --hard: %w", gitrun.ErrStaleLock) }
	slow := func() error { return fmt.Errorf("git switch: %w after 1m0s", gitrun.ErrTimedOut) }
	other := func() error { return &gitrun.GitError{Args: []string{"reset"}, Code: 128, Stderr: "fatal: bad object"} }

	cases := []struct {
		name   string
		inject func(f *fakeGit) *atomic.Pointer[error]
		mk     func() error
		broken bool
	}{
		{"clean-lock", func(f *fakeGit) *atomic.Pointer[error] { return &f.cleanErr }, lock, false},
		{"clean-timeout", func(f *fakeGit) *atomic.Pointer[error] { return &f.cleanErr }, slow, false},
		{"switch-lock", func(f *fakeGit) *atomic.Pointer[error] { return &f.switchErr }, lock, false},
		{"switch-timeout", func(f *fakeGit) *atomic.Pointer[error] { return &f.switchErr }, slow, false},
		{"clean-other", func(f *fakeGit) *atomic.Pointer[error] { return &f.cleanErr }, other, true},
		{"switch-other", func(f *fakeGit) *atomic.Pointer[error] { return &f.switchErr }, other, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Clean = true, true })
			first := e.mustLease(LeaseRequest{Name: "first", Detach: true})
			if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(first.LeaseID)}); err != nil {
				t.Fatal(err)
			}
			prior, _ := e.worktreeOf(first.ID)

			ptr := tc.inject(e.fake)
			err := tc.mk()
			ptr.Store(&err)
			_, lerr := e.lease(LeaseRequest{Name: "second", Detach: true})
			if lerr == nil {
				t.Fatal("lease succeeded")
			}
			got, ok := e.worktreeOf(first.ID)
			if tc.broken {
				if !isBroken(lerr) || (ok && got.Status != state.Broken) {
					t.Fatalf("err = %v, worktree = ok=%v %+v; want broken", lerr, ok, got)
				}
				return
			}
			if !isGitSlow(lerr) || isBroken(lerr) {
				t.Fatalf("err = %v, want the retry-later refusal", lerr)
			}
			if !ok || got.Status != prior.Status || got.Lease != nil {
				t.Fatalf("worktree = ok=%v %+v, want status %s and no lease", ok, got, prior.Status)
			}
			if ev := e.events(); strings.Contains(ev, `"kind":"broken"`) || !strings.Contains(ev, `"kind":"lease-declined"`) {
				t.Errorf("events:\n%s", ev)
			}

			ptr.Store(nil)
			second := e.mustLease(LeaseRequest{Name: "second", Detach: true})
			if second.ID != first.ID {
				t.Errorf("not reused after the lock cleared: %s vs %s", second.ID, first.ID)
			}
		})
	}
}
