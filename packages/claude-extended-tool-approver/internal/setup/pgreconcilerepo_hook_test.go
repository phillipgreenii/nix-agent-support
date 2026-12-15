package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestLiveHook_PgReconcileRepo drives the engine the live PreToolUse hook builds
// (the real rule chain), not only the effect-engine schema: the path and --help
// forms are approved bare, under bgrun and after a cd prefix, while --check-cmd,
// --no-check, a path outside the workspace and a runtime expansion abstain.
func TestLiveHook_PgReconcileRepo(t *testing.T) {
	withXDGConfig(t, "")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		command string
		want    hookio.Decision
	}{
		{"pg-reconcile-repo " + cwd, hookio.Approve},
		{"pg-reconcile-repo --help", hookio.Approve},
		{"bgrun reconcile-base -- pg-reconcile-repo " + cwd, hookio.Approve},
		{"cd " + cwd + " && bgrun reconcile-base -- pg-reconcile-repo " + cwd, hookio.Approve},
		{"pg-reconcile-repo --check-cmd true " + cwd, hookio.NoOpinion},
		{"pg-reconcile-repo --no-check " + cwd, hookio.NoOpinion},
		{"bgrun r -- pg-reconcile-repo --no-check " + cwd, hookio.NoOpinion},
		{"pg-reconcile-repo /home/nobody/elsewhere", hookio.NoOpinion},
		{"pg-reconcile-repo $REPO", hookio.NoOpinion},
		{"pg-reconcile-repo " + cwd + " extra", hookio.NoOpinion},
	}
	for _, mode := range []string{"auto", "dontAsk"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.command, func(t *testing.T) {
				ti, _ := json.Marshal(map[string]string{"command": tc.command})
				in := &hookio.HookInput{
					SessionID: "s", CWD: cwd, ToolName: "Bash", ToolInput: ti,
					PermissionMode: mode, HookEventName: "PreToolUse", ToolUseID: "t",
					Unattended: true,
				}
				verdict, final := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(in)
				if verdict.Decision != tc.want {
					t.Errorf("verdict = %v (%s), want %v", verdict.Decision, verdict.Reason, tc.want)
				}
				if tc.want == hookio.Approve && final.Decision != hookio.Approve {
					t.Errorf("delivered = %v, want approve", final.Decision)
				}
			})
		}
	}
}
