package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// terraformForms records which terraform subcommands are modeled and which
// stay unmodeled by decision. init downloads providers and modules and writes
// .terraform and the dependency lock file, so it is a write and must abstain.
// providers and providers schema -json are reads (the schema form launches
// provider plugins, as plan does); providers lock and providers mirror write
// files and stay unmodeled.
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
	{"terraform providers", evalcontract.Approve, "modeled read: prints the provider requirement tree"},
	{"terraform -chdir=. providers", evalcontract.Approve, "modeled read"},
	{"terraform providers schema -json", evalcontract.Approve, "modeled read: plugin launch is the same exposure as plan, approved under the same ruling"},
	{"terraform providers lock", evalcontract.Abstain, "negative control: writes the dependency lock file"},
	{"terraform providers mirror /tmp/m", evalcontract.Abstain, "negative control: saves provider plugins to a directory"},
	{"terraform providers mirror", evalcontract.Abstain, "negative control: mirror needs a target directory and writes it"},
	{"terraform providers ./dir", evalcontract.Abstain, "decision: a DIR operand is not modeled"},
	{"terraform providers -weird", evalcontract.Abstain, "unknown flag stays insufficient"},
	{"terraform providers schema", evalcontract.Approve, "schema without -json only errors"},
	{"terraform providers schema -out x", evalcontract.Abstain, "unknown flag stays insufficient"},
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
