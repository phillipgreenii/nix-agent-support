package effectgraph

import (
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hooktypes"
)

// resolveKnownVars replaces the live expansions of a leaf's arguments and
// redirect targets with their values when, and only when, every reference in
// the word is KNOWN: a literal assignment earlier in the same straight-line
// expression (ctx.Vars) or a variable of the vetted environment snapshot
// (ctx.KnownEnv). Operator rulings (Phillip, 2026-11-26): only known variables
// are substituted; command substitution is never evaluated; a word that cannot
// be resolved stays live ("undetermined"), which the path policies abstain on.
//
// It is all-or-nothing per word and fails closed, with the same refusals as
// the program-text resolver (interpreter.go resolveStraightLine): a leaf whose
// source has a single quote or backslash is left untouched (words arrive
// post-unquote, so a literal `'$X'` is indistinguishable from a reference),
// and cmdparse.ExpandInCommand refuses an unknown name, `${X:-d}`, `$(..)`,
// `$1`, a glob or a leading `~`. In-command assignments shadow the snapshot,
// as in the shell. The executable word is never resolved.
func resolveKnownVars(leaf cmdparse.ParsedCommand, ctx cmddesc.Context) cmdparse.ParsedCommand {
	if (len(ctx.Vars) == 0 && len(ctx.KnownEnv) == 0) || strings.ContainsAny(leaf.Raw, "'\\") {
		return leaf
	}
	vars := make(map[string]string, len(ctx.Vars)+len(ctx.KnownEnv))
	for k, v := range ctx.KnownEnv {
		vars[k] = v
	}
	for k, v := range ctx.Vars {
		if cmdparse.StraightLineSafeValue(v) {
			vars[k] = v
		} else {
			delete(vars, k) // shadowed by a value we cannot splice
		}
	}
	var live []bool
	var args []string
	for i, a := range leaf.Args {
		if !leaf.ArgIsLiveExpansion(i) {
			continue
		}
		v, ok := cmdparse.ExpandInCommand(a, vars)
		// A value that resolves to an option-shaped word never rides as a
		// literal: the operator did not see which option it names.
		if !ok || (strings.HasPrefix(v, "-") && !strings.HasPrefix(a, "-")) {
			continue
		}
		if args == nil {
			args = append([]string(nil), leaf.Args...)
			live = make([]bool, len(leaf.Args))
			for j := range live {
				live[j] = leaf.ArgIsLiveExpansion(j)
			}
		}
		args[i], live[i] = v, false
	}
	if args != nil {
		leaf.Args, leaf.ArgLiveExpansion = args, live
	}
	var redirs []hooktypes.Redirection
	for i, r := range leaf.Redirections {
		if !r.LiveExpansion {
			continue
		}
		v, ok := cmdparse.ExpandInCommand(r.Path, vars)
		if !ok {
			continue
		}
		if redirs == nil {
			redirs = append(redirs, leaf.Redirections...)
		}
		redirs[i].Path, redirs[i].LiveExpansion = v, false
	}
	if redirs != nil {
		leaf.Redirections = redirs
	}
	return leaf
}
