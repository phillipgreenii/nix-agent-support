package recipehumanonly

import (
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hooktypes"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

// progress is a partly matched display form: the first `matched` words of the
// form's command have been seen.
type progress struct{ form, matched int }

// displays reports whether argv holds a recipe of d followed by one of its
// forms. It reads argv once and keeps every partial match, so several recipes in
// one call, options before the subcommand, an argument that holds several words
// and a loop variable with several values all need no special case.
func displays(d configrules.RecipeDisplayArgs, argv []word) bool {
	open := map[progress]bool{}
	for _, w := range argv {
		next := map[progress]bool{}
		for _, text := range w.texts {
			now := open
			for _, token := range strings.Fields(text) {
				var hit bool
				if now, hit = step(d, now, token); hit {
					return true
				}
			}
			for p := range now {
				next[p] = true
			}
		}
		open = next
	}
	return false
}

// step advances every partial match by one token and reports a full match.
func step(d configrules.RecipeDisplayArgs, open map[progress]bool, token string) (map[progress]bool, bool) {
	next := map[progress]bool{}
	for p := range open {
		f := d.Forms[p.form]
		switch {
		case p.matched == len(f.Command):
			if f.When == configrules.RecipeDisplayAnyArg || sameFlag(f.When, token) {
				return nil, true
			}
			next[p] = true
		case strings.HasPrefix(token, "-"):
			next[p] = true // an option of the program before its subcommand
		case token == f.Command[p.matched]:
			p.matched++
			if p.matched == len(f.Command) && always(f) {
				return nil, true
			}
			next[p] = true
		}
	}
	for _, verb := range d.Verbs {
		if recipeName(token) != verb {
			continue
		}
		for i, f := range d.Forms {
			if len(f.Command) == 0 && always(f) {
				return nil, true
			}
			next[progress{form: i}] = true
		}
	}
	return next, false
}

// always treats a missing condition as the strict one.
func always(f configrules.RecipeDisplayForm) bool {
	return f.When == configrules.RecipeDisplayAlways || f.When == ""
}

// recipeName drops the directory or module a recipe is addressed through
// (dir/recipe, module::recipe).
func recipeName(token string) string {
	token = token[strings.LastIndexByte(token, '/')+1:]
	if i := strings.LastIndex(token, "::"); i >= 0 {
		token = token[i+2:]
	}
	return token
}

// sameFlag compares two flags by name: -x and --x are the same, a glued value is
// ignored.
func sameFlag(flag, token string) bool {
	if !strings.HasPrefix(token, "-") {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimLeft(token, "-"), "=")
	return name != "" && name == strings.TrimLeft(flag, "-")
}

// dupStdoutRe finds stdout duplicated onto another descriptor (>&2), which the
// lowering does not record as a redirection.
var dupStdoutRe = regexp.MustCompile(`(^|\s)1?>&\s*[0-9]`)

// stdout says where the command's output goes: its own redirection first, then
// its pipeline, then whatever encloses it. A redirection of an enclosing group
// (`{ ...; } > f`) is not seen, so the call counts as printing.
func stdout(pc cmdparse.ParsedCommand, p place, sc scope) sink {
	if cmdparse.CapturesStdout(pc) {
		if dupStdoutRe.MatchString(pc.Raw) {
			return sinkTranscript
		}
		for _, rd := range pc.Redirections {
			if rd.Kind != hooktypes.RedirectStdout && rd.Kind != hooktypes.RedirectAll {
				continue
			}
			target := words([]string{rd.Path}, func(int) bool { return rd.LiveExpansion }, p, sc)[0]
			for _, t := range target.texts {
				if strings.HasPrefix(t, ">(") {
					return sinkPipe
				}
				if strings.HasPrefix(t, "/dev/") || strings.HasPrefix(t, "/proc/") {
					return sinkTranscript
				}
			}
		}
		return sinkFile
	}
	if p.hasDownstream() {
		return sinkPipe
	}
	return sc.out
}
