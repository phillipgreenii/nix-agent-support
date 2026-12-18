// Package pgrouter approves, in the LIVE hook, `pg-router doctor` and
// `pg-router doctor --clauses`.
//
// # Why a legacy rule as well as the command spec
//
// The cmddesc schema (internal/cmddesc/registry_plugin_support_tools.go) models
// doctor and feeds only the effect engine that drives evaluate, replay and the
// golden corpus. The live PreToolUse hook decides through the rule chain built
// in internal/setup, which had no pg-router rule, so a bare doctor abstained
// live and a dontAsk session was denied it although the schema approved it.
// This rule is the live-hook half of that schema.
//
// # Classification
//
// doctor runs the commands the pg-router config of the working directory names,
// so the schema states an Exec fact judged by the trusted-checkout policy. This
// rule applies the same judgment: APPROVE `doctor` or `doctor --clauses` (and
// nothing else) only when the working directory is inside a git, go or pn
// workspace. Any other verb or flag (--socket, --token), an absolute-path
// executable, and any leaf with a redirection, process substitution, heredoc or
// live expansion abstain.
package pgrouter

import (
	"fmt"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pathspec"
)

// Rule approves the pg-router doctor forms.
type Rule struct{}

// New constructs the rule. It takes no configuration.
func New() *Rule { return &Rule{} }

func (r *Rule) Name() string { return "pg-router-doctor" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pg-router-doctor: read bash command: %w", err)
	}
	for _, pc := range parsed {
		// Bare name only: an absolute-path executable is an untrusted identity.
		if pc.Executable != "pg-router" {
			continue
		}
		if len(pc.Redirections) > 0 || len(pc.ProcessSubstitutions) > 0 || pc.HasHeredoc {
			continue
		}
		live := false
		for _, l := range pc.ArgLiveExpansion {
			live = live || l
		}
		if live || !isDoctor(pc.Args) {
			continue
		}
		if input.CWD == "" || !pathspec.InsideMarkerWorkspace(pathspec.DefaultKinds(), []string{"git", "go", "pn"}, patheval.ResolveRealPath(input.CWD)) {
			continue
		}
		return hookio.RuleResult{
			Decision: hookio.Approve,
			Reason:   "pg-router doctor: config check run from a trusted checkout",
			Module:   r.Name(),
		}, nil
	}
	return hookio.NotApplicable()
}

func isDoctor(args []string) bool {
	switch len(args) {
	case 1:
		return args[0] == "doctor"
	case 2:
		return args[0] == "doctor" && args[1] == "--clauses"
	}
	return false
}
