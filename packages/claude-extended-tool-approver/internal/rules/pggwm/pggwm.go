// Package pggwm approves the read-only verbs of the pg-gwm worktree manager in
// the LIVE hook: list, info, preserved list, config check, reap --dry-run,
// completion and version, plus the one lease shape the drain protocol runs
// (`pg-gwm lease --name V -b V --print=path`, see leaseShape).
//
// # Why a legacy rule as well as the command spec
//
// The cmddesc schema (internal/cmddesc/registry_pg_gwm.go) feeds only the
// effect engine that drives evaluate, replay and the golden corpus. The live
// PreToolUse hook decides through the rule chain built in internal/setup, which
// had no pg-gwm approval, so every bare read-only call abstained live while the
// corpus case (which runs the effect engine) approved. This rule is the
// live-hook half of that schema and mirrors its closed surface.
//
// # Classification
//
//   - APPROVE: the read-only verbs above, with only the flags listed here.
//   - NOT approved (left to the rest of the chain / the operator): lease-class
//     verbs, reap without --dry-run, preserved prune, serve, any unknown verb or
//     flag, and any path-valued flag (--repo, --config), which the effect
//     engine path-checks and this rule does not model.
//   - APPROVE (exception to the lease-class line above): exactly the lease shape
//     the drain skills instruct, `lease --name V -b V --print=path` (flags in
//     any order, `--print path` accepted). A router drain worker runs in dontAsk
//     mode, where an unapproved call is denied outright, so without it a worker
//     cannot isolate a bead in a repo with a pg-gwm configuration. Any other
//     lease flag (--repo, --detach, --ttl, ...) still abstains.
//
// The raw-worktree deny lives in the separate pggwmworktree rule and is not
// touched here. A leaf with a redirection, process substitution, heredoc or a
// live expansion in any argument defers.
package pggwm

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// Rule approves read-only pg-gwm verbs. It takes no configuration.
type Rule struct{ pe *patheval.PathEvaluator }

// New constructs the pg-gwm read-only rule.
func New() *Rule { return &Rule{} }

// NewWithPaths constructs the rule with a path evaluator, which lets the
// `lease --repo <abs>` form through when the repository path is writable (the
// effect schema path-checks --repo like git -C). Without one, --repo abstains.
func NewWithPaths(pe *patheval.PathEvaluator) *Rule { return &Rule{pe: pe} }

func (r *Rule) Name() string { return "pg-gwm-readonly" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pg-gwm-readonly: read bash command: %w", err)
	}
	for _, pc := range parsed {
		if filepath.Base(pc.Executable) != "pg-gwm" {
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
		if readOnly(pc.Args, r.pe) {
			return hookio.RuleResult{
				Decision: hookio.Approve,
				Reason:   "pg-gwm: read-only verb",
				Module:   r.Name(),
			}, nil
		}
	}
	return hookio.NotApplicable()
}

type surface struct {
	bools  map[string]bool
	values map[string]bool
	// positionals is the number of plain operands allowed (-1: any).
	positionals int
	// required is a boolean flag that MUST be present.
	required string
}

var common = []string{"--json"}

func mk(bools, values []string, pos int, required string) surface {
	s := surface{bools: map[string]bool{}, values: map[string]bool{"--format": true}, positionals: pos, required: required}
	for _, b := range append(append([]string{}, common...), bools...) {
		s.bools[b] = true
	}
	for _, v := range values {
		s.values[v] = true
	}
	return s
}

var verbs = map[string]surface{
	"list":           mk([]string{"--include-unmanaged"}, nil, 0, ""),
	"info":           mk(nil, []string{"--path", "--id", "--lease-id", "--name", "--print"}, -1, ""),
	"preserved list": mk(nil, nil, 0, ""),
	"config check":   mk(nil, nil, 0, ""),
	"reap":           mk([]string{"--all-repos"}, []string{"--deadline"}, 0, "--dry-run"),
	"completion":     {bools: map[string]bool{}, values: map[string]bool{}, positionals: -1},
	"version":        {bools: map[string]bool{}, values: map[string]bool{}, positionals: 0},
}

func readOnly(args []string, pe *patheval.PathEvaluator) bool {
	if len(args) == 0 {
		return false
	}
	verb, rest := args[0], args[1:]
	if (verb == "preserved" || verb == "config") && len(rest) > 0 {
		verb, rest = verb+" "+rest[0], rest[1:]
	}
	if verb == "lease" {
		if len(rest) == 1 && (rest[0] == "--help" || rest[0] == "-h") {
			return true
		}
		return leaseShape(rest, pe)
	}
	s, ok := verbs[verb]
	if !ok {
		return false
	}
	if s.required != "" {
		s.bools = map[string]bool{s.required: true, "--all-repos": s.bools["--all-repos"], "--json": true}
	}
	seenRequired := s.required == ""
	pos := 0
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if !plain(a) {
			return false
		}
		switch {
		case s.bools[a]:
			if a == s.required {
				seenRequired = true
			}
		case strings.HasPrefix(a, "-"):
			name, glued, hasEq := strings.Cut(a, "=")
			if !s.values[name] {
				return false
			}
			if hasEq {
				if glued == "" {
					return false
				}
				continue
			}
			if i+1 >= len(rest) || strings.HasPrefix(rest[i+1], "-") || !plain(rest[i+1]) {
				return false
			}
			i++
		default:
			pos++
			if s.positionals >= 0 && pos > s.positionals {
				return false
			}
		}
	}
	return seenRequired
}

// leaseShape reports whether args are exactly `--name V -b V --print=path`
// (each once, any order, `--print path` or `--print=path`), every value plain
// and not dash-leading.
func leaseShape(args []string, pe *patheval.PathEvaluator) bool {
	seen := map[string]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !plain(a) {
			return false
		}
		name, val, hasEq := strings.Cut(a, "=")
		if name != "--name" && name != "-b" && name != "--print" && name != "--repo" {
			return false
		}
		if _, dup := seen[name]; dup {
			return false
		}
		if !hasEq {
			if i+1 >= len(args) || !plain(args[i+1]) {
				return false
			}
			i++
			val = args[i]
		}
		if val == "" || strings.HasPrefix(val, "-") {
			return false
		}
		if name == "--repo" && !repoPath(val, pe) {
			return false
		}
		seen[name] = val
	}
	delete(seen, "--repo") // optional; validated above
	return len(seen) == 3 && seen["--print"] == "path"
}

// repoPath reports whether val is an absolute path with no `..` segment that the path evaluator can write (as git -C is judged): the
// canonical clone the lease is taken from. pg-gwm only leases repositories its
// own configuration lists, so the flag selects among those and creates the
// worktree under the configured root, never at the path given.
func repoPath(val string, pe *patheval.PathEvaluator) bool {
	if pe == nil || !filepath.IsAbs(val) || !pe.Evaluate(val).CanWrite() {
		return false
	}
	for _, seg := range strings.Split(val, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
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
