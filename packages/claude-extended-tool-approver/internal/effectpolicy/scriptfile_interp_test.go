package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// scriptFileForms guards the python3/perl script-file policy (operator ruling
// 2026-12-24): running an existing script FILE from a trusted checkout
// approves; every inline-code, stdin-script, in-place and unlisted-flag form
// abstains, and so does a run from outside a recognised workspace.
var scriptFileForms = []struct {
	command string
	want    evalcontract.Decision
}{
	{"cd <ROOT> && python3 README.md", evalcontract.Approve},
	{"cd <ROOT> && python3 -I README.md arg1 arg2", evalcontract.Approve},
	{"cd <ROOT> && python3 -B -u README.md --flag value", evalcontract.Approve},
	{"cd <ROOT> && python3 README.md -c 'not an interpreter flag'", evalcontract.Approve},
	{"cd <ROOT> && perl README.md", evalcontract.Approve},
	{"cd <ROOT> && perl -w README.md in.txt out.txt", evalcontract.Approve},
	{"cd <ROOT> && perl README.md -e 'not an interpreter flag'", evalcontract.Approve},
	// Inline code.
	{"cd <ROOT> && python3 -c 'print(1)'", evalcontract.Abstain},
	{"cd <ROOT> && python3 -I -c 'print(1)'", evalcontract.Abstain},
	{"cd <ROOT> && python3 -m http.server", evalcontract.Abstain},
	{"cd <ROOT> && python3 -i README.md", evalcontract.Abstain},
	{"cd <ROOT> && perl -e 'print 1'", evalcontract.Abstain},
	{"cd <ROOT> && perl -E 'say 1'", evalcontract.Abstain},
	{"cd <ROOT> && perl -MPOSIX README.md", evalcontract.Abstain},
	// In-place and implicit-loop edits.
	{"cd <ROOT> && perl -i -pe 's/a/b/' README.md", evalcontract.Abstain},
	{"cd <ROOT> && perl -pi.bak README.md", evalcontract.Abstain},
	{"cd <ROOT> && perl -ne 'print' README.md", evalcontract.Abstain},
	// Script read from stdin, heredoc, bare interpreter.
	{"cd <ROOT> && python3 -", evalcontract.Abstain},
	{"cd <ROOT> && python3 - <<'EOF'\nprint(1)\nEOF", evalcontract.Abstain},
	{"cd <ROOT> && python3 <<'EOF'\nprint(1)\nEOF", evalcontract.Abstain},
	{"cd <ROOT> && echo 'print(1)' | python3", evalcontract.Abstain},
	{"cd <ROOT> && echo 'print(1)' | python3 -", evalcontract.Abstain},
	{"cd <ROOT> && perl -", evalcontract.Abstain},
	{"cd <ROOT> && perl <<'EOF'\nprint 1;\nEOF", evalcontract.Abstain},
	{"cd <ROOT> && python3", evalcontract.Abstain},
	// Unlisted flag, secret-named script, and a script run outside a trusted checkout.
	{"cd <ROOT> && python3 --bogus README.md", evalcontract.Abstain},
	{"cd <ROOT> && python3 /etc/shadow", evalcontract.Abstain},
	{"cd /tmp && python3 /tmp/x.py", evalcontract.Abstain},
}

func TestScriptFileInterpreterForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range scriptFileForms {
		cmd := strings.ReplaceAll(f.command, "<ROOT>", root)
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s\n  reason: %s", f.command, resp.Decision, f.want, resp.Reason)
		}
	}
}
