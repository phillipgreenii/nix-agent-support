package drain

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

// callVerb is the bd verb of a call, past a leading -C <dir>.
func callVerb(c cmdrun.Call) string {
	a := c.Args
	if c.Name != "bd" {
		return ""
	}
	if len(a) > 1 && a[0] == "-C" {
		a = a[2:]
	}
	if len(a) == 0 {
		return ""
	}
	return a[0]
}

func matchFoldShow(c cmdrun.Call) bool {
	return callVerb(c) == "show" && !strings.Contains(bdArgs(c), "--include-comments")
}

func matchBeadShow(c cmdrun.Call) bool {
	return callVerb(c) == "show" && strings.Contains(bdArgs(c), "--include-comments")
}

func matchDepList(c cmdrun.Call) bool { return callVerb(c) == "dep" }

func matchDirReady(c cmdrun.Call) bool { return callVerb(c) == "ready" }

func matchDirClaim(c cmdrun.Call) bool { return callVerb(c) == "update" }

func matchDirChildren(c cmdrun.Call) bool { return callVerb(c) == "list" }

type foldCase struct {
	Name     string `json:"name"`
	Blockers []struct {
		ID         string `json:"id"`
		Type       string `json:"type"`
		Status     string `json:"status"`
		Resolution string `json:"resolution"`
	} `json:"blockers"`
	Folded []string `json:"folded"`
	Want   []string `json:"want"`
}

func loadFoldCases(t *testing.T) []foldCase {
	t.Helper()
	raw, err := os.ReadFile("testdata/fold-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []foldCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 12 {
		t.Fatalf("fold-cases.json holds %d cases, want at least 12", len(cases))
	}
	return cases
}

// envelope wraps a payload in the object form of bd --json, or leaves it bare.
func envelope(payload string, wrapped bool) string {
	if wrapped {
		return `{"data":` + payload + `,"schema_version":1}`
	}
	return payload
}

// foldFake scripts bd for one case: dep list answers the blockers (type under
// issue_type) and show answers the resolution of each blocker asked for.
func foldFake(t *testing.T, c foldCase, wrapped bool) *cmdruntest.Fake {
	t.Helper()
	deps := []map[string]string{}
	shown := []map[string]any{}
	for _, b := range c.Blockers {
		deps = append(deps, map[string]string{"id": b.ID, "issue_type": b.Type, "status": b.Status})
		meta := map[string]string{}
		if b.Resolution != "" {
			meta["resolution"] = b.Resolution
		}
		shown = append(shown, map[string]any{"id": b.ID, "metadata": meta})
	}
	d, _ := json.Marshal(deps)
	s, _ := json.Marshal(shown)
	f := cmdruntest.New(t)
	f.On(matchDepList).Return(cmdruntest.Out(envelope(string(d), wrapped)))
	f.On(matchShow).Return(cmdruntest.Out(envelope(string(s), wrapped)))
	return f
}

func foldedMeta(t *testing.T, folded []string, asString bool) map[string]json.RawMessage {
	t.Helper()
	arr, _ := json.Marshal(folded)
	if asString {
		arr, _ = json.Marshal(string(arr))
	}
	return map[string]json.RawMessage{"folded_requests": arr}
}

func TestPendingFolds_everyCaseOfTheSharedTable(t *testing.T) {
	for _, c := range loadFoldCases(t) {
		for _, wrapped := range []bool{true, false} {
			for _, asString := range []bool{true, false} {
				f := foldFake(t, c, wrapped)
				got, err := PendingFolds(context.Background(), Deps{Run: f.Runner()}, "", "example-1", foldedMeta(t, c.Folded, asString))
				if err != nil || got != len(c.Want) {
					t.Errorf("%s (enveloped=%v, string form=%v): got %d, %v; want %d", c.Name, wrapped, asString, got, err, len(c.Want))
				}
			}
		}
	}
}

func TestPendingFolds_costIsOneDepListAndOneShowOnlyForClosedRequests(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchDepList).Return(cmdruntest.Out(`{"data":[{"id":"r-1","issue_type":"support-request","status":"open"},{"id":"t-1","issue_type":"task","status":"closed"}]}`))
	n, err := PendingFolds(context.Background(), Deps{Run: f.Runner()}, "", "example-1", nil)
	if err != nil || n != 0 || len(f.Calls()) != 1 {
		t.Fatalf("n=%d err=%v calls=%d: want 0, nil, 1 call", n, err, len(f.Calls()))
	}
	got := bdArgs(f.Calls()[0])
	if got != "bd dep list example-1 --type blocks --json" {
		t.Errorf("call = %q", got)
	}

	f2 := cmdruntest.New(t)
	f2.On(matchDepList).Return(cmdruntest.Out(`[{"id":"r-1","issue_type":"support-request","status":"closed"},{"id":"r-2","issue_type":"support-request","status":"closed"}]`))
	f2.On(matchShow).Return(cmdruntest.Out(`[{"id":"r-1","metadata":{"resolution":"withdrawn"}},{"id":"r-2","metadata":{"resolution":"done"}}]`))
	n, err = PendingFolds(context.Background(), Deps{Run: f2.Runner()}, "", "example-1", nil)
	if err != nil || n != 1 || len(f2.Calls()) != 2 || bdArgs(f2.Calls()[1]) != "bd show r-1 r-2 --json" {
		t.Fatalf("n=%d err=%v calls=%v", n, err, f2.Calls())
	}
}

func TestPendingFolds_dirReachesBothCalls(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchDepList).Return(cmdruntest.Out(`{"data":[{"id":"r-1","issue_type":"support-request","status":"closed"}]}`))
	f.On(matchFoldShow).Return(cmdruntest.Out(`{"data":[{"id":"r-1","metadata":{}}]}`))
	n, err := PendingFolds(context.Background(), Deps{Run: f.Runner()}, "/the/db", "example-1", nil)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, c := range f.Calls() {
		if !strings.HasPrefix(bdArgs(c), "bd -C /the/db ") {
			t.Errorf("call lacks -C: %s", bdArgs(c))
		}
	}
	if got := bdArgs(f.Calls()[0]); got != "bd -C /the/db dep list example-1 --type blocks --json" {
		t.Errorf("dep list = %q", got)
	}
}

func TestPendingFolds_bdFailureIsAnError(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(matchDepList).Return(cmdruntest.Fail(1, "down"))
	if _, err := PendingFolds(context.Background(), Deps{Run: f.Runner()}, "", "example-1", nil); err == nil {
		t.Fatal("want an error")
	}
	f2 := cmdruntest.New(t)
	f2.On(matchDepList).Return(cmdruntest.Out(`{"data":[{"id":"r-1","issue_type":"support-request","status":"closed"}]}`))
	f2.On(matchShow).Return(cmdruntest.Fail(1, "down"))
	if _, err := PendingFolds(context.Background(), Deps{Run: f2.Runner()}, "", "example-1", nil); err == nil {
		t.Fatal("want an error from the show call")
	}
}

// The fold pair on show --probe: 0 with no blockers, 2 for two waiting
// responses, unknown on a bd failure (outcome and error unchanged), and no
// count without --probe.
func TestShow_probeFoldPair(t *testing.T) {
	fake := func(dep cmdrun.Result) *cmdruntest.Fake {
		f := cmdruntest.New(t)
		f.On(matchShow).Return(showBody("task", "in_progress", "a-drain", ""))
		f.On(matchChildren).Return(cmdruntest.Out(`{"data":[]}`))
		f.On(matchDepList).Return(dep)
		return f
	}
	res, err := show(t, fake(cmdruntest.Out(`{"data":[]}`)), ShowParams{Probe: true})
	if err != nil || res.Outcome != ShowClaimed || res.Fold != "0" {
		t.Errorf("no blockers: res = %+v err = %v", res, err)
	}
	f := cmdruntest.New(t)
	f.On(matchFoldShow).
		Return(cmdruntest.Out(`{"data":[{"id":"r-1","metadata":{"resolution":"answered"}},{"id":"r-2","metadata":{}}]}`))
	f.On(matchBeadShow).Return(showBody("task", "in_progress", "a-drain", ""))
	f.On(matchDirChildren).Return(cmdruntest.Out(`{"data":[]}`))
	f.On(matchDepList).Return(cmdruntest.Out(`[{"id":"r-1","issue_type":"support-request","status":"closed"},{"id":"r-2","issue_type":"support-request","status":"closed"}]`))
	res, err = show(t, f, ShowParams{Probe: true, Dir: "/the/db"})
	if err != nil || res.Fold != "2" {
		t.Errorf("two waiting: res = %+v err = %v", res, err)
	}
	res, err = show(t, fake(cmdruntest.Fail(1, "down")), ShowParams{Probe: true})
	if err != nil || res.Outcome != ShowClaimed || res.Fold != FoldUnknown {
		t.Errorf("bd failure: res = %+v err = %v", res, err)
	}
	f4 := cmdruntest.New(t)
	f4.On(matchShow).Return(showBody("task", "in_progress", "a-drain", ""))
	res, _ = show(t, f4, ShowParams{})
	if res.Fold != "" {
		t.Errorf("without --probe: fold = %q, want none", res.Fold)
	}
	// A container hit carries no count.
	f5 := cmdruntest.New(t)
	f5.On(matchShow).Return(showBody("task", "in_progress", "a-drain", `,"notes":"Do NOT claim this container bead for direct work"`))
	res, _ = show(t, f5, ShowParams{Probe: true})
	if res.Outcome != ShowHit || res.Fold != "" {
		t.Errorf("container hit: res = %+v", res)
	}
}

func TestClaimNext_foldPairOnlyForClaimed(t *testing.T) {
	f := descFake(t, `{"data":[{"id":"example-d"}]}`)
	res, err := claim(t, f, ClaimParams{Descendant: "example-e"})
	if err != nil || res.Outcome != ClaimClaimed || res.Fold != "0" {
		t.Fatalf("res=%+v err=%v", res, err)
	}

	// Two waiting responses, scripted against the --dir tracker.
	g := cmdruntest.New(t)
	g.On(matchDirReady).Return(cmdruntest.Out(`[{"id":"example-d"}]`))
	g.On(matchDirClaim).Return(cmdruntest.Out(`{}`))
	g.On(matchBeadShow).Return(cmdruntest.Out(`{"data":[{"id":"example-d","issue_type":"task","status":"in_progress","assignee":"a","priority":2,"metadata":{"folded_requests":"[\"r-3\"]"}}]}`))
	g.On(matchDirChildren).Return(cmdruntest.Out(`{"data":[]}`))
	g.On(func(c cmdrun.Call) bool { return matchDepList(c) && strings.Contains(bdArgs(c), "-C /d ") }).
		Return(cmdruntest.Out(`{"data":[{"id":"r-1","issue_type":"support-request","status":"closed"},{"id":"r-2","issue_type":"support-request","status":"closed"},{"id":"r-3","issue_type":"support-request","status":"closed"}]}`))
	g.On(matchFoldShow).Return(cmdruntest.Out(`[{"id":"r-1","metadata":{"resolution":"done"}},{"id":"r-2","metadata":{}}]`))
	res, err = claim(t, g, ClaimParams{Dir: "/d"})
	if err != nil || res.Outcome != ClaimClaimed || res.Fold != "2" {
		t.Fatalf("res=%+v err=%v", res, err)
	}

	// bd failure behind the count: fold=unknown, outcome and error unchanged.
	h := cmdruntest.New(t)
	h.On(matchReady).Return(cmdruntest.Out(`[{"id":"example-d"}]`))
	h.On(matchClaim).Return(cmdruntest.Out(`{}`))
	h.On(matchBeadShow).Return(showBody("task", "in_progress", "a", ""))
	h.On(matchChildren).Return(cmdruntest.Out(`{"data":[]}`))
	h.On(matchDepList).Return(cmdruntest.Fail(1, "down"))
	res, err = claim(t, h, ClaimParams{})
	if err != nil || res.Outcome != ClaimClaimed || res.Fold != FoldUnknown {
		t.Fatalf("res=%+v err=%v", res, err)
	}

	// A container hit and an empty queue carry no count.
	k := cmdruntest.New(t)
	k.On(matchReady).Return(cmdruntest.Out(`{"data":[]}`))
	res, _ = claim(t, k, ClaimParams{})
	if res.Fold != "" {
		t.Errorf("empty: fold = %q", res.Fold)
	}
}
