package settle_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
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

// Moved from the real harness: with no Store, Wake skips the removal-gauge
// refresh that reads the store directly, as Tick does, so a Wake runs over the
// fake world.

func fakeStageGauge(e *fakeEnv, stage string) float64 {
	v, _ := e.obs.Reg.Gauge(obs.MConversationsByStage, map[string]string{"stage": stage})
	return v
}

// A Wake over a world with no Store neither panics nor refreshes the removal
// gauges, and still keeps the stage gauges current.
func TestWakeWithNoStoreSkipsTheRemovalGaugeRefresh(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	e.tick(t)
	if _, err := e.sett.Wake(e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{obs.MRemovalBacklogConvs, obs.MRemovalBacklogBytes} {
		if v, _ := e.obs.Reg.Gauge(name, nil); v != 0 {
			t.Fatalf("gauge %s = %v after a Wake with no Store, want 0 (not refreshed)", name, v)
		}
	}
	if got := fakeStageGauge(e, settle.StageQuiet); got != 1 {
		t.Fatalf("quiet = %v after a wake, want 1", got)
	}
}

// A Wake publishes the stage gauges from the kept maps, and a stage change a
// wake makes moves the count.
func TestWakeKeepsTheStageGaugesCurrent(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	e.tick(t) // the reconciliation
	if got := fakeStageGauge(e, settle.StageQuiet); got != 1 {
		t.Fatalf("quiet = %v after the reconciliation, want 1", got)
	}
	e.clk.Advance(24*time.Hour + time.Minute)
	if _, err := e.sett.Wake(e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	row, ok, err := e.world.Stage(orderSess)
	if err != nil || !ok || row.Stage != settle.StageSettled {
		t.Fatalf("stage %+v (ok %v, err %v), want settled", row, ok, err)
	}
	if q, s := fakeStageGauge(e, settle.StageQuiet), fakeStageGauge(e, settle.StageSettled); q != 0 || s != 1 {
		t.Fatalf("quiet %v settled %v after the wake, want 0 and 1", q, s)
	}
	counts, _, ok := e.sett.LastCounts()
	if !ok || counts[settle.StageSettled] != 1 || counts[settle.StageQuiet] != 0 {
		t.Fatalf("LastCounts %v (ok %v) after the wake", counts, ok)
	}
}

// Corrupting a kept counter is detected by the next reconciliation, which logs
// once, meters it and heals the count; a later reconciliation is quiet.
func TestReconcileDetectsAndHealsDriftedCounts(t *testing.T) {
	var buf bytes.Buffer
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	e.obs.Log = slog.New(slog.NewTextHandler(&buf, nil))
	e.tick(t)
	if _, err := e.sett.Wake(e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	counter := func() float64 {
		v, _ := e.obs.Reg.Counter(obs.MSettleCountsDrift, nil)
		return v
	}
	if got := counter(); got != 0 {
		t.Fatalf("drift %v before any corruption", got)
	}
	settle.AddKeptCount(e.sett, settle.StageQuiet, 5)

	e.tick(t)
	if got := counter(); got != 1 {
		t.Fatalf("settle_counts_drift_total = %v, want 1", got)
	}
	if n := strings.Count(buf.String(), "settle_counts_drift"); n != 1 {
		t.Fatalf("%d drift log lines, want 1:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "quiet=6") || !strings.Contains(buf.String(), "quiet=1") {
		t.Fatalf("the warning does not carry both values:\n%s", buf.String())
	}
	if got := settle.KeptCounts(e.sett)[settle.StageQuiet]; got != 1 {
		t.Fatalf("kept quiet count %d after the reconciliation, want the healed 1", got)
	}
	if got := fakeStageGauge(e, settle.StageQuiet); got != 1 {
		t.Fatalf("quiet gauge %v, want 1", got)
	}
	e.tick(t)
	if got := counter(); got != 1 {
		t.Fatalf("drift counter %v after a clean reconciliation, want still 1", got)
	}
	if n := strings.Count(buf.String(), "settle_counts_drift"); n != 1 {
		t.Fatalf("%d drift log lines after a clean reconciliation, want 1", n)
	}
}

// A session with a persisted removed stage and no files is counted from its
// stage row, by the reconciliation and by a wake that touches it.
func TestRemovedSessionsWithNoFilesAreCountedFromStageRows(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Mode = settle.ModeEvent })
	const gone = "0a1b2c3d-0000-4000-8000-0000000000aa"
	if err := e.world.CommitRemoved(context.Background(), settle.RemovedCommit{Session: gone, At: orderT0}); err != nil {
		t.Fatal(err)
	}
	e.tick(t)
	if got := fakeStageGauge(e, "removed"); got != 1 {
		t.Fatalf("removed = %v after the reconciliation, want 1", got)
	}
	if got := settle.KeptCounts(e.sett)["removed"]; got != 1 {
		t.Fatalf("kept removed = %d, want 1", got)
	}
	if _, err := e.sett.Wake(e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if got := fakeStageGauge(e, "removed"); got != 1 {
		t.Fatalf("removed = %v after a wake, want 1", got)
	}
}
