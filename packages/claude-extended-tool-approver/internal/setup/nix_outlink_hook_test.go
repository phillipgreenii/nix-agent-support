package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/nixoutlink"
)

// outlinkEnv is the hermetic world of the nix-out-link hook tests: a claude-code
// tmp root (depth 3, `shared` exempt) and a build tmp root (depth 1), both with
// their marker files, a session unit inside the first, and a repository outside
// both. Everything lives under t.TempDir().
type outlinkEnv struct {
	cc, bt, unit, repo, home, state string
}

func newOutlinkEnv(t *testing.T) outlinkEnv {
	t.Helper()
	withXDGConfig(t, "")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := outlinkEnv{
		cc:    filepath.Join(base, "cc"),
		bt:    filepath.Join(base, "bt"),
		repo:  filepath.Join(base, "repo"),
		home:  filepath.Join(base, "home"),
		state: filepath.Join(base, "state"),
	}
	e.unit = filepath.Join(e.cc, "claude-502", "p", "sid-1")
	for _, d := range []string{e.unit, filepath.Join(e.bt, "n"), e.repo, e.home, e.state} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []string{filepath.Join(e.cc, ".claude-code-tmp-root"), filepath.Join(e.bt, ".build-tmp-root")} {
		if err := os.WriteFile(m, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CETA_SWEPT_ROOTS",
		"3\t.claude-code-tmp-root\tshared\t"+e.cc+"\n1\t.build-tmp-root\t\t"+e.bt)
	t.Setenv("HOME", e.home)
	t.Setenv("TMPDIR", base)
	t.Setenv("CLAUDE_CODE_TMPDIR", e.cc)
	t.Setenv("XDG_STATE_HOME", e.state)
	t.Setenv(nixoutlink.ExceptionEnv, "")
	return e
}

func (e outlinkEnv) eval(t *testing.T, cwd, cmd, mode string) (verdict, final hookio.RuleResult) {
	t.Helper()
	ti, _ := json.Marshal(map[string]string{"command": cmd})
	in := &hookio.HookInput{
		SessionID: "sid-1", CWD: cwd, ToolName: "Bash", ToolInput: ti,
		PermissionMode: mode, HookEventName: "PreToolUse", ToolUseID: "t",
	}
	eng := NewEngineForCWDLiveUnattended(cwd, nil)
	eng.SetTrace(true)
	return eng.EvaluateHookBoth(in)
}

func (e outlinkEnv) rejected(t *testing.T, cwd, cmd string) hookio.RuleResult {
	t.Helper()
	v, _ := e.eval(t, cwd, cmd, "auto")
	if v.Decision != hookio.Reject || v.Module != nixoutlink.ModuleName {
		t.Fatalf("%q from %s: got %v by %q (%s), want Reject by nix-out-link", cmd, cwd, v.Decision, v.Module, v.Reason)
	}
	return v
}

func (e outlinkEnv) notRejectedByRule(t *testing.T, cwd, cmd string) hookio.RuleResult {
	t.Helper()
	v, _ := e.eval(t, cwd, cmd, "auto")
	if v.Module == nixoutlink.ModuleName {
		t.Fatalf("%q from %s: nix-out-link decided %v (%s), want it to step aside", cmd, cwd, v.Decision, v.Reason)
	}
	return v
}

func TestLiveHook_NixOutLinkRejectsLinkingBuilds(t *testing.T) {
	e := newOutlinkEnv(t)
	cases := []string{
		"nix build .#x",
		"nix -L build .#x",
		"nix --print-build-logs --impure build .#x",
		"nix build .#x -o ~/.cache/rc14-impl/rc14-pushbranch",
		"nix build .#x --out-link=~/.cache/rc14-impl/rc14-pushbranch",
		"nix build .#x --profile ~/.cache/p",
		"nix develop --profile ~/.cache/p -c true",
		"nix bundle .#x",
		"cd " + e.repo + " && nix build .#x",
		"bgrun n -- nix build .#x",
		"nice -n 10 nix build .#x",
		"timeout 600 nix build .#x",
		"pg-nix-log-wrapped -- nix build .#x",
		"nix develop -c nix build .#x",
		"nix-build -A x",
		"darwin-rebuild build --flake .",
		"darwin-rebuild --show-trace build",
		"nixos-rebuild build-vm",
		"home-manager build",
		"nix-instantiate --add-root ~/.cache/d --indirect e.nix",
		// Locations the sweep never removes.
		`nix build .#x -o "$CLAUDE_CODE_TMPDIR/gwm-result"`,
		`nix build .#x -o "$CLAUDE_CODE_TMPDIR/claude-502/p/result"`,
		`nix build .#x -o "$CLAUDE_CODE_TMPDIR/shared/a/b/r"`,
		"nix build .#x -o " + e.bt + "/result",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			v := e.rejected(t, e.repo, cmd)
			if !strings.Contains(v.Reason, "--no-link") && !strings.Contains(v.Reason, "--no-out-link") {
				t.Errorf("reason names no --no-link/--no-out-link: %s", v.Reason)
			}
			if !strings.Contains(v.Reason, "L-6") || !strings.Contains(v.Reason, nixoutlink.ExceptionEnv) {
				t.Errorf("reason lacks L-6 or the exception marker: %s", v.Reason)
			}
		})
	}
}

func TestLiveHook_NixOutLinkReasonNamesResolvedLink(t *testing.T) {
	e := newOutlinkEnv(t)
	v := e.rejected(t, e.repo, "nix build .#x")
	if !strings.Contains(v.Reason, filepath.Join(e.repo, "result")) {
		t.Errorf("reason lacks the resolved link %s: %s", filepath.Join(e.repo, "result"), v.Reason)
	}
	v = e.rejected(t, e.repo, "nix build .#x -o ~/.cache/a/b")
	if !strings.Contains(v.Reason, filepath.Join(e.home, ".cache", "a", "b")) {
		t.Errorf("reason lacks the resolved -o link: %s", v.Reason)
	}
}

func TestLiveHook_NixOutLinkRejectsUpwardEscapeFromUnit(t *testing.T) {
	e := newOutlinkEnv(t)
	e.rejected(t, e.unit, "nix build .#x -o ../result")
}

func TestLiveHook_NixOutLinkNegativeControls(t *testing.T) {
	e := newOutlinkEnv(t)
	approved := []struct{ cwd, cmd string }{
		{e.repo, "nix build --no-link .#x"},
		{e.repo, "nix build --no-link --print-out-paths .#x"},
		{e.repo, "nix build --dry-run .#x"},
		{e.repo, `nix build .#x -o "$CLAUDE_CODE_TMPDIR/claude-502/p/sid-1/result"`},
		{e.repo, "nix build .#x -o " + e.bt + "/n/result"},
		{e.unit, "nix build .#x"},
		{e.repo, "cd " + e.unit + " && nix build /repo#x"},
		{e.repo, "home-manager build --no-out-link"},
		{e.repo, "nix flake check"},
	}
	for _, c := range approved {
		t.Run(c.cmd, func(t *testing.T) {
			v := e.notRejectedByRule(t, c.cwd, c.cmd)
			if v.Decision != hookio.Approve && !strings.HasPrefix(c.cmd, "home-manager") {
				t.Fatalf("got %v by %q (%s), want Approve as before", v.Decision, v.Module, v.Reason)
			}
		})
	}
	// nix-build --no-out-link stays NoOpinion: no rule approves it today.
	if v := e.notRejectedByRule(t, e.repo, "nix-build --no-out-link"); v.Decision != hookio.NoOpinion {
		t.Errorf("nix-build --no-out-link: got %v by %q, want NoOpinion", v.Decision, v.Module)
	}
	// darwin-rebuild switch still Rejects, through the nix rule.
	v, _ := e.eval(t, e.repo, "darwin-rebuild switch --flake .", "auto")
	if v.Decision != hookio.Reject || v.Module != "nix" {
		t.Errorf("darwin-rebuild switch: got %v by %q, want Reject by nix", v.Decision, v.Module)
	}
}

func TestLiveHook_NixOutLinkCoversPoolSessions(t *testing.T) {
	e := newOutlinkEnv(t)
	t.Setenv("CLAUDE_CODE_TMPDIR", "")
	e.rejected(t, e.repo, "nix build .#x")
}

func TestLiveHook_NixOutLinkUndeterminedPathIsNeverApproved(t *testing.T) {
	e := newOutlinkEnv(t)
	for _, cmd := range []string{
		`nix build .#x -o "$OUT/r"`,
		`nix build .#x -o "$(mktemp -d)/r"`,
		`cd "$WT" && nix build .#x`,
	} {
		t.Run(cmd, func(t *testing.T) {
			v, final := e.eval(t, e.repo, cmd, "auto")
			if v.Decision != hookio.NoOpinion {
				t.Fatalf("got %v by %q (%s), want NoOpinion", v.Decision, v.Module, v.Reason)
			}
			found := strings.Contains(v.Reason, "L-6")
			for _, tr := range v.Trace {
				if tr.RuleName == nixoutlink.ModuleName && strings.Contains(tr.Reason, "L-6") {
					found = true
				}
			}
			if !found {
				t.Errorf("neither the verdict nor the trace carries the nix-out-link refusal: %+v", v)
			}
			if final.Decision == hookio.Approve {
				t.Errorf("final verdict is Approve")
			}
		})
	}
}

func TestLiveHook_NixOutLinkExceptionMarker(t *testing.T) {
	e := newOutlinkEnv(t)
	logPath := filepath.Join(e.state, "claude-extended-tool-approver", "nix-out-link", "exceptions.jsonl")

	v, _ := e.eval(t, e.repo, "PG_NIX_OUTLINK_EXCEPTION='bisecting a store path' nix build .#x", "auto")
	if v.Decision != hookio.Approve {
		t.Fatalf("honoured exception: got %v by %q (%s), want Approve", v.Decision, v.Module, v.Reason)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("exceptions.jsonl: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("want exactly one exceptions.jsonl line, got %d: %s", len(lines), raw)
	}
	var rec map[string]string
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["reason"] != "bisecting a store path" || rec["session_id"] != "sid-1" ||
		rec["link"] != filepath.Join(e.repo, "result") || rec["cwd"] != e.repo || rec["tool"] != "nix build" || rec["ts"] == "" {
		t.Errorf("record = %v", rec)
	}
	if c := nixoutlink.ReadCounters(filepath.Join(e.state, "claude-extended-tool-approver")); c.Exceptions["nix build"] != 1 {
		t.Errorf("counters = %+v", c)
	}

	// The honoured bgrun spelling is the marker in front of the wrapper: the
	// unwrapped leaf carries it.
	v, _ = e.eval(t, e.repo, "PG_NIX_OUTLINK_EXCEPTION='why' bgrun n -- nix build .#x", "auto")
	if v.Decision != hookio.Approve {
		t.Errorf("marker before bgrun: got %v by %q (%s), want Approve", v.Decision, v.Module, v.Reason)
	}

	for _, empty := range []string{"PG_NIX_OUTLINK_EXCEPTION= nix build .#x", "PG_NIX_OUTLINK_EXCEPTION='  ' nix build .#x"} {
		v := e.rejected(t, e.repo, empty)
		if !strings.Contains(v.Reason, "empty reason") {
			t.Errorf("%q: reason lacks \"empty reason\": %s", empty, v.Reason)
		}
	}
	// The empty-reason rejects wrote nothing to the log.
	raw, _ = os.ReadFile(logPath)
	if n := len(strings.Split(strings.TrimSpace(string(raw)), "\n")); n != 2 {
		t.Errorf("exceptions.jsonl has %d lines, want the 2 honoured ones", n)
	}
	// Nothing was written outside the temp directories.
	if _, err := os.Stat(filepath.Join(e.repo, "result")); err == nil {
		t.Error("a result link appeared")
	}
}

func TestLiveHook_NixOutLinkFailsOpenWithoutRoots(t *testing.T) {
	e := newOutlinkEnv(t)
	t.Setenv("CETA_SWEPT_ROOTS", "")
	if v := e.notRejectedByRule(t, e.repo, "nix build .#x"); v.Decision != hookio.Approve {
		t.Errorf("unset roots: got %v, want Approve", v.Decision)
	}
	// Every marker missing.
	t.Setenv("CETA_SWEPT_ROOTS", "3\t.absent\tshared\t"+e.cc+"\n1\t.absent\t\t"+e.bt)
	if v := e.notRejectedByRule(t, e.repo, "nix build .#x"); v.Decision != hookio.Approve {
		t.Errorf("missing markers: got %v, want Approve", v.Decision)
	}
}

func TestLiveHook_NixOutLinkUnattendedDeniesWithTheSameReason(t *testing.T) {
	e := newOutlinkEnv(t)
	v, final := e.eval(t, e.repo, "nix build .#x", "dontAsk")
	if v.Decision != hookio.Reject || v.Module != nixoutlink.ModuleName {
		t.Fatalf("verdict = %v by %q", v.Decision, v.Module)
	}
	if final.Decision != hookio.Reject || final.Reason != v.Reason {
		t.Errorf("final = %v %q, want a deny with the same reason %q", final.Decision, final.Reason, v.Reason)
	}
}

// TestRuleChain_NixOutLinkOrder pins the registration: after configrules (a
// consumer approvedCommands entry still wins) and before every rule that could
// approve a linking build first.
func TestRuleChain_NixOutLinkOrder(t *testing.T) {
	chain := chainForErrorTests(t)
	idx := map[string]int{}
	for i, r := range chain {
		idx[r.Name()] = i
	}
	at, ok := idx[nixoutlink.ModuleName]
	if !ok {
		t.Fatal("nix-out-link is not in the chain")
	}
	if idx["config-rules"] >= at {
		t.Errorf("nix-out-link (%d) must come after config-rules (%d)", at, idx["config-rules"])
	}
	for _, later := range []string{"path-safety", "nix", "safe-commands", "build-tools", "pg-nix-log-wrapped"} {
		j, ok := idx[later]
		if !ok {
			t.Fatalf("%s missing from the chain", later)
		}
		if at >= j {
			t.Errorf("nix-out-link (%d) must come before %s (%d)", at, later, j)
		}
	}
	if idx["pg-gwm-worktree"]+1 != at {
		t.Errorf("nix-out-link (%d) must follow pg-gwm-worktree (%d) immediately", at, idx["pg-gwm-worktree"])
	}
}
