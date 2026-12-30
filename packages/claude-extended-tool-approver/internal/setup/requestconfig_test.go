package setup

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/claudecodeadapter"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

func loadKubeFixture(t *testing.T) *configrules.Config {
	t.Helper()
	return configrules.Load(filepath.Join("testdata", "rules-kube-contexts.json"))
}

func evalKubectl(t *testing.T, cfg claudecodeadapter.RequestConfig, command string) evalcontract.Decision {
	t.Helper()
	raw, err := json.Marshal(hookio.BashToolInput{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	cfg.ProjectRoot = t.TempDir()
	cfg.EnvSnapshot = map[string]string{}
	cfg.PgGwmRepos = map[string][]string{}
	resp, err := claudecodeadapter.Evaluate(&hookio.HookInput{CWD: cfg.ProjectRoot, ToolName: "Bash", ToolInput: raw},
		cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
	if err != nil {
		t.Fatal(err)
	}
	return resp.Decision
}

func TestRulesJSONKubeContexts_LoadedAndSanitized(t *testing.T) {
	got := loadKubeFixture(t).KubeContextRules()
	if len(got) != 2 {
		t.Fatalf("want 2 surviving contexts (empty-name and blank-value entries dropped), got %v", got)
	}
	k := got["kagents"]
	if len(k.AllowVerbs) != 3 || !k.AbstainOther || len(k.Allow) != 1 || k.Allow[0] != "read" {
		t.Errorf("kagents rule = %+v", k)
	}
}

func TestRulesJSONKubeContexts_EngineVerdicts(t *testing.T) {
	cfg := RequestConfigFromRules(loadKubeFixture(t))
	tests := []struct {
		cmd  string
		want evalcontract.Decision
	}{
		{"kubectl --context kagents delete pod mypod", evalcontract.Approve},
		{"kubectl --context kagents delete job myjob", evalcontract.Approve},
		{"kubectl --context kagents scale deploy/web --replicas=2", evalcontract.Approve},
		// A listed context without the verb is not approved by the engine.
		{"kubectl --context kdev delete pod mypod", evalcontract.Abstain},
		{"kubectl --context kdev scale deploy/web --replicas=2", evalcontract.Abstain},
		// An unlisted context abstains.
		{"kubectl --context kother delete pod mypod", evalcontract.Abstain},
		{"kubectl --context kother scale deploy/web --replicas=2", evalcontract.Abstain},
	}
	for _, tc := range tests {
		if got := evalKubectl(t, cfg, tc.cmd); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.cmd, got, tc.want)
		}
	}
	// Without the production config the same command is not approved.
	if got := evalKubectl(t, RequestConfigFromRules(nil), "kubectl --context kagents delete pod mypod"); got == evalcontract.Approve {
		t.Errorf("zero config approved delete-pod on kagents")
	}
}
