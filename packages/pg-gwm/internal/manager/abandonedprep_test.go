package manager

import (
	"os"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// abandonPreparing leaves rec as a record stuck in preparing: nothing holds
// its operation hold (its creator is gone) and its directory is missing.
func abandonPreparing(t *testing.T, e *env, rec Record) {
	t.Helper()
	e.seed(func(st *state.State) {
		for i := range st.Worktrees {
			if st.Worktrees[i].ID == rec.ID {
				st.Worktrees[i].Status = state.Preparing
			}
		}
	})
	if err := os.RemoveAll(rec.WorktreePath); err != nil {
		t.Fatal(err)
	}
}

// A lease --or-renew for the name of an abandoned preparing record with no
// directory never gets the missing slot back: it gets a fresh, existing one.
func TestOrRenewOverAbandonedPreparingGetsFreshSlot(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "n", Owner: "o", Detach: true})
	abandonPreparing(t, e, rec)

	got, err := e.lease(LeaseRequest{Name: "n", Owner: "o", Detach: true, OrRenew: true})
	if err != nil {
		t.Fatalf("or-renew: %v", err)
	}
	if got.ID == rec.ID || !exists(got.WorktreePath) {
		t.Fatalf("handed %s at %s (exists=%v), want a fresh existing slot", got.ID, got.WorktreePath, exists(got.WorktreePath))
	}
	if w, _ := e.worktreeOf(rec.ID); w.Status != state.Broken || w.Lease != nil {
		t.Errorf("abandoned record = %s lease=%v, want broken with no lease", w.Status, w.Lease)
	}
}

// A plain lease for that name is not refused as name-held either.
func TestLeaseOverAbandonedPreparingGetsFreshSlot(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "n", Owner: "o", Detach: true})
	abandonPreparing(t, e, rec)

	got, err := e.lease(LeaseRequest{Name: "n", Owner: "o", Detach: true})
	if err != nil {
		t.Fatalf("lease: %v", err)
	}
	if got.ID == rec.ID || !exists(got.WorktreePath) {
		t.Fatalf("handed %s at %s, want a fresh existing slot", got.ID, got.WorktreePath)
	}
}

// A preparing record a live command holds is still name-held.
func TestLeaseOverLivePreparingIsRenewedNotRetired(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "n", Owner: "o", Detach: true})
	abandonPreparing(t, e, rec)
	rel, err := e.m.Store.HoldOp(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	got, err := e.lease(LeaseRequest{Name: "n", Owner: "o", Detach: true, OrRenew: true})
	if err != nil || got.ID != rec.ID {
		t.Fatalf("a preparing record held by a live creator was taken over: %v %v", got.ID, err)
	}
}

// Expire of an abandoned preparing record succeeds instead of answering busy,
// and ends the lease so the name is free.
func TestExpireAbandonedPreparing(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "n", Owner: "o", Detach: true})
	abandonPreparing(t, e, rec)

	if _, err := e.m.Expire(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if w, _ := e.worktreeOf(rec.ID); w.Lease != nil {
		t.Errorf("lease still held after expire: %+v", w.Lease)
	}
}

// Expire of a preparing record a live command holds is still busy.
func TestExpireLivePreparingStaysBusy(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "n", Owner: "o", Detach: true})
	abandonPreparing(t, e, rec)
	rel, err := e.m.Store.HoldOp(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	_, err = e.m.Expire(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)})
	_ = wantErr(t, err, "busy", 9)
}
