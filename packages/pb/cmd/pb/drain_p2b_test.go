package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
	"github.com/spf13/cobra"
)

func TestDrainContainerHit_registered(t *testing.T) {
	if c, _, err := newDrainCmd().Find([]string{"container-hit"}); err != nil || c.Name() != "container-hit" {
		t.Error("pb drain container-hit is not registered")
	}
}

func hitPad(t *testing.T) string {
	t.Helper()
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	sp := filepath.Join(t.TempDir(), "claude-1", "proj", "44444444-4444-4444-8444-444444444444", "drain")
	if err := os.MkdirAll(sp, 0o755); err != nil {
		t.Fatal(err)
	}
	return sp
}

func hitDeps(t *testing.T, prio int, children string, updateExit int) drain.Deps {
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "show" }).
		Return(cmdruntest.Out(fmt.Sprintf(`{"data":[{"id":"example-1","issue_type":"task","status":"in_progress","assignee":"a-drain","priority":%d}]}`, prio)))
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "list" }).Return(cmdruntest.Out(`{"data":` + children + `}`))
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "comment" }).Return(cmdruntest.Out(`{}`))
	if updateExit == 0 {
		f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "update" }).Return(cmdruntest.Out(`{}`))
	} else {
		f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "update" }).Return(cmdruntest.Fail(updateExit, "x"))
	}
	return drain.Deps{Run: f.Runner()}
}

func TestDrainContainerHit_outputAndExitCodes(t *testing.T) {
	sp := hitPad(t)
	base := []string{"--bead", "example-1", "--actor", "a-drain", "--scratchpad", sp}
	out, err := execCmd(newDrainContainerHitCmdWith(hitDeps(t, 0, `[]`, 0)), base...)
	want := "outcome=reclaim id=example-1 hits=1 reason=budget priority=0 child_priority=none claim=released"
	if err != nil || firstLine(out) != want {
		t.Errorf("out = %q err = %v, want %q", out, err, want)
	}
	// Fourth hit with no live child: stuck, exit 26, line before the exit, evidence follows.
	if err := os.WriteFile(drain.HitsPath(sp, "a-drain"), []byte(`{"consecutive":3,"demoted":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = execCmd(newDrainContainerHitCmdWith(hitDeps(t, 1, `[{"id":"c1","status":"open","priority":0}]`, 0)), base...)
	if exitCodeFor(err) != exitContainerStuck || !strings.HasPrefix(out, "outcome=stuck id=example-1 hits=4 reason=no-demotion-possible ") ||
		!strings.Contains(out, "claim=held\nchild c1 open P0\n") {
		t.Errorf("exit = %d out = %q", exitCodeFor(err), out)
	}
	// Guard mismatch with another holder: not-mine, exit 11.
	if err := os.Remove(drain.HitsPath(sp, "a-drain")); err != nil {
		t.Fatal(err)
	}
	out, err = execCmd(newDrainContainerHitCmdWith(hitDeps(t, 0, `[]`, 13)), base...)
	if exitCodeFor(err) != exitConflict || !strings.HasPrefix(out, "outcome=not-mine ") {
		t.Errorf("exit = %d out = %q", exitCodeFor(err), out)
	}
}

func TestDrainContainerHit_validation(t *testing.T) {
	sp := hitPad(t)
	for _, args := range [][]string{
		{"--bead", "-x", "--actor", "a", "--scratchpad", sp},
		{"--bead", "example-1", "--actor", "a", "--scratchpad", filepath.Join(t.TempDir(), "missing")},
		{"--bead", "example-1", "--actor", "a", "--scratchpad", "relative"},
		{"--bead", "example-1", "--scratchpad", sp}, // no actor
	} {
		t.Setenv("BEADS_ACTOR", "")
		if _, err := execCmd(newDrainContainerHitCmd(), args...); exitCodeFor(err) != exitUsage {
			t.Errorf("%v: exit = %d", args, exitCodeFor(err))
		}
	}
}

func TestDrainClaimNext_flagValidation(t *testing.T) {
	sp := hitPad(t)
	for _, args := range [][]string{
		{"--actor", "a", "--descendant-of", "example-e", "--parent", "example-p"},
		{"--actor", "a", "--type", "epic"},
		{"--actor", "a", "--priority", "9"},
		{"--actor", "a", "--label", "-x"},
		{"--actor", "a", "--descendant-of", "--evil"},
		{"--actor", "a", "--scratchpad", filepath.Join(sp, "missing")},
	} {
		if _, err := execCmd(newDrainClaimNextCmd(), args...); exitCodeFor(err) != exitUsage {
			t.Errorf("%v: exit = %d", args, exitCodeFor(err))
		}
	}
}

func TestRefusalLine_perKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		line string
		code int
	}{
		{"conflict", fmt.Errorf("x: %w", drain.ErrConflict), "outcome=refused reason=conflict next=stuck", exitConflict},
		{"max-reached", fmt.Errorf("x: %w", drain.ErrGwmMaxReached), "outcome=refused reason=max-reached next=release-open", exitGwmMaxReached},
		{"git timeout", fmt.Errorf("x: %w", drain.ErrGitTimeout), "outcome=refused reason=git-timeout next=retry", 1},
		{"lease lost", fmt.Errorf("x: %w", drain.ErrLeaseLost), "outcome=refused reason=lease-lost next=reisolate", 1},
		{"other", errors.New("boom"), "outcome=refused reason=other next=none", 1},
	}
	for _, c := range cases {
		cmd := &cobra.Command{}
		var out, errb bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errb)
		code := isolateRefusal(cmd, c.err, false)
		if code != c.code || out.String() != c.line+"\n" || !strings.HasPrefix(errb.String(), "pb: ") {
			t.Errorf("%s: code = %d out = %q err = %q", c.name, code, out.String(), errb.String())
		}
	}
	var out bytes.Buffer
	printRefusal(&out, fmt.Errorf("x: %w", drain.ErrReleaseDirty), true)
	if out.String() != `{"outcome":"refused","reason":"dirty","next":"save-work"}`+"\n" {
		t.Errorf("json = %q", out.String())
	}
}

func TestDrainRelease_refusalLineBeforeError(t *testing.T) {
	// A repo that is not a git repo makes release fail before pg-gwm runs.
	out, err := execCmd(newDrainReleaseCmd(), "--bead", "example-1", "--repo", filepath.Join(t.TempDir(), "nope"), "--landed", "ff-merge")
	if err == nil || firstLine(out) != "outcome=refused reason=other next=none" {
		t.Errorf("out = %q err = %v", out, err)
	}
}

func TestDrainRelease_successOutputIsUnchanged(t *testing.T) {
	var b bytes.Buffer
	printRelease(&b, drain.ReleaseResult{Outcome: "released", Branch: "drain/example-1", Isolation: "pg-gwm"}, false)
	if b.String() != "outcome=released branch=drain/example-1 isolation=pg-gwm\n" {
		t.Errorf("success line changed: %q", b.String())
	}
	b.Reset()
	printRelease(&b, drain.ReleaseResult{Outcome: "none", Branch: "drain/example-1", Isolation: "legacy"}, true)
	if b.String() != `{"branch":"drain/example-1","isolation":"legacy","outcome":"none"}`+"\n" {
		t.Errorf("json changed: %q", b.String())
	}
}
