package claudecodeadapter

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestMonitorCommandJudgedLikeBash: Monitor runs its command in the same shell
// as Bash, so the same text gets the same verdict and reason from either tool,
// in every permission mode.
func TestMonitorCommandJudgedLikeBash(t *testing.T) {
	// The nix test builder sets HOME to its temporary directory, where deleting
	// ~/workspace is rightly approved. Pin a HOME outside every temporary root.
	t.Setenv("HOME", "/home/example-user")
	root := fixture(t)
	cases := []struct {
		command string
		want    evalcontract.Decision
	}{
		{"cat README.md", evalcontract.Approve},
		{"until rg -q done README.md; do sleep 5; done; echo ready", evalcontract.Approve},
		{"echo x > out.log", evalcontract.Approve}, // a write: plan mode must cap it here too
		{"rm -rf ~/workspace", evalcontract.Abstain},
		{"some-unknown-tool --watch", evalcontract.Abstain},
		{"", evalcontract.Abstain},
		{"git push --force origin main", evalcontract.Reject},
		{"cat ~/.config/beads/credentials", evalcontract.Reject},
		{"while true; do cat .env; sleep 5; done", evalcontract.Reject},
	}
	for _, c := range cases {
		t.Run(c.command, func(t *testing.T) {
			if got := evalMode(t, root, "default", "Monitor", map[string]any{"command": c.command, "description": "d", "timeout_ms": 1000, "persistent": false}); got.Decision != c.want {
				t.Errorf("Monitor = %s (%s), want %s", got.Decision, got.Reason, c.want)
			}
			for _, mode := range []string{"default", "auto", "plan"} {
				bash := evalMode(t, root, mode, "Bash", map[string]any{"command": c.command})
				mon := evalMode(t, root, mode, "Monitor", map[string]any{"command": c.command, "description": "d", "timeout_ms": 1000})
				if mon.Decision != bash.Decision || mon.Reason != bash.Reason {
					t.Errorf("%s mode: Monitor = %s (%s), Bash = %s (%s)", mode, mon.Decision, mon.Reason, bash.Decision, bash.Reason)
				}
			}
		})
	}
}

// TestMonitorWebSocketSource: a ws source is a request to its host, decided by
// the vetted-host list ("vetted" in evalMode); WebFetch's default documentation
// hosts do not apply to it.
func TestMonitorWebSocketSource(t *testing.T) {
	root := fixture(t)
	for rawURL, want := range map[string]evalcontract.Decision{
		"wss://vetted/stream":       evalcontract.Approve,
		"ws://vetted:8080/x":        evalcontract.Approve,
		"wss://events.example.com/": evalcontract.Abstain,
		"wss://github.com/x":        evalcontract.Abstain,
		"https://vetted/x":          evalcontract.Abstain,
		"file:///etc/passwd":        evalcontract.Abstain,
		"wss://":                    evalcontract.Abstain,
		"":                          evalcontract.Abstain,
	} {
		got := evalMode(t, root, "default", "Monitor", map[string]any{"ws": map[string]any{"url": rawURL, "protocols": []string{"v1"}}, "description": "d"})
		if got.Decision != want {
			t.Errorf("ws %q = %s (%s), want %s", rawURL, got.Decision, got.Reason, want)
		}
	}
}

// TestMonitorWithoutOneKnownSourceNeverApproves: an input whose source the
// adapter cannot name is not read as harmless.
func TestMonitorWithoutOneKnownSourceNeverApproves(t *testing.T) {
	root := fixture(t)
	ws := `"ws":{"url":"wss://vetted/x"}`
	for raw, want := range map[string]evalcontract.Decision{
		`{}`:                                                   evalcontract.Abstain,
		`{"description":"d"}`:                                  evalcontract.Abstain,
		`{"command":null}`:                                     evalcontract.Abstain,
		`{"command":["rm","-rf","/"]}`:                         evalcontract.Abstain,
		`{"command":"cat README.md",` + ws + `}`:               evalcontract.Abstain,
		`{"command":"cat .env",` + ws + `}`:                    evalcontract.Reject,
		`{"command":"cat README.md","script":"rm -rf /"}`:      evalcontract.Abstain,
		`{"ws":{"url":"wss://vetted/x","command":"rm -rf /"}}`: evalcontract.Abstain,
		`not json`: evalcontract.Abstain,
	} {
		in := &hookio.HookInput{CWD: root, ToolName: "Monitor", ToolInput: json.RawMessage(raw)}
		cfg := RequestConfig{ProjectRoot: root, EnvSnapshot: map[string]string{}, VettedHosts: []string{"vetted"}}
		got, err := Evaluate(in, cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if got.Decision != want {
			t.Errorf("%s = %s (%s), want %s", raw, got.Decision, got.Reason, want)
		}
	}
}
