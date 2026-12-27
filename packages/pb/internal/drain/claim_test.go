package drain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pb/internal/run"
)

var readyArgs = []string{
	"ready", "-n", "0", "--json",
	"--exclude-label", "escalated,attention,human-focus,human-focus-required,human,refactor-campaign,no-drain",
	"--exclude-type", "epic",
}

func ok(s string) run.Result { return run.Result{Stdout: s} }

func TestClaimNext_emptyWhenOnlyTemplates(t *testing.T) {
	f := run.NewFakeRunner()
	f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-1","is_template":true}]}`), nil)
	res, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a"})
	if err != nil || res.Outcome != ClaimEmpty {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, c := range f.Calls() {
		if len(c.Args) > 1 && c.Args[1] == "update" {
			t.Fatalf("a template must never be claimed: %v", c.Args)
		}
	}
}

func TestClaimNext_requiresActor(t *testing.T) {
	if _, err := ClaimNext(context.Background(), run.NewFakeRunner(), ClaimParams{}); err == nil {
		t.Fatal("want an error without an actor")
	}
}

func TestClaimNext_skipsTemplateAndSkipIDsThenClaims(t *testing.T) {
	f := run.NewFakeRunner()
	f.AddResponse("bd", append(append([]string{"-C", "/d"}, readyArgs...), "--label", "x"),
		ok(`[{"id":"x-1","is_template":true},{"id":"x-2"},{"id":"x-3"}]`), nil) // bare J-1 form
	f.AddResponse("bd", []string{"-C", "/d", "update", "x-3", "--claim", "--actor", "a", "--json"}, ok(`{}`), nil)
	f.AddResponse("bd", []string{"-C", "/d", "show", "x-3", "--json", "--include-comments"},
		ok(`{"data":[{"id":"x-3","issue_type":"task","status":"in_progress","priority":2,"title":"T","design":"abc","comments":[{"created_at":"c","author":"u","text":"hi"}]}]}`), nil)
	f.AddResponse("bd", []string{"-C", "/d", "list", "--parent", "x-3", "--status", "all", "-n", "0", "--json"}, ok(`{"data":[]}`), nil)
	res, err := ClaimNext(context.Background(), f, ClaimParams{
		Dir: "/d", Actor: "a", Skip: []string{"x-2"}, ReadyArgs: []string{"--label", "x"},
	})
	if err != nil || res.Outcome != ClaimClaimed || res.ID != "x-3" || res.Attempts != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	p := Projection(*res.Bead)
	for _, want := range []string{"x-3 [task] in_progress P2 T", "design: present, 3 chars", "COMMENTS (1)", "--- c u\nhi"} {
		if !strings.Contains(p, want) {
			t.Errorf("projection lacks %q:\n%s", want, p)
		}
	}
}

func TestClaimNext_lostRaceRestartsFromList(t *testing.T) {
	f := run.NewFakeRunner()
	f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-1"},{"id":"x-2"}]}`), nil)
	f.AddResponse("bd", []string{"update", "x-1", "--claim", "--actor", "a", "--json"}, run.Result{ExitCode: 1}, errors.New("already claimed"))
	f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-2"}]}`), nil)
	f.AddResponse("bd", []string{"update", "x-2", "--claim", "--actor", "a", "--json"}, ok(`{}`), nil)
	f.AddResponse("bd", []string{"show", "x-2", "--json", "--include-comments"}, ok(`{"data":[{"id":"x-2","issue_type":"task"}]}`), nil)
	f.AddResponse("bd", []string{"list", "--parent", "x-2", "--status", "all", "-n", "0", "--json"}, ok(`{"data":[]}`), nil)
	slept := 0
	res, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a", Sleep: func(time.Duration) { slept++ }})
	if err != nil || res.ID != "x-2" || res.Attempts != 2 || slept != 1 {
		t.Fatalf("res=%+v err=%v slept=%d", res, err, slept)
	}
}

func TestClaimNext_givesUpAfterRetries(t *testing.T) {
	f := run.NewFakeRunner()
	for i := 0; i < 2; i++ {
		f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-1"}]}`), nil)
		f.AddResponse("bd", []string{"update", "x-1", "--claim", "--actor", "a", "--json"}, run.Result{ExitCode: 1}, errors.New("nope"))
	}
	_, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a", Retries: 2, Sleep: func(time.Duration) {}})
	if err == nil || !strings.Contains(err.Error(), "2 attempts") {
		t.Fatalf("err=%v", err)
	}
}

func TestClaimNext_containerNoteHit(t *testing.T) {
	f := run.NewFakeRunner()
	f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-1"}]}`), nil)
	f.AddResponse("bd", []string{"update", "x-1", "--claim", "--actor", "a", "--json"}, ok(`{}`), nil)
	f.AddResponse("bd", []string{"show", "x-1", "--json", "--include-comments"},
		ok(`{"data":[{"id":"x-1","issue_type":"task","priority":1,"notes":"Do NOT claim this container bead for direct work"}]}`), nil)
	res, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a"})
	if err != nil || res.Outcome != ClaimContainerHit || res.Check != "note" || res.Priority != 1 || res.Bead != nil {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestClaimNext_containerChildrenHit(t *testing.T) {
	f := run.NewFakeRunner()
	f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-1"}]}`), nil)
	f.AddResponse("bd", []string{"update", "x-1", "--claim", "--actor", "a", "--json"}, ok(`{}`), nil)
	f.AddResponse("bd", []string{"show", "x-1", "--json", "--include-comments"}, ok(`{"data":[{"id":"x-1","issue_type":"task"}]}`), nil)
	f.AddResponse("bd", []string{"list", "--parent", "x-1", "--status", "all", "-n", "0", "--json"},
		ok(`{"data":[{"id":"x-1.1","status":"closed","priority":2}]}`), nil)
	res, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a"})
	if err != nil || res.Check != "children" || len(res.Children) != 1 || res.Children[0].ID != "x-1.1" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestClaimNext_epicSkipsProbe(t *testing.T) {
	f := run.NewFakeRunner()
	f.AddResponse("bd", readyArgs, ok(`{"data":[{"id":"x-1"}]}`), nil)
	f.AddResponse("bd", []string{"update", "x-1", "--claim", "--actor", "a", "--json"}, ok(`{}`), nil)
	f.AddResponse("bd", []string{"show", "x-1", "--json", "--include-comments"},
		ok(`{"data":[{"id":"x-1","issue_type":"epic","notes":"[container note] x"}]}`), nil)
	res, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a"})
	if err != nil || res.Outcome != ClaimClaimed {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestClaimNext_doesNotClaimNoDrainBead(t *testing.T) {
	if !slices.Contains(DefaultExcludeLabels, "no-drain") {
		t.Fatalf("DefaultExcludeLabels lacks no-drain: %v", DefaultExcludeLabels)
	}
	f := run.NewFakeRunner()
	// bd applies the exclusion; the claim query must carry no-drain, so a no-drain bead is never returned.
	f.AddResponse("bd", readyArgs, ok(`{"data":[]}`), nil)
	res, err := ClaimNext(context.Background(), f, ClaimParams{Actor: "a"})
	if err != nil || res.Outcome != ClaimEmpty {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(strings.Join(f.Calls()[0].Args, " "), ",no-drain") {
		t.Fatalf("claim query lacks no-drain: %v", f.Calls()[0].Args)
	}
}
