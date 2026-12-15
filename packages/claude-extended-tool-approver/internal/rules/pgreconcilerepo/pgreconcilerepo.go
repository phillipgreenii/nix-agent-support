// Package pgreconcilerepo approves, in the LIVE hook, `pg-reconcile-repo
// <repo-path>` and `pg-reconcile-repo --help`.
//
// # Why a legacy rule as well as the command spec
//
// The cmddesc schema (internal/cmddesc/registry_repo_base.go,
// pgReconcileRepoSchema) feeds only the effect engine that drives evaluate,
// replay and the golden corpus. The live PreToolUse hook decides through the
// rule chain built in internal/setup, which had no pg-reconcile-repo rule, so
// the path form abstained live and an unattended (dontAsk) session was denied
// it. This rule is the live-hook half of that schema, in the style of the
// pggitlander rule.
//
// # Classification
//
//   - APPROVE `--help` / `-h` as the only argument.
//   - APPROVE exactly one absolute, plain operand that the path evaluator can
//     write (the tool rebases the repo), when the working directory is inside a
//     git/go/pn workspace: the tool runs the repository's own pre-land gate, so
//     it carries the schema's trusted-checkout Exec fact. Through ceta's bgrun
//     unwrapping, `bgrun NAME -- pg-reconcile-repo <path>` is judged by this
//     same payload rule, and a `cd <dir> &&` prefix leaves the same payload
//     leaf.
//   - NOT approved: --check-cmd (runs an arbitrary command), --no-check (skips
//     the pre-land gate), any other flag, a second positional, a relative or
//     runtime-expanded operand, an absolute-path executable, and any leaf with
//     a redirection, process substitution, heredoc or live expansion.
package pgreconcilerepo

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pathspec"
)

// Rule approves the pg-reconcile-repo path and help forms.
type Rule struct {
	pe *patheval.PathEvaluator
}

// New constructs the rule; pe judges the repo operand.
func New(pe *patheval.PathEvaluator) *Rule { return &Rule{pe: pe} }

func (r *Rule) Name() string { return "pg-reconcile-repo" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pg-reconcile-repo: read bash command: %w", err)
	}
	for _, pc := range parsed {
		// Bare name only: an absolute-path executable is an untrusted identity.
		if pc.Executable != "pg-reconcile-repo" {
			continue
		}
		if len(pc.Redirections) > 0 || len(pc.ProcessSubstitutions) > 0 || pc.HasHeredoc {
			continue
		}
		live := false
		for _, l := range pc.ArgLiveExpansion {
			live = live || l
		}
		if live {
			continue
		}
		if why, ok := r.classify(pc.Args, input.CWD); ok {
			return hookio.RuleResult{Decision: hookio.Approve, Reason: "pg-reconcile-repo: " + why, Module: r.Name()}, nil
		}
	}
	return hookio.NotApplicable()
}

func (r *Rule) classify(args []string, cwd string) (string, bool) {
	if len(args) != 1 || !plain(args[0]) {
		return "", false
	}
	op := args[0]
	if op == "--help" || op == "-h" {
		return "help", true
	}
	if strings.HasPrefix(op, "-") || !filepath.IsAbs(op) {
		return "", false
	}
	if r.pe == nil || !r.pe.Evaluate(op).CanWrite() {
		return "", false
	}
	if cwd == "" || !pathspec.InsideMarkerWorkspace(pathspec.DefaultKinds(), []string{"git", "go", "pn"}, patheval.ResolveRealPath(cwd)) {
		return "", false
	}
	return "reconcile a workspace repo (trusted checkout)", true
}

// plain reports whether tok carries no shell metacharacter, quote, backslash,
// expansion or control character.
func plain(tok string) bool {
	if tok == "" || strings.ContainsAny(tok, ";&|<>()$`\\\"'{}*?[]!~#\x7f") {
		return false
	}
	for _, r := range tok {
		if r < 0x20 {
			return false
		}
	}
	return true
}
