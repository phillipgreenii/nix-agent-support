package tracker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

const issueJSON = `{"id":"x-1","issue_type":"support-request","status":"open","title":"T","priority":1,"labels":["human"],"metadata":{"kind":"question"}}`

func hasArg(c cmdrun.Call, a ...string) bool {
	for i := 0; i+len(a) <= len(c.Args); i++ {
		if slices.Equal(c.Args[i:i+len(a)], a) {
			return true
		}
	}
	return false
}

func TestBothEnvelopesDecodeToTheSameIssues(t *testing.T) {
	for name, out := range map[string]string{
		"bare array":    `[` + issueJSON + `]`,
		"data array":    `{"data":[` + issueJSON + `],"schema_version":1}`,
		"data object":   `{"data":` + issueJSON + `}`,
		"single object": issueJSON,
	} {
		t.Run(name, func(t *testing.T) {
			f := cmdruntest.New(t)
			f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(out))
			got, err := Client{Run: f.Runner()}.Show(context.Background(), "x-1")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].ID != "x-1" || got[0].Type != "support-request" ||
				got[0].Priority != 1 || !slices.Equal(got[0].Labels, []string{"human"}) {
				t.Fatalf("decoded %+v", got)
			}
			if k, ok := got[0].MetaString("kind"); !ok || k != "question" {
				t.Fatalf("metadata kind = %q, %v", k, ok)
			}
		})
	}
}

func TestBlockersDecodeBothEnvelopesAndKeepTheType(t *testing.T) {
	rows := `{"id":"r-1","issue_type":"support-request","status":"open","labels":["escalated"]}`
	for name, out := range map[string]string{
		"bare": `[` + rows + `]`,
		"data": `{"data":[` + rows + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := cmdruntest.New(t)
			f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(out))
			got, err := Client{Run: f.Runner()}.Blockers(context.Background(), "x-1")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].ID != "r-1" || got[0].Type != "support-request" || got[0].Status != "open" {
				t.Fatalf("blockers %+v", got)
			}
			want := []string{"dep", "list", "x-1", "--type", "blocks", "--json"}
			if calls := f.Calls(); len(calls) != 1 || !slices.Equal(calls[0].Args, want) {
				t.Fatalf("argv %v, want %v", calls[0].Args, want)
			}
		})
	}
}

func TestDependentsAddDirectionUp(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(`[]`))
	if _, err := (Client{Run: f.Runner()}).Dependents(context.Background(), "x-1"); err != nil {
		t.Fatal(err)
	}
	if !hasArg(f.Calls()[0], "--direction=up") {
		t.Fatalf("argv %v lacks --direction=up", f.Calls()[0].Args)
	}
}

func TestBlockerWithoutATypeIsReadWithOneShow(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return hasArg(c, "dep", "list") }).
		Return(cmdruntest.Out(`[{"id":"r-1","status":"open"}]`))
	f.On(func(c cmdrun.Call) bool { return hasArg(c, "show", "r-1") }).Return(cmdruntest.Out(
		`[{"id":"r-1","issue_type":"task","status":"open","labels":["a"]}]`,
	))
	got, err := Client{Run: f.Runner()}.Blockers(context.Background(), "x-1")
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Type != "task" || !slices.Equal(got[0].Labels, []string{"a"}) {
		t.Fatalf("blocker %+v", got[0])
	}
	if n := len(f.Calls()); n != 2 {
		t.Fatalf("%d bd calls, want 2 (one list, one show)", n)
	}
}

func TestTypeRegisteredReadsBdTypesJSON(t *testing.T) {
	types := `{"core_types":[{"name":"task"}],"custom_types":["handoff","support-request"],"system_types":[{"name":"gate"}],"schema_version":1}`
	for name, out := range map[string]string{"bare": types, "data": `{"data":` + types + `}`} {
		t.Run(name, func(t *testing.T) {
			f := cmdruntest.New(t)
			f.On(cmdruntest.Match("bd", "types", "--json")).Return(cmdruntest.Out(out))
			c := Client{Run: f.Runner()}
			for typ, want := range map[string]bool{"support-request": true, "task": true, "gate": true, "nope": false} {
				got, err := c.TypeRegistered(context.Background(), typ)
				if err != nil || got != want {
					t.Errorf("TypeRegistered(%q) = %v, %v; want %v", typ, got, err, want)
				}
			}
		})
	}
}

func TestEveryListCallCarriesLimitZero(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(`[]`))
	c := Client{Run: f.Runner()}
	if _, err := c.List(context.Background(), "--type", "support-request"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Ready(context.Background(), "--label", "human"); err != nil {
		t.Fatal(err)
	}
	for _, call := range f.Calls() {
		if !hasArg(call, "--limit", "0") {
			t.Errorf("list call %v lacks --limit 0", call.Args)
		}
	}
}

func TestEmptyDirAddsNoDashCAndSetDirStartsEveryCall(t *testing.T) {
	t.Setenv("BEADS_DIR", "/inherited/tracker")
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(`[` + issueJSON + `]`))
	ctx := context.Background()

	plain := Client{Run: f.Runner()}
	_, _ = plain.Show(ctx, "x-1")
	_, _ = plain.Blockers(ctx, "x-1")
	_, _ = plain.List(ctx)
	for _, call := range f.Calls() {
		if slices.Contains(call.Args, "-C") {
			t.Errorf("empty Dir still passed -C: %v", call.Args)
		}
	}

	g := cmdruntest.New(t)
	g.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out(`[` + issueJSON + `]`))
	dir := Client{Run: g.Runner(), Dir: "/trackers/one", Actor: "a"}
	_, _ = dir.Show(ctx, "x-1")
	_, _ = dir.Blockers(ctx, "x-1")
	_, _ = dir.List(ctx)
	_, _ = dir.Ready(ctx)
	_, _ = dir.TypeRegistered(ctx, "x")
	_ = dir.Update(ctx, "x-1", UpdateArgs{Status: "open"})
	_ = dir.Close(ctx, "x-1", "r")
	_ = dir.RemoveDependency(ctx, "x-1", "r-1")
	_, _ = dir.Create(ctx, CreateArgs{Type: "t", Title: "t", BodyFile: "f", Blocks: "x-1", MetadataJSON: "{}"})
	for _, call := range g.Calls() {
		if len(call.Args) < 2 || call.Args[0] != "-C" || call.Args[1] != "/trackers/one" {
			t.Errorf("call does not start bd -C /trackers/one: %v", call.Args)
		}
	}
	for _, call := range append(f.Calls(), g.Calls()...) {
		if call.EnvMode != cmdrun.EnvExact {
			t.Errorf("call inherits the whole environment: %v", call.Args)
		}
		for _, kv := range call.Env {
			if strings.HasPrefix(kv, "BEADS_DIR=") {
				t.Errorf("BEADS_DIR reached the child of %v", call.Args)
			}
		}
		if call.Timeout <= 0 {
			t.Errorf("call %v has no timeout", call.Args)
		}
	}
}

func TestCreateIsOneCallWithDepsBlocksAndSilent(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out("x-9\n"))
	id, err := Client{Run: f.Runner(), Actor: "me"}.Create(context.Background(), CreateArgs{
		Type: "support-request", Title: "T", BodyFile: "/tmp/b", Priority: 2, Blocks: "x-1",
		MetadataJSON: `{"kind":"question"}`, Labels: []string{"escalated", "p"},
	})
	if err != nil || id != "x-9" {
		t.Fatalf("Create = %q, %v", id, err)
	}
	calls := f.Calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	want := []string{
		"create", "--type", "support-request", "--title", "T", "--body-file", "/tmp/b",
		"--priority", "2", "--deps", "blocks:x-1", "--metadata", `{"kind":"question"}`,
		"--labels", "escalated,p", "--actor", "me", "--silent",
	}
	if !slices.Equal(calls[0].Args, want) {
		t.Fatalf("argv\n%v\nwant\n%v", calls[0].Args, want)
	}
}

func TestUpdateMapsTheGuardMismatchAndCloseSendsTheReasonOnStdin(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return hasArg(c, "update") }).Return(cmdruntest.Fail(13, "guard"))
	f.On(func(c cmdrun.Call) bool { return hasArg(c, "close") }).Return(cmdruntest.Out("{}"))
	c := Client{Run: f.Runner(), Actor: "me"}
	guard := "me"
	err := c.Update(context.Background(), "x-1", UpdateArgs{Status: "open", ClearAssignee: true, IfAssignee: &guard})
	if !errors.Is(err, ErrPrecondition) {
		t.Fatalf("Update error = %v, want ErrPrecondition", err)
	}
	if err := c.Close(context.Background(), "x-1", "because `$(x)`"); err != nil {
		t.Fatal(err)
	}
	closeCall := f.Calls()[1]
	if string(closeCall.Stdin) != "because `$(x)`" || slices.Contains(closeCall.Args, "because `$(x)`") {
		t.Fatalf("close reason not on stdin only: %v / %q", closeCall.Args, closeCall.Stdin)
	}
}

func TestShowOfAMissingIdIsErrNotFound(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Fail(1, "Issue x-404 not found"))
	_, err := Client{Run: f.Runner()}.ShowOne(context.Background(), "x-404")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	g := cmdruntest.New(t)
	g.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Fail(1, "dolt unreachable"))
	_, err = Client{Run: g.Runner()}.ShowOne(context.Background(), "x-1")
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("a bd failure reads as %v", err)
	}
}

func TestUpdateCarriesLabelsBodyFileAndDeferAsFlags(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Out("{}"))
	c := Client{Run: f.Runner(), Actor: "me"}
	err := c.Update(context.Background(), "x-1", UpdateArgs{
		AddLabels: []string{"a"}, RemoveLabels: []string{"b", "c"}, BodyFile: "/tmp/body", Defer: "2026-12-17T08:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"update", "x-1", "--add-label", "a", "--remove-label", "b", "--remove-label", "c",
		"--body-file", "/tmp/body", "--defer", "2026-12-17T08:00:00Z", "--actor", "me", "--json",
	}
	if got := f.Calls()[0].Args; !slices.Equal(got, want) {
		t.Fatalf("argv\n%v\nwant\n%v", got, want)
	}
}

func TestAddDependencyPriorityTitleAndForceCloseAreFlags(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.Any).Return(cmdruntest.Out(`{}`))
	c := Client{Run: f.Runner(), Actor: "me"}
	ctx := context.Background()
	p := 1
	if err := c.AddDependency(ctx, "x-1", "r-1"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, "r-1", UpdateArgs{Priority: &p, Title: "T"}); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseForce(ctx, "x-1", "why", true); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	if !hasArg(calls[0], "dep", "add", "x-1", "r-1") || !hasArg(calls[1], "--priority", "1") ||
		!hasArg(calls[1], "--title", "T") || !hasArg(calls[2], "--force") || string(calls[2].Stdin) != "why" {
		t.Fatalf("calls %+v", calls)
	}
}
