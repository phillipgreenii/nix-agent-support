package hygiene

import (
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// The orphan reconcile of a close-or-triage session runs the completion check on
// the bead first, then applies the end fallback or the counted deferral the lost
// handler would have applied; a finished bead is left untouched.

func triageOrphanBead(status, extra string) string {
	return `{"id":"zr-w","status":"` + status + `","labels":["escalated","agent-support"]` + extra + `}`
}

func runTriageOrphan(t *testing.T, issue string) *orphanHarness {
	t.Helper()
	h := newOrphanHarness(t, orphanRow(ccpool.StateIdle))
	h.bd.Issues["zr-w"] = issue
	if r, _ := h.run(orphanRole(roles.CloseOrTriage, 0)); r != 1 {
		t.Fatalf("the session must still be reclaimed; reclaimed=%d", r)
	}
	return h
}

func TestReclaimIdleOrphan_triageNotDoneGetsEndFallback(t *testing.T) {
	h := runTriageOrphan(t, triageOrphanBead("open", ""))
	w := h.bd.Writes()
	if len(w) != 2 || !strings.Contains(w[0], "update zr-w --status open --defer="+dtest.OrphanNowT.Add(6*time.Hour).UTC().Format(time.RFC3339)) ||
		!strings.Contains(w[0], "pg_router_triage_waits=1") || !strings.Contains(w[0], "pg_router_triage_counted_session="+orphanID) ||
		!strings.HasSuffix(w[0], "--if-status open --if-assignee ") {
		t.Errorf("a not-done triage orphan is deferred once by the handler, counted for its session; writes=%v", w)
	}
}

func TestReclaimIdleOrphan_triageDeferredByTriagerIsCountedAndClamped(t *testing.T) {
	soon := dtest.OrphanNowT.Add(time.Minute).UTC().Format(time.RFC3339)
	h := runTriageOrphan(t, triageOrphanBead("deferred", `,"defer_until":"`+soon+`"`))
	w := h.bd.Writes()
	want := "--status open --defer=" + dtest.OrphanNowT.Add(10*time.Minute).UTC().Format(time.RFC3339)
	if len(w) != 2 || !strings.Contains(w[0], want) || !strings.Contains(w[0], "pg_router_triage_waits=1") ||
		!strings.Contains(w[0], "pg_router_triage_counted_session="+orphanID) {
		t.Errorf("a triager deferral gets the counted increment and the minimum-wait clamp (%s); writes=%v", want, w)
	}
}

func TestReclaimIdleOrphan_triageDeferralAlreadyCountedForSessionIsNotCountedAgain(t *testing.T) {
	later := dtest.OrphanNowT.Add(time.Hour).UTC().Format(time.RFC3339)
	h := runTriageOrphan(t, triageOrphanBead("deferred",
		`,"defer_until":"`+later+`","metadata":{"pg_router_triage_waits":1,"pg_router_triage_counted_session":"`+orphanID+`"}`))
	if w := h.bd.Writes(); len(w) != 0 {
		t.Errorf("finishWait already counted this session's wait; writes=%v", w)
	}
}

func TestReclaimIdleOrphan_triageFinishedBeadsAreUntouched(t *testing.T) {
	cases := map[string]string{
		"closed":        `{"id":"zr-w","status":"closed","labels":["escalated"]}`,
		"de-escalated":  `{"id":"zr-w","status":"open","labels":["agent-support"]}`,
		"blocked":       triageOrphanBead("open", `,"dependencies":[{"id":"x","status":"open","dependency_type":"blocks"}]`),
		"human handoff": `{"id":"zr-w","status":"open","labels":["human","attention"]}`,
	}
	for name, issue := range cases {
		t.Run(name, func(t *testing.T) {
			h := runTriageOrphan(t, issue)
			if w := h.bd.Writes(); len(w) != 0 {
				t.Errorf("a finished triage leaves the bead untouched; writes=%v", w)
			}
		})
	}
}
