package recipehumanonly

import (
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// maxDepth bounds the nesting of evaluators and substitutions. Text below it is
// judged by the word match.
const maxDepth = 8

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

var (
	// shells read a script from -c, a heredoc, a here-string or a pipe.
	shells = set("bash", "sh", "zsh", "dash", "ksh", "mksh", "ash", "fish")
	// shellValueOpts are shell options that take the next argument.
	shellValueOpts = set("-o", "+o", "-O", "+O", "--rcfile", "--init-file")
	// textLaunchers join their arguments into text that a shell runs.
	textLaunchers = set("ssh", "tmux", "screen", "watch")
	// argvLaunchers run a command given as separate arguments. cmdparse already
	// unwraps env, command, nice, timeout, nohup, stdbuf and bgrun in command
	// position; they are here for when another launcher runs them. The executable
	// "env:unmodeled-option" is an env call cmdparse could not unwrap.
	argvLaunchers = set("sudo", "doas", "exec", "builtin", "env", "command", "time", "env:unmodeled-option", "parallel", "flock",
		"setsid", "script", "unbuffer", "ionice", "chrt", "taskset", "systemd-run", "unshare", "nsenter",
		"strace", "mise", "devenv", "flox", "busybox", "entr", "caffeinate", "docker", "podman", "kubectl",
		"su", "runuser", "nice", "timeout", "nohup", "stdbuf", "bgrun", "pg-nix-log-wrapped", ",")
	// execFlags introduce a command in the argv of find, fd and nix.
	execFlags = map[string]map[string]bool{
		"find":      set("-exec", "-execdir", "-ok", "-okdir"),
		"fd":        set("-x", "-X", "--exec", "--exec-batch"),
		"fdfind":    set("-x", "-X", "--exec", "--exec-batch"),
		"nix":       set("-c", "--command"),
		"nix-shell": set("--run", "--command"),
	}
	xargsValueOpts = set("-a", "-d", "-E", "-I", "-J", "-L", "-n", "-P", "-R", "-S", "-s",
		"--arg-file", "--delimiter", "--max-args", "--max-procs", "--max-chars", "--process-slot-var")
	// inert are commands for which the words that follow are data, so a later
	// mention of the tool is no call.
	inert = set("git", "bd", "gh", "find", "fd", "tee", "dd", "python", "python3", "perl", "node", "curl")
)

func isInert(name string) bool { return inert[name] || cmdparse.PipeFilterCmds[name] }

func isLauncher(name string) bool {
	return shells[name] || textLaunchers[name] || argvLaunchers[name] || execFlags[name] != nil ||
		name == "eval" || name == "source" || name == "." || name == "xargs" || name == "direnv"
}

// evaluator judges the command or text that the program `name` runs, if it is one
// that runs any.
func (a *analysis) evaluator(name string, pc cmdparse.ParsedCommand, argv []word, p place, sc scope) {
	if !isLauncher(name) {
		return
	}
	in := scope{via: true, openArgs: sc.openArgs, out: stdout(pc, p, sc), depth: sc.depth + 1, vars: p.vars(sc)}
	argvAt := func(i int) {
		if i >= 0 && i < len(argv) {
			a.argv(pc, argv[i:], p, in)
		}
	}
	switch {
	case shells[name]:
		a.shell(pc, argv, p, in)
	case name == "eval":
		a.scripts(joined(argv), in)
		a.generatedBySubstitution(pc, in)
	case name == "source" || name == ".":
		a.generatedBySubstitution(pc, in)
		a.stdin(pc, p, in)
	case name == "xargs":
		in.openArgs = true
		argvAt(xargsCommand(argv))
	case name == "direnv":
		if len(argv) > 2 && argv[0].texts[0] == "exec" {
			argvAt(2)
		}
	case execFlags[name] != nil:
		for i, w := range argv {
			if execFlags[name][w.texts[0]] {
				argvAt(i + 1)
			}
		}
		if name == "nix" && len(argv) > 1 && argv[0].texts[0] == "run" {
			argvAt(1)
		}
	case textLaunchers[name]:
		// tmux types its arguments into a terminal that other calls type into too.
		in.openArgs = in.openArgs || name == "tmux"
		i := a.start(argv)
		if i >= 0 {
			a.scripts(joined(argv[i:]), in)
		}
		if name == "ssh" && (i < 0 || !isInert(firstWord(argv[i])) || mentionsShell(argv[i:])) {
			a.stdin(pc, p, in)
		}
	default:
		i := a.start(argv)
		argvAt(i)
		if i < 0 && name == "parallel" {
			a.stdin(pc, p, in)
		}
	}
}

// argv judges a command given as separate arguments.
func (a *analysis) argv(pc cmdparse.ParsedCommand, argv []word, p place, sc scope) {
	for _, raw := range argv[0].raws {
		if strings.ContainsAny(raw, " \t\n") {
			a.script(scriptText(raw), sc)
			continue
		}
		// pc keeps its redirections, heredocs and pipeline place.
		pc.Executable = raw
		pc.Args = nil
		pc.ArgLiveExpansion = nil
		for _, w := range argv[1:] {
			pc.Args = append(pc.Args, w.raws[0])
			pc.ArgLiveExpansion = append(pc.ArgLiveExpansion, w.live)
		}
		a.leaf(pc, p, sc)
	}
}

// start finds the command among a launcher's own options and operands: the first
// argument that is the tool, another launcher, a command whose words are data, or
// text that mentions the tool.
func (a *analysis) start(argv []word) int {
	for i, w := range argv {
		for _, t := range w.texts {
			first := firstWord(w)
			optionValue := i > 0 && strings.HasPrefix(argv[i-1].texts[0], "-")
			if a.isToolArg(t) || (!optionValue && (isInert(base(first)) || isLauncher(base(first)))) ||
				(strings.ContainsAny(t, " \t\n") && a.toolRe.MatchString(t)) {
				return i
			}
		}
	}
	return -1
}

func firstWord(w word) string {
	if f := strings.Fields(w.texts[0]); len(f) > 0 {
		return f[0]
	}
	return ""
}

func mentionsShell(argv []word) bool {
	for _, line := range joined(argv) {
		for _, f := range strings.Fields(line) {
			if shells[base(strings.Trim(plain(f), ";|&(){}"))] {
				return true
			}
		}
	}
	return false
}

// shell judges the script a shell runs.
func (a *analysis) shell(pc cmdparse.ParsedCommand, argv []word, p place, sc scope) {
	command, readsStdin := false, true
	for i := 0; i < len(argv); i++ {
		t := argv[i].texts[0]
		if t != "-" && (strings.HasPrefix(t, "-") || strings.HasPrefix(t, "+")) {
			if shellValueOpts[t] {
				i++
			} else if !strings.HasPrefix(t, "--") && strings.Contains(t, "c") {
				command = true
			}
			continue
		}
		if t == "-" {
			continue
		}
		readsStdin = false
		if command {
			a.scripts(joined(argv[i:i+1]), sc)
			// "$0" and "$@" of the script are the arguments after it.
			for j := i + 1; j < len(argv); j++ {
				if a.isToolArg(argv[j].texts[0]) {
					a.argv(pc, argv[j:], p, sc)
				}
			}
		}
		break
	}
	a.generatedBySubstitution(pc, sc)
	if readsStdin || hasText(argv, "-s") || hasText(argv, "/dev/stdin") {
		a.stdin(pc, p, sc)
	}
}

func hasText(argv []word, text string) bool {
	for _, w := range argv {
		if w.texts[0] == text {
			return true
		}
	}
	return false
}

// xargsCommand is the index of the command xargs runs, or -1.
func xargsCommand(argv []word) int {
	for i := 0; i < len(argv); i++ {
		t := argv[i].texts[0]
		switch {
		case t == "--":
			return i + 1
		case !strings.HasPrefix(t, "-"):
			return i
		case xargsValueOpts[t]:
			i++
		}
	}
	return -1
}

// stdin judges the script a program reads from its standard input.
func (a *analysis) stdin(pc cmdparse.ParsedCommand, p place, sc scope) {
	a.scripts(stdinTexts(pc), sc)
	a.generated(p.upstream(), sc)
}

// stdinTexts are the heredoc bodies and the here-string of a command.
func stdinTexts(pc cmdparse.ParsedCommand) []string {
	var out []string
	for _, h := range pc.Heredocs {
		out = append(out, h.Body)
	}
	if _, after, ok := strings.Cut(pc.Raw, "<<<"); ok && pc.HasHeredoc {
		out = append(out, plain(strings.TrimSpace(after)))
	}
	return out
}

// generatedBySubstitution judges the text that a command's own substitutions
// hand to it.
func (a *analysis) generatedBySubstitution(pc cmdparse.ParsedCommand, sc scope) {
	for _, s := range pc.Substitutions {
		a.generated(s.Leaves, sc)
	}
}

// generated judges the output of the producers as a script, as far as the
// command text shows it.
func (a *analysis) generated(producers []cmdparse.ParsedCommand, sc scope) {
	sc.via = true
	sc.depth++
	for _, pc := range producers {
		name, args := cmdparse.EffectiveExec(pc)
		switch name {
		case "echo", "printf":
			for len(args) > 1 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
			lines := strings.NewReplacer(`\n`, "\n", `\t`, "\t", "%s", "", "%b", "")
			texts := make([]string, len(args))
			for i, arg := range args {
				texts[i] = lines.Replace(scriptText(arg))
			}
			a.script(strings.Join(texts, " "), sc)
			if name == "printf" && len(texts) > 1 {
				a.script(strings.Join(texts[1:], " "), sc)
			}
		case "cat", "tee":
			a.scripts(stdinTexts(pc), sc)
		default:
			a.mention(pc.Raw, sc)
		}
	}
}

func (a *analysis) scripts(texts []string, sc scope) {
	for _, t := range texts {
		a.script(t, sc)
	}
}

// script judges text that a shell runs.
func (a *analysis) script(text string, sc scope) {
	if a.reject != "" || (!strings.Contains(plain(text), a.tool) && !a.hasFlag(text)) {
		return
	}
	sc.via = true
	sc.depth++
	sp := cmdparse.ParseShell(text)
	a.walk(sp.Leaves, sc)
	if sp.Unparseable || sc.depth > maxDepth {
		a.mention(text, sc)
	}
}

// mention is the fallback for text that cannot be parsed: the tool as a command
// word together with the flag, or with an expansion while the flag is elsewhere.
func (a *analysis) mention(text string, sc scope) {
	if a.toolRe.MatchString(text) &&
		(a.hasFlag(text) || (a.flagAnywhere && (sc.openArgs || strings.ContainsAny(text, "$`")))) {
		a.rejectFlag(ReasonHumanFlagEvaluator, sc)
	}
}
