package main

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

// A re-offered escalated bead whose previous triage handler died: the dispatch's
// own orphan reconcile settles the orphaned session by deferring the bead (one
// counted wait). The dispatch must then see that deferral, so its precheck
// declines the bead as moot: no second session is launched, and the bead is not
// charged a second wait for one lost handler.
func TestDispatch_triageOrphanSettledDeferralIsSeenByThePrecheck(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var deferred, closed atomic.Bool
	future := time.Now().Add(6 * time.Hour).UTC().Format(time.RFC3339)
	f := cmdruntest.New(t)
	bdSub := func(s string) func(cmdrun.Call) bool {
		return func(c cmdrun.Call) bool { return c.Name == "bd" && slices.Contains(c.Args, s) }
	}
	ccSub := func(s string) func(cmdrun.Call) bool {
		return func(c cmdrun.Call) bool { return c.Name == "ccpool" && slices.Contains(c.Args, s) }
	}
	f.On(bdSub("show")).Respond(func(cmdrun.Call) cmdrun.Result {
		if deferred.Load() {
			return cmdruntest.Out(`{"data":[{"id":"esc-orph","status":"deferred","labels":["escalated"],"defer_until":"` + future + `","metadata":{"pg_router_triage_waits":1}}]}`)
		}
		return cmdruntest.Out(`{"data":[{"id":"esc-orph","status":"open","labels":["escalated"]}]}`)
	})
	f.On(bdSub("update")).Respond(func(c cmdrun.Call) cmdrun.Result {
		if strings.Contains(strings.Join(c.Args, " "), "--defer=") {
			deferred.Store(true)
		}
		return cmdruntest.Out("")
	})
	f.On(ccSub("list")).Respond(func(cmdrun.Call) cmdrun.Result {
		// The orphan row is listed until the reconcile closes it.
		if closed.Load() {
			return cmdruntest.Out("[]\n")
		}
		return cmdruntest.Out(`[{"external_id":"pg-router-triager-esc-orph-20260101T000000Z","state":"idle","live":true,"close_reason":"","meta":{"pgrouter.bead":"esc-orph","pgrouter.role":"triager","pgrouter.pool":"pg-router","pgrouter.lease_until":"2026-01-01T00:00:00Z"}}]` + "\n")
	})
	f.On(ccSub("close")).Respond(func(cmdrun.Call) cmdrun.Result {
		closed.Store(true)
		return cmdruntest.Out("")
	})
	f.On(ccSub("capacity")).Return(cmdruntest.Out(`{"max_sessions":4,"free":4,"counted":0,"live":0,"preserved":0}` + "\n"))
	f.On(cmdruntest.MatchName("ccpool")).Return(cmdruntest.Out(""))
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(""))
	useRunner(t, f.Runner())

	triager := roleUnderTest{"triager", configFrom(t, `{"ccpool":{"actor":"test-actor","completion":"close-or-triage","precheck":"triage","onFailure":"support-request","onDispatchFail":"unclaim","promptBody":"hello"}}`)}
	event := `{"id":"e-1","type":"dispatch","payload":{"id":"esc-orph","type":"escalated.pg2"}}`
	code, reply := runDispatchReply(t, triager, event)

	if !deferred.Load() {
		t.Fatalf("test setup: the orphan reconcile never deferred the bead; calls=%v", f.Calls())
	}
	for _, c := range f.Calls() {
		if c.Name == "ccpool" && slices.Contains(c.Args, "new") {
			t.Fatalf("a second session was launched for a bead the orphan settle just deferred; calls=%v", f.Calls())
		}
	}
	assertSkippedCompletion(t, code, reply, "skipped-bead-deferred-triage")
}
