package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestLiveHook_PreLandEval drives the engine the live PreToolUse hook builds
// (the real rule chain), not only the effect-engine schema: the repo+ref and
// --help forms are approved bare, under bgrun and after a cd prefix, while other
// flags, a third positional, a path outside the workspace and a runtime
// expansion abstain.
func TestLiveHook_PreLandEval(t *testing.T) {
	withXDGConfig(t, "")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		command string
		want    hookio.Decision
	}{
		{"pre-land-eval " + cwd + " main", hookio.Approve},
		{"pre-land-eval --no-ifd " + cwd + " main", hookio.Approve},
		{"pre-land-eval --help", hookio.Approve},
		{"bgrun pl -- pre-land-eval " + cwd + " drain/x", hookio.Approve},
		{"cd " + cwd + " && bgrun pl -- pre-land-eval " + cwd + " main", hookio.Approve},
		{"pre-land-eval --other " + cwd + " main", hookio.NoOpinion},
		{"pre-land-eval " + cwd + " main extra", hookio.NoOpinion},
		{"pre-land-eval /home/nobody/elsewhere main", hookio.NoOpinion},
		{"pre-land-eval $REPO main", hookio.NoOpinion},
		{"pre-land-eval " + cwd + " $REF", hookio.NoOpinion},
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
