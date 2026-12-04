package setup

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestLiveHook_Pb drives the engine the live PreToolUse hook builds (the real
// rule chain): the pb command spec alone approves nothing live, so the chain
// must carry the pb rule.
func TestLiveHook_Pb(t *testing.T) {
	withXDGConfig(t, "")
	cwd := t.TempDir()
	cases := []struct {
		command string
		want    hookio.Decision
	}{
		{"pb actor --role drain --scratchpad /tmp/x", hookio.Approve},
		{"pb drain isolate --bead X --repo /abs/repo --actor A", hookio.Approve},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A", hookio.Approve},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason halt --comment-only", hookio.Approve},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason 'two words'", hookio.NoOpinion},
		{"pb drain claim-next --actor X", hookio.Approve},
		{"pb drain claim-next --actor X --skip B --retries 2 --json", hookio.Approve},
		{"pb drain start --scratchpad /tmp/s/11111111-2222-4333-8444-555555555555/drain --detail P1,db --prime --json", hookio.Approve},
		{"pb drain show --bead example-1 --actor example-drain --probe --design --json", hookio.Approve},
		{"pb drain renew --bead example-1 --repo /abs/repo --isolation pg-gwm --json", hookio.Approve},
		{"pb drain container-hit --bead example-1 --actor example-drain --scratchpad /tmp/s/11111111-2222-4333-8444-555555555555/drain --json", hookio.Approve},
		{"pb drain verify-landed --repo /abs/repo --sha abc1234 --json", hookio.Approve},
		{"pb drain brief --role lander --bead example-1 --repo /abs/repo --worktree /abs/wt --note-file /tmp/n.txt", hookio.Approve},
		{"pb drain brief --role lander --bead example-1 --note 'free text'", hookio.NoOpinion},
		{"pb drain stamp-check --bead example-1 --json", hookio.Approve},
		{"pb drain stamp-refuse --bead example-1 --repo /abs/repo --actor example-drain --json", hookio.Approve},
		{"pb drain stamp-refuse --bead example-1 --repo /abs/repo --actor 'an actor'", hookio.NoOpinion},
		{"pb drain land-status --bead example-1 --repo /abs/repo --json", hookio.Approve},
		{"pb drain claim-next --actor X --descendant-of example-e --label a --priority 2 --parent p --type task --scratchpad /tmp/s", hookio.Approve},
		{"pb drain claim-next --actor X --ready-arg=--label=x", hookio.Approve},
		{"pb drain container-hit --bead example-1 --actor 'an actor' --scratchpad /tmp/s", hookio.NoOpinion},
		{"pb drain claim-next --actor X --label 'two words'", hookio.NoOpinion},
		{"pb drain claim-next --actor X --ready-arg=--label=$(id)", hookio.NoOpinion},
		{"pb drain start --scratchpad /tmp/s --detail 'two words'", hookio.NoOpinion},
		{"pb drain show --bead example-1 --actor 'an actor'", hookio.NoOpinion},
		{"pb drain renew --bead example-1 --repo /abs/repo --bogus", hookio.NoOpinion},
		{"pb gate check --dry-run", hookio.Approve},
		{"pb gate check --stale-handler close", hookio.NoOpinion},
		{"pb completion bash", hookio.NoOpinion},
		{"pb frobnicate --bead X", hookio.NoOpinion},
		{"pb drain isolate --bead X --repo /r && pb gate check --strict", hookio.NoOpinion},
		{"pb drain isolate --bead $(id) --repo /abs/repo", hookio.NoOpinion},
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
