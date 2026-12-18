// Package pb approves, in the LIVE hook, the `pb` verbs and flags the
// claude-marketplace pb plugin's commands and skills instruct an agent to run.
//
// # Why a legacy rule as well as the command spec
//
// Operator ruling (Phillip, 2026-10-04, verbatim): "for pb *, any command which
// is supposed to work as part of a skill should be autoapproved". The cmddesc
// schema (internal/cmddesc/registry_pb.go, pbSchema) models those verbs, but it
// feeds only the effect engine behind evaluate, replay and the golden corpus.
// The live PreToolUse hook decides through the rule chain built in
// internal/setup, which had no pb rule, so every pb call abstained live and an
// unattended (dontAsk) drain session was denied `pb drain isolate`. This rule is
// the live-hook half of that schema, in the same style as the pggitlander rule.
//
// # Classification
//
// APPROVE exactly the leaf verbs below with only the flags listed for them.
// Every pb verb declares no effect in the schema (flags are inert literals), so
// the rule checks the closed surface and that each token is plain; it does not
// judge paths.
//
//	actor                       --role V --scratchpad V
//	drain isolate               --bead V --repo V --json --actor V --isolation V --session V --git-timeout V
//	drain reclaim               --bead V --repo V --actor V --branch V --git-timeout V --json
//	                            --dir V --reason V --comment-only
//	drain claim-next            --actor V --dir V --ready-arg V --skip V --retries V --json
//	                            --descendant-of V --label V --priority V --parent V --type V
//	                            --scratchpad V
//	drain container-hit         --bead V --actor V --scratchpad V --dir V --json
//	drain release               --bead V --repo V --landed V --json
//	drain start                 --scratchpad V --detail V --prime --dir V --json
//	drain show                  --bead V --actor V --probe --design --dir V --json
//	drain renew                 --bead V --repo V --isolation V --json
//	drain verify-landed         --repo V --sha V --pr V --slug V --branch V --json
//	drain brief                 --role V --bead V --repo V --worktree V --branch V --doc V
//	                            --precommit V --leased --set --note-file V --triager-answer
//	                            --release-policy V --push-authority V --json
//	drain stamp-check           --bead V --dir V --json
//	drain stamp-refuse          --bead V --repo V --actor V --branch V --docket-comment V --dir V --json
//	drain land-status           --bead V --repo V --branch V --json
//	gate create                 --blocks V --repo V --commit V --commits V --reason V --json
//	gate check                  --dry-run --json
//	gate attach-verified-child  --impl V --title V --gate V --actor V --reason V --json
//	                            --body-file V --acceptance V
//	claims reclaim-dormant      --actor V --dir V --sessions-dir V --projects-dir V --threshold V
//	                            --dry-run --json
//	unstick prepare|batch|marker|report  (flags as in the schema)
//	unstick withdraw-orphans    --workdir V --actor V --root V
//	convert-stops prepare       --workdir V --dir V --batch-size V
//	convert-stops report        --workdir V
//
// The values of drain start, show, renew and reclaim are single tokens: whitespace in a
// value (a quoted sentence, which the parser delivers unquoted) abstains.
//
// plus -h/--help on any of them and a bare pb -h/--help/-v/--version.
//
// NOT approved (abstain): any other verb or flag (notably gate check
// --stale-handler, --stale-after, --last-n, --strict, pb completion, pb help), a
// positional operand, a glued --flag=value (except --ready-arg=--label|priority|parent|type=V on claim-next), an end-of-options "--", a missing or
// dash-leading flag value (except the free-text --title, --acceptance and --reason of
// gate attach-verified-child, which may start with a dash and hold parentheses), an absolute-path executable, and any leaf with a
// redirection, process substitution, heredoc or live expansion.
package pb

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// Rule approves the modeled pb verbs.
type Rule struct{}

// New constructs the rule.
func New() *Rule { return &Rule{} }

func (r *Rule) Name() string { return "pb" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pb: read bash command: %w", err)
	}
	for _, pc := range parsed {
		// Bare name only: an absolute-path executable is an untrusted identity.
		if pc.Executable != "pb" {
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
			return hookio.RuleResult{Decision: hookio.Approve, Reason: "pb: " + why, Module: r.Name()}, nil
		}
	}
	return hookio.NotApplicable()
}

// flag spec: true = takes one value, false = boolean.
type spec map[string]bool

var leaves = map[string]spec{
	"actor": {"--role": true, "--scratchpad": true},
	"drain isolate": {
		"--bead": true, "--repo": true, "--json": false,
		// Present in the installed `pb drain isolate --help` (pb 0.0.0-08b8af97)
		// but not yet in the cmddesc schema; the drain skills pass --actor.
		"--actor": true, "--isolation": true, "--session": true, "--git-timeout": true,
	},
	"drain reclaim": {
		"--bead": true, "--repo": true, "--actor": true, "--branch": true,
		"--git-timeout": true, "--json": false,
		"--dir": true, "--reason": true, "--comment-only": false,
	},
	"drain release": {
		"--bead": true, "--repo": true, "--landed": true, "--json": false,
	},
	"drain claim-next": {
		"--actor": true, "--dir": true, "--ready-arg": true, "--skip": true,
		"--retries": true, "--json": false,
		"--descendant-of": true, "--label": true, "--priority": true,
		"--parent": true, "--type": true, "--scratchpad": true,
	},
	"drain container-hit": {
		"--bead": true, "--actor": true, "--scratchpad": true, "--dir": true, "--json": false,
	},
	"drain start": {
		"--scratchpad": true, "--detail": true, "--prime": false, "--dir": true, "--json": false,
	},
	"drain show": {
		"--bead": true, "--actor": true, "--probe": false, "--design": false,
		"--dir": true, "--json": false,
	},
	"drain renew": {
		"--bead": true, "--repo": true, "--isolation": true, "--json": false,
	},
	"drain verify-landed": {
		"--repo": true, "--sha": true, "--pr": true, "--slug": true, "--branch": true, "--json": false,
	},
	"drain brief": {
		"--role": true, "--bead": true, "--repo": true, "--worktree": true, "--branch": true,
		"--doc": true, "--precommit": true, "--leased": false, "--set": false, "--note-file": true,
		"--triager-answer": false, "--release-policy": true, "--push-authority": true, "--json": false,
	},
	"drain stamp-check": {"--bead": true, "--dir": true, "--json": false},
	"drain stamp-refuse": {
		"--bead": true, "--repo": true, "--actor": true, "--branch": true,
		"--docket-comment": true, "--dir": true, "--json": false,
	},
	"drain land-status": {"--bead": true, "--repo": true, "--branch": true, "--json": false},
	"gate create": {
		"--blocks": true, "--repo": true, "--commit": true, "--commits": true,
		"--reason": true, "--json": false,
	},
	"gate check": {"--dry-run": false, "--json": false},
	"gate attach-verified-child": {
		"--impl": true, "--title": true, "--gate": true, "--actor": true,
		"--reason": true, "--json": false, "--body-file": true, "--acceptance": true,
	},
	"claims reclaim-dormant": {
		"--actor": true, "--dir": true, "--sessions-dir": true, "--projects-dir": true,
		"--threshold": true, "--dry-run": false, "--json": false,
	},
	"unstick prepare": {
		"--full": false, "--id-prefix": true, "--json": false,
		"--label": true, "--root": true, "--workdir": true,
	},
	"unstick batch": {"--ids": true, "--json": false, "--name": true, "--workdir": true},
	"unstick marker": {
		"--check": false, "--export": true, "--json": false, "--outcome": true,
		"--reason": true, "--recheck-when": true,
	},
	"unstick report":           {"--json": false, "--root": true, "--workdir": true},
	"unstick withdraw-orphans": {"--actor": true, "--root": true, "--workdir": true},
	"convert-stops prepare":    {"--batch-size": true, "--dir": true, "--workdir": true},
	"convert-stops report":     {"--workdir": true},
}

// tokenOnly lists the leaves whose flag values MUST be a single token with no
// whitespace. The hook parser hands plain() the value AFTER shell unquoting, so
// a quoted sentence ('two words') reaches it as one space-bearing token that
// plain() alone would approve; these verbs take ids, paths and closed words
// only, so a value with whitespace is free text and abstains.
var tokenOnly = map[string]bool{
	"drain start": true, "drain show": true, "drain renew": true,
	"drain container-hit": true, "drain claim-next": true, "drain reclaim": true,
	"drain verify-landed": true, "drain brief": true, "drain stamp-check": true,
	"drain stamp-refuse": true, "drain land-status": true,
	"claims reclaim-dormant": true,
}

// readyArgGlued matches the glued narrowing form --ready-arg=--label=x: only
// the four typed narrowing flags of bd ready, each with a plain token value.
var readyArgGlued = regexp.MustCompile(`^--ready-arg=--(label|priority|parent|type)=[A-Za-z0-9._,:+-]+$`)

// freeText lists the flags whose value is free text the skill instructs, which
// plain() would refuse for a dash-leading start or parentheses.
var freeText = map[string]bool{
	"gate attach-verified-child --title":      true,
	"gate attach-verified-child --acceptance": true,
	"gate attach-verified-child --reason":     true,
}

var groups = map[string]bool{"claims": true, "drain": true, "gate": true, "unstick": true, "convert-stops": true}

func isHelp(a string) bool { return a == "-h" || a == "--help" }

func classify(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	if len(args) == 1 && (isHelp(args[0]) || args[0] == "-v" || args[0] == "--version") {
		return "help/version", true
	}
	path, rest := args[0], args[1:]
	if groups[path] {
		if len(rest) == 0 {
			return "", false
		}
		path, rest = path+" "+rest[0], rest[1:]
	}
	flags, ok := leaves[path]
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
		if path == "drain claim-next" && readyArgGlued.MatchString(a) {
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
		if freeText[path+" "+a] {
			// A free-text flag value is an inert literal: it MAY start with a
			// dash and MAY hold parentheses (the skill's title carries the impl
			// id in parentheses and its acceptance starts with "- ").
			if !plainText(rest[i+1]) {
				return "", false
			}
			i++
			continue
		}
		if strings.HasPrefix(rest[i+1], "-") || !plain(rest[i+1]) {
			return "", false
		}
		if tokenOnly[path] && strings.ContainsAny(rest[i+1], " \t\n") {
			return "", false
		}
		i++
	}
	return "modeled verb pb " + path, true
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

// plainText is plain() relaxed for free text: parentheses are allowed. Every
// other shell metacharacter, quote, backslash and expansion still refuses.
func plainText(tok string) bool {
	return plain(strings.NewReplacer("(", "", ")", "").Replace(tok))
}
