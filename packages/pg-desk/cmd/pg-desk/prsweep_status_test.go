package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// Tests of the PR age sweep's recorded last outcome and its `pg-desk status`
// line (docs/behavior/pg-desk/changes.md, "PR age sweep for open anchors").

func TestRunPRSweepRecordsLastOutcomeAndStatusPrintsIt(t *testing.T) {
	withPRSweepClock(t)
	withReleaseVersion(t)
	rs := newRIStore(t)
	seedAnchoredPR(t, rs, 1, prSweepNow.Add(-config.DefaultSweepMaxAge-time.Hour))
	h := &fakeHydrator{err: fmt.Errorf("pg-connector [pr show]: exit 1: unavailable: 502")}
	withFakeHydrator(t, h)

	if out := statusOut(t); !strings.Contains(out, "last pr sweep: never\n") {
		t.Errorf("before any sweep:\n%s", out)
	}
	st, err := store.Open(rs.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	cmd, _ := newCatchUpCmd(context.Background())
	runPRSweep(cmd, st, prSweepNow)

	run, found, err := st.LastPRSweepRun(context.Background())
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if run.At != "2026-11-10T12:00:00Z" || run.Selected != 1 || run.Failed != 1 || run.Refreshed != 0 || run.Announced != 0 ||
		!strings.Contains(run.FirstError, "unavailable: 502") {
		t.Errorf("run = %+v", run)
	}
	want := `last pr sweep: 2026-11-10T12:00:00Z: selected 1, refreshed 0, announced 0, failed 1, stopped by "", first error: start_failed: pg-connector [pr show]: exit 1: unavailable: 502` + "\n"
	if out := statusOut(t); !strings.Contains(out, want) {
		t.Errorf("status lacks %q:\n%s", want, out)
	}
}

// An idle pass records nothing, so the line keeps describing the last pass
// that did work; the first error is truncated.
func TestRecordPRSweepRunSkipsIdleAndTruncates(t *testing.T) {
	rs := newRIStore(t)
	ctx := context.Background()
	if wrote, err := rs.seed.RecordPRSweepRun(ctx, store.PRSweepRun{At: "t"}); err != nil || wrote {
		t.Fatalf("idle: wrote=%v err=%v", wrote, err)
	}
	long := strings.Repeat("x", store.PRSweepErrorMax+50)
	if wrote, err := rs.seed.RecordPRSweepRun(ctx, store.PRSweepRun{At: "t", Selected: 1, Failed: 1, FirstError: long}); err != nil || !wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	run, _, _ := rs.seed.LastPRSweepRun(ctx)
	if len([]rune(run.FirstError)) != store.PRSweepErrorMax+3 || !strings.HasSuffix(run.FirstError, "...") {
		t.Errorf("first error len %d", len(run.FirstError))
	}
	if wrote, _ := rs.seed.RecordPRSweepRun(ctx, store.PRSweepRun{At: "t2"}); wrote {
		t.Error("idle pass overwrote the record")
	}
	if run, _, _ := rs.seed.LastPRSweepRun(ctx); run.At != "t" {
		t.Errorf("record = %+v", run)
	}
}
