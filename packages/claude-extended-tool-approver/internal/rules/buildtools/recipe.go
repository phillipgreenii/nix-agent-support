package buildtools

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/recipehumanonly"
)

// The recipe runner default (configured by buildtools.recipeRunners).
//
// A call of a configured runner (such as `just`) is approved by default when all
// of these hold, and otherwise is REFUSED (the NoOpinion floor, so a later rule
// cannot approve it) with a reason that names the condition:
//
//	flag              a flag before the recipe fails the strict flag check
//	outside-roots     the justfile that runs is not under one of roots
//	target-unknown    the justfile cannot be found or the directory is not known
//	marker-missing    the repository lacks a file that `requires` asks for
//	env-variable      a variable set for the call is not in allowedEnv
//	recipe-name       the recipe word holds '/', '::' or '='
//	excluded-recipe   a word after the flags is an excluded recipe or starts '_'
//	shell-character   an argument holds a shell metacharacter
//	unresolved-argument  an argument's value cannot be read from the command
//
// The human-only flag and the calls that print a secret are rejected earlier by
// the recipe-human-only rule; nothing here concerns a redirect or a pipe.
const (
	reasonApproved        = recipehumanonly.ReasonPrefix + "approved: "
	reasonFlag            = recipehumanonly.ReasonPrefix + "flag: "
	reasonOutsideRoots    = recipehumanonly.ReasonPrefix + "outside-roots: "
	reasonTargetUnknown   = recipehumanonly.ReasonPrefix + "target-unknown: "
	reasonMarkerMissing   = recipehumanonly.ReasonPrefix + "marker-missing: "
	reasonEnvVariable     = recipehumanonly.ReasonPrefix + "env-variable: "
	reasonRecipeName      = recipehumanonly.ReasonPrefix + "recipe-name: "
	reasonExcludedRecipe  = recipehumanonly.ReasonPrefix + "excluded-recipe: "
	reasonShellCharacter  = recipehumanonly.ReasonPrefix + "shell-character: "
	reasonUnresolvedArgum = recipehumanonly.ReasonPrefix + "unresolved-argument: "
)

// informationalFlags are the forms of the runner that only print: they get the
// directory check and nothing else. The value is how many words the flag takes.
var informationalFlags = map[string]int{"--list": 0, "--show": 1, "--summary": 0, "--usage": 1}

// shellCharacters are the bytes an argument of an approved call may not hold.
const shellCharacters = ";|&$`<>()\n\r"

type recipeRunner struct {
	cfg      configrules.RecipeRunner
	excluded map[string]bool
	env      map[string]bool
}

// newRecipeRunners compiles the valid entries; the first entry of a tool wins.
func newRecipeRunners(cfg []configrules.RecipeRunner) map[string]*recipeRunner {
	out := map[string]*recipeRunner{}
	for _, c := range cfg {
		if strings.TrimSpace(c.Tool) == "" || strings.TrimSpace(c.HumanFlag) == "" || len(c.Roots) == 0 {
			continue
		}
		if out[c.Tool] != nil {
			continue
		}
		out[c.Tool] = &recipeRunner{cfg: c, excluded: toSet(c.ExcludedVerbs), env: toSet(c.AllowedEnv)}
	}
	return out
}

func (r *Rule) refuse(reason string) (hookio.RuleResult, bool, error) {
	res, err := hookio.Refused(r.Name(), reason)
	return res, true, err
}

// recipeLeaf judges leaf `at` of leaves when its command is a configured runner.
// handled is false for any other command.
func (r *Rule) recipeLeaf(input *hookio.HookInput, leaves []cmdparse.ParsedCommand, at int, cwd string) (hookio.RuleResult, bool, error) {
	if len(r.runners) == 0 {
		return hookio.RuleResult{}, false, nil
	}
	pc := leaves[at]
	exec, args := cmdparse.EffectiveExec(pc)
	run := r.runners[exec]
	if run == nil {
		return hookio.RuleResult{}, false, nil
	}
	skipped := len(pc.Args) - len(args)
	tool := run.cfg.Tool

	// Flags before the recipe: the strict check of the tool's own data.
	policy := r.flagPolicyFor(exec)
	policy.strict = true
	info := false
	scan := policy
	scan.allowed = map[string]bool{}
	scan.valueFlags = map[string]int{}
	for k, v := range policy.allowed {
		scan.allowed[k] = v
	}
	for k, v := range policy.valueFlags {
		scan.valueFlags[k] = v
	}
	for name, n := range informationalFlags {
		if n == 0 {
			scan.allowed[name] = true
		} else {
			scan.valueFlags[name] = n
		}
	}
	end, ok := scanFlags(args, scan)
	if !ok {
		return r.refuse(reasonFlag + "a flag before the " + tool + " recipe is not one the configuration lists as safe")
	}
	for _, a := range args[:end] {
		name := a
		if eq := strings.IndexByte(a, '='); eq >= 0 {
			name = a[:eq]
		}
		if _, is := informationalFlags[name]; is && !policy.allowed[name] && policy.valueFlags[name] == 0 {
			info = true
		}
	}

	root, idx, vars := recipeContext(input, leaves, pc)
	engine := input.ParsedRoot != nil

	// Where the justfile is.
	justfile, why := r.locateJustfile(tool, pc, args[:end], scan.valueFlags, cwd, root, idx, engine, vars)
	if why != "" {
		return r.refuse(reasonTargetUnknown + why)
	}
	resolved, err := filepath.EvalSymlinks(justfile)
	if err != nil {
		return r.refuse(reasonTargetUnknown + "the " + tool + " file " + justfile + " cannot be resolved")
	}
	// The strict check read the flags as written. A value the shell fills in must
	// stay one word, or it could bring a flag of its own.
	for i, a := range args[:end] {
		if !pc.ArgIsLiveExpansion(i + skipped) {
			continue
		}
		v, known := cmdparse.ExpandInCommand(a, vars)
		if !known || len(strings.Fields(v)) != 1 {
			return r.refuse(reasonFlag + "the flag value " + a + " does not resolve to one word")
		}
	}
	if !underRoots(resolved, run.cfg.Roots) {
		return r.refuse(reasonOutsideRoots + resolved + " is not under a root the configuration trusts for " + tool)
	}
	if info {
		return approved(r, tool, "an informational call")
	}

	// requires: the repository that holds the justfile.
	if repo := repoRoot(filepath.Dir(resolved)); repo != "" {
		for _, req := range run.cfg.Requires {
			if req.IfExists != "" && !exists(filepath.Join(repo, req.IfExists)) {
				continue
			}
			if !exists(filepath.Join(repo, req.Exists)) {
				return r.refuse(reasonMarkerMissing + "the repository of " + resolved + " lacks " + req.Exists)
			}
		}
	}

	// The environment the call runs in.
	if name := r.disallowedEnv(run, pc, root, idx); name != "" {
		return r.refuse(reasonEnvVariable + name + " is set for the " + tool + " call and is not in allowedEnv")
	}

	// The recipe word and the arguments.
	words := resolveWords(args[end:], func(i int) bool { return pc.ArgIsLiveExpansion(i + skipped + end) }, vars, cmdparse.InCommandLoopVars(root, idx))
	if len(words) > 0 {
		for _, c := range words[0].texts {
			// The word did not look like a flag to the strict check, but its value
			// is one, or is empty and lets the next word take its place.
			if t := strings.TrimSpace(c); t == "" || strings.HasPrefix(t, "-") {
				return r.refuse(reasonFlag + words[0].raw + " resolves to a flag or to nothing in front of the " + tool + " recipe")
			}
			if strings.Contains(c, "/") || strings.Contains(c, "::") || strings.Contains(c, "=") {
				return r.refuse(reasonRecipeName + "the " + tool + " recipe word " + c + " names a path, a module or a variable assignment")
			}
		}
	}
	for _, w := range words {
		for _, c := range w.texts {
			for _, f := range strings.Fields(c) {
				if run.excluded[f] || strings.HasPrefix(f, "_") {
					return r.refuse(reasonExcludedRecipe + f + " is not approved by default")
				}
			}
		}
	}
	for _, w := range words {
		if w.unresolved {
			return r.refuse(reasonUnresolvedArgum + w.raw + " cannot be read from the command text")
		}
		for _, c := range w.texts {
			if strings.ContainsAny(c, shellCharacters) {
				return r.refuse(reasonShellCharacter + "the argument " + w.raw + " holds a shell metacharacter")
			}
		}
		for _, c := range w.texts {
			if strings.ContainsAny(c, "*?") || strings.HasPrefix(c, "~") {
				return r.refuse(reasonUnresolvedArgum + w.raw + " holds a glob or a tilde")
			}
		}
	}
	return approved(r, tool, "every condition of the recipe runner default holds")
}

func approved(r *Rule, tool, why string) (hookio.RuleResult, bool, error) {
	return hookio.RuleResult{Decision: hookio.Approve, Reason: reasonApproved + tool + ": " + why, Module: r.Name()}, true, nil
}

// recipeContext returns the leaves of the whole command, the position of pc in
// them and the variables the command itself sets before it.
func recipeContext(input *hookio.HookInput, own []cmdparse.ParsedCommand, pc cmdparse.ParsedCommand) ([]cmdparse.ParsedCommand, int, map[string]string) {
	root := hookio.RootLeavesOf(input)
	if len(root) == 0 {
		root = own
	}
	// The same text can occur twice, and the leaf does not say which one it is:
	// the last one has every earlier assignment and `cd` in front of it, so a
	// repeated call is judged by the strictest position.
	idx := -1
	for i, l := range root {
		if l.Raw == pc.Raw {
			idx = i
		}
	}
	if idx < 0 {
		return []cmdparse.ParsedCommand{pc}, 0, nil
	}
	if input.ParsedRoot != nil {
		return root, idx, input.InCommandVars
	}
	return root, idx, cmdparse.InCommandVars(root, idx)
}

// locateJustfile returns the justfile that really runs: -f wins over -d; a
// relative value is relative to the working directory of the call; without -f
// the file is searched upward from -d or the working directory. why is
// non-empty when the file or the directory cannot be known.
func (r *Rule) locateJustfile(tool string, pc cmdparse.ParsedCommand, flags []string, valueFlags map[string]int, cwd string, root []cmdparse.ParsedCommand, idx int, engine bool, vars map[string]string) (file, why string) {
	if tool != "just" {
		return "", "the justfile of " + tool + " is not known"
	}
	if strings.Contains(pc.Raw, "env") && envChangesDir(pc.Raw, tool) {
		return "", "env -C changes the working directory of the call"
	}
	if w := r.directoryMoves(root, idx, engine); w != "" {
		return "", w
	}
	if unresolvable(cwd) || !filepath.IsAbs(cwd) {
		return "", "the working directory " + cwd + " is not known from the command text"
	}
	var justfile, workdir string
	haveFile := false
	for i := 0; i < len(flags); i++ {
		name, val, glued := flags[i], "", false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name, val, glued = name[:eq], name[eq+1:], true
		}
		var target *string
		switch name {
		case "-f", "--justfile":
			target = &justfile
			haveFile = true
		case "-d", "--working-directory":
			target = &workdir
		default:
			if n := valueFlags[name]; n > 0 && !glued {
				i += n
			}
			continue
		}
		if !glued {
			if i+1 >= len(flags) {
				return "", "a flag is missing its value"
			}
			i++
			val = flags[i]
		}
		exp, ok := cmdparse.ExpandInCommand(val, vars)
		if !ok {
			return "", "the value " + val + " cannot be read from the command text"
		}
		*target = exp
	}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(cwd, p)
	}
	if haveFile {
		f := abs(justfile)
		if st, err := os.Stat(f); err != nil || st.IsDir() {
			return "", "the file " + f + " does not exist"
		}
		return f, ""
	}
	start := cwd
	if workdir != "" {
		start = abs(workdir)
	}
	if f := searchJustfile(start); f != "" {
		return f, ""
	}
	return "", "no justfile is found from " + start
}

// envChangesDir reports whether the command line runs the tool under `env -C`
// (or `--chdir`), which the parser drops from the leaf.
func envChangesDir(raw, tool string) bool {
	fields := strings.Fields(raw)
	inEnv := false
	for _, f := range fields {
		if filepath.Base(f) == tool && inEnv {
			return false
		}
		if f == "env" || strings.HasSuffix(f, "/env") {
			inEnv = true
			continue
		}
		if inEnv && (strings.HasPrefix(f, "-C") || strings.HasPrefix(f, "--chdir") ||
			strings.HasPrefix(f, "-S") || strings.HasPrefix(f, "--split-string")) {
			return true
		}
	}
	return false
}

// directoryMoves says why an earlier command of the expression leaves the
// working directory of leaf idx unknown, or "". The engine hands the rule the
// directory after the `cd` it models; the shapes it does not model are found here.
func (r *Rule) directoryMoves(root []cmdparse.ParsedCommand, idx int, engine bool) string {
	if idx < 0 || idx >= len(root) {
		return ""
	}
	me := root[idx]
	for i := 0; i < idx; i++ {
		l := root[i]
		switch l.Executable {
		case "cd", "pushd", "popd":
		default:
			continue
		}
		if !engine {
			return "a `" + l.Executable + "` before the call is not followed outside the rule engine"
		}
		modelled := (l.Executable == "cd" || l.Executable == "pushd") && len(l.Args) == 1 &&
			!strings.HasPrefix(l.Args[0], "-") && !strings.HasPrefix(l.Args[0], "~")
		if !modelled {
			return "a `" + l.Executable + "` before the call moves to a directory the rule cannot follow"
		}
		if len(l.SubshellScope) > len(me.SubshellScope) || !hasPrefix(me.SubshellScope, l.SubshellScope) {
			return "a `" + l.Executable + "` in a subshell before the call does not apply to it"
		}
		// Only neighbours count: inside a subshell the parser gives a later
		// pipeline the number of an earlier one.
		for _, j := range []int{i - 1, i + 1} {
			if j < 0 || j >= len(root) {
				continue
			}
			if o := root[j]; o.PipelineID >= 0 && o.PipelineID == l.PipelineID && o.PipelineIndex-l.PipelineIndex == j-i {
				return "a `" + l.Executable + "` in a pipeline before the call does not apply to it"
			}
		}
	}
	return ""
}

func hasPrefix(path, prefix []int) bool {
	if len(prefix) > len(path) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func unresolvable(p string) bool {
	for _, comp := range strings.Split(filepath.ToSlash(p), "/") {
		if strings.ContainsAny(comp, "$`*?") || strings.HasPrefix(comp, "~") {
			return true
		}
	}
	return p == ""
}

// searchJustfile looks for the justfile upward from dir, as just does: the name
// `justfile` in any case, or `.justfile`.
func searchJustfile(dir string) string {
	for {
		if entries, err := os.ReadDir(dir); err == nil {
			hidden := ""
			for _, e := range entries {
				p := filepath.Join(dir, e.Name())
				if st, err := os.Stat(p); err != nil || st.IsDir() {
					continue
				}
				if strings.EqualFold(e.Name(), "justfile") {
					return p
				}
				if e.Name() == ".justfile" {
					hidden = p
				}
			}
			if hidden != "" {
				return hidden
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// underRoots reports whether the symlink-resolved path lies under one of the
// configured roots, which are resolved the same way.
func underRoots(resolved string, roots []string) bool {
	home, _ := os.UserHomeDir()
	for _, root := range roots {
		if root == "~" || strings.HasPrefix(root, "~/") {
			if home == "" {
				continue
			}
			root = filepath.Join(home, strings.TrimPrefix(root, "~"))
		}
		if !filepath.IsAbs(root) {
			continue
		}
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(real, resolved)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// repoRoot returns the directory that holds the .git entry above dir, or "".
func repoRoot(dir string) string {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// disallowedEnv returns the first variable that is set for the call and is not
// in allowedEnv: a prefix assignment of the call, or a variable exported earlier
// in the command. A plain assignment or a loop variable stays in the shell, so it
// counts only when it reaches the recipe's environment all the same: the session
// already exports that name, or `set -a` is on.
func (r *Rule) disallowedEnv(run *recipeRunner, pc cmdparse.ParsedCommand, root []cmdparse.ParsedCommand, idx int) string {
	for _, ev := range pc.EnvVars {
		if !run.env[ev.Name] {
			return ev.Name
		}
	}
	allExport := false
	check := func(name string, exported bool) string {
		if name == "" || run.env[name] {
			return ""
		}
		if _, inSession := os.LookupEnv(name); !exported && !allExport && !inSession {
			return ""
		}
		return name
	}
	for i := 0; i < idx && i < len(root); i++ {
		l := root[i]
		switch l.Executable {
		case "set":
			for j, a := range l.Args {
				if (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "a")) ||
					(a == "allexport" && j > 0 && l.Args[j-1] == "-o") {
					allExport = true
				}
			}
		case "":
			for _, ev := range l.EnvVars {
				if n := check(ev.Name, false); n != "" {
					return n
				}
			}
		case "export", "declare", "typeset", "local", "readonly":
			exported := l.Executable == "export"
			for _, ev := range l.EnvVars {
				if n := check(ev.Name, exported); n != "" {
					return n
				}
			}
			for _, a := range l.Args {
				if strings.HasPrefix(a, "-") {
					exported = exported || (strings.HasPrefix(a, "-") && strings.Contains(a, "x"))
					continue
				}
				name := a
				if j := strings.IndexAny(a, "=["); j >= 0 {
					name = a[:j]
				}
				name = strings.TrimSuffix(name, "+")
				if n := check(name, exported); n != "" {
					return n
				}
			}
		}
	}
	for _, b := range pc.LoopVars {
		if n := check(b.Name, false); n != "" {
			return n
		}
	}
	return ""
}

// word is one argument: the texts it can have once the variables of the command
// are resolved.
type word struct {
	raw        string
	texts      []string
	unresolved bool
}

func resolveWords(args []string, live func(int) bool, vars map[string]string, loop map[string][]string) []word {
	out := make([]word, len(args))
	var merged map[string][]string
	for i, a := range args {
		w := word{raw: a, texts: []string{a}}
		if live(i) {
			if merged == nil {
				merged = cmdparse.MergeInCommandVars(vars, loop)
			}
			cands, ok := cmdparse.ExpandInCommandMulti(a, merged)
			if !ok {
				w.unresolved = true
			} else {
				w.texts = cands
			}
		}
		out[i] = w
	}
	return out
}

// JudgeRunnerLeaf judges leaf `at` of leaves when its command is a configured
// recipe runner, for a caller outside the rule chain (the effect engine's
// adapter). handled is false for any other command. The verdict is the runner
// default alone: an Approve, or a refusal (Decision NoOpinion) whose reason
// names the failed condition. cwd is the directory the call runs in; the caller
// sets input.ParsedRoot only when that directory already follows the `cd`
// commands before the call (see directoryMoves).
func (r *Rule) JudgeRunnerLeaf(input *hookio.HookInput, leaves []cmdparse.ParsedCommand, at int, cwd string) (hookio.RuleResult, bool, error) {
	return r.recipeLeaf(input, leaves, at, cwd)
}
