package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// nixExecCommandForms pins `nix develop|shell -c ARGV`: the inner command is
// judged as a child, so a violating one rejects; the wrapper is never
// sufficient, so nothing here may approve (the flake's shellHook and packages
// stay unseen). Every non-Reject row must stay Abstain.
var nixExecCommandForms = []pluginForm{
	{"nix", "nix develop -c rm -rf /", evalcontract.Reject, ""},
	{"nix", "nix develop --command rm -rf /", evalcontract.Reject, ""},
	{"nix", "nix shell nixpkgs#coreutils -c rm -rf /", evalcontract.Reject, ""},
	{"nix", "nix shell nixpkgs#coreutils --command rm -rf /", evalcontract.Reject, ""},
	{"nix", "nix develop -c bats tests", evalcontract.Abstain, "the wrapper is never sufficient, so an approvable inner command still abstains"},
	{"nix", "nix develop -c true", evalcontract.Abstain, "the wrapper is never sufficient"},
	{"nix", "nix shell nixpkgs#jq -c jq .", evalcontract.Abstain, "the wrapper is never sufficient"},
	{"nix", "nix develop -c 'cat ~/.ssh/id_rsa'", evalcontract.Abstain, "the quoted word is one argv element, not a judgeable command; never approvable"},
	{"nix", "nix shell x#y -c cat ~/.ssh/id_rsa", evalcontract.Reject, ""},
	{"nix", "nix develop", evalcontract.Abstain, "bare develop starts an interactive shell"},
	{"nix", "nix develop -c", evalcontract.Abstain, "no command operand"},
	{"nix", "nix develop -c $CMD", evalcontract.Abstain, "a runtime-expanded command cannot be judged"},
	{"nix", "nix develop --option -c true", evalcontract.Abstain, "-c consumed as a flag value leaves the wrapper insufficient"},
	{"nix", "nix develop -- -c true", evalcontract.Abstain, "after -- the token is not the -c flag"},
}

// TestNixExecCommandForms runs every row through the full effect engine.
func TestNixExecCommandForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range nixExecCommandForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision == evalcontract.Approve {
			t.Errorf("%s: APPROVED; the nix -c wrapper must only reject or abstain\n  reason: %s", f.command, resp.Reason)
		}
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
	}
}
