package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// shellcheckForms grades shellcheck, a read-only linter: file operands are
// reads, so linting a file in the project approves; an unmodeled flag and a
// file outside the readable zones stay unapproved.
var shellcheckForms = []struct {
	command string
	want    evalcontract.Decision
}{
	{"cd <ROOT> && shellcheck -s bash script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck -s bash -S warning a.sh b.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck --shell=bash --severity=error script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck -x -e SC2086,SC2155 script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck -f json script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck -f diff script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck --rcfile .shellcheckrc script.sh", evalcontract.Approve},
	{"cd <ROOT> && shellcheck script.sh 2>&1 | head -40", evalcontract.Approve},
	{"shellcheck --version", evalcontract.Approve},
	{"shellcheck --help", evalcontract.Approve},
	// An unmodeled flag stays insufficient.
	{"cd <ROOT> && shellcheck --bogus script.sh", evalcontract.Abstain},
	// A redirect to a path outside the project is a write the linter does not make safe.
	{"cd <ROOT> && shellcheck -f diff script.sh > /etc/fix.patch", evalcontract.Abstain},
	{"cd <ROOT> && shellcheck -f diff script.sh | patch -p1", evalcontract.Abstain},
}

func TestShellcheckForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range shellcheckForms {
		cmd := strings.ReplaceAll(f.command, "<ROOT>", root)
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s\n  reason: %s", f.command, resp.Decision, f.want, resp.Reason)
		}
	}
}
