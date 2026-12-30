package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// A process substitution inside a vetted-host ssh command abstains: the
// content flow of its inputs over ssh is not modelled. A plain remote
// command is unaffected.
func TestRemoteProcessSubstitutionAbstains(t *testing.T) {
	root := t.TempDir()
	eval := func(cmd string) evalcontract.Decision {
		return Evaluate(evalcontract.Request{
			Command: cmd, CWD: root, ProjectRoot: root, VettedHosts: []string{"host"},
		}, cmddesc.DefaultRegistry(), DefaultPolicies(), DefaultGraphPolicies()).Decision
	}
	if got := eval(`ssh host 'diff <(uname -r) <(uname -m)'`); got != evalcontract.Abstain {
		t.Errorf("remote process substitution: got %v, want Abstain", got)
	}
	if got := eval(`ssh host 'uname -r'`); got != evalcontract.Approve {
		t.Errorf("remote plain command: got %v, want Approve", got)
	}
}
