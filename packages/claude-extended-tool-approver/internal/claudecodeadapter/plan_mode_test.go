package claudecodeadapter

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// evalMode evaluates one tool call from root in the given permission mode.
func evalMode(t *testing.T, root, mode, tool string, input map[string]any) evalcontract.Response {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	in := &hookio.HookInput{CWD: root, ToolName: tool, ToolInput: raw, PermissionMode: mode}
	cfg := RequestConfig{ProjectRoot: root, EnvSnapshot: map[string]string{}, VettedHosts: []string{"vetted"}}
	resp, err := Evaluate(in, cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// TestPlanModeCapsWritesAndExecs pins ADR 0075 P2: "In plan mode the hook MUST
// NOT approve any write/exec effect". Every case approves in default mode, so
// a demotion is the cap's doing and a kept approve is a real negative control.
func TestPlanModeCapsWritesAndExecs(t *testing.T) {
	root := fixture(t)
	bash := func(cmd string) map[string]any { return map[string]any{"command": cmd} }
	cases := []struct {
		name, tool string
		input      map[string]any
		plan       evalcontract.Decision
	}{
		{"redirect to a file", "Bash", bash("echo x > /tmp/ceta-plan-f"), evalcontract.Abstain},
		{"create a directory", "Bash", bash("mkdir -p /tmp/ceta-plan-d"), evalcontract.Abstain},
		{"write hidden behind a read", "Bash", bash("ls -la && touch /tmp/ceta-plan-g"), evalcontract.Abstain},
		{"write in a pipe stage", "Bash", bash("echo x | tee /tmp/ceta-plan-t"), evalcontract.Abstain},
		{"remote mutation", "Bash", bash("git push origin feat"), evalcontract.Abstain},
		{"tracker write", "Bash", bash("bd create t --type task"), evalcontract.Abstain},
		{"write tool", "Write", map[string]any{"file_path": filepath.Join(root, "README.md"), "content": "x"}, evalcontract.Abstain},
		{"edit tool", "Edit", map[string]any{"file_path": filepath.Join(root, "README.md"), "old_string": "a", "new_string": "b"}, evalcontract.Abstain},

		{"listing", "Bash", bash("ls -la"), evalcontract.Approve},
		{"file read", "Bash", bash("cat README.md"), evalcontract.Approve},
		{"discarded stderr", "Bash", bash("ls -la 2>/dev/null"), evalcontract.Approve},
		{"device sink operand", "Bash", bash("echo x | tee /dev/null"), evalcontract.Approve},
		{"git read", "Bash", bash("git status"), evalcontract.Approve},
		{"tracker read", "Bash", bash("bd show x"), evalcontract.Approve},
		{"shell variable", "Bash", bash(`D=/tmp; ls "$D"`), evalcontract.Approve},
		{"read tool", "Read", map[string]any{"file_path": filepath.Join(root, "README.md")}, evalcontract.Approve},
		{"page fetch", "WebFetch", map[string]any{"url": "https://github.com/o/r", "prompt": ""}, evalcontract.Approve},
		{"mcp read", "mcp__S__listThings", map[string]any{}, evalcontract.Approve},
		{"agent control", "TodoWrite", map[string]any{}, evalcontract.Approve},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := evalMode(t, root, "default", c.tool, c.input); got.Decision != evalcontract.Approve {
				t.Fatalf("default mode: got %s (%s), want approve", got.Decision, got.Reason)
			}
			got := evalMode(t, root, "plan", c.tool, c.input)
			if got.Decision != c.plan {
				t.Fatalf("plan mode: got %s (%s), want %s", got.Decision, got.Reason, c.plan)
			}
			if c.plan == evalcontract.Abstain && !strings.HasPrefix(got.Reason, "plan mode: ") {
				t.Errorf("reason %q does not name plan mode", got.Reason)
			}
		})
	}
}

// TestPlanModeKeepsRejectAndAbstain: the cap only demotes an Approve. A Reject
// stays a Reject, and an Abstain keeps its own reason.
func TestPlanModeKeepsRejectAndAbstain(t *testing.T) {
	root := fixture(t)
	for cmd, want := range map[string]evalcontract.Decision{
		"echo x > .env":            evalcontract.Reject,
		"some-unknown-tool --flag": evalcontract.Abstain,
	} {
		in := map[string]any{"command": cmd}
		def, plan := evalMode(t, root, "default", "Bash", in), evalMode(t, root, "plan", "Bash", in)
		if plan.Decision != want || plan.Decision != def.Decision || plan.Reason != def.Reason {
			t.Errorf("%q: plan = %s (%s), default = %s (%s), want %s unchanged", cmd, plan.Decision, plan.Reason, def.Decision, def.Reason, want)
		}
	}
}

// TestWritesOrExecutesByKind covers the effects no approving command above
// carries, including the fail-closed default for an unlisted kind.
func TestWritesOrExecutesByKind(t *testing.T) {
	cases := []struct {
		name string
		e    cmddesc.Effect
		want bool
	}{
		{"stat", cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessStat, Path: "/x"}, false},
		{"delete", cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessDelete, Path: "/x"}, true},
		{"checkout exec", cmddesc.Effect{Kind: cmddesc.EffectExec}, true},
		{"exec source", cmddesc.Effect{Kind: cmddesc.EffectExecProgram}, true},
		{"config source", cmddesc.Effect{Kind: cmddesc.EffectConfigSource}, true},
		{"config key write", cmddesc.Effect{Kind: cmddesc.EffectConfigKey}, true},
		{"opaque", cmddesc.Effect{Kind: cmddesc.EffectOpaque}, true},
		{"fetch updates local refs", cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: "fetch"}, true},
		{"kubectl read", cmddesc.Effect{Kind: cmddesc.EffectRemote, Family: "kubectl", Operation: "read"}, false},
		{"kubectl mutation", cmddesc.Effect{Kind: cmddesc.EffectRemote, Family: "kubectl", Operation: "mutation"}, true},
		{"dry-run push", cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: "push", DryRun: true}, false},
		{"download", cmddesc.Effect{Kind: cmddesc.EffectNet, Direction: cmddesc.NetInbound}, false},
		{"upload", cmddesc.Effect{Kind: cmddesc.EffectNet, Direction: cmddesc.NetOutbound}, true},
		{"ssh transport", cmddesc.Effect{Kind: cmddesc.EffectNet, Direction: cmddesc.NetOutbound, NetProducer: "ssh"}, false},
		{"unlisted kind", cmddesc.Effect{Kind: cmddesc.EffectKind(999)}, true},
	}
	for _, c := range cases {
		if got := writesOrExecutes(c.e); got != c.want {
			t.Errorf("%s: writesOrExecutes = %v, want %v", c.name, got, c.want)
		}
	}
}
