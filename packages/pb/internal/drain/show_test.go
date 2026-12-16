package drain

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func matchShow(c cmdrun.Call) bool {
	return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "show"
}

func matchChildren(c cmdrun.Call) bool {
	return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "list" && strings.Contains(strings.Join(c.Args, " "), "--parent")
}

func showBody(typ, status, assignee, extra string) cmdrun.Result {
	return cmdruntest.Out(`{"data":[{"id":"example-1","issue_type":"` + typ + `","status":"` + status + `","assignee":"` + assignee + `","priority":2,"title":"T","design":"the design"` + extra + `}]}`)
}

func show(t *testing.T, f *cmdruntest.Fake, p ShowParams) (ShowResult, error) {
	t.Helper()
	p.Bead, p.Actor = "example-1", "a-drain"
	return Show(context.Background(), Deps{Run: f.Runner()}, p)
}

func TestShow_claimedTaskPrintsProjection(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(showBody("task", "in_progress", "a-drain", ""))
	res, err := show(t, f, ShowParams{})
	if err != nil || res.Outcome != ShowClaimed || res.Check != "" || res.Next != "" || res.Curated != "no" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	// Same projection function as claim-next.
	if res.Bead == nil || !strings.Contains(Projection(*res.Bead), "example-1 [task] in_progress P2 T") {
		t.Errorf("bead = %+v", res.Bead)
	}
	if len(f.Calls()) != 1 {
		t.Errorf("without --probe only the show call is made: %d calls", len(f.Calls()))
	}
}

func TestShow_curatedReadFromMetadata(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(showBody("task", "in_progress", "a-drain", `,"metadata":{"pd_curated_rev":3}`))
	res, _ := show(t, f, ShowParams{})
	if res.Curated != "yes" {
		t.Errorf("curated = %q", res.Curated)
	}
}

func TestShow_notMineWhenStatusOrAssigneeDiffer(t *testing.T) {
	for name, body := range map[string]cmdrun.Result{
		"other assignee":  showBody("task", "in_progress", "someone-drain", ""),
		"not in progress": showBody("task", "open", "a-drain", ""),
	} {
		f := cmdruntest.New(t)
		f.On(matchShow).Return(body)
		res, err := show(t, f, ShowParams{Probe: true})
		if !errors.Is(err, ErrNotMine) || res.Outcome != ShowNotMine {
			t.Errorf("%s: res = %+v err = %v", name, res, err)
		}
	}
}

func TestShow_notFound(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(cmdruntest.Fail(1, "Issue example-1 not found"))
	if _, err := show(t, f, ShowParams{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestShow_probeContainerNoteAndChildren(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(showBody("task", "in_progress", "a-drain", `,"notes":"Do NOT claim this container bead for direct work"`))
	res, err := show(t, f, ShowParams{Probe: true})
	if err != nil || res.Outcome != ShowHit || res.Check != "note" {
		t.Errorf("note: res = %+v err = %v", res, err)
	}
	f2 := cmdruntest.New(t)
	f2.On(matchShow).Return(showBody("task", "in_progress", "a-drain", ""))
	f2.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"example-2","status":"open","priority":2}]}`))
	res, err = show(t, f2, ShowParams{Probe: true})
	if err != nil || res.Outcome != ShowHit || res.Check != "children" || len(res.Children) != 1 {
		t.Errorf("children: res = %+v err = %v", res, err)
	}
	f3 := cmdruntest.New(t)
	f3.On(matchShow).Return(showBody("task", "in_progress", "a-drain", ""))
	f3.On(matchChildren).Return(cmdruntest.Out(`{"data":[]}`))
	f3.On(matchDepList).Return(cmdruntest.Out(`{"data":[]}`))
	res, err = show(t, f3, ShowParams{Probe: true})
	if err != nil || res.Outcome != ShowClaimed || res.Check != "" {
		t.Errorf("clean: res = %+v err = %v", res, err)
	}
}

func TestShow_epicWithChildrenDrillsDown(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(showBody("epic", "in_progress", "a-drain", ""))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"example-2","status":"closed","priority":2}]}`))
	res, err := show(t, f, ShowParams{})
	if err != nil || res.Outcome != ShowClaimed || res.Next != "drill-down" || res.Check != "" {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestShow_neverDecomposedEpicHasNoNext(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchShow).Return(showBody("epic", "in_progress", "a-drain", ""))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[]}`))
	f.On(matchDepList).Return(cmdruntest.Out(`{"data":[]}`))
	res, err := show(t, f, ShowParams{Probe: true})
	if err != nil || res.Outcome != ShowClaimed || res.Check != "never-decomposed" || res.Next != "" {
		t.Errorf("res = %+v err = %v", res, err)
	}
}
