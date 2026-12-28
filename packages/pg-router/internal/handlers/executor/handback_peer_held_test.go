package executor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
)

// A close-or-handback dispatch whose session ended while ANOTHER actor holds the
// bead must write nothing: the claim is not the dispatch's to release.

const (
	phSession   = "pg-router-worker-zr-w"
	phSID       = "0a1b2c3d-1111-2222-3333-444455556666"
	phRoleActor = "pgii-pool__worker"
)

func runHandbackEnd(t *testing.T, status, assignee, sid, closeReason string) (*dtest.ScriptBD, error) {
	t.Helper()
	cfg := fastCfg()
	bd := &dtest.ScriptBD{
		StatusSeq:   map[string][]string{"zr-w": {status}},
		AssigneeSeq: map[string][]string{"zr-w": {assignee}},
	}
	row := ccpool.Session{ExternalID: phSession, Live: false, State: ccpool.StateIdle, ClaudeSessionID: sid, CloseReason: closeReason}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{row}}}
	e := newExec(cc, bd, cfg)
	e.deps.LatestActivity = func(string) (time.Time, bool) { return time.Unix(0, 0).Add(-time.Hour), true }
	e.deps.InFlight = func(string, time.Time) bool { return false }
	d := DispatchContext{Role: workerRole(cfg), Item: item.Item{ID: "zr-w"}}
	err := e.waitDone(context.Background(), nil, d, phSession)
	if errors.Is(err, ErrPeerHeld) {
		res, ferr := e.finishWait(context.Background(), d.Role.CCPool, d, phSession, "", err)
		if ferr != nil || len(res.Actions) != 0 {
			t.Fatalf("peer-held end must produce no actions and no error: %+v, %v", res, ferr)
		}
	}
	return bd, err
}

func TestWaitDoneHandback_peerHeldEndWritesNothing(t *testing.T) {
	for _, closeReason := range []string{"", "idle_ttl"} {
		t.Run("closeReason="+closeReason, func(t *testing.T) {
			bd, err := runHandbackEnd(t, "in_progress", "other-sess-drain", phSID, closeReason)
			if !errors.Is(err, ErrPeerHeld) {
				t.Fatalf("want ErrPeerHeld, got %v", err)
			}
			if len(bd.Updates) != 0 || len(bd.Comments) != 0 {
				t.Errorf("no write to a peer's bead; updates=%v comments=%v", bd.Updates, bd.Comments)
			}
		})
	}
}

// Without a session id the claim cannot be judged a peer's: the existing
// session-ended handling applies.
func TestWaitDoneHandback_unknownSessionIDKeepsSessionDiedPath(t *testing.T) {
	_, err := runHandbackEnd(t, "in_progress", phSID+"-drain", "", "")
	if err == nil || errors.Is(err, ErrPeerHeld) {
		t.Fatalf("got %v", err)
	}
}

func TestWaitDoneHandback_ownClaimStillFailsDead(t *testing.T) {
	for _, assignee := range []string{phSID + "-drain", phRoleActor} {
		t.Run(assignee, func(t *testing.T) {
			bd, err := runHandbackEnd(t, "in_progress", assignee, phSID, "")
			if err == nil || errors.Is(err, ErrPeerHeld) {
				t.Fatalf("own claim must take the session-died path, got %v", err)
			}
			if len(bd.Updates) == 0 {
				t.Errorf("the dead session's claim must still be released; updates=%v", bd.Updates)
			}
		})
	}
}
