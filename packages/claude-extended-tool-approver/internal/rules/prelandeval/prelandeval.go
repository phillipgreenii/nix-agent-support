// Package prelandeval approves, in the LIVE hook, `pre-land-eval [--no-ifd]
// <repo-path> <ref>` and `pre-land-eval --help`.
//
// # Why a legacy rule as well as the command spec
//
// The cmddesc schema (internal/cmddesc/registry_repo_base.go, preLandEvalSchema)
// feeds only the effect engine behind evaluate, replay and the golden corpus.
// The live PreToolUse hook decides through the rule chain built in
// internal/setup, which had no pre-land-eval rule, so the form abstained live
// and an unattended (dontAsk) lander could not run it bare. This rule is the
// live-hook half of that schema, in the style of the pgreconcilerepo rule.
//
// # Classification
//
//   - APPROVE `--help` / `-h` as the only argument.
//   - APPROVE an optional leading --no-ifd, then exactly one absolute, plain
//     repo operand that the path evaluator can read, then exactly one plain ref
//     (no leading dash), when the working directory is inside a git/go/pn
//     workspace: the tool evaluates the repo's flake, which executes its Nix
//     code, so it carries the schema's trusted-checkout Exec fact. Through
//     ceta's bgrun unwrapping, `bgrun NAME -- pre-land-eval <repo> <ref>` is
//     judged by this same payload rule, and a `cd <dir> &&` prefix leaves the
//     same payload leaf.
//   - NOT approved: any other flag, a third positional, a relative or
//     runtime-expanded operand, an absolute-path executable, and any leaf with
//     a redirection, process substitution, heredoc or live expansion.
package prelandeval

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pathspec"
)

// Rule approves the pre-land-eval forms.
type Rule struct {
	pe *patheval.PathEvaluator
}

// New constructs the rule; pe judges the repo operand.
func New(pe *patheval.PathEvaluator) *Rule { return &Rule{pe: pe} }

func (r *Rule) Name() string { return "pre-land-eval" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pre-land-eval: read bash command: %w", err)
	}
	for _, pc := range parsed {
		// Bare name only: an absolute-path executable is an untrusted identity.
		if pc.Executable != "pre-land-eval" {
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
			return hookio.RuleResult{Decision: hookio.Approve, Reason: "pre-land-eval: " + why, Module: r.Name()}, nil
		}
	}
	return hookio.NotApplicable()
}

func (r *Rule) classify(args []string, cwd string) (string, bool) {
	for _, a := range args {
		if !plain(a) {
			return "", false
		}
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		return "help", true
	}
	if len(args) > 0 && args[0] == "--no-ifd" {
		args = args[1:]
	}
	if len(args) != 2 {
		return "", false
	}
	repo, ref := args[0], args[1]
	if strings.HasPrefix(repo, "-") || strings.HasPrefix(ref, "-") || !filepath.IsAbs(repo) {
		return "", false
	}
	if r.pe == nil || !r.pe.Evaluate(repo).CanRead() {
		return "", false
	}
	if cwd == "" || !pathspec.InsideMarkerWorkspace(pathspec.DefaultKinds(), []string{"git", "go", "pn"}, patheval.ResolveRealPath(cwd)) {
		return "", false
	}
	return "eval-only pre-land check of a workspace repo (trusted checkout)", true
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
