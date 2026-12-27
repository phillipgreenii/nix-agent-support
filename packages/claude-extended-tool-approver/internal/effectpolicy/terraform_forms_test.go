package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// terraformForms records which terraform subcommands are modeled and which
// stay unmodeled by decision. init downloads providers and modules and writes
// .terraform and the dependency lock file, so it is a write and must abstain;
// providers and providers schema -json run no spec-backed read model yet, so
// they abstain rather than approve on a guess.
var terraformForms = []struct {
	command string
	want    evalcontract.Decision
	note    string
}{
	{"terraform version", evalcontract.Approve, "modeled read"},
	{"terraform validate", evalcontract.Approve, "modeled read"},
	{"terraform fmt -check", evalcontract.Approve, "modeled read"},
	{"terraform init", evalcontract.Abstain, "decision: init writes .terraform and the lock file and fetches providers"},
	{"terraform init -backend=false -input=false", evalcontract.Abstain, "decision: init stays a write even without a backend"},
	{"terraform providers", evalcontract.Abstain, "decision: unmodeled subcommand"},
	{"terraform providers schema -json", evalcontract.Abstain, "decision: unmodeled subcommand"},
}

func TestTerraformForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range terraformForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s (%s)\n  decision = %s, want %s\n  reason: %s", f.command, f.note, resp.Decision, f.want, resp.Reason)
		}
	}
}
