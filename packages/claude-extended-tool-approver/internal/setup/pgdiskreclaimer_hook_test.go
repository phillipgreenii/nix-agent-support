package setup

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestLiveHook_PgDiskReclaimer drives the real rule chain: the read-only forms
// approve; --apply (any position), a bare reclaim, auto and the go-cache helpers
// never do.
func TestLiveHook_PgDiskReclaimer(t *testing.T) {
	withXDGConfig(t, "")
	cwd := t.TempDir()
	cases := []struct {
		command string
		want    hookio.Decision
	}{
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp", hookio.Approve},
		{"pg-disk-reclaimer list", hookio.Approve},
		{"pg-disk-reclaimer reclaim --help", hookio.Approve},
		{"pg-disk-reclaimer reclaim --apply --aggressiveness 1 claude-code-tmp", hookio.NoOpinion},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 --apply claude-code-tmp", hookio.NoOpinion},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --apply", hookio.NoOpinion},
		{"pg-disk-reclaimer reclaim --aggressiveness 1", hookio.NoOpinion},
		{"pg-disk-reclaimer go-cache-trim --cache /tmp/c --older-than-days 3", hookio.NoOpinion},
		{"pg-disk-reclaimer go-cache-wipe --cache /tmp/c", hookio.NoOpinion},
		{"pg-disk-reclaimer auto --apply", hookio.NoOpinion},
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
