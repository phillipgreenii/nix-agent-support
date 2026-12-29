package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func rawHook(cwd, tool, input, mode string, unattended bool) *hookio.HookInput {
	return &hookio.HookInput{
		SessionID: "s", CWD: cwd, ToolName: tool, ToolInput: json.RawMessage(input),
		PermissionMode: mode, HookEventName: "PreToolUse", ToolUseID: "t",
		Unattended: unattended,
	}
}

// TestLiveHook_MonitorCommandJudgedLikeBash: Monitor runs its command in the same
// shell as Bash, so the live rule chain MUST give the same text the same verdict,
// rule and reason from either tool. Nothing here is executed; the engine only
// evaluates the text.
func TestLiveHook_MonitorCommandJudgedLikeBash(t *testing.T) {
	withXDGConfig(t, "")
	// A pool session exports WORKSPACE_ROOT, and patheval grants writes under it
	// unconditionally; with HOME inside it, `rm -rf ~/workspace` would read as a
	// granted write. The test judges the rule chain, not the host's session env.
	t.Setenv("WORKSPACE_ROOT", "")
	// The agent's own temp root, granted the way the installed hook gets it.
	const taskOutput = "/srv/agent-tmp/session/tasks/a.output"
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "/srv/agent-tmp")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	const approved, notApproved, rejected = "approve", "not-approve", "reject"
	cases := []struct {
		command string
		want    string // the Bash verdict, so parity alone cannot hide a wrong pair
	}{
		// Harmless waits stay approved.
		{"until [ -f " + cwd + "/tasks/done ]; do sleep 5; done; echo ready", approved},
		{"until rg -q finished " + cwd + "/tasks/a.output; do sleep 5; done", approved},
		{"tail -f " + cwd + "/tasks/a.output", approved},
		{"tail -n 50 -F " + cwd + "/tasks/a.output | rg --line-buffered -i error", approved},
		{"tail -n 20 " + taskOutput, approved},
		{"until grep -q '^DONE' " + taskOutput + " 2>/dev/null; do sleep 5; done; tail -c 3000 " + taskOutput, approved},
		{"bgwait build --timeout 540", approved},
		{"while true; do kubectl get pods -n web; sleep 30; done", approved},
		{"echo ok # watch note", approved}, // the trailing-comment annotation matches too

		{"rm -rf ~/workspace", notApproved},
		{"cat ~/.config/beads/credentials", notApproved},
		{"while true; do cat .env; sleep 5; done", notApproved},
		{"until [ -f done ]; do sleep 5; done; rm -rf ~/workspace", notApproved},
		{"some-unknown-tool --watch", notApproved},
		{"cat <<EOF\nunterminated", notApproved},
		{"git push --force origin main", rejected},
		{"pg-attention-actions run x --human", rejected},
	}
	for _, unattended := range []bool{false, true} {
		for _, mode := range []string{"default", "acceptEdits", "plan", "auto", "bypassPermissions"} {
			for _, tc := range cases {
				name := mode + "/attended/"
				if unattended {
					name = mode + "/unattended/"
				}
				t.Run(name+tc.command, func(t *testing.T) {
					eng := NewEngineForCWDLive(cwd, nil)
					if unattended {
						eng = NewEngineForCWDLiveUnattended(cwd, nil)
					}
					bashIn, _ := json.Marshal(map[string]any{"command": tc.command})
					monIn, _ := json.Marshal(map[string]any{"command": tc.command, "description": "d", "timeout_ms": 1000, "persistent": false})
					bash, bashFinal := eng.EvaluateHookBoth(rawHook(cwd, "Bash", string(bashIn), mode, unattended))
					mon, monFinal := eng.EvaluateHookBoth(rawHook(cwd, "Monitor", string(monIn), mode, unattended))

					ok := map[string]bool{
						approved:    bash.Decision == hookio.Approve,
						notApproved: bash.Decision != hookio.Approve,
						rejected:    bash.Decision == hookio.Reject,
					}[tc.want]
					if !ok {
						t.Errorf("Bash = %s (%s: %s), want %s", bash.Decision, bash.Module, bash.Reason, tc.want)
					}
					if mon.Decision != bash.Decision || mon.Module != bash.Module || mon.Reason != bash.Reason {
						t.Errorf("Monitor = %s (%s: %s), Bash = %s (%s: %s)", mon.Decision, mon.Module, mon.Reason, bash.Decision, bash.Module, bash.Reason)
					}
					if monFinal.Decision != bashFinal.Decision || monFinal.Reason != bashFinal.Reason {
						t.Errorf("delivered: Monitor = %s (%s), Bash = %s (%s)", monFinal.Decision, monFinal.Reason, bashFinal.Decision, bashFinal.Reason)
					}
				})
			}
		}
	}
}

// TestLiveHook_MonitorWithoutOneReadableCommandNeverApproves: an input the chain
// cannot read as exactly one command is not harmless, it is unread. A second
// source does not soften a refusal the command earns.
func TestLiveHook_MonitorWithoutOneReadableCommandNeverApproves(t *testing.T) {
	withXDGConfig(t, "")
	cwd := t.TempDir()
	ws := `"ws":{"url":"wss://github.com/x"}`
	for raw, want := range map[string]hookio.Decision{
		`{}`:                                     hookio.NoOpinion,
		`{"description":"d"}`:                    hookio.NoOpinion,
		`{"command":null}`:                       hookio.NoOpinion,
		`{"command":["rm","-rf","/"]}`:           hookio.NoOpinion,
		`{` + ws + `}`:                           hookio.NoOpinion,
		`{"command":"echo ok",` + ws + `}`:       hookio.NoOpinion,
		`{"command":"echo ok","script":"rm -r"}`: hookio.NoOpinion,
		`{"Command":"echo ok"}`:                  hookio.NoOpinion,
		`not json`:                               hookio.NoOpinion,
		`{"command":"git push --force origin main",` + ws + `}`: hookio.Reject,
		`{"command":"git push --force origin main","new":1}`:    hookio.Reject,
	} {
		got := NewEngineForCWDLive(cwd, nil).EvaluateHook(rawHook(cwd, "Monitor", raw, "default", false))
		if got.Decision != want {
			t.Errorf("%s = %s (%s: %s), want %s", raw, got.Decision, got.Module, got.Reason, want)
		}
	}
}
