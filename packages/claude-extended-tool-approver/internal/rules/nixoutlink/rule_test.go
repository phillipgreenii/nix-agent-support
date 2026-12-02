package nixoutlink

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

type fixture struct {
	cc, bt, repo, state string
	env                 map[string]string
	globs               map[string][]string
	rule                *Rule
	warn                bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		cc: filepath.Join(base, "cc"), bt: filepath.Join(base, "bt"),
		repo: filepath.Join(base, "repo"), state: filepath.Join(base, "state"),
		globs: map[string][]string{},
	}
	for _, d := range []string{f.cc, f.bt, f.repo} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.env = map[string]string{
		"CETA_SWEPT_ROOTS":   "3\t.cc\tshared\t" + f.cc + "\n1\t.bt\t\t" + f.bt,
		"CLAUDE_CODE_TMPDIR": f.cc,
		"HOME":               base,
	}
	present := map[string]bool{filepath.Join(f.cc, ".cc"): true, filepath.Join(f.bt, ".bt"): true}
	lstat := func(p string) (fs.FileInfo, error) {
		if present[p] {
			return nil, nil
		}
		return nil, fs.ErrNotExist
	}
	glob := func(p string) ([]string, error) { return f.globs[p], nil }
	fixed := time.Date(2026, 12, 2, 1, 2, 3, 0, time.UTC)
	f.rule = NewWith(f.state, func(k string) string { return f.env[k] }, lstat, glob,
		func() int { return 502 }, &f.warn, func() time.Time { return fixed })
	return f
}

func (f *fixture) eval(cwd, cmd string) (hookio.RuleResult, bool) {
	ti, _ := json.Marshal(hookio.BashToolInput{Command: cmd})
	res, err := f.rule.Evaluate(&hookio.HookInput{SessionID: "s1", CWD: cwd, ToolName: "Bash", ToolInput: ti})
	if err != nil {
		return res, errors.Is(err, hookio.ErrRefused)
	}
	return res, true
}

func TestRejectNamesFixThenAllowedDirectoryThenMarker(t *testing.T) {
	f := newFixture(t)
	unit := filepath.Join(f.cc, "claude-502", "proj", "s1")
	f.globs[filepath.Join(f.cc, "claude-502", "*", "s1")] = []string{unit}
	res, applied := f.eval(f.repo, "nix build .#x")
	if !applied || res.Decision != hookio.Reject || res.Module != "nix-out-link" {
		t.Fatalf("got %+v", res)
	}
	iFix := strings.Index(res.Reason, "--no-link")
	iDir := strings.Index(res.Reason, unit+"/")
	iMark := strings.Index(res.Reason, ExceptionEnv)
	if iFix < 0 || iDir < iFix || iMark < iDir {
		t.Errorf("want fix, then the session directory, then the marker in order: %s", res.Reason)
	}
}

func TestAllowedDirectoryFallsBackToBuildTmp(t *testing.T) {
	f := newFixture(t)
	res, _ := f.eval(f.repo, "nix build .#x")
	if !strings.Contains(res.Reason, filepath.Join(f.bt, "<name>")+"/") {
		t.Errorf("fallback directory missing: %s", res.Reason)
	}
}

func TestRebuildReasonSuggestsNixBuildNoLink(t *testing.T) {
	f := newFixture(t)
	res, _ := f.eval(f.repo, "darwin-rebuild build --flake .")
	if !strings.Contains(res.Reason, "nix build --no-link") || !strings.Contains(res.Reason, "darwinConfigurations") {
		t.Errorf("reason: %s", res.Reason)
	}
	res, _ = f.eval(f.repo, "home-manager build")
	if !strings.Contains(res.Reason, "--no-out-link") {
		t.Errorf("reason: %s", res.Reason)
	}
	res, _ = f.eval(f.repo, "nix-instantiate --add-root /x/y e.nix")
	if !strings.Contains(res.Reason, "--add-root") || !strings.Contains(res.Reason, "--no-link") {
		t.Errorf("reason: %s", res.Reason)
	}
}

func TestUndeterminedIsAFloorNotAnApprovalOrReject(t *testing.T) {
	f := newFixture(t)
	for _, cmd := range []string{`nix build .#x -o "$NOPE/r"`, `nix build .#x -o "$(mktemp -d)/r"`} {
		res, applied := f.eval(f.repo, cmd)
		if !applied || res.Decision != hookio.NoOpinion || !strings.Contains(res.Reason, "L-6") {
			t.Errorf("%q: got %+v (applied=%v), want the NoOpinion floor", cmd, res, applied)
		}
	}
}

func TestDeterminedRejectBeatsUndetermined(t *testing.T) {
	f := newFixture(t)
	res, _ := f.eval(f.repo, `nix build .#x -o "$NOPE/r" --profile `+filepath.Join(f.repo, "p"))
	if res.Decision != hookio.Reject {
		t.Errorf("got %+v, want Reject", res)
	}
}

func TestNotApplicableWithoutActiveRootOrForOtherTools(t *testing.T) {
	f := newFixture(t)
	for _, cmd := range []string{"nix flake check", "ls", "nix build --no-link .#x", "nix build --dry-run .#x", "home-manager build --no-out-link", "nix-build --no-out-link"} {
		if _, applied := f.eval(f.repo, cmd); applied {
			t.Errorf("%q: rule applied, want not-applicable", cmd)
		}
	}
	f.env["CETA_SWEPT_ROOTS"] = ""
	if _, applied := f.eval(f.repo, "nix build .#x"); applied {
		t.Error("applied with no roots")
	}
	f.env["CETA_SWEPT_ROOTS"] = "3\t.missing\tshared\t" + f.cc
	if _, applied := f.eval(f.repo, "nix build .#x"); applied {
		t.Error("applied with a missing marker")
	}
}

func TestExceptionRecordFields(t *testing.T) {
	f := newFixture(t)
	if _, applied := f.eval(f.repo, "PG_NIX_OUTLINK_EXCEPTION='two words' nix build .#x"); applied {
		t.Fatal("an honoured exception must step aside")
	}
	raw, err := os.ReadFile(filepath.Join(f.state, "nix-out-link", "exceptions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]string
	if err := json.Unmarshal(bytes.TrimSpace(raw), &rec); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"ts": "2026-12-02T01:02:03Z", "session_id": "s1", "tool": "nix build",
		"link": filepath.Join(f.repo, "result"), "reason": "two words", "cwd": f.repo,
	}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %q, want %q", k, rec[k], v)
		}
	}
	if c := ReadCounters(f.state); c.Exceptions["nix build"] != 1 || c.Denies != 0 {
		t.Errorf("counters = %+v", c)
	}
	if res, _ := f.eval(f.repo, "nix build .#x"); res.Decision != hookio.Reject {
		t.Fatal("want Reject")
	}
	if c := ReadCounters(f.state); c.Denies != 1 {
		t.Errorf("counters = %+v, want one deny", c)
	}
}

func TestExceptionOnAnAllowedLinkLogsNothing(t *testing.T) {
	f := newFixture(t)
	f.eval(f.repo, "PG_NIX_OUTLINK_EXCEPTION='x' nix build .#x -o "+filepath.Join(f.bt, "n", "result"))
	if _, err := os.Stat(filepath.Join(f.state, "nix-out-link", "exceptions.jsonl")); err == nil {
		t.Error("an allowed link must not be logged as an exception")
	}
}
