package claudecodeadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

// TestRecipeRunnerFollowsCd pins the directory handling of the runner default in
// the effect engine: a `cd` the graph builder tracked moves the call to the
// recipe file of the new directory (so a trusted directory approves and one
// outside the roots does not), and a `cd` to a runtime value abstains.
func TestRecipeRunnerFollowsCd(t *testing.T) {
	base, err := os.MkdirTemp("/tmp", "ceta-recipe-cd-")
	if err != nil {
		t.Skipf("no scratch directory under /tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	mk := func(rel string) string {
		dir := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "justfile"), []byte("deploy target:\n    echo {{ target }}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	trusted, other := mk("trusted"), mk("other")
	cfg := RequestConfig{
		ProjectRoot: trusted,
		EnvSnapshot: map[string]string{},
		Buildtools: configrules.BuildtoolsConfig{RecipeRunners: []configrules.RecipeRunner{
			{Tool: "just", Roots: []string{trusted}, HumanFlag: "--i-am-a-human"},
		}},
	}
	eval := func(cwd, command string) evalcontract.Decision {
		t.Helper()
		raw, _ := json.Marshal(hookio.BashToolInput{Command: command})
		resp, err := Evaluate(&hookio.HookInput{CWD: cwd, ToolName: "Bash", ToolInput: raw}, cfg,
			cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
		if err != nil {
			t.Fatal(err)
		}
		return resp.Decision
	}
	if got := eval(trusted, "just deploy staging"); got != evalcontract.Approve {
		t.Fatalf("trusted directory: %s, want approve", got)
	}
	if got := eval(other, "cd "+trusted+" && just deploy staging"); got != evalcontract.Approve {
		t.Errorf("cd into the trusted directory: %s, want approve", got)
	}
	if got := eval(trusted, "cd "+other+" && just deploy staging"); got == evalcontract.Approve {
		t.Errorf("cd out of the trusted roots: %s, want not approve", got)
	}
	if got := eval(trusted, `cd "$D" && just deploy staging`); got == evalcontract.Approve {
		t.Errorf("cd to a runtime value: %s, want not approve", got)
	}
	if got := eval(trusted, "just deploy staging && rm -rf /"); got == evalcontract.Approve {
		t.Errorf("a runner call next to an unapproved command: %s, want not approve", got)
	}
}
