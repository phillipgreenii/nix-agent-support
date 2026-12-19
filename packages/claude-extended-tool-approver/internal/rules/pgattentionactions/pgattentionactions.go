// Package pgattentionactions is CETA's one rule for the pg-attention-actions
// CLI. It is reject-unless-exact: a pool worker runs in bypassPermissions where
// anything not Rejected may execute, so a guard that only declines to approve
// is no guard there.
//
// # Classification (Bash only)
//
// APPROVE only when the whole command is one plain leaf (no compound, no
// environment assignment, no redirection, no live expansion, no comment, no
// wrapper prefix) whose executable is the bare name pg-attention-actions and
// whose arguments are exactly one of:
//
//	run <id>
//	run <id> --client <name>
//	show <id>
//	show --json <id>...
//	list
//	list --json
//
// where <id> and <name> match ^[a-z0-9][a-z0-9-]*$ and <name> is not "menubar".
//
// REJECT every other leaf whose executable basename is pg-attention-actions
// (bare or by any path, directly or behind a prefix the parser unwraps),
// whatever its arguments: an extra or unknown argument, --human in any
// spelling, --client menubar, --notify, a redirection, an environment
// assignment, a live expansion, a prefix, or membership in a compound.
//
// REJECT (backstop) an opaque evaluator (eval, source, ., xargs, or
// bash/sh/zsh/dash with a flag containing "c" or reading a heredoc or
// here-string) whose text contains the word pg-attention-actions.
//
// Everything else is NotApplicable and the rest of the chain decides. The
// Rejects hold in every permission mode; there is no Ask path.
//
// The rule MUST be registered first in RuleChain, before config-rules, which
// approves a consumer's approvedCommands entry argument-blind.
package pgattentionactions

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

const cliName = "pg-attention-actions"

// Rule approves the exact pg-attention-actions forms and rejects the rest.
type Rule struct{}

// New constructs the rule.
func New() *Rule { return &Rule{} }

func (r *Rule) Name() string { return "pg-attention-actions" }

var (
	tokenRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// wordRe finds cliName bounded by start/end or a character other than a
	// letter, digit, '-', '_' or '.', so a '/' before it counts as a boundary.
	wordRe = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])pg-attention-actions($|[^A-Za-z0-9_.-])`)
)

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	leaves, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pg-attention-actions: read bash command: %w", err)
	}
	root := hookio.RootLeavesOf(input)
	alone := len(root) <= 1 && len(leaves) <= 1

	var approve *cmdparse.ParsedCommand
	for i := range leaves {
		pc := leaves[i]
		if filepath.Base(pc.Executable) == cliName {
			if alone && isPlain(pc) && exactForm(pc.Args) {
				approve = &leaves[i]
				continue
			}
			return r.reject(pc), nil
		}
		if isEvaluator(pc) && mentions(pc) {
			return r.rejectBackstop(pc), nil
		}
	}
	if approve != nil {
		return hookio.RuleResult{Decision: hookio.Approve, Reason: "pg-attention-actions: approved exact form", Module: r.Name()}, nil
	}
	return hookio.NotApplicable()
}

// isPlain reports a leaf with no environment, redirection, substitution,
// heredoc, live expansion, comment or wrapper prefix, invoked by the bare name.
func isPlain(pc cmdparse.ParsedCommand) bool {
	if pc.Executable != cliName || len(pc.EnvVars) > 0 || len(pc.Redirections) > 0 ||
		len(pc.ProcessSubstitutions) > 0 || pc.HasHeredoc || pc.Comment != "" {
		return false
	}
	for i := range pc.Args {
		if i >= len(pc.ArgLiveExpansion) || pc.ArgLiveExpansion[i] {
			return false
		}
	}
	// The parser unwraps prefixes (env, command, nice, timeout, bgrun ...), so
	// the first word as written must itself be the bare name.
	f := strings.Fields(pc.Raw)
	return len(f) > 0 && f[0] == cliName
}

func exactForm(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "run":
		switch len(args) {
		case 2:
			return tokenRe.MatchString(args[1])
		case 4:
			return tokenRe.MatchString(args[1]) && args[2] == "--client" &&
				tokenRe.MatchString(args[3]) && args[3] != "menubar"
		}
	case "show":
		if len(args) == 2 {
			return tokenRe.MatchString(args[1])
		}
		if len(args) >= 3 && args[1] == "--json" {
			for _, a := range args[2:] {
				if !tokenRe.MatchString(a) {
					return false
				}
			}
			return true
		}
	case "list":
		return len(args) == 1 || (len(args) == 2 && args[1] == "--json")
	}
	return false
}

func isEvaluator(pc cmdparse.ParsedCommand) bool {
	switch filepath.Base(pc.Executable) {
	case "eval", "source", ".", "xargs":
		return true
	case "bash", "sh", "zsh", "dash":
		if pc.HasHeredoc || len(pc.Heredocs) > 0 {
			return true
		}
		for _, a := range pc.Args {
			if strings.HasPrefix(a, "-") && strings.Contains(a, "c") {
				return true
			}
		}
	}
	return false
}

// mentions reports whether the evaluator's argument text, heredoc body or
// here-string contains the word pg-attention-actions.
func mentions(pc cmdparse.ParsedCommand) bool {
	if wordRe.MatchString(pc.Raw) {
		return true
	}
	for _, a := range pc.Args {
		if wordRe.MatchString(a) {
			return true
		}
	}
	for _, h := range pc.Heredocs {
		if wordRe.MatchString(h.Body) {
			return true
		}
	}
	return false
}

const approvedForms = "run only the approved form alone in its Bash call: " +
	"pg-attention-actions run <id> [--client <name>], show <id>, show --json <id>..., list [--json]"

func (r *Rule) reject(pc cmdparse.ParsedCommand) hookio.RuleResult {
	reason := "pg-attention-actions: not an approved form; " + approvedForms
	return r.rejectWith(reason, pc.Raw+" "+strings.Join(pc.Args, " "))
}

func (r *Rule) rejectBackstop(pc cmdparse.ParsedCommand) hookio.RuleResult {
	reason := "pg-attention-actions: reached through an evaluator (" + filepath.Base(pc.Executable) + "); " + approvedForms
	return r.rejectWith(reason, pc.Raw)
}

func (r *Rule) rejectWith(reason, text string) hookio.RuleResult {
	if strings.Contains(strings.ToLower(text), "human") {
		reason += "; never pass --human: ask the operator to click the offer"
	}
	return hookio.RuleResult{Decision: hookio.Reject, Reason: reason, Module: r.Name()}
}
