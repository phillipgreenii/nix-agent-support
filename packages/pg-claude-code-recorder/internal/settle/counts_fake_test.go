package settle_test

import (
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// Moved from the real harness to the fake world: the reconciliation reads the
// counts only through the ports, so the Settler runs in event mode over the
// fake world with no Store, Copier or Parser.

// A stage change no event caused (a row written behind the settler's back) is
// found by the reconciliation and metered as rescued, and the kept counts follow.
func TestReconcileMetersARescuedSession(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	counter := func(name string) float64 {
		v, _ := e.obs.Reg.Counter(name, nil)
		return v
	}
	e.tick(t)
	if got := counter(obs.MSettleReconcileRescued); got != 0 {
		t.Fatalf("rescued %v at start", got)
	}
	e.clk.Advance(24*time.Hour + time.Minute)
	// No Wake: the due deadline passed unnoticed, the reconciliation settles it.
	e.tick(t)
	row, ok, err := e.world.Stage(orderSess)
	if err != nil || !ok || row.Stage != settle.StageSettled {
		t.Fatalf("stage %+v (ok %v, err %v), want settled", row, ok, err)
	}
	if got := counter(obs.MSettleReconcileRescued); got != 1 {
		t.Fatalf("settle_reconcile_rescued_total = %v, want 1", got)
	}
	if got := counter(obs.MSettleCountsDrift); got != 0 {
		t.Fatalf("a rescued settle is not drift, got %v", got)
	}
}
