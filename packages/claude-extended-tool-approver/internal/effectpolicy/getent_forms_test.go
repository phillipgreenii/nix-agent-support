package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// getentForms grades the getent spec through the full effect engine: read-only
// NSS lookups in the closed database set approve; anything unmodeled abstains.
var getentForms = []struct {
	command string
	want    evalcontract.Decision
	note    string
}{
	{"getent hosts git.example.test", evalcontract.Approve, ""},
	{"getent passwd root", evalcontract.Approve, ""},
	{"getent group docker", evalcontract.Approve, ""},
	{"getent ahostsv4 example.test", evalcontract.Approve, ""},
	{"getent -i hosts example.test", evalcontract.Approve, ""},
	{"getent --version", evalcontract.Approve, ""},
	{"getent shadow root", evalcontract.Abstain, "shadow returns password hashes"},
	{"getent gshadow wheel", evalcontract.Abstain, "gshadow returns password hashes"},
	{"getent -s files passwd root", evalcontract.Abstain, "-s can select another NSS module"},
	{"getent aliases", evalcontract.Abstain, "database outside the closed set"},
}

func TestGetentForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range getentForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, strings.TrimSpace(resp.Reason))
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve row must say why", f.command)
		}
	}
}
