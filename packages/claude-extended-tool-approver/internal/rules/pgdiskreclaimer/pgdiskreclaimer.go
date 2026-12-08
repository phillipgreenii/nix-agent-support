// Package pgdiskreclaimer approves, in the LIVE hook, the read-only forms of
// pg-disk-reclaimer that global agent rule C-3 allows an agent to run: "reclaim
// only as a dry run with explicit item ids", plus list and --help. It is the
// live-hook half of the cmddesc schema in internal/cmddesc/registry_pg_disk_reclaimer.go
// (same relationship as the pb and pg-gwm rules): the schema drives only
// evaluate, replay and the golden corpus.
//
// # Classification
//
// APPROVE exactly:
//
//	pg-disk-reclaimer -h | --help
//	pg-disk-reclaimer <list|reclaim> -h | --help          (the help flag alone)
//	pg-disk-reclaimer list [--aggressiveness N] [-v|--verbose]
//	pg-disk-reclaimer reclaim [--aggressiveness N] [-v|--verbose] <item-id>...
//
// where N is a bare non-negative integer and an item id is a plain token that
// does not start with "-". `reclaim` without --apply is the tool's default dry
// run.
//
// NOT approved (abstain): --apply in ANY argument position (the flag is simply
// not in the closed surface, so first, middle and last position all abstain),
// --yes/--no, auto, go-cache-trim, go-cache-wipe (with or without --dry-run),
// validate, any other verb or flag, glued --flag=value, "--", an absolute-path
// executable, an env-assignment prefix (PGDR_* variables redirect the registry
// and tool paths), and any leaf with a redirection, process substitution,
// heredoc or live expansion.
//
// # Decision: a bare `reclaim --aggressiveness N` (no item ids)
//
// NOT approved. Reasons: C-3 says "explicit item ids"; a bare dry run runs every
// qualifying registry item's own display and size command across the whole
// machine, which the approver cannot see or bound; naming ids (found with
// `list`) bounds the dry run to what the agent chose; abstaining costs one extra
// `list` call. A mistaken `--aggressiveness 1 --apply` was once run by accident
// against the real registry, so the closed surface is deliberately narrow.
package pgdiskreclaimer

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// Rule approves the read-only pg-disk-reclaimer forms.
type Rule struct{}

// New constructs the rule.
func New() *Rule { return &Rule{} }

func (r *Rule) Name() string { return "pg-disk-reclaimer-readonly" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("pg-disk-reclaimer-readonly: read bash command: %w", err)
	}
	for _, pc := range parsed {
		if pc.Executable != "pg-disk-reclaimer" {
			continue
		}
		if len(pc.EnvVars) > 0 || len(pc.Redirections) > 0 || len(pc.ProcessSubstitutions) > 0 || pc.HasHeredoc {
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
			return hookio.RuleResult{Decision: hookio.Approve, Reason: "pg-disk-reclaimer: " + why, Module: r.Name()}, nil
		}
	}
	return hookio.NotApplicable()
}

var (
	levelRe = regexp.MustCompile(`^[0-9]+$`)
	idRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:+-]*$`)
)

func isHelp(a string) bool { return a == "-h" || a == "--help" }

func classify(args []string) (string, bool) {
	if len(args) == 1 && isHelp(args[0]) {
		return "help", true
	}
	if len(args) == 0 {
		return "", false
	}
	verb, rest := args[0], args[1:]
	if verb != "list" && verb != "reclaim" {
		return "", false
	}
	if len(rest) == 1 && isHelp(rest[0]) {
		return "help for " + verb, true
	}
	ids := 0
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "-v" || a == "--verbose":
		case a == "--aggressiveness":
			if i+1 >= len(rest) || !levelRe.MatchString(rest[i+1]) {
				return "", false
			}
			i++
		case strings.HasPrefix(a, "-"):
			return "", false
		case verb == "reclaim" && idRe.MatchString(a):
			ids++
		default:
			return "", false
		}
	}
	if verb == "reclaim" && ids == 0 {
		return "", false
	}
	return "read-only " + verb + " (dry run)", true
}
