package feed

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/store"
)

// countingStore wraps nothing: it counts the rows the feed reads by scanning
// through a Config.Store hook is not available, so the tests read the log
// through the store's own ChangesAfter after pruning to prove behaviour instead.

func (r *rig) fillLog(n int) {
	r.t.Helper()
	err := r.st.InTx(context.Background(), func(tx *store.Tx) error {
		for i := 0; i < n; i++ {
			if _, err := tx.AppendChange(context.Background(), store.ChangeRow{
				Kind: entityKind, ID: refA, Version: 1, Kinds: []string{kindContent}, Origin: "refresh", At: r.clk.Now(), Watched: true,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		r.t.Fatal(err)
	}
}

// A repeated Positions call over a large retained log does not scan it: the
// second call reads only rows appended since, and stays correct.
func TestPositionsDoesNotRescanTheRetainedLog(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.poll(viewAll, "a", "mine")
	r.fillLog(20000)
	if ps, err := r.f.Positions(ctx); err != nil || ps[0].LagRows != 20000 {
		t.Fatalf("first = %+v, %v", ps, err)
	}
	// Remove the rows from the store behind the cache's back: a call that
	// rescanned the log would now count none of them.
	if _, err := r.st.PruneChangesBefore(ctx, r.clk.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(time.Minute)
	r.plain(refA)
	ps, err := r.f.Positions(ctx)
	if err != nil || ps[0].LagRows != 20001 {
		t.Fatalf("second = %+v, %v (cached lag plus the one new row)", ps, err)
	}
}

func TestPositionsRecomputesAfterAPruneOrAMemberChange(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.poll(viewAll, "a", "mine")
	r.plain(refA)
	r.clk.Advance(time.Hour)
	r.plain(refA)
	if ps, _ := r.f.Positions(ctx); ps[0].LagRows != 2 {
		t.Fatalf("before prune = %+v", ps)
	}
	r.clk.Advance(8 * day)
	r.poll(viewAll, "a", "mine") // keep the cursor fresh
	r.clk.Advance(8 * day)
	r.poll(viewAll, "a", "mine")
	if rows, _, err := r.f.Prune(ctx); err != nil || rows != 2 {
		t.Fatalf("prune = %d, %v", rows, err)
	}
	if ps, _ := r.f.Positions(ctx); ps[0].LagRows != 0 {
		t.Fatalf("after prune = %+v", ps)
	}
	r.plain(refB)
	if ps, _ := r.f.Positions(ctx); ps[0].LagRows != 0 {
		t.Fatalf("refB is not a member of mine: %+v", ps)
	}
	r.q.set("mine", true, refA, refB)
	if ps, _ := r.f.Positions(ctx); ps[0].LagRows != 1 {
		t.Fatalf("after a member change = %+v", ps)
	}
}
