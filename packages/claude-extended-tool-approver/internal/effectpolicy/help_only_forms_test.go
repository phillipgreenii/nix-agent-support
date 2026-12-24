package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// helpOnlyForms inventories the bare `<tool> <verb> --help` forms and bare
// `pg-hooks` that approve (each prints usage text and exits; verified by
// running the tool's own --help on this host), with the negative controls
// that MUST NOT approve: the same verb with any other argument builds,
// installs, applies or reaches a registry.
var helpOnlyForms = []pluginForm{
	{"docker", "docker build --help", evalcontract.Approve, ""},
	{"docker", "docker build .", evalcontract.Abstain, "a real build is not modeled"},
	{"docker", "docker build", evalcontract.Abstain, "a bare build is not the help form"},
	{"docker", "docker build --help .", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"docker", "docker build -t x --help", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"docker", "docker build -h", evalcontract.Abstain, "-h is not the modeled spelling"},
	{"docker", "docker build --push --help", evalcontract.Abstain, "a push flag next to --help is not a bare help request"},
	{"npm", "npm install --help", evalcontract.Approve, ""},
	{"npm", "npm install", evalcontract.Abstain, "a bare install writes node_modules and contacts a registry"},
	{"npm", "npm install lodash", evalcontract.Abstain, "a package install is not modeled"},
	{"npm", "npm install --help lodash", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"npm", "npm install -g --help", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"kubectl", "kubectl apply --help", evalcontract.Approve, ""},
	{"kubectl", "kubectl --context prod apply --help", evalcontract.Approve, ""},
	{"kubectl", "kubectl apply -f x.yaml", evalcontract.Abstain, "an apply is a cluster mutation"},
	{"kubectl", "kubectl apply --help -f x.yaml", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"kubectl", "kubectl apply -f x.yaml --help", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"kubectl", "kubectl delete --help", evalcontract.Approve, ""},
	{"kubectl", "kubectl delete pod x", evalcontract.Abstain, "a delete is a cluster mutation"},
	{"pg-hooks", "pg-hooks", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks help", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks help run", evalcontract.Abstain, "help takes no operand"},
	{"pg-hooks", "pg-hooks --verbose", evalcontract.Abstain, "a flags-only invocation is not the bare form"},
	{"pg-hooks", "pg-hooks run pre-push -- --verbose", evalcontract.Abstain, "the -- tail goes to prek, which accepts --config"},
	{"pg-hooks", "pg-hooks run pre-push -- --config /tmp/x.yaml", evalcontract.Abstain, "prek --config names arbitrary hooks"},
	{"yq", "yq -s '.a' f.yaml", evalcontract.Abstain, "-s writes files named by the expression result"},
	{"yq", "yq --split-exp '.a' f.yaml", evalcontract.Abstain, "--split-exp writes files named by the expression result"},
	{"yq", "yq --split-exp-file x.expr f.yaml", evalcontract.Abstain, "--split-exp-file writes files named by an expression"},
}

// TestHelpOnlyForms runs every inventoried form through the full effect engine.
func TestHelpOnlyForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range helpOnlyForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
