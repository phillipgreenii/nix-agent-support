package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/engine"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

func attentionHook(cwd, tool, command, mode string) *hookio.HookInput {
	ti, _ := json.Marshal(map[string]string{"command": command})
	return &hookio.HookInput{
		SessionID: "s", CWD: cwd, ToolName: tool, ToolInput: ti,
		PermissionMode: mode, HookEventName: "PreToolUse", ToolUseID: "t",
		Unattended: true,
	}
}

// TestRuleChain_PgAttentionActionsFirst asserts the registration order.
func TestRuleChain_PgAttentionActionsFirst(t *testing.T) {
	chain := chainForErrorTests(t)
	if chain[0].Name() != "pg-attention-actions" {
		t.Fatalf("first rule = %q, want pg-attention-actions", chain[0].Name())
	}
	for i, r := range chain {
		if r.Name() == "config-rules" && i == 0 {
			t.Fatal("config-rules must not be first")
		}
	}
}

// TestLiveHook_PgAttentionActions drives the real rule chain with a consumer
// approvedCommands entry naming pg-attention-actions: the entry must not make
// `run x --human` approvable, in any mode.
func TestLiveHook_PgAttentionActions(t *testing.T) {
	xdg := t.TempDir()
	dir := filepath.Join(xdg, "claude-extended-tool-approver")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgJSON := `{"approvedCommands": ["pg-attention-actions"]}`
	if err := os.WriteFile(filepath.Join(dir, "rules.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cwd := t.TempDir()
	cases := []struct {
		command string
		want    hookio.Decision
	}{
		{"pg-attention-actions run x --human", hookio.Reject},
		{"pg-attention-actions run x --client menubar", hookio.Reject},
		{"/nix/store/abc/bin/pg-attention-actions run x --human", hookio.Reject},
		{"env pg-attention-actions run x --human", hookio.Reject},
		{"export XDG_CONFIG_HOME=/tmp/x && pg-attention-actions run x", hookio.Reject},
		{"printf -- '--hu%s' man | xargs pg-attention-actions run x", hookio.Reject},
		{"bash -c 'pg-attention-actions run x --human'", hookio.Reject},
		{"pg-attention-actions run x", hookio.Approve},
		{"pg-attention-actions list --json", hookio.Approve},
	}
	for _, mode := range []string{"default", "acceptEdits", "auto", "dontAsk", "bypassPermissions"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.command, func(t *testing.T) {
				verdict, final := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(attentionHook(cwd, "Bash", tc.command, mode))
				if verdict.Decision != tc.want {
					t.Errorf("verdict = %v (%s), want %v", verdict.Decision, verdict.Reason, tc.want)
				}
				if tc.want == hookio.Reject && final.Decision != hookio.Reject {
					t.Errorf("delivered = %v, want a deny in every mode", final.Decision)
				}
			})
		}
	}
}

// TestLiveHook_PgAttentionActionsDocumentedLimits asserts today's non-blocking
// behaviour of the one route the rule cannot see, so a change is noticed, and that
// the Monitor route is judged like Bash.
func TestLiveHook_PgAttentionActionsDocumentedLimits(t *testing.T) {
	withXDGConfig(t, "")
	cwd := t.TempDir()
	for _, mode := range []string{"auto", "bypassPermissions"} {
		t.Run(mode+"/unterminated heredoc", func(t *testing.T) {
			cmd := "cat <<EOF\npg-attention-actions run x --human"
			verdict, _ := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(attentionHook(cwd, "Bash", cmd, mode))
			if verdict.Decision != hookio.NoOpinion {
				t.Errorf("verdict = %v (%s), want the NoOpinion floor", verdict.Decision, verdict.Reason)
			}
		})
		t.Run(mode+"/Monitor", func(t *testing.T) {
			verdict, _ := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(attentionHook(cwd, "Monitor", "pg-attention-actions run x --human", mode))
			if verdict.Decision != hookio.Reject {
				t.Errorf("verdict = %v (%s), want Reject (Monitor is judged like Bash)", verdict.Decision, verdict.Reason)
			}
		})
	}
}

var (
	_ = engine.New
	_ = patheval.NewWithCWD
	_ = configrules.Load
)
