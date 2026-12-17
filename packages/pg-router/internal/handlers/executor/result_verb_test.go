package executor

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/complete"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// labelFlipBD answers like inner but swaps the seeded labels to endLabels once
// the bead's status script has moved past its first entry, so a dispatch sees
// the labels the bead started with and then the ones it ended with.
type labelFlipBD struct {
	mu        sync.Mutex
	inner     *dtest.ScriptBD
	id        string
	endLabels []string
}

func (b *labelFlipBD) Run(ctx context.Context, args ...string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(args) > 1 && args[0] == "show" && b.inner.Idx[b.id] >= 1 {
		b.inner.Labels[b.id] = b.endLabels
	}
	return b.inner.Run(ctx, args...)
}

// resultVerbOf runs a full triage-role dispatch of bead pg2-x whose bead
// carries startLabels and then endLabels, ending in finalStatus, and returns
// the dispatch's report.
func resultVerbOf(t *testing.T, role func() roles.Role, firstStatus, finalStatus string, blocked bool, startLabels, endLabels []string) participant.Report {
	t.Helper()
	cfg := fastCfg()
	inner := &dtest.ScriptBD{
		StatusSeq: map[string][]string{"pg2-x": {firstStatus, finalStatus}},
		Labels:    map[string][]string{"pg2-x": startLabels},
	}
	if blocked {
		inner.BlockerStatus = map[string]string{"pg2-x": "open"}
	}
	cc := newSettleCC("sess-1", func() ccpool.SessionState {
		if inner.Idx["pg2-x"] >= 2 {
			return ccpool.StateIdle
		}
		return ccpool.StateWorking
	})
	d := DispatchContext{Role: noBudget(role()), Item: item.Item{ID: "pg2-x"}}
	deps := newExec(&dtest.FakeCC{}, inner, cfg).deps
	deps.BD = &labelFlipBD{inner: inner, id: "pg2-x", endLabels: endLabels}
	deps.CC = cc
	deps.ExternalID = "sess-1"
	clk := &dtest.ManualClock{T: time.Unix(0, 0)}
	deps.Now, deps.Tick = clk.Now, clk.TickAdvancing()
	deps.Git = &dtest.NoopGit{}
	deps.GitOpener = (&dtest.NoopGitOpener{}).Open
	res, err := ccpoolExecutor{}.Dispatch(context.Background(), d, deps)
	if err != nil {
		t.Fatalf("dispatch must succeed: %v", err)
	}
	return res
}

// Every completed dispatch of a session-backed role ends with exactly one
// result verb and the bead ref, derived from the bead's observed end state.
func TestResultVerb_dispatchEndsWithOneVerbPerOutcome(t *testing.T) {
	triager := func() roles.Role { return triagerRole(fastCfg()) }
	worker := func() roles.Role { return workerRole(fastCfg()) }
	cases := []struct {
		name        string
		role        func() roles.Role
		first       string
		final       string
		blocked     bool
		start, end  []string
		wantVerb    participant.Verb
		wantBeadRef string
	}{
		{"closed", triager, "open", "closed", false, []string{"escalated"}, []string{"escalated"}, participant.Closed, "pg2-x"},
		{"handed-back (worker released the bead)", worker, "in_progress", "open", false, nil, nil, participant.HandedBack, "pg2-x"},
		{"handed-back (triager took escalated off)", triager, "open", "open", false, []string{"escalated"}, nil, participant.HandedBack, "pg2-x"},
		{"escalated (triage left it escalated behind a blocker)", triager, "open", "open", true, []string{"escalated"}, []string{"escalated"}, participant.Escalated, "pg2-x"},
		{"handed-to-human", triager, "open", "open", false, []string{"escalated"}, []string{"human", "attention"}, participant.HandedToHuman, "pg2-x"},
		{"no-op", triager, "open", "open", true, nil, nil, participant.NoOp, "pg2-x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := resultVerbOf(t, tc.role, tc.first, tc.final, tc.blocked, tc.start, tc.end)
			if len(res.Actions) < 1 || res.Actions[0].Verb != tc.wantVerb {
				t.Fatalf("actions = %+v, want first verb %q", res.Actions, tc.wantVerb)
			}
			if refs := res.Actions[0].Refs; len(refs) != 1 || refs[0].Type != "bead" || refs[0].ID != tc.wantBeadRef {
				t.Errorf("refs = %+v, want bead %s", refs, tc.wantBeadRef)
			}
		})
	}
}

// resultVerb in isolation: the precedence and the close-or-release path, which
// a full dispatch can only reach once the session row has ended.
func TestResultVerb_derivation(t *testing.T) {
	obs := func(status string, labels ...string) *complete.Observation {
		return &complete.Observation{Status: status, Labels: labels}
	}
	cases := []struct {
		name     string
		c        roles.Completion
		kind     complete.Kind
		released bool
		start    []string
		end      *complete.Observation
		want     participant.Verb
	}{
		{"closed", roles.CloseOnly, complete.Closed, false, nil, obs("closed"), participant.Closed},
		{"closed wins over a new human label", roles.CloseOrRelease, complete.Closed, false, nil, obs("closed", "human"), participant.Closed},
		{"drain release is handed-back", roles.CloseOrRelease, complete.Other, true, nil, obs("open"), participant.HandedBack},
		{"drain park is handed-to-human", roles.CloseOrRelease, complete.Other, true, nil, obs("open", "human"), participant.HandedToHuman},
		{"drain escalation is escalated", roles.CloseOrRelease, complete.Other, true, nil, obs("open", "escalated"), participant.Escalated},
		{"human wins over escalated", roles.CloseOrRelease, complete.Other, true, nil, obs("open", "escalated", "human"), participant.HandedToHuman},
		{"human already at dispatch is not new", roles.CloseOrRelease, complete.Other, true, []string{"human"}, obs("open", "human"), participant.HandedBack},
		{"escalated already at dispatch on a drain role is not new", roles.CloseOrRelease, complete.Other, false, []string{"escalated"}, obs("open", "escalated"), participant.NoOp},
		{"attention is handed-to-human", roles.CloseOnly, complete.Other, false, nil, obs("open", "attention"), participant.HandedToHuman},
		{"no observation is no-op", roles.CloseOnly, complete.NotDone, false, nil, nil, participant.NoOp},
		{"no change is no-op", roles.CloseOnly, complete.Other, false, nil, obs("in_progress"), participant.NoOp},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resultVerb(tc.c, tc.kind, tc.released, tc.start, tc.end); got != tc.want {
				t.Errorf("resultVerb = %q, want %q", got, tc.want)
			}
		})
	}
}
