package claudecodeadapter

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func evalRaw(t *testing.T, mode, tool, rawInput string) (evalcontract.Response, error) {
	t.Helper()
	root := tempDirUnderRealTmp(t)
	in := &hookio.HookInput{CWD: root, ToolName: tool, ToolInput: []byte(rawInput), PermissionMode: mode}
	return Evaluate(in, RequestConfig{ProjectRoot: root}, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
}

func TestNonBashToolVerdicts(t *testing.T) {
	cases := []struct {
		name, tool, input string
		want              evalcontract.Decision
	}{
		{"skill approves", "Skill", `{"skill":"x"}`, evalcontract.Approve},
		{"agent approves", "Agent", `{"prompt":"x"}`, evalcontract.Approve},
		{"taskstop approves", "TaskStop", `{"task_id":"1"}`, evalcontract.Approve},
		{"monitor approves", "Monitor", `{}`, evalcontract.Approve},
		{"websearch approves", "WebSearch", `{"query":"x"}`, evalcontract.Approve},
		{"webfetch github", "WebFetch", `{"url":"https://github.com/o/r/issues","prompt":""}`, evalcontract.Approve},
		{"webfetch subdomain", "WebFetch", `{"url":"https://sub.pkg.go.dev/x","prompt":""}`, evalcontract.Approve},
		{"webfetch unknown host abstains", "WebFetch", `{"url":"https://evil.example/x","prompt":""}`, evalcontract.Abstain},
		{"webfetch release binary abstains", "WebFetch", `{"url":"https://github.com/o/r/releases/download/v1/a.tgz","prompt":""}`, evalcontract.Abstain},
		{"mcp read verb", "mcp__S__listThings", `{}`, evalcontract.Approve},
		{"mcp allowlisted", "mcp__Atlassian-MCP-Server__getJiraIssue", `{}`, evalcontract.Approve},
		{"mcp mutating", "mcp__S__createThing", `{}`, evalcontract.Abstain},
		{"mcp read plus mutate", "mcp__S__getAndDeleteWidget", `{}`, evalcontract.Abstain},
		{"mcp unknown verb", "mcp__S__frobnicate", `{}`, evalcontract.Abstain},
		{"notebook ordinary path", "NotebookEdit", `{"notebook_path":"NB/a.ipynb"}`, evalcontract.Approve},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := tempDirUnderRealTmp(t)
			input := c.input
			input = replaceAll(input, "NB", root)
			in := &hookio.HookInput{CWD: root, ToolName: c.tool, ToolInput: []byte(input)}
			resp, err := Evaluate(in, RequestConfig{ProjectRoot: root}, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
			if err != nil {
				t.Fatal(err)
			}
			if resp.Decision != c.want {
				t.Fatalf("got %v (%s), want %v", resp.Decision, resp.Reason, c.want)
			}
		})
	}
}

func replaceAll(s, old, new string) string {
	for {
		i := indexOf(s, old)
		if i < 0 {
			return s
		}
		s = s[:i] + new + s[i+len(old):]
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestUnmappedToolsStillAbstain(t *testing.T) {
	for _, tool := range []string{"ExitPlanMode", "EnterPlanMode", "KillShell", "SomeNewTool"} {
		if _, err := evalRaw(t, "", tool, `{}`); err == nil {
			t.Errorf("%s: expected unsupported-tool error (abstain)", tool)
		}
	}
}

func TestNotebookEditPlanModeNeverApproves(t *testing.T) {
	root := tempDirUnderRealTmp(t)
	in := `{"notebook_path":"` + root + `/a.ipynb"}`
	resp, err := evalRaw(t, "default", "NotebookEdit", in)
	if err != nil || resp.Decision != evalcontract.Approve {
		t.Fatalf("default mode: %v %v", resp.Decision, err)
	}
	resp, err = evalRaw(t, "plan", "NotebookEdit", in)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Decision == evalcontract.Approve {
		t.Fatal("plan mode approved a write")
	}
}

// TestNotebookEditUnderNixIsReadOnly pins the adapter side of the
// nix-sandbox failure: the whole /nix tree is a read-only zone by design, so a
// NotebookEdit whose project root lives under it (as t.TempDir() does inside a
// nix build) never approves. The fixtures above therefore build their roots
// under literal /tmp via tempDirUnderRealTmp, not t.TempDir().
func TestNotebookEditUnderNixIsReadOnly(t *testing.T) {
	root := "/nix/var/nix/builds/ceta-fixture"
	in := &hookio.HookInput{CWD: root, ToolName: "NotebookEdit", ToolInput: []byte(`{"notebook_path":"` + root + `/a.ipynb"}`), PermissionMode: "default"}
	resp, err := Evaluate(in, RequestConfig{ProjectRoot: root}, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Decision == evalcontract.Approve {
		t.Fatalf("NotebookEdit under /nix approved (%s); /nix is read-only", resp.Reason)
	}
}
