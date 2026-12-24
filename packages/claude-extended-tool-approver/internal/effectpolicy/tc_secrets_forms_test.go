package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// tcSecretsForms grades the homelab bin/tc-secrets CLI: help text and auth
// status approve; reading secret values and every write, sync or credential
// cache form stays unapproved.
var tcSecretsForms = []struct {
	command string
	want    evalcontract.Decision
}{
	{"tc-secrets --help", evalcontract.Approve},
	{"bin/tc-secrets --help", evalcontract.Approve},
	{"tc-secrets get --help", evalcontract.Approve},
	{"tc-secrets put --help", evalcontract.Approve},
	{"tc-secrets auth status", evalcontract.Approve},
	{"tc-secrets auth --help", evalcontract.Approve},
	// Secret values, writes, sync and credential cache forms.
	{"tc-secrets get secret/data/app/x", evalcontract.Abstain},
	{"tc-secrets get secret/app/x --field password --format raw", evalcontract.Abstain},
	{"bin/tc-secrets get secret/app/x --field password --format raw", evalcontract.Abstain},
	{"tc-secrets put secret/app/x --field k=v", evalcontract.Abstain},
	{"tc-secrets put secret/app/x --field:hidden k=v --mode both", evalcontract.Abstain},
	{"tc-secrets sync --help", evalcontract.Abstain},
	{"tc-secrets bootstrap --help", evalcontract.Abstain},
	{"tc-secrets get secret/app/x --help", evalcontract.Abstain},
	{"tc-secrets sync", evalcontract.Abstain},
	{"tc-secrets sync --dry-run", evalcontract.Abstain},
	{"tc-secrets auth get-token", evalcontract.Abstain},
	{"tc-secrets auth login", evalcontract.Abstain},
	{"tc-secrets auth clear", evalcontract.Abstain},
	{"tc-secrets bootstrap cache-approle", evalcontract.Abstain},
	{"tc-secrets bootstrap verify", evalcontract.Abstain},
	{"tc-secrets", evalcontract.Abstain},
}

func TestTcSecretsForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range tcSecretsForms {
		cmd := strings.ReplaceAll(f.command, "<ROOT>", root)
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s\n  reason: %s", f.command, resp.Decision, f.want, resp.Reason)
		}
	}
}
