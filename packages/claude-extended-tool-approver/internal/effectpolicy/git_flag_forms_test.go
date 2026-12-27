package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// gitFlagForms inventories the git flag rows modeled from this host's
// `git <verb> -h` / `git help <verb>` text (git 2.54.0), each beside a
// negative control for the dangerous sibling. Reject and Abstain rows record
// why they are deliberate exceptions.
var gitFlagForms = []pluginForm{
	// fetch -u lifts only git's guard on fetching into the checked-out branch.
	{"git", "git fetch -u origin", evalcontract.Approve, ""},
	{"git", "git fetch --update-head-ok origin", evalcontract.Approve, ""},
	{"git", "git fetch -u --upload-pack=/tmp/x origin", evalcontract.Abstain, "--upload-pack runs a program: unmodeled flag"},
	{"git", "git fetch -u https://example.com/r.git", evalcontract.Abstain, "a URL remote is not a plain remote name"},
	// diff output-indicator options only change the marker characters.
	{"git", "git diff --output-indicator-new=+", evalcontract.Approve, ""},
	{"git", "git diff --output-indicator-old=- --output-indicator-context=' '", evalcontract.Approve, ""},
	{"git", "git diff --output=/etc/x --output-indicator-new=+", evalcontract.Abstain, "--output writes outside the project: still decided by its own path policy"},
	{"git", "git diff --output-indicator-new=+ -- .env", evalcontract.Reject, "a secret pathspec is still judged"},
	// symbolic-ref negations stay on the read form.
	{"git", "git symbolic-ref --no-recurse HEAD", evalcontract.Approve, ""},
	{"git", "git symbolic-ref --no-delete HEAD", evalcontract.Approve, ""},
	{"git", "git symbolic-ref --no-short --recurse HEAD", evalcontract.Approve, ""},
	{"git", "git symbolic-ref --no-delete HEAD refs/heads/other", evalcontract.Abstain, "the two-operand form writes the symbolic ref"},
	{"git", "git symbolic-ref -d HEAD", evalcontract.Abstain, "-d deletes the symbolic ref: unmodeled"},
	// branch --no-contains is a listing filter.
	{"git", "git branch --no-contains HEAD", evalcontract.Approve, ""},
	// A positional without -l/--list creates a branch, which now approves (a
	// RefMoving write, abstaining only on the canonical clone's primary branch).
	{"git", "git branch --no-contains HEAD newbranch", evalcontract.Approve, ""},
}

func TestGitFlagForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range gitFlagForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
