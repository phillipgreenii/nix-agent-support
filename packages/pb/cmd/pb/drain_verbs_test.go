package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
	"github.com/spf13/cobra"
)

func execCmd(cmd *cobra.Command, args ...string) (string, error) {
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func firstLine(s string) string { return strings.SplitN(s, "\n", 2)[0] }

func TestDrainVerbs_registered(t *testing.T) {
	d := newDrainCmd()
	for _, name := range []string{"start", "show", "renew"} {
		if c, _, err := d.Find([]string{name}); err != nil || c.Name() != name {
			t.Errorf("pb drain %s is not registered", name)
		}
	}
}

func TestDrainStart_outputAndExit(t *testing.T) {
	const sid = "33333333-3333-4333-8333-333333333333"
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	sp := filepath.Join(t.TempDir(), sid, "drain")
	if err := os.MkdirAll(sp, 0o755); err != nil {
		t.Fatal(err)
	}
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" }).Return(cmdruntest.Out(`{"data":[{"id":"example-1","issue_type":"task","priority":1,"title":"A title"}]}`))
	out, err := execCmd(newDrainStartCmdWith(drain.Deps{Run: f.Runner()}), "--scratchpad", sp, "--detail", "P1,db")
	if err != nil {
		t.Fatal(err)
	}
	want := "actor=" + sid + "-drain source=scratchpad mode=set resume=example-1"
	if firstLine(out) != want || !strings.Contains(out, "\n\nresume-bead example-1 task P1 A title\n") {
		t.Errorf("out = %q, want first line %q", out, want)
	}
	// JSON carries the same fields.
	jo, err := execCmd(newDrainStartCmdWith(drain.Deps{Run: f.Runner()}), "--scratchpad", sp, "--json")
	if err != nil || !strings.Contains(jo, `"actor": "`+sid+`-drain"`) {
		t.Errorf("json = %q err = %v", jo, err)
	}
}

func TestDrainStart_scratchpadWithoutSessionIDIsExit2(t *testing.T) {
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	sp := filepath.Join(t.TempDir(), "drain-scratch")
	if err := os.MkdirAll(sp, 0o755); err != nil {
		t.Fatal(err)
	}
	f := cmdruntest.New(t)
	_, err := execCmd(newDrainStartCmdWith(drain.Deps{Run: f.Runner()}), "--scratchpad", sp)
	if exitCodeFor(err) != exitUsage {
		t.Errorf("exit = %d (err %v), want 2", exitCodeFor(err), err)
	}
	if _, err := execCmd(newDrainStartCmd()); exitCodeFor(err) != exitUsage {
		t.Errorf("missing --scratchpad: exit = %d", exitCodeFor(err))
	}
}

func TestDrainStart_bdDownIsExit3(t *testing.T) {
	const sid = "44444444-4444-4444-8444-444444444444"
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	sp := filepath.Join(t.TempDir(), sid)
	if err := os.MkdirAll(sp, 0o755); err != nil {
		t.Fatal(err)
	}
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Fail(1, "down")).Times(2)
	_, err := execCmd(newDrainStartCmdWith(drain.Deps{Run: f.Runner()}), "--scratchpad", sp)
	if exitCodeFor(err) != 3 {
		t.Errorf("exit = %d, want 3", exitCodeFor(err))
	}
}

func showFake(t *testing.T, typ, assignee string, kids string) drain.Deps {
	t.Helper()
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "show" }).
		Return(cmdruntest.Out(`{"data":[{"id":"example-1","issue_type":"` + typ + `","status":"in_progress","assignee":"` + assignee + `","priority":2,"title":"T","design":"D-TEXT","metadata":{"pd_curated_rev":1}}]}`))
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "list" }).Return(cmdruntest.Out(`{"data":` + kids + `}`))
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "dep" }).Return(cmdruntest.Out(`{"data":[]}`))
	return drain.Deps{Run: f.Runner()}
}

func TestDrainShow_firstLines(t *testing.T) {
	const base = "outcome=claimed id=example-1 type=%s priority=2 status=in_progress assignee=a-drain"
	cases := []struct {
		name, typ, kids string
		args            []string
		want            string
	}{
		{"task", "task", `[]`, nil, strings.Replace(base, "%s", "task", 1) + " curated=yes"},
		{"task probed", "task", `[]`, []string{"--probe"}, strings.Replace(base, "%s", "task", 1) + " curated=yes fold=0"},
		{"epic with children", "epic", `[{"id":"c","status":"open","priority":2}]`, nil, strings.Replace(base, "%s", "epic", 1) + " next=drill-down curated=yes"},
		{"epic without children", "epic", `[]`, []string{"--probe"}, strings.Replace(base, "%s", "epic", 1) + " check=never-decomposed curated=yes fold=0"},
	}
	for _, c := range cases {
		out, err := execCmd(newDrainShowCmdWith(showFake(t, c.typ, "a-drain", c.kids)), append([]string{"--bead", "example-1", "--actor", "a-drain"}, c.args...)...)
		if err != nil || firstLine(out) != c.want {
			t.Errorf("%s: out = %q err = %v, want first line %q", c.name, out, err, c.want)
		}
	}
	out, _ := execCmd(newDrainShowCmdWith(showFake(t, "task", "a-drain", `[]`)), "--bead", "example-1", "--actor", "a-drain")
	if strings.Contains(out, "D-TEXT") || !strings.Contains(out, "design: present") {
		t.Errorf("design printed without --design: %q", out)
	}
	out, _ = execCmd(newDrainShowCmdWith(showFake(t, "task", "a-drain", `[]`)), "--bead", "example-1", "--actor", "a-drain", "--design")
	if !strings.Contains(out, "\nDESIGN\nD-TEXT\n") {
		t.Errorf("--design missing the design: %q", out)
	}
}

func TestDrainShow_notMineIsExit11WithLineFirst(t *testing.T) {
	out, err := execCmd(newDrainShowCmdWith(showFake(t, "task", "other-drain", `[]`)), "--bead", "example-1", "--actor", "a-drain")
	if exitCodeFor(err) != exitConflict || !strings.HasPrefix(out, "outcome=not-mine ") {
		t.Errorf("exit = %d out = %q", exitCodeFor(err), out)
	}
}

func TestDrainShow_notFoundIsExit4(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Fail(1, "Issue example-1 not found"))
	_, err := execCmd(newDrainShowCmdWith(drain.Deps{Run: f.Runner()}), "--bead", "example-1", "--actor", "a")
	if exitCodeFor(err) != 4 {
		t.Errorf("exit = %d", exitCodeFor(err))
	}
}

func TestDrainShow_validation(t *testing.T) {
	for _, args := range [][]string{
		{"--bead", "-x", "--actor", "a"},
		{"--bead", "../x", "--actor", "a"},
		{"--bead", "example-1"}, // no actor
	} {
		t.Setenv("BEADS_ACTOR", "")
		if _, err := execCmd(newDrainShowCmd(), args...); exitCodeFor(err) != exitUsage {
			t.Errorf("%v: exit = %d", args, exitCodeFor(err))
		}
	}
}

func TestDrainRenew_exitCodes(t *testing.T) {
	gw := func(code int, name string) drain.Deps {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("pg-gwm")).Return(cmdrun.Result{Code: code, Stdout: []byte(`{"error":{"name":"` + name + `","message":"m"}}`)})
		return drain.Deps{Run: f.Runner()}
	}
	absent := func() drain.Deps {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("pg-gwm")).Return(cmdrun.Result{Code: -1, StartErr: errors.New("nf")})
		return drain.Deps{Run: f.Runner()}
	}
	base := []string{"--bead", "example-1", "--repo", "/abs/repo"}
	cases := []struct {
		name string
		deps drain.Deps
		args []string
		code int
		line string
	}{
		{"lease lost", gw(25, "lease-lost"), nil, 25, "outcome=lease-lost lease=drain/example-1 isolation=pg-gwm next=isolate"},
		{"busy", gw(9, "busy"), nil, 9, "outcome=busy lease=drain/example-1 isolation=pg-gwm next=retry"},
		{"not found is legacy", gw(4, "not-found"), nil, 0, "outcome=none lease=drain/example-1 isolation=legacy"},
		{"absent, legacy", absent(), []string{"--isolation", "legacy"}, 0, "outcome=none lease=drain/example-1 isolation=legacy"},
		{"absent, no flag", absent(), nil, 0, "outcome=none lease=drain/example-1 isolation=legacy"},
		{"absent, isolation pg-gwm", absent(), []string{"--isolation", "pg-gwm"}, 3, "outcome=unavailable lease=drain/example-1 isolation=pg-gwm"},
		{"broken", gw(28, "broken"), nil, 1, ""},
	}
	for _, c := range cases {
		out, err := execCmd(newDrainRenewCmdWith(c.deps), append(append([]string{}, base...), c.args...)...)
		if exitCodeFor(err) != c.code || (c.line != "" && firstLine(out) != c.line) {
			t.Errorf("%s: exit = %d (want %d) out = %q (want %q)", c.name, exitCodeFor(err), c.code, out, c.line)
		}
	}
}

func TestDrainRenew_validation(t *testing.T) {
	for _, args := range [][]string{
		{"--bead", "example-1", "--repo", "relative"},
		{"--bead", "-x", "--repo", "/abs"},
		{"--bead", "example-1", "--repo", "/abs", "--isolation", "bogus"},
	} {
		if _, err := execCmd(newDrainRenewCmd(), args...); exitCodeFor(err) != exitUsage {
			t.Errorf("%v: exit = %d", args, exitCodeFor(err))
		}
	}
}
