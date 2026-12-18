package hygiene

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// A working orphan whose process is gone (ccpool row live=false), for instance
// after a host reboot, is reclaimed at once and never budget-stopped
// (INV-CCH-18, dead orphan).

func deadRow(state ccpool.SessionState) ccpool.Session {
	s := orphanRow(state)
	s.Live = false
	return s
}

var deadStates = []ccpool.SessionState{ccpool.StateStarting, ccpool.StateReady, ccpool.StateWorking}

func assertNoBudgetWrites(t *testing.T, h *orphanHarness) {
	t.Helper()
	for _, w := range h.bd.Writes() {
		if strings.Contains(w, "budget-stop") || strings.Contains(w, "escalat") || strings.Contains(w, "interrupted") {
			t.Errorf("a dead orphan must carry no budget stop, escalation or budget comment; write=%q", w)
		}
	}
	if h.eventOfKind(t, "orphan_hard_stop") != nil || h.eventOfKind(t, "hard_stop") != nil {
		t.Errorf("a dead orphan must record no hard stop; events=%v", h.events(t))
	}
}

func assertReclaimedOnce(t *testing.T, h *orphanHarness, r, s int) {
	t.Helper()
	if r != 1 || s != 0 {
		t.Fatalf("reclaimed=%d stopped=%d, want 1/0", r, s)
	}
	if got := h.cc.Closed(); len(got) != 1 || got[0] != orphanID || h.cc.Purges[0] {
		t.Errorf("must close the orphan once, non-purge; closes=%v purges=%v", got, h.cc.Purges)
	}
	if h.eventOfKind(t, "orphan_reclaimed") == nil {
		t.Errorf("missing orphan_reclaimed event; events=%v", h.events(t))
	}
}

func TestDeadOrphan_underBudgetIsReclaimedWithoutBudgetStop(t *testing.T) {
	for _, st := range deadStates {
		t.Run(string(st), func(t *testing.T) {
			h := newOrphanHarness(t, deadRow(st))
			role := orphanRole(roles.CloseOnly, 2*time.Hour)
			role.CCPool.BudgetStopEscalateAfter = 1
			r, s := h.run(role)
			assertReclaimedOnce(t, h, r, s)
			assertNoBudgetWrites(t, h)
			if got := releaseUpdates(h); len(got) != 1 ||
				got[0] != "update zr-w --status=open --assignee= --if-assignee "+orphanActor+" --if-status in_progress" {
				t.Errorf("the claim must be released once, guarded; got %v", got)
			}
			if len(h.opener.Removed) != 1 || h.opener.Removed[0] != orphanCWD {
				t.Errorf("worktree must be removed; removed=%v", h.opener.Removed)
			}
		})
	}
}

func TestDeadOrphan_overBudgetGetsNoBudgetStopOrEscalation(t *testing.T) {
	for _, st := range deadStates {
		t.Run(string(st), func(t *testing.T) {
			row := deadRow(st)
			row.Meta[ccpool.MetaKeyLaunchedAt] = dtest.OrphanNowT.Add(-3 * time.Hour).Format(time.RFC3339)
			h := newOrphanHarness(t, row)
			role := orphanRole(roles.CloseOnly, 2*time.Hour)
			role.CCPool.BudgetStopEscalateAfter = 1
			r, s := h.run(role)
			assertReclaimedOnce(t, h, r, s)
			assertNoBudgetWrites(t, h)
		})
	}
}

func TestDeadOrphan_closedBeadClosesRowAndWritesNothing(t *testing.T) {
	h := newOrphanHarness(t, deadRow(ccpool.StateWorking))
	h.bd.Issues["zr-w"] = `{"id":"zr-w","status":"closed","assignee":"` + orphanActor + `"}`
	r, s := h.run(orphanRole(roles.CloseOnly, 2*time.Hour))
	assertReclaimedOnce(t, h, r, s)
	if w := h.bd.Writes(); len(w) != 0 {
		t.Errorf("a closed bead must not be written; writes=%v", w)
	}
}

func TestDeadOrphan_missingBeadClosesRowAndWritesNothing(t *testing.T) {
	h := newOrphanHarness(t, deadRow(ccpool.StateWorking))
	h.bd.ShowErr = &beads.ExitError{Cmdline: "bd show zr-w --json", Code: 1, Stderr: "Issue zr-w not found\nHint: this ID may have never existed"}
	r, s := h.run(orphanRole(roles.CloseOnly, 2*time.Hour))
	assertReclaimedOnce(t, h, r, s)
	if w := h.bd.Writes(); len(w) != 0 {
		t.Errorf("a missing bead must not be written; writes=%v", w)
	}
}

func TestDeadOrphan_unreadableBeadLeavesRowForNextPass(t *testing.T) {
	h := newOrphanHarness(t, deadRow(ccpool.StateWorking))
	h.bd.ShowErr = errors.New("bd: unreachable")
	r, s := h.run(orphanRole(roles.CloseOnly, 2*time.Hour))
	if r != 0 || s != 0 || len(h.cc.Closed()) != 0 || len(h.bd.Writes()) != 0 {
		t.Errorf("an unreadable bead must leave the orphan; r=%d s=%d closes=%v writes=%v", r, s, h.cc.Closed(), h.bd.Writes())
	}
}

func TestDeadOrphan_claimKeptWhileAnotherLiveSessionWorksBead(t *testing.T) {
	peer := orphanRow(ccpool.StateWorking)
	peer.ExternalID = "pg-router-worker-zr-w-newer"
	h := newOrphanHarness(t, deadRow(ccpool.StateWorking), peer)
	// Claimed under the role's own actor, which the newer live session holds now.
	r, s := h.run(orphanRole(roles.CloseOnly, 2*time.Hour))
	if r != 1 || s != 0 {
		t.Fatalf("reclaimed=%d stopped=%d, want 1/0", r, s)
	}
	if got := h.cc.Closed(); len(got) != 1 || got[0] != orphanID {
		t.Errorf("only the dead row is closed; closes=%v", got)
	}
	if w := h.bd.Writes(); len(w) != 0 {
		t.Errorf("the live peer's claim must be untouched; writes=%v", w)
	}
}

func TestDeadOrphan_openBeadNotWritten(t *testing.T) {
	h := newOrphanHarness(t, deadRow(ccpool.StateWorking))
	h.bd.Issues["zr-w"] = `{"id":"zr-w","status":"open"}`
	r, s := h.run(orphanRole(roles.CloseOnly, 2*time.Hour))
	assertReclaimedOnce(t, h, r, s)
	if w := h.bd.Writes(); len(w) != 0 {
		t.Errorf("an open bead must not be written; writes=%v", w)
	}
}

func TestLiveWorkingOrphan_timeBudgetPathUnchanged(t *testing.T) {
	under := newOrphanHarness(t, orphanRow(ccpool.StateWorking))
	if r, s := under.run(orphanRole(roles.CloseOnly, 2*time.Hour)); r != 0 || s != 0 || len(under.cc.Closed()) != 0 {
		t.Errorf("live under budget must be left alone; r=%d s=%d closes=%v", r, s, under.cc.Closed())
	}
	row := orphanRow(ccpool.StateWorking)
	row.Meta[ccpool.MetaKeyLaunchedAt] = dtest.OrphanNowT.Add(-3 * time.Hour).Format(time.RFC3339)
	over := newOrphanHarness(t, row)
	if r, s := over.run(orphanRole(roles.CloseOnly, 2*time.Hour)); r != 0 || s != 1 {
		t.Errorf("live over budget must be hard-stopped; r=%d s=%d", r, s)
	}
}
