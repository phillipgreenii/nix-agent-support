package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// macosProbeForms inventories colima, pmset, log and sw_vers with the negative
// controls that MUST NOT approve (every state-changing form).
var macosProbeForms = []pluginForm{
	{"colima", "colima status", evalcontract.Approve, ""},
	{"colima", "colima status --extended --json", evalcontract.Approve, ""},
	{"colima", "colima status -p dev", evalcontract.Approve, ""},
	{"colima", "colima list", evalcontract.Approve, ""},
	{"colima", "colima ls --json", evalcontract.Approve, ""},
	{"colima", "colima version", evalcontract.Approve, ""},
	{"colima", "colima --help", evalcontract.Approve, ""},
	{"colima", "colima ssh -- uname -a", evalcontract.Approve, ""},
	{"colima", "colima ssh -p dev -- uname -a", evalcontract.Approve, ""},
	{"colima", "colima ssh -- 'uname -a'", evalcontract.Approve, ""},
	{"colima", "colima ssh -- ls /tmp", evalcontract.Abstain, "paths inside the VM are not judged as local paths, so a path operand abstains"},
	{"colima", "colima ssh -- cat /etc/hosts", evalcontract.Abstain, "a path inside the VM abstains"},
	{"colima", "colima ssh -- rm -rf /", evalcontract.Abstain, "rm in the VM is not approved"},
	{"colima", "colima ssh -- 'uname; rm -rf /'", evalcontract.Abstain, "a chained rm inside the VM"},
	{"colima", "colima ssh -- some-unknown-tool --go", evalcontract.Abstain, "unknown inner command"},
	{"colima", "colima ssh", evalcontract.Abstain, "interactive shell"},
	{"colima", "colima ssh --", evalcontract.Abstain, "no command after --"},
	{"colima", "colima ssh uname", evalcontract.Abstain, "command not introduced by --"},
	{"colima", "colima ssh --bogus -- uname", evalcontract.Abstain, "unknown flag"},
	{"colima", "colima --bogus ssh -- uname", evalcontract.Abstain, "unknown global flag"},
	{"colima", "colima exec -- uname", evalcontract.Abstain, "ssh alias is unmodeled"},
	{"colima", "colima delete", evalcontract.Abstain, "deletes the VM"},
	{"colima", "colima delete --force", evalcontract.Abstain, "deletes the VM"},
	{"colima", "colima start", evalcontract.Abstain, "starts a VM; no ruling"},
	{"colima", "colima start --cpu 4 --memory 8", evalcontract.Abstain, "starts a VM; no ruling"},
	{"colima", "colima stop -p dev", evalcontract.Abstain, "stops a VM; no ruling"},
	{"colima", "colima restart", evalcontract.Abstain, "restarts the VM"},
	{"colima", "colima prune", evalcontract.Abstain, "deletes cached assets"},
	{"colima", "colima template", evalcontract.Abstain, "opens an editor"},
	{"colima", "colima update", evalcontract.Abstain, "updates the runtime"},
	{"colima", "colima nerdctl run x", evalcontract.Abstain, "runs a container"},
	{"colima", "colima ssh-config", evalcontract.Abstain, "unmodeled verb"},

	{"pmset", "pmset -g", evalcontract.Approve, ""},
	{"pmset", "pmset -g batt", evalcontract.Approve, ""},
	{"pmset", "pmset -g assertions", evalcontract.Approve, ""},
	{"pmset", "pmset -g log", evalcontract.Approve, ""},
	{"pmset", "pmset -g everything", evalcontract.Approve, ""},
	{"pmset", "pmset -g bogus", evalcontract.Abstain, "argument outside the closed report list"},
	{"pmset", "pmset -g batt extra", evalcontract.Abstain, "more than one argument"},
	{"pmset", "pmset -a sleep 0", evalcontract.Abstain, "changes a power setting"},
	{"pmset", "pmset -b sleep 0", evalcontract.Abstain, "changes a power setting"},
	{"pmset", "pmset sleepnow", evalcontract.Abstain, "sleeps the machine"},
	{"pmset", "pmset displaysleepnow", evalcontract.Abstain, "sleeps the display"},
	{"pmset", "pmset batt", evalcontract.Abstain, "report argument without -g"},
	{"pmset", "pmset", evalcontract.Abstain, "no arguments"},
	{"pmset", "pmset -g -a sleep 0", evalcontract.Abstain, "-g followed by a setting flag"},
	{"pmset", "pmset -a -g", evalcontract.Abstain, "-g must be first"},
	{"pmset", "pmset schedule sleep '1/1/2030 00:00:00'", evalcontract.Abstain, "schedules a power event"},
	{"pmset", "pmset boot", evalcontract.Abstain, "changes state"},
	{"pmset", "pmset -g $ARG", evalcontract.Abstain, "runtime expansion as the report argument"},

	{"log", "log show", evalcontract.Approve, ""},
	{"log", "log show --last 5m", evalcontract.Approve, ""},
	{"log", "log stream", evalcontract.Approve, ""},
	{"log", "log stream --level debug", evalcontract.Approve, ""},
	{"log", "log stats", evalcontract.Approve, ""},
	{"log", "log collect", evalcontract.Abstain, "writes an archive"},
	{"log", "log erase --all", evalcontract.Abstain, "deletes log data"},
	{"log", "log erase", evalcontract.Abstain, "deletes log data"},
	{"log", "log config --mode level:debug", evalcontract.Abstain, "changes logging settings"},
	{"log", "log config --status", evalcontract.Abstain, "config is unmodeled"},
	{"log", "log emit foo", evalcontract.Abstain, "writes a message"},
	{"log", "log repack", evalcontract.Abstain, "writes an archive"},
	{"log", "log show --pager less", evalcontract.Abstain, "--pager runs a program"},
	{"log", "log show --bogus", evalcontract.Abstain, "unknown flag"},
	{"log", "log", evalcontract.Abstain, "no verb"},

	{"sw_vers", "sw_vers", evalcontract.Approve, ""},
	{"sw_vers", "sw_vers --productVersion", evalcontract.Approve, ""},
	{"sw_vers", "sw_vers --buildVersion", evalcontract.Approve, ""},
	{"sw_vers", "sw_vers -productVersion", evalcontract.Approve, ""},
	{"sw_vers", "sw_vers --bogus", evalcontract.Abstain, "unknown flag"},
	{"sw_vers", "sw_vers extra", evalcontract.Abstain, "takes no operand"},
	{"colima", "colima list extra", evalcontract.Abstain, "list takes no operand"},
	{"colima", "colima version extra", evalcontract.Abstain, "version takes no operand"},
}

// TestMacosProbeForms runs every inventoried form through the full effect engine.
func TestMacosProbeForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range macosProbeForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
