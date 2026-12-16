// Package supportrequest approves, in the LIVE hook, the `support-request` helper's
// verbs and flags.
//
// # Why a legacy rule as well as the command spec
//
// The cmddesc schema (internal/cmddesc/registry_support_request.go) feeds only the
// effect engine behind evaluate, replay and the golden corpus. The live PreToolUse hook
// decides through the rule chain built in internal/setup, so without this rule every
// helper call would abstain live. This rule is the live half of that schema, in the
// style of the pb rule, and a parity test pins the two together.
//
// # Policy
//
// This is the plan's one policy point for who may run the helper. Operator ruling
// (Phillip, 2026-12-10), verbatim: "approve everywhere except when declining. decline
// will be abstained". So the rule APPROVES every verb below with only the flags listed
// for it, and ABSTAINS on `decline` in every session. It never reads whether a session
// is attended: an abstain leaves `decline` to the session's own permission handling,
// which prompts the operator in an attended session and refuses in an unattended one,
// because no role holds a grant for the helper.
//
// # Classification
//
// The verb comes first and every flag, the global ones (--bd-dir, --actor, --json)
// included, comes after it; a global flag before the verb abstains. A flag that belongs
// to another verb's row is unknown for this verb. Free text never rides a flag, so every
// value is one plain token (no whitespace, no shell metacharacter, no leading dash); the
// one exception is a lone "-" for a --*-file flag, which names standard input.
//
// NOT approved (abstain): `decline`, any other verb or flag, a positional operand, a
// glued --flag=value, an end-of-options "--", a missing or dash-leading flag value, an
// absolute-path executable, and any leaf with a redirection, process substitution,
// heredoc or live expansion. -h/--help on a verb and a bare -h/--help/-v/--version are
// approved.
package supportrequest

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// Rule approves the helper's verbs.
type Rule struct{}

// New constructs the rule.
func New() *Rule { return &Rule{} }

func (r *Rule) Name() string { return "support-request" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("support-request: read bash command: %w", err)
	}
	for _, pc := range parsed {
		// Bare name only: an absolute-path executable is an untrusted identity.
		if pc.Executable != "support-request" {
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
		if why, ok := classify(pc.Args); ok {
			return hookio.RuleResult{Decision: hookio.Approve, Reason: "support-request: " + why, Module: r.Name()}, nil
		}
	}
	return hookio.NotApplicable()
}

// flag spec: true = takes one value, false = boolean.
type spec map[string]bool

// globals are the flags every verb takes after its name.
var globals = spec{"--bd-dir": true, "--actor": true, "--json": false}

// bodyFlags are the text-part flags `file` and `amend --replace` share.
var bodyFlags = []string{
	"--title-file", "--ask-file", "--context-file", "--options-file", "--recommendation-file",
	"--steps-file", "--where-file", "--success-file", "--report-file", "--evidence-file",
	"--preserved-file",
}

func verb(value []string, boolean ...string) spec {
	s := spec{}
	for k, v := range globals {
		s[k] = v
	}
	for _, f := range value {
		s[f] = true
	}
	for _, f := range boolean {
		s[f] = false
	}
	return s
}

// leaves is the closed surface. `decline` is deliberately absent.
var leaves = map[string]spec{
	"file": verb(append([]string{
		"--blocks", "--kind", "--rung", "--label", "--meta", "--stop-filed", "--stop-linked",
	}, bodyFlags...)),
	"add-bead":    verb([]string{"--request", "--bead", "--context-file", "--stop-filed", "--stop-linked"}),
	"release":     verb([]string{"--bead"}),
	"rollback":    verb([]string{"--bead", "--withdraw", "--unlink"}),
	"list":        verb([]string{"--bead", "--status", "--filed-by"}),
	"pending":     verb([]string{"--bead"}),
	"blocks":      verb([]string{"--request"}),
	"open":        verb([]string{"--rung"}),
	"fold":        verb([]string{"--bead", "--request"}),
	"respond":     verb([]string{"--request", "--responder", "--resolution", "--response-file"}),
	"ask-context": verb([]string{"--request", "--rung", "--title-file", "--ask-file", "--context-file", "--label"}),
	"hand-up":     verb([]string{"--request", "--from", "--findings-file", "--backend", "--also-remove"}),
	"send-back":   verb([]string{"--request", "--responder", "--note-file"}),
	"not-now":     verb([]string{"--request", "--responder", "--until"}),
	"withdraw":    verb([]string{"--request", "--responder", "--reason-file"}),
	"cancel-work": verb([]string{"--bead", "--responder", "--reason-file"}),
	"amend": verb(append([]string{
		"--request", "--by", "--heading", "--text-file",
	}, bodyFlags...), "--append", "--replace"),
}

func isHelp(a string) bool { return a == "-h" || a == "--help" }

func classify(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	if len(args) == 1 && (isHelp(args[0]) || args[0] == "-v" || args[0] == "--version") {
		return "help/version", true
	}
	name, rest := args[0], args[1:]
	flags, ok := leaves[name]
	if !ok {
		return "", false
	}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if !plain(a) {
			return "", false
		}
		if isHelp(a) {
			continue
		}
		takesValue, known := flags[a]
		if !known {
			return "", false
		}
		if !takesValue {
			continue
		}
		if i+1 >= len(rest) {
			return "", false
		}
		v := rest[i+1]
		if !plain(v) || strings.ContainsAny(v, " \t\n") {
			return "", false
		}
		if strings.HasPrefix(v, "-") && (v != "-" || !strings.HasSuffix(a, "-file")) {
			return "", false
		}
		i++
	}
	return "modeled verb support-request " + name, true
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
