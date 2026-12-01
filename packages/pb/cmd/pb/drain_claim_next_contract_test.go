//go:build contract

package main

// Real-bd tests of "pb drain claim-next": a throwaway embedded bd database
// (isolate() pins HOME/XDG), the real bd for list, claim, show and the children
// probe. Run by the pb-contract gate, never by the unit gate.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/pb/internal/run"
)

// hermeticBDRunner forces the hermetic environment onto every child, so no
// ambient BEADS_* variable can repoint bd at a live tracker.
type hermeticBDRunner struct {
	before func(name string, args []string)
}

func (h hermeticBDRunner) Run(ctx context.Context, name string, args []string, opts run.Options) (run.Result, error) {
	if h.before != nil {
		h.before(name, args)
	}
	opts.Env = hermeticEnviron()
	return run.CLIRunner{}.Run(ctx, name, args, opts)
}

// claimWS initialises a throwaway bd database and returns its directory.
func claimWS(t *testing.T) string {
	t.Helper()
	skipNoBin(t, "bd")
	isolate(t)
	ws := t.TempDir()
	bdInit(t, ws, "cn")
	return ws
}

// importTemplate adds a molecule template (is_template=true) at P0, so it
// sorts ahead of every ordinary bead. bd has no create flag for one; import
// is the route a template reaches the database by.
func importTemplate(t *testing.T, ws, id string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "tpl.jsonl")
	line := `{"id":"` + id + `","title":"PR: {{title}}","status":"open","priority":0,"issue_type":"task","is_template":true}` + "\n"
	if err := os.WriteFile(f, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	shellOut(t, ws, "bd", "import", f)
}

func assigneeOf(t *testing.T, ws, id string) string {
	t.Helper()
	b, err := drain.ClaimNext, error(nil)
	_, _ = b, err
	out := shellOut(t, ws, "bd", "show", id, "--json")
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `"assignee"`) {
			return strings.Trim(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]), `",`)
		}
	}
	return ""
}

func TestContract_ClaimNext_SkipsTemplate(t *testing.T) {
	ws := claimWS(t)
	importTemplate(t, ws, "cn-tpl")
	real := dataID(t, shellOut(t, ws, "bd", "create", "real work", "-p", "2", "--json"))

	res, err := drain.ClaimNext(context.Background(), hermeticBDRunner{},
		drain.ClaimParams{Dir: ws, Actor: "me", Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != drain.ClaimClaimed || res.ID != real {
		t.Fatalf("want the non-template %s claimed, got %+v", real, res)
	}
	if got := assigneeOf(t, ws, real); got != "me" {
		t.Errorf("assignee of %s = %q, want me", real, got)
	}
	if got := assigneeOf(t, ws, "cn-tpl"); got != "" {
		t.Errorf("the template was claimed by %q", got)
	}
	if !strings.Contains(drain.Projection(*res.Bead), "real work") {
		t.Errorf("projection lacks the title: %s", drain.Projection(*res.Bead))
	}

	// Only the template is left: reads as empty, nothing is claimed.
	res, err = drain.ClaimNext(context.Background(), hermeticBDRunner{},
		drain.ClaimParams{Dir: ws, Actor: "me", Retries: 1})
	if err != nil || res.Outcome != drain.ClaimEmpty {
		t.Fatalf("want empty, got %+v err=%v", res, err)
	}
	if got := assigneeOf(t, ws, "cn-tpl"); got != "" {
		t.Errorf("the template was claimed by %q", got)
	}
}

func TestContract_ClaimNext_LostRaceRetries(t *testing.T) {
	ws := claimWS(t)
	first := dataID(t, shellOut(t, ws, "bd", "create", "first", "-p", "1", "--json"))
	second := dataID(t, shellOut(t, ws, "bd", "create", "second", "-p", "2", "--json"))

	raced := false
	r := hermeticBDRunner{before: func(name string, args []string) {
		// A peer wins the first candidate between our list and our claim.
		if name == "bd" && !raced && contains(args, "--claim") {
			raced = true
			shellOut(t, ws, "bd", "update", first, "--claim", "--actor", "peer")
		}
	}}
	res, err := drain.ClaimNext(context.Background(), r,
		drain.ClaimParams{Dir: ws, Actor: "me", Retries: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !raced || res.Outcome != drain.ClaimClaimed || res.ID != second || res.Attempts != 2 {
		t.Fatalf("want %s claimed on attempt 2 after the lost race, got %+v (raced=%v)", second, res, raced)
	}
	if got := assigneeOf(t, ws, first); got != "peer" {
		t.Errorf("first is held by %q, want peer", got)
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestContract_ClaimNext_ContainerHit(t *testing.T) {
	ws := claimWS(t)
	marked := dataID(t, shellOut(t, ws, "bd", "create", "marked", "-p", "0",
		"--notes", "Do NOT claim this container bead for direct work", "--json"))

	res, err := drain.ClaimNext(context.Background(), hermeticBDRunner{},
		drain.ClaimParams{Dir: ws, Actor: "me", Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != drain.ClaimContainerHit || res.ID != marked || res.Check != "note" {
		t.Fatalf("want a note container-hit on %s, got %+v", marked, res)
	}
	if got := assigneeOf(t, ws, marked); got != "me" {
		t.Errorf("a container-hit keeps the claim; assignee = %q", got)
	}

	// An unmarked parent with a child is caught by the children probe.
	parent := dataID(t, shellOut(t, ws, "bd", "create", "parent", "-p", "1", "--json"))
	child := dataID(t, shellOut(t, ws, "bd", "create", "child", "-p", "3", "--parent", parent, "--json"))
	res, err = drain.ClaimNext(context.Background(), hermeticBDRunner{},
		drain.ClaimParams{Dir: ws, Actor: "me", Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != drain.ClaimContainerHit || res.ID != parent || res.Check != "children" ||
		len(res.Children) != 1 || res.Children[0].ID != child || res.Children[0].Priority != 3 {
		t.Fatalf("want a children container-hit on %s naming %s, got %+v", parent, child, res)
	}
}

func TestContract_ClaimNext_CLIOutput(t *testing.T) {
	ws := claimWS(t)
	// The verb's own bd calls inherit the process environment: drop every BEADS_*.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "BEADS_") {
			t.Setenv(k, "")
			_ = os.Unsetenv(k)
		}
	}
	shellOut(t, ws, "bd", "create", "cli bead", "-p", "1", "--description", "hello body", "--json")
	var out strings.Builder
	root := newRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"drain", "claim-next", "--dir", ws, "--actor", "me", "--retries", "1"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "outcome=claimed id=") || !strings.Contains(out.String(), "hello body") {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"drain", "claim-next", "--dir", ws, "--actor", "me", "--retries", "1"})
	if err := root.Execute(); err != nil || !strings.HasPrefix(out.String(), "outcome=empty") {
		t.Fatalf("want empty, err=%v out=%s", err, out.String())
	}
}
