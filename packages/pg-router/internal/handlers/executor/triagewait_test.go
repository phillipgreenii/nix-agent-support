package executor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// close-or-triage end fallback (INV-CCH-45): every end that leaves the bead
// without a guaranteed-return state is settled by ONE guarded deferral in
// finishWait; on_failure and on_death never run for a triager.

// staleGuard is bd's refusal when a --if-status/--if-assignee guard no longer
// holds (exit 13).
type staleGuard struct{}

func (staleGuard) Error() string { return "exit status 13" }
func (staleGuard) ExitCode() int { return 13 }

func triageFinish(t *testing.T, bd *dtest.ScriptBD, werr error) {
	t.Helper()
	_ = triageFinishErr(t, bd, werr)
}

func triageFinishErr(t *testing.T, bd *dtest.ScriptBD, werr error) error {
	t.Helper()
	cfg := fastCfg()
	e := newExec(&dtest.FakeCC{ListSeq: [][]ccpool.Session{{{ExternalID: triSession, Live: false, State: ccpool.StateIdle}}}}, bd, cfg)
	d := DispatchContext{Role: triagerRole(cfg), Item: item.Item{ID: triBead}}
	res, err := e.finishWait(context.Background(), d.Role.CCPool, d, triSession, "", werr)
	// A settled end is not a failure: it reports no failure verb. The only
	// verb a completed dispatch may owe is the result verb, which is no-op here
	// because the test reads no end observation.
	if vs := verbsOf(res); len(vs) > 1 || (len(vs) == 1 && vs[0] != participant.NoOp) {
		t.Errorf("a settled triage end reports no failure verb; actions=%v", vs)
	}
	return err
}

func escalatedBead(status string) *dtest.ScriptBD {
	return &dtest.ScriptBD{
		StatusSeq: map[string][]string{triBead: {status}},
		Labels:    map[string][]string{triBead: {"escalated", "agent-support"}},
	}
}

func triageWrites(bd *dtest.ScriptBD) []string {
	var out []string
	for _, u := range bd.Updates {
		if strings.Contains(u, "--defer") || strings.Contains(u, "pg_router_triage") {
			out = append(out, u)
		}
	}
	return out
}

func TestTriageFallback_everyEndKindDefersOnceThenComments(t *testing.T) {
	for _, kind := range []string{"session ended", "deadline (not complete within 1h0m0s)", "session ended (api-auth)", "pool eviction (cap_eviction)"} {
		t.Run(kind, func(t *testing.T) {
			bd := escalatedBead("open")
			err := triageFinishErr(t, bd, &triageNotSettled{beadID: triBead, kind: kind})
			if err != nil {
				t.Fatalf("a settled end returns no error, got %v", err)
			}
			if len(bd.Updates) != 1 {
				t.Fatalf("want exactly one update (no on_failure), got %v", bd.Updates)
			}
			u := bd.Updates[0]
			for _, want := range []string{"update " + triBead, "--status open --defer=1970-01-01T06:00:00Z", "--set-metadata pg_router_triage_waits=1", "--set-metadata pg_router_triage_last_at=1970-01-01T00:00:00Z"} {
				if !strings.Contains(u, want) {
					t.Errorf("update %q lacks %q", u, want)
				}
			}
			if !strings.HasSuffix(u, "--if-status open --if-assignee ") {
				t.Errorf("update must be guarded on the observed status and no assignee: %q", u)
			}
			if len(bd.Comments) != 1 || !strings.Contains(bd.Comments[0], "triage ended without a guaranteed-return state ("+kind+"); deferred 6h0m0s by the handler, wait 1 of 3") {
				t.Errorf("comments=%v", bd.Comments)
			}
		})
	}
}

func TestTriageFallback_pastDeferredIsWaitableAndGuardsOnDeferred(t *testing.T) {
	bd := escalatedBead("deferred")
	bd.DeferUntil = map[string]string{triBead: "1969-12-31T00:00:00Z"}
	triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
	if len(bd.Updates) != 1 || !strings.HasSuffix(bd.Updates[0], "--if-status deferred --if-assignee ") {
		t.Errorf("a deferred bead with a past defer_until is waitable; updates=%v", bd.Updates)
	}
}

func TestTriageFallback_exemptDeathDefersWithoutCounting(t *testing.T) {
	bd := escalatedBead("open")
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 2}}
	triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended (api-rate-limit)", exempt: true})
	if len(bd.Updates) != 1 || strings.Contains(bd.Updates[0], beads.MetaTriageWaits) || strings.Contains(bd.Updates[0], beads.MetaTriageLastAt) || !strings.Contains(bd.Updates[0], "--defer=") {
		t.Errorf("an exempt death defers without touching the counter or the clock; updates=%v", bd.Updates)
	}
	if len(bd.Comments) != 1 || !strings.Contains(bd.Comments[0], "not counted, 2 of 3 waits used") {
		t.Errorf("comments=%v", bd.Comments)
	}
}

func TestTriageFallback_counterIncrementsFromMetadata(t *testing.T) {
	bd := escalatedBead("open")
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 2}}
	triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
	if len(bd.Updates) != 1 || !strings.Contains(bd.Updates[0], "pg_router_triage_waits=3") {
		t.Errorf("updates=%v", bd.Updates)
	}
	if !strings.Contains(bd.Comments[0], "wait 3 of 3") {
		t.Errorf("comments=%v", bd.Comments)
	}
}

func TestTriageFallback_fourthCountedWaitHandsToOperator(t *testing.T) {
	for _, status := range []string{"open", "deferred"} {
		t.Run(status, func(t *testing.T) {
			bd := escalatedBead(status)
			bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 3}}
			if status == "deferred" {
				bd.DeferUntil = map[string]string{triBead: "1969-12-31T00:00:00Z"}
			}
			triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "deadline (x)"})
			if len(bd.Updates) != 1 {
				t.Fatalf("updates=%v", bd.Updates)
			}
			u := bd.Updates[0]
			for _, want := range []string{"--add-label human", "--add-label attention", "--remove-label escalated", "--defer= ", "--set-metadata pg_router_triage_waits=0", "--if-status " + status} {
				if !strings.Contains(u+" ", want) {
					t.Errorf("hand-off %q lacks %q", u, want)
				}
			}
			if hasStatusOpen := strings.Contains(u, "--status open"); hasStatusOpen != (status == "deferred") {
				t.Errorf("--status open must be present iff the bead was deferred: %q", u)
			}
			if len(bd.Comments) != 1 || !strings.Contains(bd.Comments[0], "already waited 3 times (limit 3)") {
				t.Errorf("comments=%v", bd.Comments)
			}
		})
	}
}

func TestTriageFallback_exemptEndNeverHandsOff(t *testing.T) {
	bd := escalatedBead("open")
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 3}}
	triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended (api-transient)", exempt: true})
	if hasUpdateContaining(bd, "human") {
		t.Errorf("an uncounted wait must not hand off; updates=%v", bd.Updates)
	}
}

func TestTriageFallback_notWaitableWritesNothing(t *testing.T) {
	for name, bd := range map[string]*dtest.ScriptBD{
		"closed": escalatedBead("closed"),
		"held": func() *dtest.ScriptBD {
			b := escalatedBead("open")
			b.AssigneeSeq = map[string][]string{triBead: {"someone"}}
			return b
		}(),
		"in_progress": escalatedBead("in_progress"),
		"future-deferred": func() *dtest.ScriptBD {
			b := escalatedBead("deferred")
			b.DeferUntil = map[string]string{triBead: "2099-01-01T00:00:00Z"}
			return b
		}(),
		"de-escalated": {StatusSeq: map[string][]string{triBead: {"open"}}, Labels: map[string][]string{triBead: {"agent-support"}}},
		"human-family": {StatusSeq: map[string][]string{triBead: {"open"}}, Labels: map[string][]string{triBead: {"escalated", "attention"}}},
		"human":        {StatusSeq: map[string][]string{triBead: {"open"}}, Labels: map[string][]string{triBead: {"escalated", "human"}}},
	} {
		t.Run(name, func(t *testing.T) {
			triageFinish(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
			if len(bd.Updates) != 0 || len(bd.Comments) != 0 {
				t.Errorf("no write and no comment expected; updates=%v comments=%v", bd.Updates, bd.Comments)
			}
		})
	}
}

func TestTriageFallback_guardMismatchWritesNoComment(t *testing.T) {
	bd := escalatedBead("open")
	bd.UpdateErr = staleGuard{}
	err := triageFinishErr(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
	if err != nil {
		t.Errorf("a stale guard is a lost race, not an error: %v", err)
	}
	if len(bd.Comments) != 0 {
		t.Errorf("no comment after a refused write; comments=%v", bd.Comments)
	}
}

func TestTriageFallback_writeFailureSurfacesAndWritesNoComment(t *testing.T) {
	bd := escalatedBead("open")
	bd.UpdateErr = context.DeadlineExceeded
	err := triageFinishErr(t, bd, &triageNotSettled{beadID: triBead, kind: "session ended"})
	if err == nil {
		t.Error("a failed write must surface")
	}
	if len(bd.Comments) != 0 {
		t.Errorf("comments=%v", bd.Comments)
	}
}

func TestTriageFallback_supersededWritesNothing(t *testing.T) {
	bd := escalatedBead("open")
	cfg := fastCfg()
	e := newExec(&dtest.FakeCC{}, bd, cfg)
	e.superseded.Store(true)
	d := DispatchContext{Role: triagerRole(cfg), Item: item.Item{ID: triBead}}
	if _, err := e.finishWait(context.Background(), d.Role.CCPool, d, triSession, "", &triageNotSettled{beadID: triBead, kind: "x"}); err == nil {
		t.Error("a superseded dispatch reports ErrSuperseded")
	}
	if len(bd.Updates) != 0 || len(bd.Comments) != 0 {
		t.Errorf("updates=%v comments=%v", bd.Updates, bd.Comments)
	}
}

// waitDone ends a pool-evicted triager as not settled, with the eviction named and
// the eviction strike label untouched.
func TestWaitDone_triagerPoolEvictionIsNotSettled(t *testing.T) {
	cfg := fastCfg()
	bd := escalatedBead("open")
	row := ccpool.Session{ExternalID: triSession, Live: false, State: ccpool.StateWorking, CloseReason: "cap_eviction"}
	e := newExec(&dtest.FakeCC{ListSeq: [][]ccpool.Session{{row}}}, bd, cfg)
	d := DispatchContext{Role: triagerRole(cfg), Item: item.Item{ID: triBead}}
	err := e.waitDone(context.Background(), nil, d, triSession)
	var ns *triageNotSettled
	if !asNotSettled(err, &ns) || !strings.HasPrefix(ns.kind, "pool eviction") || ns.exempt {
		t.Fatalf("got %v", err)
	}
	if len(bd.Updates) != 0 {
		t.Errorf("waitDone writes nothing for a triager; updates=%v", bd.Updates)
	}
}

func asNotSettled(err error, out **triageNotSettled) bool {
	ns, ok := err.(*triageNotSettled)
	*out = ns
	return ok
}

func TestTriageSettled_triagerDeferralCountsAndClampsToMinWait(t *testing.T) {
	bd := escalatedBead("deferred")
	bd.DeferUntil = map[string]string{triBead: "1970-01-01T00:01:00Z"} // 1m, shorter than the 10m minimum
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 1}}
	triageFinish(t, bd, nil)
	w := triageWrites(bd)
	if len(w) != 1 {
		t.Fatalf("want one counting update, got %v", bd.Updates)
	}
	for _, want := range []string{"--status open --defer=1970-01-01T00:10:00Z", "pg_router_triage_waits=2", "pg_router_triage_last_at=", "--if-status deferred --if-assignee "} {
		if !strings.Contains(w[0], want) {
			t.Errorf("update %q lacks %q", w[0], want)
		}
	}
	if len(bd.Comments) != 1 || !strings.Contains(bd.Comments[0], "wait 2 of 3") {
		t.Errorf("comments=%v", bd.Comments)
	}
}

func TestTriageSettled_longTriagerDeferralKeepsItsTime(t *testing.T) {
	bd := escalatedBead("deferred")
	bd.DeferUntil = map[string]string{triBead: "2099-01-01T00:00:00Z"}
	triageFinish(t, bd, nil)
	w := triageWrites(bd)
	if len(w) != 1 || !strings.Contains(w[0], "--status open --defer=2099-01-01T00:00:00Z") || !strings.Contains(w[0], "pg_router_triage_waits=1") {
		t.Errorf("updates=%v", bd.Updates)
	}
}

func TestTriageSettled_triagerDeferralAtLimitHandsOff(t *testing.T) {
	bd := escalatedBead("deferred")
	bd.DeferUntil = map[string]string{triBead: "2099-01-01T00:00:00Z"}
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 3}}
	triageFinish(t, bd, nil)
	w := triageWrites(bd)
	if len(w) != 1 || !strings.Contains(w[0], "--add-label human") || !strings.Contains(w[0], "--status open") || !strings.Contains(w[0], "--defer= ") {
		t.Errorf("the 4th counted wait hands off and clears the deferral; updates=%v", bd.Updates)
	}
}

func TestTriageSettled_blockIsNotCounted(t *testing.T) {
	bd := escalatedBead("open")
	bd.BlockerStatus = map[string]string{triBead: "open"}
	bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 2}}
	triageFinish(t, bd, nil)
	if w := triageWrites(bd); len(w) != 0 || len(bd.Comments) != 0 {
		t.Errorf("a block is not a wait; updates=%v comments=%v", bd.Updates, bd.Comments)
	}
}

func TestTriageSettled_closeAndDeescalateResetTheCounter(t *testing.T) {
	for name, bd := range map[string]*dtest.ScriptBD{
		"closed":       {StatusSeq: map[string][]string{triBead: {"closed"}}, Labels: map[string][]string{triBead: {"escalated"}}},
		"de-escalated": {StatusSeq: map[string][]string{triBead: {"open"}}, Labels: map[string][]string{triBead: {"human", "attention"}}},
	} {
		t.Run(name, func(t *testing.T) {
			bd.Metadata = map[string]map[string]any{triBead: {beads.MetaTriageWaits: 2}}
			triageFinish(t, bd, nil)
			if !dtest.HasUpdate(bd, "update "+triBead+" --set-metadata pg_router_triage_waits=0") {
				t.Errorf("updates=%v", bd.Updates)
			}
		})
	}
	// Nothing to reset when the counter is already zero.
	bd := &dtest.ScriptBD{StatusSeq: map[string][]string{triBead: {"closed"}}}
	triageFinish(t, bd, nil)
	if w := triageWrites(bd); len(w) != 0 {
		t.Errorf("updates=%v", bd.Updates)
	}
}

func TestTriageLaunch_stampsClockForTriageOnly(t *testing.T) {
	cfg := fastCfg()
	bd := &dtest.ScriptBD{}
	e := newExec(&dtest.FakeCC{}, bd, cfg)
	e.stampTriageLaunch(context.Background(), triagerRole(cfg).CCPool, triBead)
	if !dtest.HasUpdate(bd, "update "+triBead+" --set-metadata pg_router_triage_last_at="+time.Unix(0, 0).UTC().Format(time.RFC3339)) {
		t.Errorf("updates=%v", bd.Updates)
	}
	bd2 := &dtest.ScriptBD{}
	e2 := newExec(&dtest.FakeCC{}, bd2, cfg)
	e2.stampTriageLaunch(context.Background(), workerRole(cfg).CCPool, triBead)
	if len(bd2.Updates) != 0 {
		t.Errorf("only close-or-triage stamps the clock; updates=%v", bd2.Updates)
	}
}

func TestTriageRoleConfigDefaults(t *testing.T) {
	cc := &roles.CCPoolConfig{}
	if cc.WaitFallbackOr() != 6*time.Hour || cc.MinWaitOr() != 10*time.Minute || cc.MaxWaitsOr() != 3 {
		t.Errorf("defaults: %v %v %v", cc.WaitFallbackOr(), cc.MinWaitOr(), cc.MaxWaitsOr())
	}
	cc = &roles.CCPoolConfig{WaitFallback: time.Hour, MinWait: time.Minute, MaxWaits: 5}
	if cc.WaitFallbackOr() != time.Hour || cc.MinWaitOr() != time.Minute || cc.MaxWaitsOr() != 5 {
		t.Errorf("explicit: %v %v %v", cc.WaitFallbackOr(), cc.MinWaitOr(), cc.MaxWaitsOr())
	}
}
