package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestUnknownEnvNameForms pins docket rule P3 for environment names: an unknown
// name abstains wherever it reaches a program's environment (prefix, export, env
// operand), a name on the known-inert allowlist approves, and a lone assignment
// (a shell variable) keeps its verdict unless the environment snapshot already
// holds the name. Operator ruling, 2026-12-25: a lone R=/abs is a shell
// variable, so `R=/abs; ls $R/x` keeps approving.
func TestUnknownEnvNameForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	tests := []struct {
		name      string
		command   string
		snapshot  []string
		want      evalcontract.Decision
		reasonHas string
	}{
		{"prefix unknown", `FOO=x ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix unknown, seed golden shape", `CETA_UNMODELED_TOKEN=/tmp/x cat README.md`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"export unknown", `export FOO=x`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"env operand unknown", `env FOO=x ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix with substitution value unknown", `T4=$(bd create x --type task) echo hi`, nil, evalcontract.Abstain, ""},
		{"prefix allowlisted", `NO_COLOR=1 ls`, nil, evalcontract.Approve, ""},
		{"export allowlisted", `export NO_COLOR=1`, nil, evalcontract.Approve, ""},
		{"env operand allowlisted", `env LC_ALL=C ls`, nil, evalcontract.Approve, ""},
		{"prefix editor inert true", `GIT_EDITOR=true ls`, nil, evalcontract.Approve, ""},
		{"prefix editor inert colon", `GIT_EDITOR=: ls`, nil, evalcontract.Approve, ""},
		{"prefix sequence editor inert true", `GIT_SEQUENCE_EDITOR=true ls`, nil, evalcontract.Approve, ""},
		{"prefix editor program", `GIT_EDITOR=vim ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix editor path", `GIT_EDITOR=/tmp/x ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix editor near miss", `GIT_EDITOR=true2 ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix editor substitution", `GIT_EDITOR=$(echo true) ls`, nil, evalcontract.Abstain, ""},
		{"prefix editor expansion", `GIT_EDITOR=$X ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix editor inert on git rebase continue", `GIT_EDITOR=true git rebase --continue`, nil, evalcontract.Approve, ""},
		{"prefix config-selecting name", `PAGER=/tmp/x ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix search-path name", `PYTHONPATH=/tmp/x ls`, nil, evalcontract.Abstain, "known-inert allowlist"},
		{"prefix injector", `LD_PRELOAD=/tmp/x.so ls`, nil, evalcontract.Reject, "injector"},
		{"prefix git-locating on git", `GIT_DIR=/tmp/x git status`, nil, evalcontract.Reject, "GIT_DIR"},
		{"lone unknown then use", `R=docs; ls $R/x`, nil, evalcontract.Approve, ""},
		{"lone unknown", `FOO=bar`, nil, evalcontract.Approve, ""},
		{"lone PATH from a temp dir keeps its verdict", `T=$(mktemp -d); PATH="$T/bin:$PATH" ls`, nil, evalcontract.Approve, ""},
		{"lone injector", `LD_PRELOAD=/tmp/x.so; ls`, nil, evalcontract.Reject, "injector"},
		{"lone git-locating", `GIT_DIR=/tmp/x; git status`, nil, evalcontract.Reject, "GIT_DIR"},
		{"lone shell-behaviour", `IFS=/; echo hi`, nil, evalcontract.Abstain, "IFS"},
		{"lone name the snapshot holds", `KUBECONFIG=/x; kubectl get pods`, []string{"KUBECONFIG"}, evalcontract.Abstain, "KUBECONFIG"},
		{"lone name the snapshot lacks", `KUBECONFIG=/x; ls`, []string{"HOME"}, evalcontract.Approve, ""},
		{"read into a shell variable", `read -r key`, nil, evalcontract.Approve, ""},
		{"read into a name the snapshot holds", `read -r KUBECONFIG`, []string{"KUBECONFIG"}, evalcontract.Abstain, "KUBECONFIG"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := Evaluate(evalcontract.Request{Command: tc.command, CWD: root, ProjectRoot: root, EnvSnapshotNames: tc.snapshot}, reg, DefaultPolicies(), DefaultGraphPolicies())
			if resp.Decision != tc.want {
				t.Fatalf("%s\n  decision = %s, want %s\n  reason: %s", tc.command, resp.Decision, tc.want, resp.Reason)
			}
			if tc.reasonHas != "" && !strings.Contains(resp.Reason, tc.reasonHas) {
				t.Errorf("%s\n  reason %q does not contain %q", tc.command, resp.Reason, tc.reasonHas)
			}
		})
	}
}
