package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestLiveHook_DrainSessionShapes drives the real live rule chain from an
// unattended dontAsk session for the commands a drain worker runs that were
// denied although the cmddesc schemas (evaluate/replay only) modeled or could
// model them: pg-router doctor, pg-connector router summary, pg-gwm lease with
// --repo and --help, and pb drain release.
func TestLiveHook_DrainSessionShapes(t *testing.T) {
	withXDGConfig(t, "")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	bare := t.TempDir()
	cases := []struct {
		command string
		cwd     string
		want    hookio.Decision
	}{
		{"pg-router doctor", repo, hookio.Approve},
		{"pg-router doctor --clauses", repo, hookio.Approve},
		{"pg-router doctor", bare, hookio.NoOpinion},
		{"pg-router doctor --socket /tmp/s", repo, hookio.NoOpinion},
		{"pg-connector router summary --json", bare, hookio.Approve},
		{"pg-connector router dispatches --since 2h", bare, hookio.Approve},
		{"pg-gwm lease --help", bare, hookio.Approve},
		{"pg-gwm lease --name drain/x -b drain/x --print=path --repo " + repo, repo, hookio.Approve},
		{"pg-gwm lease --name drain/x -b drain/x --print=path --repo /etc", bare, hookio.NoOpinion},
		{"pb drain release --bead x-1 --repo " + repo + " --landed ff-merge", bare, hookio.Approve},
		{"pb drain release --bead x-1 --repo " + repo + " --landed pull-request --json", bare, hookio.Approve},
		{"pb drain release --help", bare, hookio.Approve},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			ti, _ := json.Marshal(map[string]string{"command": tc.command})
			in := &hookio.HookInput{
				SessionID: "s", CWD: tc.cwd, ToolName: "Bash", ToolInput: ti,
				PermissionMode: "dontAsk", HookEventName: "PreToolUse", ToolUseID: "t",
				Unattended: true,
			}
			verdict, final := NewEngineForCWDLiveUnattended(tc.cwd, nil).EvaluateHookBoth(in)
			if verdict.Decision != tc.want {
				t.Errorf("verdict = %v (%s), want %v", verdict.Decision, verdict.Reason, tc.want)
			}
			if tc.want == hookio.Approve && final.Decision != hookio.Approve {
				t.Errorf("delivered = %v, want approve", final.Decision)
			}
		})
	}
}
