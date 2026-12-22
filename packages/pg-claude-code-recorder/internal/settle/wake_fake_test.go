package settle_test

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// Moved from the real harness to the fake world: Wake skips the removal-gauge
// refresh when the Settler has no Store, so these tests drive it over the fake
// world with no Store, Copier or Parser.

func fakeWakes(e *fakeEnv, reason string) float64 {
	v, _ := e.obs.Reg.Counter(obs.MSettleWakes, map[string]string{"reason": reason})
	return v
}

// Each reason label is incremented by its own trigger.
func TestWakeReasonsAreCountedByTheirOwnTrigger(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	e.tick(t) // reconcile
	if got := fakeWakes(e, "reconcile"); got != 1 {
		t.Fatalf("reconcile %v after one Tick, want 1", got)
	}
	want := map[string]float64{"reconcile": 1}
	check := func(step string) {
		t.Helper()
		for _, r := range []string{"dirty", "due", "reconcile", "poll"} {
			if got := fakeWakes(e, r); got != want[r] {
				t.Fatalf("%s: wakes{%s} = %v, want %v", step, r, got, want[r])
			}
		}
	}
	wake := func() {
		t.Helper()
		if _, err := e.sett.Wake(e.clk.Now()); err != nil {
			t.Fatal(err)
		}
	}
	e.sett.TakeDirty()
	wake() // nothing happened: the poll
	want["poll"]++
	check("idle wake")

	e.sett.Dirty(orderFile, orderOffset+9) // a write the ingest reported
	wake()
	want["dirty"]++
	check("a write")

	e.clk.Advance(24*time.Hour + time.Minute) // the quiet deadline passes
	wake()
	want["due"]++
	check("a deadline")
	row, ok, err := e.world.Stage(orderSess)
	if err != nil || !ok || row.Stage != settle.StageSettled {
		t.Fatalf("stage %+v (ok %v, err %v), want settled by the due wake", row, ok, err)
	}
}

// A wake that queues for the run lock reports the wait in its phases, apart
// from the work phases, so a slow wake shows whether it waited or worked.
func TestWakeReportsRunLockWaitInPhases(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	e.tick(t) // the reconciliation
	unlock := settle.LockRunWait(e.sett, "test_hold")
	done := make(chan error)
	go func() {
		_, err := e.sett.Wake(e.clk.Now())
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if ph := e.sett.LastPhases(); ph.LockWait < 10*time.Millisecond {
		t.Fatalf("wake lock wait %v, want at least the time the lock was held", ph.LockWait)
	}
	// A wake that finds the lock free reports no wait.
	if _, err := e.sett.Wake(e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if ph := e.sett.LastPhases(); ph.LockWait > 5*time.Millisecond {
		t.Fatalf("uncontended wake lock wait %v", ph.LockWait)
	}
}

// An event-driven Wake examines nothing once the context is done.
func TestWakeStopsBeforeEvaluatingWhenContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) {
		c.Mode = settle.ModeEvent
		c.Ctx = ctx
	})
	e.tick(t) // reconcile seeds the wake state
	e.sett.TakeDirty()
	e.sett.Dirty(orderFile, orderOffset+9)
	cancel()
	st, err := e.sett.Wake(e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st.Examined != 0 {
		t.Fatalf("Wake examined %d Conversations under a cancelled context, want 0", st.Examined)
	}
}
