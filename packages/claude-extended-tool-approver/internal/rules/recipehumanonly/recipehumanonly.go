// Package recipehumanonly is CETA's reject rule for recipe runners (such as
// just): a runner call that carries the human-only flag, or that would print a
// secret into the transcript, is Rejected in every permission mode. The rule is a
// mechanism only. The runner, its flag, the recipes and forms that print a secret
// and the message all come from buildtools.recipeRunners in rules.json; without
// an entry there the rule is not applicable to anything.
//
// # Classification (Bash only, over the whole command)
//
// REJECT human-flag: a runner call with the flag in an argument, after quoting
// and the variables the command itself sets are resolved. An argument that
// contains the flag among other words counts, because a recipe splits it again.
//
// REJECT human-flag-expansion: the flag is anywhere in the command while an
// argument of a runner call is a live expansion, or the flag is an argument of a
// command whose name is an expansion that cannot be resolved.
//
// REJECT human-flag-evaluator: either of the above inside text or argv that
// another program runs (a shell's -c text, heredoc, here-string or piped input,
// eval, source, xargs, ssh, direnv exec, tmux, find -exec and the other
// launchers of evaluators.go). Such text is parsed like a command, so the tool's
// name in a path, a message or a search pattern is not a call. Text the parser
// cannot read falls back to a word match.
//
// REJECT display-secret: a call that matches a configured display form and whose
// output reaches the transcript. ABSTAIN display-pipe when it goes into a pipe.
// Into a file the rule has no opinion.
//
// Everything else is NotApplicable and the rest of the chain decides. The rule
// never approves.
//
// The rule MUST be registered before config-rules, which approves a consumer's
// approvedCommands entry argument-blind.
package recipehumanonly

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

// RuleName is the rule's name in the chain and the Module of its verdicts.
const RuleName = "recipe-human-only"

// The prefixes of this rule's reasons. Every recipe runner reason is
// "recipe-runner/<slug>: <text>", with a text that depends on the configuration
// only, so the decision log can be grouped by it.
const (
	ReasonPrefix             = "recipe-runner/"
	ReasonHumanFlag          = ReasonPrefix + "human-flag: "
	ReasonHumanFlagExpansion = ReasonPrefix + "human-flag-expansion: "
	ReasonHumanFlagEvaluator = ReasonPrefix + "human-flag-evaluator: "
	ReasonDisplaySecret      = ReasonPrefix + "display-secret: "
	ReasonDisplayPipe        = ReasonPrefix + "display-pipe: "
)

// Rule rejects the human-only and the secret-printing recipe runner calls.
type Rule struct{ runners []runner }

// runner is one configured recipe runner with its compiled matchers.
type runner struct {
	tool    string
	flag    string
	display []configrules.RecipeDisplayArgs
	// flagRe finds the flag as a word of its own: `--flag-other` is another flag.
	flagRe *regexp.Regexp
	// toolRe finds the tool as a command word in text that could not be parsed. A
	// '/' bounds the word only after a bin directory, so common/just is no call.
	toolRe *regexp.Regexp
}

// New constructs the rule from the sanitized runner entries.
func New(cfg []configrules.RecipeRunner) *Rule {
	r := &Rule{}
	for _, c := range cfg {
		tool, flag := regexp.QuoteMeta(c.Tool), regexp.QuoteMeta(c.HumanFlag)
		r.runners = append(r.runners, runner{
			tool:    c.Tool,
			flag:    c.HumanFlag,
			display: c.DisplayArgs,
			flagRe:  regexp.MustCompile(`(^|[^A-Za-z0-9_-])` + flag + `($|[^A-Za-z0-9_-])`),
			toolRe:  regexp.MustCompile("(^|[\\s;|&(){}`'\"=#])(\\S*/bin/)?" + tool + "($|[\\s;|&(){}`'\"\\\\])"),
		})
	}
	return r
}

func (r *Rule) Name() string { return RuleName }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" || len(r.runners) == 0 {
		return hookio.NotApplicable()
	}
	leaves, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("%s: read bash command: %w", r.Name(), err)
	}
	// The engine hands the rule one leaf at a time together with the whole command:
	// the flag can sit in another leaf than the call, and a pipeline is a relation
	// between leaves. Outside the engine every leaf is judged.
	at, root, vars := ownLeaves(input, leaves)
	text := input.RootExpression
	if text == "" {
		for _, pc := range root {
			text += pc.Raw + "\n"
		}
	}
	pipe := ""
	for i := range r.runners {
		a := &analysis{runner: &r.runners[i]}
		a.flagAnywhere = a.hasFlag(text)
		for _, i := range at {
			a.walkOne(place{leaves: root, at: i, known: vars}, scope{})
		}
		if a.reject != "" {
			return hookio.RuleResult{Decision: hookio.Reject, Reason: a.reject, Module: r.Name()}, nil
		}
		if pipe == "" {
			pipe = a.abstain
		}
	}
	if pipe != "" {
		return hookio.Refused(r.Name(), pipe)
	}
	return hookio.NotApplicable()
}

// ownLeaves returns the whole command's leaves, the positions of the leaves to
// judge in them, and the variables the engine resolved for those positions (nil
// when it did not: every leaf is then judged with the variables found here).
func ownLeaves(input *hookio.HookInput, leaves []cmdparse.ParsedCommand) (at []int, root []cmdparse.ParsedCommand, vars map[string]string) {
	root = hookio.RootLeavesOf(input)
	if len(root) == 0 {
		root = leaves
	}
	own := false
	for i, pc := range root {
		mine := len(leaves) > 0 && pc.Raw == leaves[0].Raw
		own = own || mine
		// A leaf without a command and without assignments (a for loop's word list)
		// never reaches the rules, so it is judged along with the others.
		if mine || (pc.Executable == "" && len(pc.EnvVars) == 0) {
			at = append(at, i)
		}
	}
	if input.ParsedRoot != nil && own {
		vars = input.InCommandVars
		if vars == nil {
			vars = map[string]string{}
		}
		return at, root, vars
	}
	// A leaf with a heredoc is parsed again on its own and may not be found.
	at = at[:0]
	for i := range root {
		at = append(at, i)
	}
	return at, root, nil
}

// analysis judges one command for one runner. The first reject wins.
type analysis struct {
	*runner
	flagAnywhere bool
	reject       string
	abstain      string
}

// scope is what a leaf inherits from the command around it.
type scope struct {
	vars map[string]string
	// via is set inside text or argv that another program runs.
	via bool
	// openArgs is set when that program adds words of its own to the argv.
	openArgs bool
	// out is where the enclosing program's output goes.
	out   sink
	depth int
}

// sink is where a command's standard output goes.
type sink int

const (
	sinkTranscript sink = iota
	sinkPipe
	sinkFile
)

func (a *analysis) hasFlag(text string) bool {
	return a.flagRe.MatchString(text) || a.flagRe.MatchString(plain(text))
}

func (a *analysis) rejectFlag(slug string, sc scope) {
	if a.reject != "" {
		return
	}
	if sc.via {
		slug = ReasonHumanFlagEvaluator
	}
	a.reject = slug + a.tool + " " + a.flag + " is for a person only; ask the operator to run this recipe"
	if slug != ReasonHumanFlag {
		a.reject += " (if this command only mentions the flag, run the " + a.tool + " call on its own)"
	}
}

// walk judges every leaf of a nested command.
func (a *analysis) walk(leaves []cmdparse.ParsedCommand, sc scope) {
	for i := range leaves {
		a.walkOne(place{leaves: leaves, at: i}, sc)
	}
}

// walkOne judges one leaf and every command substitution below it.
func (a *analysis) walkOne(p place, sc scope) {
	if a.reject != "" {
		return
	}
	pc := p.leaves[p.at]
	a.leaf(pc, p, sc)
	if sc.depth >= maxDepth {
		return
	}
	subs := append(append([]cmdparse.Substitution(nil), pc.Substitutions...), pc.UnquotedHeredocSubstitutions()...)
	for _, ev := range pc.EnvVars {
		if strings.Contains(plain(ev.Value), a.tool) || a.hasFlag(ev.Value) {
			found, _ := cmdparse.AssignmentValueSubstitutions(ev.Value)
			subs = append(subs, found...)
		}
	}
	if len(subs) == 0 {
		return
	}
	sc.vars = p.vars(sc)
	sc.out = sinkTranscript
	sc.depth++
	for _, s := range subs {
		a.walk(s.Leaves, sc)
	}
}

// place is a leaf's position in its own leaf list. known holds the variables the
// engine already resolved for it, if it did.
type place struct {
	leaves []cmdparse.ParsedCommand
	at     int
	known  map[string]string
}

func (p place) vars(sc scope) map[string]string {
	if p.known != nil {
		return p.known
	}
	return cmdparse.OverlayVars(sc.vars, cmdparse.InCommandVars(p.leaves, p.at))
}

// upstream returns the earlier stages of the leaf's own pipeline.
func (p place) upstream() []cmdparse.ParsedCommand {
	me := p.leaves[p.at]
	var out []cmdparse.ParsedCommand
	for _, l := range p.leaves {
		if me.PipelineID >= 0 && l.PipelineID == me.PipelineID && l.PipelineIndex < me.PipelineIndex {
			out = append(out, l)
		}
	}
	return out
}

func (p place) hasDownstream() bool {
	me := p.leaves[p.at]
	for _, l := range p.leaves {
		if me.PipelineID >= 0 && l.PipelineID == me.PipelineID && l.PipelineIndex > me.PipelineIndex {
			return true
		}
	}
	return false
}

// word is one argument: every text it can have, as written and with its quoting
// removed, and whether the shell still expands it at run time.
type word struct {
	raws  []string
	texts []string
	live  bool
}

// words resolves args with the variables set earlier in the same command. An
// argument that cannot be resolved keeps its own text.
func words(args []string, live func(int) bool, p place, sc scope) []word {
	out := make([]word, len(args))
	var vars map[string][]string
	for i, arg := range args {
		out[i] = word{raws: []string{arg}, texts: []string{plain(arg)}, live: live(i)}
		if !out[i].live || !strings.Contains(arg, "$") {
			continue
		}
		if vars == nil {
			vars = cmdparse.MergeInCommandVars(p.vars(sc), cmdparse.InCommandLoopVars(p.leaves, p.at))
		}
		if cands, ok := cmdparse.ExpandInCommandMulti(arg, vars); ok {
			out[i].raws, out[i].texts = cands, out[i].texts[:0]
			for _, c := range cands {
				out[i].texts = append(out[i].texts, plain(c))
			}
		}
	}
	return out
}

// leaf judges one command.
func (a *analysis) leaf(pc cmdparse.ParsedCommand, p place, sc scope) {
	if pc.Executable == "" || sc.depth > maxDepth {
		return
	}
	// Step past a shell keyword the lowering left in command position.
	_, args := cmdparse.EffectiveExec(pc)
	skipped := len(pc.Args) - len(args)
	exec := pc.Executable
	if skipped > 0 {
		exec = pc.Args[skipped-1]
	}
	execLive := strings.ContainsAny(exec, "$`")
	name := words([]string{exec}, func(int) bool { return execLive }, p, sc)[0]
	argv := words(args, func(i int) bool { return pc.ArgIsLiveExpansion(i + skipped) }, p, sc)

	for _, n := range name.texts {
		if execLive && len(strings.Fields(n)) > 1 && !strings.ContainsAny(n, "$`") {
			// An unquoted variable that holds a whole command is split into words.
			for _, t := range joined(argv) {
				a.script(n+" "+t, sc)
			}
			continue
		}
		if a.isTool(n) {
			a.call(pc, argv, p, sc)
			continue
		}
		if execLive && strings.ContainsAny(base(n), "$`") {
			if a.anyFlag(argv) {
				a.rejectFlag(ReasonHumanFlagExpansion, sc)
			}
			a.generatedBySubstitution(pc, sc)
		}
		a.evaluator(base(n), pc, argv, p, sc)
	}
}

func (a *analysis) anyFlag(argv []word) bool {
	for _, w := range argv {
		for _, t := range w.texts {
			if a.flagRe.MatchString(t) {
				return true
			}
		}
	}
	return false
}

// call judges one runner call.
func (a *analysis) call(pc cmdparse.ParsedCommand, argv []word, p place, sc scope) {
	if a.anyFlag(argv) {
		a.rejectFlag(ReasonHumanFlag, sc)
		return
	}
	if a.flagAnywhere {
		open := sc.openArgs
		for _, w := range argv {
			open = open || w.live
		}
		if open {
			a.rejectFlag(ReasonHumanFlagExpansion, sc)
			return
		}
	}
	for _, d := range a.display {
		if !displays(d, argv) {
			continue
		}
		switch stdout(pc, p, sc) {
		case sinkFile:
		case sinkPipe:
			if a.abstain == "" {
				a.abstain = ReasonDisplayPipe + d.Message + " (the output goes into a pipe)"
			}
		default:
			a.reject = ReasonDisplaySecret + d.Message
			return
		}
	}
}
