package drain

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pb/internal/run"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func bdArgs(c cmdrun.Call) string { return c.Name + " " + strings.Join(c.Args, " ") }

func matchReady(c cmdrun.Call) bool {
	return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "ready"
}

func matchClaim(c cmdrun.Call) bool {
	return c.Name == "bd" && len(c.Args) > 1 && c.Args[0] == "update" && strings.Contains(bdArgs(c), "--claim")
}

func epicShow(status, assignee string) cmdrun.Result {
	return cmdruntest.Out(`{"data":[{"id":"example-e","issue_type":"epic","status":"` + status + `","assignee":"` + assignee + `","priority":1}]}`)
}

func claim(t *testing.T, f *cmdruntest.Fake, p ClaimParams) (ClaimResult, error) {
	t.Helper()
	p.Actor = "a"
	return ClaimNext(context.Background(), run.FromCmdrun(f.Runner()), p)
}

// descFake scripts an epic example-e with children; show answers the epic first
// and the descendant afterwards.
func descFake(t *testing.T, ready string) *cmdruntest.Fake {
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return matchShow(c) && strings.Contains(bdArgs(c), "example-e") }).Return(epicShow("in_progress", "a"))
	f.On(func(c cmdrun.Call) bool {
		return matchChildren(c) && strings.Contains(bdArgs(c), "--parent example-e")
	}).Return(cmdruntest.Out(`{"data":[{"id":"example-d","status":"open","priority":2}]}`))
	f.On(matchReady).Return(cmdruntest.Out(ready))
	f.On(matchClaim).Return(cmdruntest.Out(`{}`))
	f.On(func(c cmdrun.Call) bool { return matchShow(c) && strings.Contains(bdArgs(c), "example-d") }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-d","issue_type":"task","status":"in_progress","assignee":"a","priority":2,"title":"T"}]}`))
	f.On(func(c cmdrun.Call) bool { return matchChildren(c) && strings.Contains(bdArgs(c), "--parent example-d") }).Return(cmdruntest.Out(`{"data":[]}`))
	f.On(matchUpdate).Return(cmdruntest.Out(`{}`))
	f.On(matchDepList).Return(cmdruntest.Out(`{"data":[]}`))
	return f
}

func releaseCall(f *cmdruntest.Fake) string {
	for _, c := range f.Calls() {
		if matchUpdate(c) && !matchClaim(c) {
			return bdArgs(c)
		}
	}
	return ""
}

func TestClaimNext_typedNarrowingFlagsReachBdReady(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchReady).Return(cmdruntest.Out(`{"data":[]}`))
	res, err := claim(t, f, ClaimParams{Labels: []string{"x", "y"}, Priority: "2", Parent: "example-p", Type: "task"})
	if err != nil || res.Outcome != ClaimEmpty {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	got := bdArgs(f.Calls()[0])
	for _, want := range []string{"--label x", "--label y", "--priority 2", "--type task", "--parent example-p", "--exclude-type epic", "--exclude-label escalated,"} {
		if !strings.Contains(got, want) {
			t.Errorf("bd ready lacks %q: %s", want, got)
		}
	}
}

func TestClaimNext_descendantClaimsThenReleasesTheEpicGuarded(t *testing.T) {
	f := descFake(t, `{"data":[{"id":"example-d"}]}`)
	res, err := claim(t, f, ClaimParams{Descendant: "example-e"})
	if err != nil || res.Outcome != ClaimClaimed || res.ID != "example-d" || res.Epic != "example-e" || res.EpicReleased != "yes" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if rel := releaseCall(f); rel != `bd update example-e --status open --assignee  --if-assignee a --actor a --json` {
		t.Errorf("epic release = %q", rel)
	}
	for _, c := range f.Calls() {
		if matchReady(c) && !strings.Contains(bdArgs(c), "--parent example-e") {
			t.Errorf("ready must be scoped to the epic: %s", bdArgs(c))
		}
	}
}

func TestClaimNext_descendantNoCandidateReleasesEpic(t *testing.T) {
	f := descFake(t, `{"data":[]}`)
	res, err := claim(t, f, ClaimParams{Descendant: "example-e"})
	if err != nil || res.Outcome != ClaimNone || res.Epic != "example-e" || res.EpicReleased != "yes" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestClaimNext_descendantContainerHitStillReleasesEpic(t *testing.T) {
	// A non-epic container under the epic: its own children make it a hit.
	g := cmdruntest.New(t)
	g.On(func(c cmdrun.Call) bool { return matchShow(c) && strings.Contains(bdArgs(c), "example-e") }).Return(epicShow("in_progress", "a"))
	g.On(func(c cmdrun.Call) bool { return matchChildren(c) && strings.Contains(bdArgs(c), "--parent example-e") }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-d","status":"open","priority":2}]}`))
	g.On(matchReady).Return(cmdruntest.Out(`{"data":[{"id":"example-d"}]}`))
	g.On(matchClaim).Return(cmdruntest.Out(`{}`))
	g.On(func(c cmdrun.Call) bool { return matchShow(c) && strings.Contains(bdArgs(c), "example-d") }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-d","issue_type":"task","status":"in_progress","assignee":"a","priority":2}]}`))
	g.On(func(c cmdrun.Call) bool { return matchChildren(c) && strings.Contains(bdArgs(c), "--parent example-d") }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-d.1","status":"open","priority":3}]}`))
	g.On(matchUpdate).Return(cmdruntest.Out(`{}`))
	res, err := claim(t, g, ClaimParams{Descendant: "example-e"})
	if err != nil || res.Outcome != ClaimContainerHit || res.EpicReleased != "yes" || res.ID != "example-d" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestClaimNext_descendantEpicNotHeldIsNotMine(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(epicShow("in_progress", "someone-else"))
	res, err := claim(t, f, ClaimParams{Descendant: "example-e"})
	if !errors.Is(err, ErrNotMine) || res.Outcome != ClaimNotMine {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, c := range f.Calls() {
		if matchUpdate(c) {
			t.Errorf("nothing may be written: %s", bdArgs(c))
		}
	}
}

func TestClaimNext_descendantNeverDecomposed(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(epicShow("in_progress", "a"))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[]}`))
	res, err := claim(t, f, ClaimParams{Descendant: "example-e"})
	if err != nil || res.Outcome != ClaimNeverDecomposed || res.ID != "example-e" || res.EpicReleased != "no" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if releaseCall(f) != "" {
		t.Error("the epic stays held")
	}
}

func TestClaimNext_descendantTemplateOnlyListReleasesEpic(t *testing.T) {
	f := descFake(t, `{"data":[{"id":"example-t","is_template":true}]}`)
	res, err := claim(t, f, ClaimParams{Descendant: "example-e"})
	if err != nil || res.Outcome != ClaimNone || res.EpicReleased != "yes" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, c := range f.Calls() {
		if matchClaim(c) {
			t.Errorf("a template must never be claimed: %s", bdArgs(c))
		}
	}
}

func TestClaimNext_descendantEpicReleaseFailureKeepsTheClaim(t *testing.T) {
	g := cmdruntest.New(t)
	g.On(func(c cmdrun.Call) bool { return matchShow(c) && strings.Contains(bdArgs(c), "example-e") }).Return(epicShow("in_progress", "a"))
	g.On(func(c cmdrun.Call) bool { return matchChildren(c) && strings.Contains(bdArgs(c), "--parent example-e") }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-d","status":"open","priority":2}]}`))
	g.On(matchReady).Return(cmdruntest.Out(`{"data":[{"id":"example-d"}]}`))
	g.On(matchClaim).Return(cmdruntest.Out(`{}`))
	g.On(func(c cmdrun.Call) bool { return matchShow(c) && strings.Contains(bdArgs(c), "example-d") }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-d","issue_type":"task","status":"in_progress","priority":2}]}`))
	g.On(func(c cmdrun.Call) bool { return matchChildren(c) && strings.Contains(bdArgs(c), "--parent example-d") }).Return(cmdruntest.Out(`{"data":[]}`))
	g.On(func(c cmdrun.Call) bool { return matchUpdate(c) && !matchClaim(c) }).Return(cmdruntest.Fail(1, "boom"))
	g.On(matchDepList).Return(cmdruntest.Out(`{"data":[]}`))
	res, err := claim(t, g, ClaimParams{Descendant: "example-e"})
	if !errors.Is(err, ErrEpicReleaseFailed) || res.Outcome != ClaimClaimed || res.EpicReleased != "failed" || res.ID != "example-d" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(err.Error(), "bd update example-e --status open") {
		t.Errorf("the exact release command must be printed: %v", err)
	}
}

func TestClaimNext_descendantExhaustedRetriesReportsEpicHeld(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(epicShow("in_progress", "a"))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"example-d","status":"open","priority":2}]}`))
	f.On(matchReady).Return(cmdruntest.Fail(1, "down"))
	res, err := claim(t, f, ClaimParams{Descendant: "example-e", Retries: 2, Sleep: func(time.Duration) {}})
	if err == nil || res.Outcome != "error" || res.EpicReleased != "no" || res.ID != "example-e" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestClaimNext_claimedButUnreadableIsClaimedUnprobed(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchReady).Return(cmdruntest.Out(`{"data":[{"id":"example-d"}]}`))
	f.On(matchClaim).Return(cmdruntest.Out(`{}`))
	f.On(matchShow).Return(cmdruntest.Fail(1, "show down"))
	res, err := claim(t, f, ClaimParams{})
	if err == nil || res.Outcome != ClaimUnprobed || res.ID != "example-d" {
		t.Fatalf("res=%+v err=%v: the held id must be reported", res, err)
	}
}

func TestClaimNext_scratchpadStateClearedExceptOnContainerHit(t *testing.T) {
	sp := hitFixture(t)
	seed := func() { seedHits(t, sp, "a", `{"consecutive":2,"demoted":[]}`) }
	exists := func() bool { _, err := os.Stat(HitsPath(sp, "a")); return err == nil }

	seed()
	f := cmdruntest.New(t)
	f.On(matchReady).Return(cmdruntest.Out(`{"data":[]}`))
	if _, err := claim(t, f, ClaimParams{Scratchpad: sp}); err != nil || exists() {
		t.Errorf("empty outcome must clear the actor's file (err %v)", err)
	}

	seed()
	g := cmdruntest.New(t)
	g.On(matchReady).Return(cmdruntest.Out(`{"data":[{"id":"example-d"}]}`))
	g.On(matchClaim).Return(cmdruntest.Out(`{}`))
	g.On(matchShow).Return(cmdruntest.Out(`{"data":[{"id":"example-d","issue_type":"task","notes":"[container note] x"}]}`))
	res, err := claim(t, g, ClaimParams{Scratchpad: sp})
	if err != nil || res.Outcome != ClaimContainerHit || !exists() {
		t.Errorf("container-hit must keep the file (res %+v err %v)", res, err)
	}

	h := cmdruntest.New(t)
	h.On(matchReady).Return(cmdruntest.Out(`{"data":[{"id":"example-d"}]}`))
	h.On(matchClaim).Return(cmdruntest.Out(`{}`))
	h.On(matchShow).Return(cmdruntest.Out(`{"data":[{"id":"example-d","issue_type":"task"}]}`))
	h.On(matchChildren).Return(cmdruntest.Out(`{"data":[]}`))
	h.On(matchDepList).Return(cmdruntest.Out(`{"data":[]}`))
	if res, err := claim(t, h, ClaimParams{Scratchpad: sp}); err != nil || res.Outcome != ClaimClaimed || exists() {
		t.Errorf("claimed must clear the file (res %+v err %v)", res, err)
	}
}
