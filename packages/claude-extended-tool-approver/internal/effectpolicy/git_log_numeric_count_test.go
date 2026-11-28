package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestGitLogNumericCount pins the "git log -<number>" spelling of
// --max-count (git help log, Commit Limiting): an inert count, so a log with
// it approves, while a non-digit suffix, an unmodeled flag and the --output
// file sink are not widened by it.
func TestGitLogNumericCount(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	cases := []struct {
		name string
		cmd  string
		want evalcontract.Decision
	}{
		{"log_numeric", "git log -5", evalcontract.Approve},
		{"log_numeric_oneline", "git log --oneline -5", evalcontract.Approve},
		{"log_numeric_single_digit", "git log -1", evalcontract.Approve},
		{"log_explicit_n_still_approves", "git log -n 5", evalcontract.Approve},
		{"log_numeric_suffix_abstains", "git log -5x", evalcontract.Abstain},
		{"log_unmodeled_flag_abstains", "git log --no-such-flag", evalcontract.Abstain},
		{"log_numeric_output_sink_not_approved", "git log -1 --output /srv/outside-zone/x.diff", evalcontract.Abstain},
	}
	for _, c := range cases {
		resp := Evaluate(evalcontract.Request{Command: c.cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != c.want {
			t.Errorf("%s: %q = %v (%s), want %v", c.name, c.cmd, resp.Decision, resp.Reason, c.want)
		}
	}
}
