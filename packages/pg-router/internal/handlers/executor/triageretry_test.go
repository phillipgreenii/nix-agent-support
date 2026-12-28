package executor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
)

// The close-or-triage send fallback, the retry bound and the idempotent counters
// (INV-CCH-45): a dispatch that never reached a model turn defers the bead
// uncounted, a bounded number of times.

func triageDispatchErr(t *testing.T, cc *dtest.FakeCC, bd *dtest.ScriptBD) error {
	t.Helper()
	cfg := fastCfg()
	d := DispatchContext{Role: triagerRole(cfg), Item: item.Item{ID: triBead}}
	deps := newExec(cc, bd, cfg).deps
	deps.ExternalID = triSession
	deps.Git = &dtest.NoopGit{}
	deps.GitOpener = (&dtest.NoopGitOpener{}).Open
	_, err := ccpoolExecutor{}.Dispatch(context.Background(), d, deps)
	return err
}

func sendFailureCC(sendErr error) *dtest.FakeCC {
	return &dtest.FakeCC{SendErr: sendErr, ListSeq: [][]ccpool.Session{{{ExternalID: triSession, Live: true, State: ccpool.StateReady}}}}
}

func TestTriageSendFallback_realSendFailuresDeferUncounted(t *testing.T) {
	for name, sendErr := range map[string]error{
		"not ingested": ccpool.ErrPromptNotIngested,
		"send error":   errors.New("ccpool send: boom"),
	} {
		t.Run(name, func(t *testing.T) {
			bd := escalatedBead("open")
			if err := triageDispatchErr(t, sendFailureCC(sendErr), bd); err == nil {
				t.Fatal("a failed send still fails the dispatch, so the router retries")
			}
			w := dispatchWrites(bd)
			if len(w) != 1 {
				t.Fatalf("want one deferral, got updates=%v", bd.Updates)
			}
			for _, want := range []string{"--status open --defer=1970-01-01T00:30:00Z", "--set-metadata pg_router_triage_retries=1", "--set-metadata pg_router_triage_counted_session=" + triSession, "--if-status open --if-assignee "} {
				if !strings.Contains(w[0]+" ", want) {
					t.Errorf("update %q lacks %q", w[0], want)
				}
			}
			for _, not := range []string{beads.MetaTriageWaits, beads.MetaTriageLastAt} {
				if strings.Contains(w[0], not) {
					t.Errorf("a send-failure defer is not a counted wait and stamps no clock: %q", w[0])
				}
			}
			if len(bd.Comments) != 1 || !strings.Contains(bd.Comments[0], "retry 1 of 24") {
				t.Errorf("comments=%v", bd.Comments)
			}
		})
	}
}

func TestTriageSendFallback_inFlightAndAbsorbWriteNothing(t *testing.T) {
	cfg := fastCfg()
	role := triagerRole(cfg)
	display := role.DisplayName(cfg.SessionPrefix, triBead)
	other := ccpool.Session{
		ExternalID: "att-1", Name: display, Live: true, State: ccpool.StateWorking,
		Meta: map[string]string{ccpool.MetaKeyEventID: "earlier-event"},
	}
	bd := escalatedBead("open")
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{other}}}
	err := triageDispatchErr(t, cc, bd)
	if !errors.Is(err, ErrSessionInFlight) {
		t.Fatalf("err = %v, want ErrSessionInFlight", err)
	}
	if len(bd.Updates)+len(bd.Comments) != 0 {
		t.Errorf("a redundant event must never defer a bead under a live session; updates=%v comments=%v", bd.Updates, bd.Comments)
	}
}

func TestTriageSendFallback_nonTriageRolesAreUntouched(t *testing.T) {
	bd := heldBD()
	cc := &dtest.FakeCC{SendErr: errors.New("boom"), ListSeq: [][]ccpool.Session{{{ExternalID: heldByActor, Live: true, State: ccpool.StateReady}}}}
	_, _ = dispatchWorker(t, cc, bd, fastCfg(), heldByActor)
	for _, u := range bd.Updates {
		if strings.Contains(u, "--defer") || strings.Contains(u, "pg_router_triage") {
			t.Errorf("a worker's failed send writes no triage state: %q", u)
		}
	}
}

func TestTriageSendFallback_notWaitableWritesNothing(t *testing.T) {
	bd := escalatedBead("closed")
	_ = triageDispatchErr(t, sendFailureCC(errors.New("boom")), bd)
	if len(dispatchWrites(bd)) != 0 || len(bd.Comments) != 0 {
		t.Errorf("updates=%v comments=%v", bd.Updates, bd.Comments)
	}
}

// dispatchWrites is the triage writes of a launched dispatch other than the
// launch-time clock stamp, which is not part of the fallback.
func dispatchWrites(bd *dtest.ScriptBD) []string {
	var out []string
	for _, u := range triageWrites(bd) {
		if !strings.HasPrefix(u, "update "+triBead+" --set-metadata "+beads.MetaTriageLastAt+"=") || strings.Contains(u, "--defer") {
			out = append(out, u)
		}
	}
	return out
}

func TestTriageRetries_incrementsFromMetadataAndHandsOffPastTheBound(t *testing.T) {
	bd := escalatedBead("open")
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageRetries: 23}}
	_ = triageDispatchErr(t, sendFailureCC(errors.New("boom")), bd)
	if w := dispatchWrites(bd); len(w) != 1 || !strings.Contains(w[0], "pg_router_triage_retries=24") || strings.Contains(w[0], "--add-label human") {
		t.Fatalf("the 24th retry is still a defer; updates=%v", bd.Updates)
	}

	bd = escalatedBead("deferred")
	bd.DeferUntil = map[string]string{triBead: "1969-12-31T00:00:00Z"}
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageRetries: 24, beads.MetaTriageWaits: 1}}
	_ = triageDispatchErr(t, sendFailureCC(errors.New("boom")), bd)
	w := dispatchWrites(bd)
	if len(w) != 1 {
		t.Fatalf("updates=%v", bd.Updates)
	}
	for _, want := range []string{
		"--add-label human", "--add-label attention", "--add-label stale-escalation", "--remove-label escalated", "--defer= ",
		"--set-metadata pg_router_triage_waits=0", "--set-metadata pg_router_triage_retries=0", "--status open", "--if-status deferred",
	} {
		if !strings.Contains(w[0]+" ", want) {
			t.Errorf("hand-off %q lacks %q", w[0], want)
		}
	}
	if len(bd.Comments) != 1 || !strings.Contains(bd.Comments[0], "deferred 24 times") {
		t.Errorf("comments=%v", bd.Comments)
	}
}

func TestTriageRetries_exemptDeathIncrementsAndDoesNotReset(t *testing.T) {
	bd := escalatedBead("open")
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageRetries: 2, beads.MetaTriageWaits: 1}}
	triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended (api-rate-limit)", exempt: true})
	if len(bd.Updates) != 1 || !strings.Contains(bd.Updates[0], "pg_router_triage_retries=3") || strings.Contains(bd.Updates[0], beads.MetaTriageWaits) {
		t.Errorf("an exempt death counts a retry and leaves the wait counter alone; updates=%v", bd.Updates)
	}
}

func TestTriageRetries_countedSettlesReset(t *testing.T) {
	retries := map[string]map[string]any{triBead: {beads.MetaTriageRetries: 5}}
	t.Run("counted end fallback", func(t *testing.T) {
		bd := escalatedBead("open")
		bd.Metadata = retries
		triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
		if len(bd.Updates) != 1 || !strings.Contains(bd.Updates[0], "pg_router_triage_retries=0") {
			t.Errorf("updates=%v", bd.Updates)
		}
	})
	t.Run("triager deferral", func(t *testing.T) {
		bd := escalatedBead("deferred")
		bd.DeferUntil = map[string]string{triBead: "2099-01-01T00:00:00Z"}
		bd.Metadata = retries
		triageFinish(t, bd, nil)
		if w := triageWrites(bd); len(w) != 1 || !strings.Contains(w[0], "pg_router_triage_retries=0") {
			t.Errorf("updates=%v", bd.Updates)
		}
	})
	t.Run("block", func(t *testing.T) {
		bd := escalatedBead("open")
		bd.BlockerStatus = map[string]string{triBead: "open"}
		bd.Metadata = retries
		triageFinish(t, bd, nil)
		if !dtest.HasUpdate(bd, "update "+triBead+" --set-metadata pg_router_triage_retries=0") {
			t.Errorf("a block settles the dispatch and resets retries; updates=%v", bd.Updates)
		}
	})
	t.Run("closed and de-escalated", func(t *testing.T) {
		for name, bd := range map[string]*dtest.ScriptBD{
			"closed":       {StatusSeq: map[string][]string{triBead: {"closed"}}, Labels: map[string][]string{triBead: {"escalated"}}},
			"de-escalated": {StatusSeq: map[string][]string{triBead: {"open"}}, Labels: map[string][]string{triBead: {"human"}}},
		} {
			bd.Metadata = retries
			triageFinish(t, bd, nil)
			if !dtest.HasUpdate(bd, "update "+triBead+" --set-metadata pg_router_triage_retries=0") {
				t.Errorf("%s: updates=%v", name, bd.Updates)
			}
		}
	})
}

// finishWait and the orphan reconcile can both see one wait after a lease lapse;
// the counted-session mark makes the second a no-op.
func TestTriageCounters_incrementIsIdempotentPerSession(t *testing.T) {
	for name, finish := range map[string]func(*testing.T, *dtest.ScriptBD){
		"end fallback": func(t *testing.T, bd *dtest.ScriptBD) {
			triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
		},
		"triager deferral": func(t *testing.T, bd *dtest.ScriptBD) { triageFinish(t, bd, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			bd := escalatedBead("deferred")
			bd.DeferUntil = map[string]string{triBead: "1969-12-31T00:00:00Z"}
			if name == "triager deferral" {
				bd.DeferUntil = map[string]string{triBead: "2099-01-01T00:00:00Z"}
			}
			bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 1, beads.MetaTriageCountedSession: triSession}}
			finish(t, bd)
			if len(triageWrites(bd)) != 0 || len(bd.Comments) != 0 {
				t.Errorf("the session was already counted; updates=%v comments=%v", bd.Updates, bd.Comments)
			}
			bd = escalatedBead("deferred")
			bd.DeferUntil = map[string]string{triBead: "2099-01-01T00:00:00Z"}
			bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 1, beads.MetaTriageCountedSession: "an-earlier-session"}}
			if name == "end fallback" {
				bd.DeferUntil = map[string]string{triBead: "1969-12-31T00:00:00Z"}
			}
			finish(t, bd)
			if w := triageWrites(bd); len(w) != 1 || !strings.Contains(w[0], "pg_router_triage_waits=2") || !strings.Contains(w[0], "pg_router_triage_counted_session="+triSession) {
				t.Errorf("a different session counts and records itself; updates=%v", bd.Updates)
			}
		})
	}
}

func TestTriageDeclineFallback_defersAWaitableBead(t *testing.T) {
	cfg := fastCfg()
	bd := escalatedBead("open")
	d := DispatchContext{Role: triagerRole(cfg), Item: item.Item{ID: triBead}}
	TriageDeclineFallback(context.Background(), d, newExec(&dtest.FakeCC{}, bd, cfg).deps, SkipBeadHumanStripFailed)
	if w := triageWrites(bd); len(w) != 1 || !strings.Contains(w[0], "pg_router_triage_retries=1") || !strings.Contains(w[0], "--status open --defer=1970-01-01T00:30:00Z") {
		t.Errorf("updates=%v", bd.Updates)
	}
	// A bead carrying a human-family label (the strip-failed case) is not waitable.
	bd = &dtest.ScriptBD{StatusSeq: map[string][]string{triBead: {"open"}}, Labels: map[string][]string{triBead: {"escalated", "human"}}}
	TriageDeclineFallback(context.Background(), d, newExec(&dtest.FakeCC{}, bd, cfg).deps, SkipBeadHumanStripFailed)
	if len(bd.Updates) != 0 {
		t.Errorf("updates=%v", bd.Updates)
	}
	// A non-triage role is ignored.
	wd := DispatchContext{Role: workerRole(cfg), Item: item.Item{ID: triBead}}
	bd = escalatedBead("open")
	TriageDeclineFallback(context.Background(), wd, newExec(&dtest.FakeCC{}, bd, cfg).deps, "x")
	if len(bd.Updates) != 0 {
		t.Errorf("updates=%v", bd.Updates)
	}
}
