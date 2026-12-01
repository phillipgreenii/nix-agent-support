package manager

import (
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// A burst of leases that would each start a creation is held to
// max-concurrent-creates: past the limit a lease is refused with busy and
// creates nothing; a creation whose creator died does not count; and a
// retry of a name already being prepared finds it instead of being refused.
func TestMaxConcurrentCreatesRefusesBurst(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.MaxConcurrentCreates = ptr(2) })
	var holds []func()
	e.seed(func(st *state.State) {
		for i, id := range []string{"w-a", "w-b"} {
			lease := &state.Lease{ID: "l-" + id, Name: "busy-" + id, Owner: "o"}
			st.Worktrees = append(st.Worktrees, state.Worktree{
				ID: id, Slot: i + 50, Path: e.m.Cfg.WorktreeRoot + "/" + id,
				Status: state.Preparing, Lease: lease, CreatedAt: e.now, StatusSince: e.now,
			})
		}
	})
	for _, id := range []string{"w-a", "w-b"} {
		rel, err := e.m.Store.HoldOp(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		holds = append(holds, rel)
	}
	before := len(e.state().Worktrees)

	_, err := e.lease(LeaseRequest{Name: "third", Owner: "o"})
	ce := wantErr(t, err, "busy", 9)
	if ce.Details["in_flight"] != 2 {
		t.Errorf("details = %v, want in_flight 2", ce.Details)
	}
	if got := len(e.state().Worktrees); got != before {
		t.Errorf("a refused lease created a record: %d -> %d", before, got)
	}

	// A retry of a name already being prepared is not a new creation.
	if _, err := e.lease(LeaseRequest{Name: "busy-w-a", Owner: "o", OrRenew: true}); err != nil {
		t.Errorf("retry by name was refused as a new creation: %v", err)
	}

	// One creation finishes (its hold drops with its creator): it no longer counts.
	holds[0]()
	holds[1]()
	if _, err := e.lease(LeaseRequest{Name: "third", Owner: "o"}); err != nil {
		t.Fatalf("lease after the in-flight creations ended: %v", err)
	}
}
