package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func TestDrainP3Verbs_registered(t *testing.T) {
	for _, v := range []string{"verify-landed", "brief", "stamp-check", "stamp-refuse", "land-status"} {
		if c, _, err := newDrainCmd().Find([]string{v}); err != nil || c.Name() != v {
			t.Errorf("pb drain %s is not registered", v)
		}
	}
}

func TestDrainVerifyLanded_outputAndExitCodes(t *testing.T) {
	gh := func(body string) drain.Deps {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("gh")).Return(cmdruntest.Out(body))
		return drain.Deps{Run: f.Runner()}
	}
	args := []string{"--pr", "7", "--slug", "example/repo"}
	out, err := execCmd(newDrainVerifyLandedCmdWith(gh(`{"state":"OPEN","isDraft":true,"headRefOid":"abc"}`)), args...)
	if err != nil || firstLine(out) != "verified=pr number=7 state=OPEN draft=true head=abc" {
		t.Errorf("open draft: out = %q err = %v", out, err)
	}
	out, err = execCmd(newDrainVerifyLandedCmdWith(gh(`{"state":"OPEN","isDraft":false,"headRefOid":"abc"}`)), args...)
	if exitCodeFor(err) != exitPRNotDraft || firstLine(out) != "verified=no reason=pr-not-draft next=convert-to-draft" {
		t.Errorf("non-draft: exit = %d out = %q", exitCodeFor(err), out)
	}
	out, err = execCmd(newDrainVerifyLandedCmdWith(gh(`{"state":"MERGED","isDraft":false,"headRefOid":"abc"}`)), args...)
	if exitCodeFor(err) != exitNotVerified || firstLine(out) != "verified=no reason=pr-not-open" {
		t.Errorf("merged: exit = %d out = %q", exitCodeFor(err), out)
	}
	for name, bad := range map[string][]string{
		"both modes":   {"--pr", "7", "--slug", "example/repo", "--sha", "abc1234"},
		"neither mode": {},
		"bad sha":      {"--repo", "/r", "--sha", "--help"},
		"relative":     {"--repo", "r", "--sha", "abc1234"},
		"bad slug":     {"--pr", "7", "--slug", "nope"},
		"dash branch":  {"--pr", "7", "--slug", "example/repo", "--branch", "-x"},
	} {
		if _, err := execCmd(newDrainVerifyLandedCmdWith(drain.Deps{}), bad...); exitCodeFor(err) != exitUsage {
			t.Errorf("%s: exit = %d, want usage", name, exitCodeFor(err))
		}
	}
}

func TestDrainLandStatus_outputAndExitCodes(t *testing.T) {
	land := func(body string) drain.Deps {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("pg-git-lander")).Return(cmdruntest.Out(body))
		return drain.Deps{Run: f.Runner()}
	}
	args := []string{"--bead", "example-1", "--repo", "/abs/repo"}
	out, err := execCmd(newDrainLandStatusCmdWith(land(`{"locks":[],"stopped":[]}`)), args...)
	if err != nil || firstLine(out) != "stopped=none busy=no" {
		t.Errorf("none: out = %q err = %v", out, err)
	}
	out, err = execCmd(newDrainLandStatusCmdWith(land(`{"stopped":[{"op_id":"o1","operation":"land","branch":"drain/example-1","stage":"rebase","reason":"a conflict","next":["run this","then that"]}]}`)), args...)
	want := "stopped=yes op=o1 operation=land branch=drain/example-1 stage=rebase reason=\"a conflict\"\nnext: run this\nnext: then that\n"
	if exitCodeFor(err) != exitLandStopped || !strings.HasPrefix(out, want) {
		t.Errorf("stopped: exit = %d out = %q", exitCodeFor(err), out)
	}
	if _, err := execCmd(newDrainLandStatusCmdWith(drain.Deps{}), "--bead", "-x", "--repo", "/r"); exitCodeFor(err) != exitUsage {
		t.Errorf("bad bead: exit = %d", exitCodeFor(err))
	}
}

func TestDrainStamp_outputAndExitCodes(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "show" }).Respond(func(c cmdrun.Call) cmdrun.Result {
		if c.Args[1] == "docket-1" {
			return cmdruntest.Out(`{"data":[{"id":"docket-1","metadata":{"pd_rev":4}}]}`)
		}
		return cmdruntest.Out(`{"data":[{"id":"example-1","parent":"docket-1","metadata":{"pd_curated_rev":3}}]}`)
	})
	out, err := execCmd(newDrainStampCheckCmdWith(drain.Deps{Run: f.Runner()}), "--bead", "example-1")
	want := "curated=yes stamp=refused reason=mismatch pd_curated_rev=3 pd_rev=4 docket=docket-1 pd_stale=unset"
	if exitCodeFor(err) != exitStampRefused || firstLine(out) != want {
		t.Errorf("refused: exit = %d out = %q", exitCodeFor(err), out)
	}
	f2 := cmdruntest.New(t)
	f2.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Fail(1, "Issue example-1 not found"))
	if _, err := execCmd(newDrainStampCheckCmdWith(drain.Deps{Run: f2.Runner()}), "--bead", "example-1"); exitCodeFor(err) != exitNotFound {
		t.Errorf("not found: exit = %d", exitCodeFor(err))
	}
}

func TestDrainStampRefuse_exitCodes(t *testing.T) {
	mk := func(assignee string, docket bool) drain.Deps {
		f := cmdruntest.New(t)
		f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "show" }).Respond(func(c cmdrun.Call) cmdrun.Result {
			if c.Args[1] == "docket-1" {
				return cmdruntest.Out(`{"data":[{"id":"docket-1","metadata":{"pd_rev":4}}]}`)
			}
			parent := ""
			if docket {
				parent = `"parent":"docket-1",`
			}
			return cmdruntest.Out(`{"data":[{"id":"example-1",` + parent + `"assignee":"` + assignee + `","metadata":{"pd_curated_rev":3}}]}`)
		})
		f.On(cmdruntest.MatchName("git")).Return(cmdruntest.Out(""))
		f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && (c.Args[0] == "update" || c.Args[0] == "comment") }).Return(cmdruntest.Out("{}"))
		return drain.Deps{Run: f.Runner()}
	}
	args := []string{"--bead", "example-1", "--repo", t.TempDir(), "--actor", "a-drain"}
	out, err := execCmd(newDrainStampRefuseCmdWith(mk("a-drain", true)), args...)
	if err != nil || firstLine(out) != "outcome=deferred reclaim=none pd_stale=set docket_comment=posted released=yes" {
		t.Errorf("ok: out = %q err = %v", out, err)
	}
	out, err = execCmd(newDrainStampRefuseCmdWith(mk("a-drain", false)), args...)
	if exitCodeFor(err) != exitStampIncomplete || !strings.Contains(out, "docket_comment=no-docket") {
		t.Errorf("no docket: exit = %d out = %q", exitCodeFor(err), out)
	}
	if _, err := execCmd(newDrainStampRefuseCmdWith(mk("someone-drain", true)), args...); exitCodeFor(err) != exitConflict {
		t.Errorf("not mine: exit = %d", exitCodeFor(err))
	}
	if _, err := execCmd(newDrainStampRefuseCmdWith(mk("a-drain", true)), append(slices.Clone(args), "--docket-comment", "maybe")...); exitCodeFor(err) != exitUsage {
		t.Errorf("bad docket-comment: exit = %d", exitCodeFor(err))
	}
}

func TestDrainBrief_exitCodes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	args := []string{"--role", "implementer", "--bead", "example-1", "--repo", "/r", "--worktree", "/w"}
	if _, err := execCmd(newDrainBriefCmd(), args...); exitCodeFor(err) != exitNotFound {
		t.Errorf("absent agent file: exit = %d, want 4", exitCodeFor(err))
	}
	dir := filepath.Join(home, ".local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "drain-implementer.md"), []byte("Standing constraints version: "+drain.BriefVersion+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := execCmd(newDrainBriefCmd(), args...)
	if err != nil || !strings.HasPrefix(out, "Implement bead example-1.") {
		t.Errorf("out = %q err = %v", out, err)
	}
	for name, bad := range map[string][]string{
		"role":     {"--role", "x", "--bead", "example-1", "--repo", "/r", "--worktree", "/w"},
		"relative": {"--role", "lander", "--bead", "example-1", "--repo", "r", "--worktree", "/w"},
		"policy":   append(slices.Clone(args), "--release-policy", "later"),
	} {
		if _, err := execCmd(newDrainBriefCmd(), bad...); exitCodeFor(err) != exitUsage {
			t.Errorf("%s: exit = %d, want usage", name, exitCodeFor(err))
		}
	}
}
