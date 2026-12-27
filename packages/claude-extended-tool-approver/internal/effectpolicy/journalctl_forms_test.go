package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// journalctlForms grades the journalctl spec through the full effect engine:
// read forms approve; the state-changing Commands (vacuum, rotate, flush,
// sync, relinquish-var, setup-keys, update-catalog) must never approve.
var journalctlForms = []struct {
	command string
	want    evalcontract.Decision
	note    string
}{
	{"journalctl -u foo.service --since '1 hour ago' --no-pager", evalcontract.Approve, ""},
	{"journalctl -g ERROR -u foo --no-pager", evalcontract.Approve, ""},
	{"journalctl --list-boots", evalcontract.Approve, ""},
	{"journalctl -b -p err -n 50 --no-pager", evalcontract.Approve, ""},
	{"journalctl --disk-usage", evalcontract.Approve, ""},
	// -b takes an optional GLUED argument (--boot[=ID]): `-b -1` is -b alone
	// followed by an option word, so the unknown-flag abstain is correct; the
	// glued and long spellings are the approving forms.
	{"journalctl -b-1 --no-pager", evalcontract.Approve, "glued boot offset"},
	{"journalctl --boot=-1 -u foo --no-pager", evalcontract.Approve, "long form with a boot offset"},
	{"journalctl -b -1 --no-pager", evalcontract.Abstain, "decision: -1 after a spaced -b parses as an unknown flag -1"},
	{"journalctl --vacuum-size=1G", evalcontract.Abstain, "vacuum deletes journal files"},
	{"journalctl --vacuum-time=2d", evalcontract.Abstain, "vacuum deletes journal files"},
	{"journalctl --vacuum-files=2", evalcontract.Abstain, "vacuum deletes journal files"},
	{"journalctl --rotate", evalcontract.Abstain, "rotate mutates the journal"},
	{"journalctl --flush", evalcontract.Abstain, "flush writes the journal"},
	{"journalctl --sync", evalcontract.Abstain, "sync mutates the journal"},
	{"journalctl --relinquish-var", evalcontract.Abstain, "mutating command"},
	{"journalctl --smart-relinquish-var", evalcontract.Abstain, "mutating command"},
	{"journalctl --setup-keys", evalcontract.Abstain, "generates sealing keys"},
	{"journalctl --update-catalog", evalcontract.Abstain, "rewrites the catalog"},
	{"journalctl --vacuum-s=1G", evalcontract.Abstain, "abbreviated vacuum must not approve"},
	{"journalctl --rot", evalcontract.Abstain, "abbreviated rotate must not approve"},
}

func TestJournalctlForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range journalctlForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, strings.TrimSpace(resp.Reason))
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve row must say why", f.command)
		}
	}
}
