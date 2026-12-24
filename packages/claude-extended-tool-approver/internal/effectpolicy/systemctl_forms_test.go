package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// systemctlForms grades the systemctl spec through the full effect engine:
// read-only queries approve, and every service-control or system-state verb
// must not approve.
var systemctlForms = []struct {
	command string
	want    evalcontract.Decision
	note    string
}{
	{"systemctl status sshd", evalcontract.Approve, ""},
	{"systemctl is-active sshd", evalcontract.Approve, ""},
	{"systemctl list-units --failed", evalcontract.Approve, ""},
	{"systemctl --user list-units --all --no-pager --plain", evalcontract.Approve, ""},
	{"systemctl cat sshd", evalcontract.Approve, ""},
	{"systemctl show sshd", evalcontract.Approve, ""},
	{"systemctl is-enabled sshd", evalcontract.Approve, ""},
	{"systemctl restart sshd", evalcontract.Abstain, "service control is unmodeled"},
	{"systemctl start sshd", evalcontract.Abstain, "service control is unmodeled"},
	{"systemctl stop sshd", evalcontract.Abstain, "service control is unmodeled"},
	{"systemctl enable sshd", evalcontract.Abstain, "unit-file change is unmodeled"},
	{"systemctl disable sshd", evalcontract.Abstain, "unit-file change is unmodeled"},
	{"systemctl mask sshd", evalcontract.Abstain, "unit-file change is unmodeled"},
	{"systemctl daemon-reload", evalcontract.Abstain, "manager reload is unmodeled"},
	{"systemctl kill sshd", evalcontract.Abstain, "signals processes"},
	{"systemctl reboot", evalcontract.Abstain, "reboots the host"},
}

func TestSystemctlForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range systemctlForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, strings.TrimSpace(resp.Reason))
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve row must say why", f.command)
		}
	}
}
