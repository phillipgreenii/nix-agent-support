package drain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func matchUpdate(c cmdrun.Call) bool {
	return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "update"
}

func matchComment(c cmdrun.Call) bool {
	return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "comment"
}

func hitShow(prio int, status, assignee string) cmdrun.Result {
	return cmdruntest.Out(`{"data":[{"id":"example-1","issue_type":"task","status":"` + status + `","assignee":"` + assignee + `","priority":` +
		string(rune('0'+prio)) + `,"notes":"container note"}]}`)
}

// hitFixture returns a scratchpad directory that passes CheckScratchpad with
// no environment session id (a UUID component).
func hitFixture(t *testing.T) string {
	t.Helper()
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	p := filepath.Join(t.TempDir(), "claude-501", "proj", sidEnv, "drain")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func hit(t *testing.T, f *cmdruntest.Fake, sp, actor string) (ContainerHitResult, error) {
	t.Helper()
	return ContainerHit(context.Background(), Deps{Run: f.Runner()}, ContainerHitParams{Bead: "example-1", Actor: actor, Scratchpad: sp})
}

func seedHits(t *testing.T, sp, actor, body string) {
	t.Helper()
	if err := os.WriteFile(HitsPath(sp, actor), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func updateArgs(f *cmdruntest.Fake) []string {
	for _, c := range f.Calls() {
		if matchUpdate(c) {
			return c.Args
		}
	}
	return nil
}

func TestContainerHit_firstThreeHitsRelease(t *testing.T) {
	sp := hitFixture(t)
	for want := 1; want <= 3; want++ {
		f := cmdruntest.New(t)
		f.On(matchShow).Return(hitShow(0, "in_progress", "a-drain"))
		f.On(matchUpdate).Return(cmdruntest.Out(`{}`))
		res, err := hit(t, f, sp, "a-drain")
		if err != nil || res.Outcome != HitReclaim || res.Reason != "budget" || res.Hits != want || res.Claim != "released" {
			t.Fatalf("hit %d: res = %+v err = %v", want, res, err)
		}
		got := strings.Join(updateArgs(f), " ")
		if got != `update example-1 --status open --assignee  --if-assignee a-drain --actor a-drain --json` {
			t.Errorf("update args = %q (one call: status, assignee and guard together)", got)
		}
	}
}

func TestContainerHit_fourthHitDemotesBelowLiveChildren(t *testing.T) {
	sp := hitFixture(t)
	seedHits(t, sp, "a-drain", `{"consecutive":3,"demoted":[]}`)
	f := cmdruntest.New(t)
	f.On(matchShow).Return(hitShow(0, "in_progress", "a-drain"))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"c1","status":"closed","priority":1},{"id":"c2","status":"open","priority":3},{"id":"c3","status":"open","priority":2}]}`))
	f.On(matchUpdate).Return(cmdruntest.Out(`{}`))
	f.On(matchComment).Return(cmdruntest.Out(`{}`))
	res, err := hit(t, f, sp, "a-drain")
	if err != nil || res.Outcome != HitReclaim || res.Reason != "demoted" || res.ChildPriority != "2" || res.Hits != 4 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	got := strings.Join(updateArgs(f), " ")
	if got != `update example-1 --priority 2 --status open --assignee  --if-assignee a-drain --actor a-drain --json` {
		t.Errorf("demotion and release must be ONE update: %q", got)
	}
	var comment string
	for _, c := range f.Calls() {
		if matchComment(c) {
			comment = c.Args[2]
		}
	}
	if comment != "container-guard: demoted P0 to P2 after 4 consecutive claims; children at P2" {
		t.Errorf("comment = %q", comment)
	}
	// The next hit on the demoted bead is stuck.
	f2 := cmdruntest.New(t)
	f2.On(matchShow).Return(hitShow(2, "in_progress", "a-drain"))
	f2.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"c2","status":"open","priority":3}]}`))
	res, err = hit(t, f2, sp, "a-drain")
	if !errors.Is(err, ErrHitStuck) || res.Reason != "post-demotion" || res.Claim != "held" {
		t.Fatalf("post-demotion: res = %+v err = %v", res, err)
	}
	if len(res.Evidence) != 1 || res.Evidence[0] != "child c2 open P3" {
		t.Errorf("evidence = %v", res.Evidence)
	}
}

func TestContainerHit_noDemotionPossible(t *testing.T) {
	for name, kids := range map[string]string{
		"children at a higher priority": `[{"id":"c1","status":"open","priority":0}]`,
		"children at the same priority": `[{"id":"c1","status":"open","priority":1}]`,
		"every child closed":            `[{"id":"c1","status":"closed","priority":3}]`,
		"no children":                   `[]`,
	} {
		sp := hitFixture(t)
		seedHits(t, sp, "a-drain", `{"consecutive":3,"demoted":[]}`)
		f := cmdruntest.New(t)
		f.On(matchShow).Return(hitShow(1, "in_progress", "a-drain"))
		f.On(matchChildren).Return(cmdruntest.Out(`{"data":` + kids + `}`))
		res, err := hit(t, f, sp, "a-drain")
		if !errors.Is(err, ErrHitStuck) || res.Reason != "no-demotion-possible" || res.Claim != "held" {
			t.Errorf("%s: res = %+v err = %v", name, res, err)
		}
		if updateArgs(f) != nil {
			t.Errorf("%s: a stuck hit must write nothing", name)
		}
	}
}

func TestContainerHit_unparsableStateTakesDemotionBranch(t *testing.T) {
	sp := hitFixture(t)
	seedHits(t, sp, "a-drain", `not json`)
	f := cmdruntest.New(t)
	f.On(matchShow).Return(hitShow(0, "in_progress", "a-drain"))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"c1","status":"open","priority":2}]}`))
	f.On(matchUpdate).Return(cmdruntest.Out(`{}`))
	f.On(matchComment).Return(cmdruntest.Out(`{}`))
	res, err := hit(t, f, sp, "a-drain")
	if err != nil || res.Reason != "demoted" || res.Hits != 4 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestContainerHit_missingScratchpadIsErrScratchpad(t *testing.T) {
	f := cmdruntest.New(t)
	_, err := ContainerHit(context.Background(), Deps{Run: f.Runner()},
		ContainerHitParams{Bead: "example-1", Actor: "a", Scratchpad: filepath.Join(t.TempDir(), "nope")})
	if !errors.Is(err, ErrScratchpad) {
		t.Errorf("err = %v", err)
	}
}

func TestContainerHit_commentFailureBlocksNothing(t *testing.T) {
	sp := hitFixture(t)
	seedHits(t, sp, "a-drain", `{"consecutive":3,"demoted":[]}`)
	f := cmdruntest.New(t)
	f.On(matchShow).Return(hitShow(0, "in_progress", "a-drain"))
	f.On(matchChildren).Return(cmdruntest.Out(`{"data":[{"id":"c1","status":"open","priority":2}]}`))
	f.On(matchUpdate).Return(cmdruntest.Out(`{}`))
	f.On(matchComment).Return(cmdruntest.Fail(1, "boom"))
	res, err := hit(t, f, sp, "a-drain")
	if err != nil || res.Reason != "demoted" || !res.CommentFailed {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	// The demotion is recorded even though the comment failed.
	if st := readHits(HitsPath(sp, "a-drain")); len(st.Demoted) != 1 {
		t.Errorf("state = %+v", st)
	}
}

func TestContainerHit_guardMismatchRereadsBothWays(t *testing.T) {
	// Crash case: state says before-write, the update exits 13, the bead is already open and unassigned.
	sp := hitFixture(t)
	f := cmdruntest.New(t)
	f.On(matchShow).Return(hitShow(0, "open", "")).Times(2)
	f.On(matchUpdate).Return(cmdruntest.Fail(13, "assignee mismatch"))
	res, err := hit(t, f, sp, "a-drain")
	if err != nil || res.Outcome != HitReclaim || res.Reason != "already-released" || res.Hits != 0 {
		t.Fatalf("already released: res = %+v err = %v", res, err)
	}
	if _, serr := os.Stat(HitsPath(sp, "a-drain")); serr == nil {
		t.Error("an already-released recognition increments and writes nothing")
	}
	// Another actor holds it.
	f2 := cmdruntest.New(t)
	f2.On(matchShow).Return(hitShow(0, "in_progress", "other-drain")).Times(2)
	f2.On(matchUpdate).Return(cmdruntest.Fail(13, "assignee mismatch"))
	res, err = hit(t, f2, sp, "a-drain")
	if !errors.Is(err, ErrHitNotMine) || res.Outcome != HitNotMine {
		t.Fatalf("not mine: res = %+v err = %v", res, err)
	}
}

func TestContainerHit_twoActorsKeepSeparateCounters(t *testing.T) {
	sp := hitFixture(t)
	run := func(actor string) ContainerHitResult {
		f := cmdruntest.New(t)
		f.On(matchShow).Return(hitShow(0, "in_progress", actor))
		f.On(matchUpdate).Return(cmdruntest.Out(`{}`))
		res, err := hit(t, f, sp, actor)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	run("a-drain")
	run("a-drain")
	if got := run("b-drain").Hits; got != 1 {
		t.Errorf("b-drain hits = %d, want its own counter (1)", got)
	}
	if got := run("a-drain").Hits; got != 3 {
		t.Errorf("a-drain hits = %d, want 3", got)
	}
}

func TestClearHits_removesOnlyTheActorsFile(t *testing.T) {
	sp := hitFixture(t)
	seedHits(t, sp, "a-drain", `{"consecutive":2}`)
	seedHits(t, sp, "b-drain", `{"consecutive":2}`)
	if err := ClearHits(sp, "a-drain"); err != nil {
		t.Fatal(err)
	}
	if err := ClearHits(sp, "a-drain"); err != nil {
		t.Errorf("a missing file is fine: %v", err)
	}
	if _, err := os.Stat(HitsPath(sp, "b-drain")); err != nil {
		t.Errorf("a peer's file must survive: %v", err)
	}
}
