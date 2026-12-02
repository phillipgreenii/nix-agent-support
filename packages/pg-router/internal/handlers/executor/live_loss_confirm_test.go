package executor

import (
	"context"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
)

// One list read that shows a working, unclosed session as not live (a tmux read
// that failed under host load) must not end the wait: the next read shows it
// live, the bead closes, and nothing is written to the bead.
func TestWaitDone_transientLiveFalse_isNotSessionGone(t *testing.T) {
	cfg := fastCfg()
	bd := &dtest.ScriptBD{StatusSeq: map[string][]string{"zr-w": {"in_progress", "in_progress", "in_progress", "closed"}}}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{
		{{ExternalID: "pg-router-worker-zr-w", Live: true, State: ccpool.StateWorking}},
		{{ExternalID: "pg-router-worker-zr-w", Live: false, State: ccpool.StateWorking}},
		{{ExternalID: "pg-router-worker-zr-w", Live: true, State: ccpool.StateWorking}},
		{{ExternalID: "pg-router-worker-zr-w", Live: true, State: ccpool.StateIdle}},
	}}
	e := newExec(cc, bd, cfg)
	d := DispatchContext{Role: workerRole(cfg), Item: item.Item{ID: "zr-w"}}
	if err := e.waitDone(context.Background(), nil, d, "pg-router-worker-zr-w"); err != nil {
		t.Fatalf("a single live=false reading must not fail the dispatch, got %v", err)
	}
	if len(bd.Updates) != 0 {
		t.Errorf("a transient reading must not write to the bead; updates=%v", bd.Updates)
	}
}

// A session that stays not live across every confirming read really died: the
// bead is still parked.
func TestWaitDone_persistentLiveFalse_stillSessionGone(t *testing.T) {
	cfg := fastCfg()
	bd := &dtest.ScriptBD{StatusSeq: map[string][]string{"zr-w": {"in_progress"}}}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{
		{{ExternalID: "pg-router-worker-zr-w", Live: false, State: ccpool.StateWorking}},
	}}
	e := newExec(cc, bd, cfg)
	d := DispatchContext{Role: workerRole(cfg), Item: item.Item{ID: "zr-w"}}
	if err := e.waitDone(context.Background(), nil, d, "pg-router-worker-zr-w"); err == nil {
		t.Fatal("a session not live on every read must still fail")
	}
	if !dtest.HasUpdate(bd, "update zr-w --add-label human --remove-label escalated --status=open --assignee=") {
		t.Errorf("must add human; updates=%v", bd.Updates)
	}
	if got := cc.PlainListCalls() + cc.LightListCalls(); got < 1+liveLossConfirmReads {
		t.Errorf("expected %d confirming reads after the first, got %d total lists", liveLossConfirmReads, got)
	}
}
