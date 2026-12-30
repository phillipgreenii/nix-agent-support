package cmddesc

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// Context is the environment an interpretation runs in. The generic
// interpreter in this slice reads neither field; they exist so a schema-driven
// interpreter for a cwd- or env-sensitive command has somewhere to look.
type Context struct {
	CWD string
	Env map[string]string
	// Vars is the in-command shell variables the leaf being interpreted can rely
	// on, as literal values (cmdparse.StraightLineVars; bead pg2-niyyq): the plain,
	// unconditional assignments that precede it in the SAME expression. nil — the
	// ordinary case — means "none", and a live expansion then stays unresolved. The
	// only reader is program(): the outer shell expands `$NAME` inside a
	// double-quoted `bash -c "cd $WT && ..."` script BEFORE bash starts, so the
	// program the child runs is the expanded text.
	Vars map[string]string
	// EnvVars is the strict in-command variable map for resolving a PATH/HOME
	// assignment value (cmdparse.InCommandEnvVars). nil means none.
	EnvVars map[string]string
	// KnownEnv is the vetted environment snapshot (internal/knownenv.Filter): the
	// only variables, besides Vars, whose references in a leaf's words may be
	// replaced by a value. nil means none are known. It is data injected by the
	// caller; nothing here reads the process environment.
	KnownEnv map[string]string
	// ApprovedCommands is the user-layer approvedCommands list (executable
	// basenames). A program on it that has no schema is a trusted identity
	// whose arguments are still judged (see ApprovedProgramEffects). nil means
	// none.
	ApprovedCommands []string
}

// ChildInvocation is a nested command an interpreter found inside an operand
// that the graph builder recurses into. It carries EITHER program TEXT in a
// shell dialect (Dialect "shell", Program) OR an already-split argument vector
// (Dialect "argv", Argv, with ArgvDynamic marking the operands whose value is
// only known at runtime — an xargs item, a replaced token). Source names the
// flag or operand that produced it (`bash -c`, `xargs`) and becomes the label
// of the scope the child is judged in.
type ChildInvocation struct {
	Dialect     string
	Program     string
	Argv        []string
	ArgvDynamic []bool
	// ArgvRuntimeItem marks the ArgvDynamic operands whose value is an item
	// xargs reads from its input (the appended item or a word carrying the
	// replacement token), as opposed to an ordinary live shell expansion.
	// Only xargs sets it.
	ArgvRuntimeItem []bool
	Source          string
	// Remote is the host this child invocation runs ON, when it is a REMOTE
	// child (slice 3aa, tc-lc8f item 4g; tc-vn5z item 4 — ssh's own remote
	// command). "" (the default, every pre-existing producer) means an
	// ordinary LOCAL child (`bash -c`, an xargs/find argv). The graph
	// builder (effectgraph/build.go) reads this to tag the new scope — and
	// every scope nested inside it, transitively — REMOTE, which is what
	// lets a path policy abstain on a path it cannot locally classify
	// without walking the graph itself (see cmddesc.Effect.Remote's doc
	// comment). Set by sshInterpreter (interpreter_ssh.go); no other
	// producer in this slice sets it.
	Remote string
}

// Interpretation is what an Interpreter produces for one leaf: its effects,
// any children to recurse into, and whether the model was SUFFICIENT — i.e.
// every token was understood. An insufficient interpretation still carries
// the effects it did understand, but can never be approved.
type Interpretation struct {
	Effects       []Effect
	Children      []ChildInvocation
	Sufficient    bool
	Insufficiency string
}

// Interpreter maps a parsed leaf plus its schema to an Interpretation. An
// implementation reads only the schema and the leaf; it MUST NOT branch on
// schema.Name.
type Interpreter interface {
	Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation
}

// interpreters is the lookup table for CommandSchema.Interpreter. The empty
// name is the generic, flag-table-driven interpreter; the other keys are the
// only place outside registry data where a command's own argument semantics
// are named — each entry exists because the generic table cannot express how
// that command gives its operands meaning.
var interpreters = map[string]Interpreter{
	"":      GenericInterpreter{},
	"xargs": xargsInterpreter{},
	// nix develop|shell -c ARGV: the inner command is judged as a child and
	// the wrapper stays insufficient - see interpreter_nixexec.go.
	"nix-exec-command": nixExecInterpreter{},
	"curl":             curlInterpreter{},
	"yq":               yqInterpreter{},
	// gh api: read-vs-write classification by method, fields and GraphQL
	// document - see interpreter_ghapi.go.
	"gh-api":       ghAPIInterpreter{},
	"gh-run-rerun": ghRunRerunInterpreter{},
	"find":         findInterpreter{},
	// slice 3y (tc-lc8f item 4f; tc-vn5z item 3): kubectl's own bespoke
	// dispatch (context capture), the `-f -` stdin special case, and cp's
	// local/remote positional split — see interpreter_kubectl.go.
	"kubectl":          kubectlInterpreter{},
	"kubectl-manifest": kubectlManifestInterpreter{},
	"kubectl-cp":       kubectlCpInterpreter{},
	// kubectl kustomize DIR: a local read unless DIR is a remote URL.
	"kubectl-kustomize": kubectlKustomizeInterpreter{},
	// slice 3aa (tc-lc8f item 4g; tc-vn5z item 4): ssh's own bespoke
	// dispatch (the host operand becomes an EffectNet; the REST of the
	// positionals become one shell-dialect ChildInvocation tagged REMOTE) —
	// see interpreter_ssh.go.
	"ssh": sshInterpreter{},
	// slice 3ad (tc-lc8f item 4i; tc-vn5z item 4 follow-up): scp's own
	// bespoke dispatch — EVERY positional operand is classified local or
	// remote by its own text, the LAST one is the destination, a remote
	// operand's path effect is stamped Remote directly (no child scope), and
	// one EffectNet is emitted per distinct remote host — see
	// interpreter_scp.go.
	"scp": scpInterpreter{},
	// P16 (tc-o14i5.3.9): `git config` write forms - see interpreter_gitconfig.go.
	"git-config": gitConfigInterpreter{},
	// git remote / git reflog verb dispatch - see interpreter_gitremote.go.
	"git-remote":               gitRemoteInterpreter{},
	"git-remote-url-write":     gitRemoteURLWriteInterpreter{},
	"git-remote-config-mutate": gitRemoteConfigMutateInterpreter{},
	"git-reflog":               gitReflogInterpreter{},
	// A subcommand whose only approvable form is a bare `--help`.
	"help-only": helpOnlyInterpreter{},
	// nix-prefetch-url / nix-prefetch-git: the first positional URL becomes one
	// inbound EffectNet - see registry_yath_prefetch.go.
	"prefetch": prefetchInterpreter{},
}

// LookupInterpreter resolves a schema's Interpreter name. The empty name
// resolves to GenericInterpreter; an unknown name reports false so the caller
// can mark the node insufficient rather than guess.
func LookupInterpreter(name string) (Interpreter, bool) {
	in, ok := interpreters[name]
	return in, ok
}

// RegisterInterpreter adds (or replaces) a command-level interpreter under
// name. It exists for tests and extension; it is not safe to call
// concurrently with interpretation.
func RegisterInterpreter(name string, in Interpreter) {
	interpreters[name] = in
}

// GenericInterpreter is the flag-table-driven interpreter. It honours `--`
// (when the schema says so), `--flag=value`, POSIX short-flag bundling
// (`-nb`), short-glued values (`-n5`), the three arities, per-flag
// transforms (applied in flag order), the unknown-flag policy, the
// Leading/Rest/Trailing positional layout with its skipped-by-flags
// switches, the stdin token, the data-or-@file convention, program operands
// via the dialect seam, and cmdparse's live-expansion signal (a dynamic path
// effect). It never inspects schema.Name.
//
// It runs in two passes: the scan collects flags (recording which spellings
// appeared) and defers every operand, and the resolve pass assigns positional
// roles once the whole argv is known — so Trailing can see the end — and
// emits effects in argument order. Both passes are shared with the
// command-level interpreters, which run them and then add what the table
// cannot say.
type GenericInterpreter struct{}

// Interpret implements Interpreter.
func (GenericInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	if len(schema.Subcommands) > 0 {
		return interpretSubcommand(leaf, schema, ctx)
	}
	// slice 3aj (tc-8og1 item 3 sub-slice 4; tc-vn5z Q4): a build-tool
	// verb-dispatch wrapper (just, npm run, devbox run) — see
	// interpretVerbDispatch's own doc comment (interpreter_subcommand.go).
	if schema.VerbFamily != "" {
		return interpretVerbDispatch(leaf, schema, ctx)
	}
	st := scan(leaf, schema, ctx)
	st.finish()
	return st.result()
}

// pendingOp is one deferred operand: a positional (role assigned at resolve
// time) or a flag value (role known at scan time, flag naming the spelling
// that carried it).
type pendingOp struct {
	tok        string
	idx        int
	positional bool
	flag       string
	role       OperandRole
	// afterOpts is true for a positional that follows the end-of-options
	// boundary (`--`, or a PositionalsEndOptions command's first positional):
	// the command cannot parse it as an option.
	afterOpts bool
}

// interpState accumulates one interpretation. Insufficiency is recorded at
// the FIRST problem; later tokens are still not trusted.
type interpState struct {
	schema     CommandSchema
	leaf       cmdparse.ParsedCommand
	ctx        Context
	ops        []pendingOp
	flagsSeen  map[string]bool
	effects    []Effect
	children   []ChildInvocation
	transforms []EffectTransform
	pathOps    int
	stdinToken bool
	scanned    bool
	insuff     string
	// cmdDir/cmdDirSet/cmdDirDynamic record the per-command working
	// directory a KindCommandDir operand (`git -C`, `bd -C`) established; see
	// commandDir and rebaseUnderCommandDir.
	cmdDir        string
	cmdDirSet     bool
	cmdDirDynamic bool
	// optName/optNameLive remember the NAME operand of a `--flag NAME VALUE`
	// setting flag (KindOptionName) for the VALUE operand that follows it.
	optName     string
	optNameLive bool
	// refspecs/delRefspecs/refspecOp collect a KindGitRefspec role's operands
	// (see attachRefspecs).
	refspecs    []string
	delRefspecs []string
	// forceRefspec is set by a `+src[:dst]` refspec: the push is a force push.
	forceRefspec bool
	refspecOp    string
}

// scan is the flag pass: it walks the argv, records every modeled flag and
// defers every operand. scanned is false when a token stopped the scan (an
// unknown flag, a missing value), in which case the operands seen so far are
// still resolved but no stdio effects are added and the state is already
// insufficient.
func scan(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) *interpState {
	st := &interpState{schema: schema, leaf: leaf, ctx: ctx, flagsSeen: map[string]bool{}, scanned: true}
	args := leaf.Args
	optionsEnded := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		isFlag := !optionsEnded && strings.HasPrefix(tok, "-") && tok != "-" && tok != schema.Positionals.StdinToken
		if !isFlag {
			st.ops = append(st.ops, pendingOp{tok: tok, idx: i, positional: true, afterOpts: optionsEnded})
			if schema.PositionalsEndOptions {
				optionsEnded = true
			}
			continue
		}
		if tok == "--" && schema.EndOfOptions {
			optionsEnded = true
			continue
		}
		consumed, ok := st.flag(tok, i)
		if !ok {
			st.scanned = false
			break
		}
		i += consumed
	}
	return st
}

// finish is the resolve pass: positional roles, operand effects, and — when
// the scan completed — the schema's implicit and stdio effects.
func (st *interpState) finish() {
	st.resolve()
	if st.scanned {
		st.implicit()
		st.stdio()
	}
}

func (st *interpState) fail(format string, a ...any) {
	if st.insuff == "" {
		st.insuff = fmt.Sprintf(format, a...)
	}
}

// positionals returns the deferred positional operands in argument order.
func (st *interpState) positionals() []pendingOp {
	var out []pendingOp
	for _, op := range st.ops {
		if op.positional {
			out = append(out, op)
		}
	}
	return out
}

// flagValues returns the values carried by any of the named flag spellings,
// in argument order.
func (st *interpState) flagValues(names ...string) []pendingOp {
	var out []pendingOp
	for _, op := range st.ops {
		if op.positional {
			continue
		}
		for _, n := range names {
			if op.flag == n {
				out = append(out, op)
				break
			}
		}
	}
	return out
}

// anyFlagSeen reports whether any of the named spellings appeared.
func (st *interpState) anyFlagSeen(names ...string) bool { return anySeen(names, st.flagsSeen) }

// baseName is the leaf's executable basename, used only to LABEL child
// invocations (`bash -c`); nothing branches on it.
func (st *interpState) baseName() string { return path.Base(st.leaf.Executable) }

// childSource labels a child invocation by the leaf's basename and the flag
// (or positional index) that carried it: `bash -c`, `sh arg 0`.
func (st *interpState) childSource(op pendingOp) string {
	if op.flag != "" {
		return st.baseName() + " " + op.flag
	}
	return fmt.Sprintf("%s arg %d", st.baseName(), op.idx)
}

// resolve assigns roles to the deferred positionals and emits every operand's
// effects in argument order.
func (st *interpState) resolve() {
	n := len(st.positionals())
	roles, reason, ok := st.schema.Positionals.resolveRoles(n, st.flagsSeen)
	if !ok {
		st.fail("%s", reason)
	}
	pos := 0
	for _, op := range st.ops {
		role := op.role
		if op.positional {
			if !ok {
				continue
			}
			role = roles[pos]
			pos++
		}
		st.operand(op, role)
	}
}

// pathToken returns the path text and liveness for a path operand. The lowering
// strips quotes only when the WHOLE word is wrapped in one quote character, so a
// mixed-quoted word (an empty quote pair glued in front of a path, a quoted
// prefix followed by plain text, or a quote pair inside a word) keeps its quote
// characters and, written that way, no longer starts with `/`: read as a plain
// relative name it would classify inside the working directory while the shell
// resolves it elsewhere. Such a word is therefore resolved here the way the
// shell does (each quote pair removed, its text kept), so the evaluator judges
// the path the command will really touch. A value glued to its flag
// (`--target-directory='/etc/'`) is unwrapped first. A word whose quoting cannot
// be resolved exactly (an unbalanced quote, a backslash) is reported live, so
// the evaluator abstains instead of judging the wrong text.
func (st *interpState) pathToken(op pendingOp, live bool) (string, bool) {
	tok := op.tok
	if op.flag != "" && op.idx < len(st.leaf.Args) && st.leaf.Args[op.idx] != tok {
		tok = cmdparse.UnwrapGluedQuotes(tok)
	}
	if live || !strings.ContainsAny(tok, "'\"\\") {
		return tok, live
	}
	if resolved, ok := resolveQuotePairs(tok); ok {
		return resolved, false
	}
	return tok, true
}

// resolveQuotePairs removes each balanced single- or double-quote pair from a
// word and keeps the text between them, as the shell does for a word with no
// expansion in it. ok is false for an unbalanced quote or any backslash, whose
// meaning depends on the quoting context this text no longer records.
func resolveQuotePairs(tok string) (string, bool) {
	if strings.ContainsRune(tok, '\\') {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if c != '\'' && c != '"' {
			b.WriteByte(c)
			continue
		}
		end := strings.IndexByte(tok[i+1:], c)
		if end < 0 {
			return "", false
		}
		inner := tok[i+1 : i+1+end]
		if c == '"' && strings.ContainsAny(inner, "$`") {
			return "", false
		}
		b.WriteString(inner)
		i += end + 1
	}
	return b.String(), true
}

// operand emits the effect for one operand under the given role.
func (st *interpState) operand(op pendingOp, role OperandRole) {
	source := fmt.Sprintf("arg %d", op.idx)
	live := st.leaf.ArgIsLiveExpansion(op.idx)
	switch {
	case role.IsPath():
		if op.positional && st.schema.Positionals.ProgramStdinToken != "" && op.tok == st.schema.Positionals.ProgramStdinToken {
			st.fail("%s names the program text on stdin; abstaining", source)
			return
		}
		if op.positional && st.schema.Positionals.StdinToken != "" && op.tok == st.schema.Positionals.StdinToken && !live {
			st.stdinToken = true
			return
		}
		st.pathOps++
		ptok, plive := st.pathToken(op, live)
		st.effects = append(st.effects, Effect{
			Kind:           EffectPath,
			Path:           ptok,
			Access:         role.pathAccess(),
			Dynamic:        plive,
			Source:         source,
			FromPositional: op.positional,
			GCRoot:         role.GCRoot,
		})
	case role.Kind == KindProgram:
		st.program(role.Dialect, op, source)
	case role.Kind == KindDataOrAtFile:
		st.dataOrAtFile(op, source, live)
	case role.Kind == KindRemote:
		st.effects = append(st.effects, Effect{Kind: EffectRemote, Resource: op.tok, Operation: role.Operation, Dynamic: live, Source: source})
	case role.Kind == KindEnvAssign:
		st.envAssign(op, source, live)
	case role.Kind == KindChdir:
		st.chdir(op.tok, live, source)
	case role.Kind == KindKeyMaterial:
		st.effects = append(st.effects, Effect{Kind: EffectKeyMaterial, Path: op.tok, Dynamic: live, Source: source})
	case role.Kind == KindCommandDir:
		st.commandDir(op.tok, live, source)
	case role.Kind == KindAllowedLiteral:
		st.allowedLiteral(role, op.tok, live, source)
	case role.Kind == KindGitRefspec:
		st.gitRefspec(role, op.tok, live, source)
	case role.Kind == KindGitPathspec:
		st.gitPathspec(op, live, source)
	case isSourceRole(role.Kind):
		st.sourceOperand(op, role, live, source)
	case role.Kind == KindLiteral, role.Kind == KindMessage:
		// Inert: no effect of its own. But a positional that BEGINS with a live
		// expansion may expand to an option the schema never saw (`git log $X`
		// with X=--output=/tmp/pwn), so it is only inert when no option can
		// follow — see liveOptionRisk (pg2-5ctay).
		if st.liveOptionRisk(op, live) {
			st.fail("%s is a runtime expansion in a positional slot and could expand to an option (option injection); abstaining", source)
		}
	default:
		st.fail("unmodeled operand role %d at %s", role.Kind, source)
	}
}

// liveOptionRisk reports whether a Literal/Message positional could be parsed
// by the command as an OPTION because its value is only known at runtime
// (pg2-5ctay). It is false for a non-live token, a positional after the
// end-of-options boundary, a word that starts with an ordinary literal
// character (so it can never begin with `-`), a command whose every option is
// inert (optionsAllInert), a pipe item (xargs) in a positional of a schema
// that opts in with RuntimeItemIsID, and — for a schema that opts in with
// LiveOperandNextToOperator — a positional beside a literal operator token.
func (st *interpState) liveOptionRisk(op pendingOp, live bool) bool {
	if !op.positional || !live || op.afterOpts {
		return false
	}
	if optionsAllInert(st.schema) {
		return false
	}
	if st.schema.Positionals.RuntimeItemIsID && st.leaf.ArgIsRuntimeItem(op.idx) {
		return false
	}
	if !startsWithExpansion(op.tok, st.leaf.Raw) {
		return false
	}
	if st.schema.Positionals.LiveOperandNextToOperator && st.nextToOperator(op.idx) {
		return false
	}
	return true
}

// optionsAllInert reports whether NO option of the command can change any
// effect: unmodeled flags are inert (UnknownFlagInert) AND every modeled flag
// is effect-free (no value, or a Literal/Message value, and no transform), and
// the schema has no bespoke interpreter or subcommand layer that gives
// operands meaning of its own. echo, true and false qualify; bd's verbs do not
// (UnknownFlagInert, but `-C` retargets the directory, `--body-file` reads a
// file and `export -o` writes one).
func optionsAllInert(s CommandSchema) bool {
	if s.UnknownFlag != UnknownFlagInert || s.Interpreter != "" || len(s.Subcommands) > 0 || s.VerbFamily != "" {
		return false
	}
	effectFree := func(r OperandRole) bool { return r.Kind == KindLiteral || r.Kind == KindMessage }
	for _, f := range s.Flags {
		if f.Transform.Kind != TransformNone {
			return false
		}
		if f.Arity != ArityNone && f.Arity != ArityBool && !effectFree(f.Operand) {
			return false
		}
		for _, r := range f.Operands {
			if !effectFree(r) {
				return false
			}
		}
	}
	return true
}

// startsWithExpansion reports whether a (shell-unquoted) argument word could
// BEGIN with a runtime value. A word that opens with an ordinary literal
// character other than `-` keeps that character as its first byte whatever
// the expansion later in the word produces; everything else (`$X`, `${X}`,
// `$(cmd)`, a backtick, a quote left in the text, `<(...)`, an empty word)
// is treated as possibly expanding to a leading `-`.
func startsWithExpansion(tok, raw string) bool {
	if tok == "" {
		return true
	}
	c := tok[0]
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return false
	case c == '/' || c == '.' || c == '_' || c == '~' || c == ':' || c == ',':
		return false
	case c == '[':
		return !quotedBracketPrefix(tok, raw)
	}
	return true
}

// quotedBracketPrefix reports whether tok opens with a QUOTED literal `[`
// followed by text containing whitespace before the first runtime expansion —
// the note-marker spelling the plugin skills instruct (`"[worktree-review
// $(date +%F)] ..."`, pg2-i4lbg). The word's first byte is then a fixed `[`,
// whatever the expansion later produces, so it can never expand to an option.
//
// An unquoted `[` is NOT accepted: it can open a glob bracket expression that
// a runtime value completes (`[$X]` with X=`!a]*[a`), matching a file named
// like an option. Quoting is not recorded per argument, so it is checked two
// ways, both required: the leaf's verbatim source text (raw) holds the word
// immediately after a double quote (`"[worktree-review $(date +%F)] ...`, which
// rules out `[a" "$X`, whose `[` is unquoted), and the literal prefix before
// the first `$`/backtick holds whitespace with no backslash (an unquoted space
// would have split the word). A word that fails either check stays on the
// conservative abstain path.
func quotedBracketPrefix(tok, raw string) bool {
	if !strings.Contains(raw, "\""+tok) {
		return false
	}
	end := strings.IndexAny(tok, "$`")
	if end < 0 {
		end = len(tok)
	}
	prefix := tok[:end]
	return strings.ContainsAny(prefix, " \t\n") && !strings.Contains(prefix, "\\")
}

// nextToOperator reports whether the argument at idx is adjacent to a LITERAL
// (non-live) operator token: a flag the schema models, or one of the string
// comparison operators. Used only by schemas that opt in with
// LiveOperandNextToOperator (test / `[`).
func (st *interpState) nextToOperator(idx int) bool {
	for _, j := range []int{idx - 1, idx + 1} {
		if j < 0 || j >= len(st.leaf.Args) || st.leaf.ArgIsLiveExpansion(j) {
			continue
		}
		t := st.leaf.Args[j]
		if _, ok := st.schema.Flags[t]; ok {
			return true
		}
		switch t {
		case "=", "==", "!=", "<", ">":
			return true
		}
	}
	return false
}

// chdir emits the two effects a KindChdir operand stands for: a metadata read
// of the target directory (judged like any read) and the EffectChdir the
// graph builder consumes. `-` is the shell's previous directory — a value
// only the runtime knows — so it is Dynamic with a Detail saying why; a live
// expansion is Dynamic the ordinary way.
func (st *interpState) chdir(target string, live bool, source string) {
	dynamic := live
	detail := ""
	if !live && target == "-" {
		dynamic, detail = true, "previous directory"
	}
	st.effects = append(
		st.effects,
		Effect{Kind: EffectPath, Path: target, Access: AccessRead, Dynamic: dynamic, Source: source, Detail: detail},
		Effect{Kind: EffectChdir, Path: target, Dynamic: dynamic, Source: source, Detail: detail},
	)
}

// commandDirDetail tags the metadata PathRead a KindCommandDir operand emits
// so rebaseUnderCommandDir never re-bases the directory against itself.
const commandDirDetail = "command working directory"

// commandDir records the per-command working directory (KindCommandDir) and
// emits a metadata PathRead of it. Directories compose left to right like
// git's own `-C a -C b` (a relative later one is relative to the earlier
// one). A runtime-expanded directory (or any composition with one) is
// remembered as dynamic, which rebaseUnderCommandDir turns into Dynamic
// relative path effects.
func (st *interpState) commandDir(target string, live bool, source string) {
	dir := target
	if st.cmdDirSet && !live && !path.IsAbs(target) && !strings.HasPrefix(target, "~") {
		dir = path.Join(st.cmdDir, target)
	}
	st.cmdDir = dir
	st.cmdDirSet = true
	st.cmdDirDynamic = st.cmdDirDynamic || live
	st.effects = append(st.effects, Effect{Kind: EffectPath, Path: target, Access: AccessRead, Dynamic: live, Source: source, Detail: commandDirDetail})
}

// rebaseUnderCommandDir re-bases the RELATIVE path effects in effects (those
// the command's other operands produced) against the command working
// directory, or makes them Dynamic when that directory is a runtime value.
// Absolute and `~` paths, non-path effects and the command-dir read itself
// are left alone. A no-op when no KindCommandDir operand was seen.
func (st *interpState) rebaseUnderCommandDir(effects []Effect) []Effect {
	if !st.cmdDirSet {
		return effects
	}
	out := make([]Effect, len(effects))
	copy(out, effects)
	for i := range out {
		e := &out[i]
		if e.Kind == EffectConfigKey {
			e.ConfigRepoDir, e.ConfigRepoDirDynamic = st.cmdDir, st.cmdDirDynamic
			continue
		}
		if e.Kind != EffectPath || e.Detail == commandDirDetail || e.Dynamic {
			continue
		}
		if path.IsAbs(e.Path) || strings.HasPrefix(e.Path, "~") {
			continue
		}
		if st.cmdDirDynamic {
			e.Dynamic = true
			e.Detail = "command working directory unknown"
			continue
		}
		e.Path = path.Join(st.cmdDir, e.Path)
	}
	return out
}

// allowedLiteralSets are the closed literal sets KindAllowedLiteral roles
// name (OperandRole.Set). Each entry is a predicate over the exact token: no
// case folding, no prefix, no pattern unless the predicate itself spells it
// out — a value the predicate does not accept is insufficient, so a key or
// value a tool learns tomorrow is excluded by construction (the closedness
// is the security control, per the old engine's clearedConfigFlagPairs
// rationale this table ports).
var allowedLiteralSets = map[string]func(string) bool{
	// "getent-read-database": see getentReadDatabase in registry_remote_exec.go.
	"getent-read-database": getentReadDatabase,
	// "ha-host-logs-listing": see haHostLogsListing in registry_remote_exec.go.
	"ha-host-logs-listing": haHostLogsListing,
	// "git-inert-config-pair": the `-c <key>=<value>` pairs git runs with no
	// way to name a program or path. Provenance per entry (ported from the
	// old engine's clearedConfigFlagPairs, internal/rules/git, each with its
	// own operator ruling; none is a widening of another):
	//   - core.fsmonitor=true|false: pg2-arfw6, operator spec S-2 of
	//     2026-07-28 (boolean literal only; a non-boolean value names a hook
	//     program and is NOT in this set).
	//   - rerere.enabled=true|false: pg2-23z9w (2026-09-21); git documents it
	//     as a plain boolean. Prescribed by integrate-branch:ff-merge-to-main
	//     and integrate-branch:pull-request (`git -c rerere.enabled=false -C
	//     <worktree> rebase <primary>`).
	//   - core.editor / sequence.editor = "true" | ":": pg2-6qh3p, operator
	//     ruling on pg2-agprs of 2026-08-13 (the INERT-VALUE editor carve-out:
	//     `true(1)` and the shell no-op).
	"git-inert-config-pair": inSet(
		"core.fsmonitor=true", "core.fsmonitor=false",
		"rerere.enabled=true", "rerere.enabled=false",
		"core.editor=true", "core.editor=:",
		"sequence.editor=true", "sequence.editor=:",
	),
	// "git-stash-message": the `-m <message>` of `git stash push` (pg2-y9xc6):
	// a plain literal that is non-empty and does not start with `-`. A
	// runtime expansion never reaches this predicate (allowedLiteral rejects a
	// live operand first), so the message is always what the command line
	// spells; the stash message is only a label on the stash commit.
	"git-stash-message": func(tok string) bool {
		return tok != "" && !strings.HasPrefix(tok, "-")
	},
	// "pn-update-scope": the closed value set of `--scope` on `pn workspace
	// update` and `pnwf update-relock` (nix-repo-base 2026-11-21: siblings,
	// flake or full). Any other value is insufficient rather than inert.
	// "pb-plain-token": a value of a `pb drain` flag: one token with no
	// whitespace, quote, shell metacharacter or leading dash (the live rule's
	// plain() plus its token-only check, internal/rules/pb).
	"pb-plain-token": func(tok string) bool {
		if tok == "" || strings.HasPrefix(tok, "-") || strings.ContainsAny(tok, ";&|<>()$`\\\"'{}*?[]!~#\x7f \t\n\r") {
			return false
		}
		for _, r := range tok {
			if r < 0x20 {
				return false
			}
		}
		return true
	},
	// "pb-ready-arg": the value of `pb drain claim-next --ready-arg`: only the
	// four typed narrowing flags of bd ready with a plain token value.
	"pb-ready-arg":    func(tok string) bool { return pbReadyArgValue.MatchString(tok) },
	"pn-update-scope": inSet("siblings", "flake", "full"),
	// "git-plain-refspec": a `git push` refspec that is neither a force
	// (`+src:dst`) nor a delete (`:dst`) nor a glob — the operand shapes
	// that turn an "ordinary" push into the unreviewable rewrites R6 rejects
	// or abstains on (the old engine's pg2-bohpm incident: `push origin
	// +main`, `push origin :main`). Anything else — `main`, `HEAD`,
	// `feature:feature`, `HEAD:refs/heads/x` — is a plain ref update.
	"git-plain-refspec": func(tok string) bool {
		return tok != "" && !strings.HasPrefix(tok, "+") && !strings.HasPrefix(tok, ":") && !strings.Contains(tok, "*") && !strings.HasPrefix(tok, "-")
	},
	// "ping-bound": a small plain decimal integer 1..120 -- the count/deadline/
	// timeout/size/ttl operand of a bounded `ping` probe (tc-jlgi9). 0 is
	// excluded (-c 0 / -w 0 mean no limit in iputils), as is any non-decimal
	// spelling.
	"ping-bound": func(tok string) bool {
		if tok == "" || len(tok) > 3 || tok[0] == '0' {
			return false
		}
		n := 0
		for _, c := range tok {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		return n >= 1 && n <= 120
	},
	// "ping-destination": a plain DNS name, IPv4 or IPv6 literal -- letters,
	// digits, '.', '-', '_' and ':' only, never starting with '-' (an
	// option) (tc-jlgi9). No expansion, URL, path or glob spelling passes.
	"ping-destination": func(tok string) bool {
		if tok == "" || len(tok) > 253 || tok[0] == '-' {
			return false
		}
		for _, c := range tok {
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_', c == ':':
			default:
				return false
			}
		}
		return true
	},
	// "local-flake-installable": a nix installable that names THIS directory's
	// own flake — "." or ".#<attr>" — the same two spellings the policy layer's
	// installable-reference class recognises (effectpolicy.isLocalFlakeInstallable).
	// A path, registry-indirect or URL flakeref (`../x`, `nixpkgs#hello`,
	// `github:o/r`) is NOT accepted: it can point outside the project tree or
	// trigger a remote fetch.
	"local-flake-installable": func(tok string) bool {
		return tok == "." || strings.HasPrefix(tok, ".#")
	},
	// "nix-store-path": one component directly under /nix/store, optionally with
	// a `^outputs` selector: the operand of the read-only nix store inspection
	// verbs (nix path-info, log, derivation show, why-depends).
	"nix-store-path": nixStorePath,
	// "pg-review-provider" and "pg-review-agent-arg": see registry_pg_review.go.
	"pg-review-provider":  pgReviewProvider,
	"pg-review-agent-arg": pgReviewToken,
	// "pvesh-read-api-path": see pveshReadAPIPath in registry_remote_exec.go.
	"pvesh-read-api-path": pveshReadAPIPath,
	// "relative-project-path": a plain relative file operand that stays inside
	// the working directory by construction -- no leading `-` (an option the
	// callee may forward to a program this schema cannot see: `nix fmt --
	// --tree-root=/`), no `~` or `$` (a home or variable spelling), no absolute
	// path and no `..` segment. It is for operands handed on to a program whose
	// own flags are unmodeled (nix fmt's formatter), where a PathModify role
	// would misread a forwarded flag as a file name (pg2-33slg).
	"relative-project-path": func(tok string) bool {
		if tok == "" || strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "/") || strings.HasPrefix(tok, "~") {
			return false
		}
		if strings.ContainsAny(tok, "$`\\") {
			return false
		}
		for _, seg := range strings.Split(tok, "/") {
			if seg == ".." {
				return false
			}
		}
		return true
	},
}

// inSet builds an exact-membership predicate.
var pbReadyArgValue = regexp.MustCompile(`^--(label|priority|parent|type)=[A-Za-z0-9._,:+-]+$`)

func inSet(members ...string) func(string) bool {
	set := make(map[string]bool, len(members))
	for _, m := range members {
		set[m] = true
	}
	return func(tok string) bool { return set[tok] }
}

// LookupAllowedLiteralSet resolves a KindAllowedLiteral role's Set name. An
// unknown name reports false so a loader can reject the spec (P13: named
// references to Go-side tables MUST be rejected when unknown).
func LookupAllowedLiteralSet(name string) (func(string) bool, bool) {
	set, ok := allowedLiteralSets[name]
	return set, ok
}

// allowedLiteral judges one KindAllowedLiteral operand: inert when the role's
// set accepts it, insufficient otherwise (including a runtime expansion,
// whose value is unknowable).
func (st *interpState) allowedLiteral(role OperandRole, tok string, live bool, source string) {
	if live {
		st.fail("operand at %s is a runtime expansion where only a closed literal set (%s) is allowed", source, role.Set)
		return
	}
	set, ok := LookupAllowedLiteralSet(role.Set)
	if !ok {
		st.fail("operand at %s names unknown literal set %q", source, role.Set)
		return
	}
	if !set(tok) {
		st.fail("operand %q at %s is not accepted by the closed literal set %s", tok, source, role.Set)
	}
}

// dataOrAtFile applies the `@` convention: `@-` consumes stdin, `@path` reads
// path, anything else is inert data. A live expansion that does not visibly
// start with `@` MIGHT still expand to one, so it is recorded as a dynamic
// read (fail-closed) rather than as inert data. A `@path` read is not a path
// OPERAND for the stdin rule (pathOps is left alone): the convention rides on
// data flags, not on the positional layout.
func (st *interpState) dataOrAtFile(op pendingOp, source string, live bool) {
	switch {
	case !live && op.tok == "@-":
		st.stdinToken = true
	case strings.HasPrefix(op.tok, "@"):
		st.effects = append(st.effects, Effect{Kind: EffectPath, Path: op.tok[1:], Access: AccessRead, Dynamic: live, Source: source, FromPositional: op.positional})
	case live:
		st.effects = append(st.effects, Effect{Kind: EffectPath, Path: op.tok, Access: AccessRead, Dynamic: true, Source: source, FromPositional: op.positional, Detail: "may expand to @file"})
	}
}

// envAssign emits an EffectEnv SET for an operand under KindEnvAssign: the
// NAME left of the first `=` (or the whole token, for a bare NAME that only
// marks an existing variable exported). A live expansion anywhere in the
// token might change WHICH variable gets set — there is no per-substring
// liveness signal to isolate a static NAME prefix from a dynamic VALUE
// suffix — so it fails closed rather than guessing.
func (st *interpState) envAssign(op pendingOp, source string, live bool) {
	if live {
		st.fail("env assignment at %s is a runtime expansion", source)
		return
	}
	name := op.tok
	if eq := strings.IndexByte(op.tok, '='); eq >= 0 {
		name = op.tok[:eq]
	}
	// EnvPersistent: an operand-role assignment (`export NAME`, `read NAME`) writes
	// the SHELL's variable, not one child's environment (see Effect.EnvPersistent).
	st.effects = append(st.effects, Effect{Kind: EffectEnv, EnvName: name, EnvSet: true, EnvPersistent: true, EnvLone: st.schema.Name == "read", Source: source})
}

// program emits the Program effect for an operand and folds in the dialect
// interpreter's classification. The Program effect always stays (the graph
// records that a program ran); sufficiency comes from the dialect: a live
// expansion or an unknown dialect is insufficient, and a known dialect's own
// insufficiency propagates. A child the dialect returns without a Source is
// labelled by the flag or operand that carried the program.
func (st *interpState) program(dialect string, op pendingOp, source string) {
	tok := op.tok
	live := st.leaf.ArgIsLiveExpansion(op.idx)
	if live && dialect == "shell" {
		if expanded, ok := st.resolveStraightLine(tok); ok {
			tok, live = expanded, false
		}
	}
	st.effects = append(st.effects, Effect{Kind: EffectProgram, Program: tok, Dialect: dialect, Source: source})
	if live {
		st.fail("program operand at %s is a runtime expansion", source)
		return
	}
	d, ok := LookupDialect(dialect)
	if !ok {
		st.fail("no interpreter for dialect %s", dialect)
		return
	}
	// A path the program names (sed's `r x`) is NOT a path operand: the
	// command's own stdin rule still keys on operands only, so pathOps is left
	// alone here.
	res := d.InterpretProgram(tok, st.ctx)
	st.effects = append(st.effects, res.Effects...)
	for _, c := range res.Children {
		if c.Source == "" {
			c.Source = st.childSource(op)
		}
		st.children = append(st.children, c)
	}
	if !res.Sufficient {
		st.fail("%s program at %s: %s", dialect, source, res.Insufficiency)
	}
}

// flag handles one `-`-prefixed token at index i. It returns how many FOLLOWING
// args it consumed and false when the token made the interpretation
// insufficient.
func (st *interpState) flag(tok string, i int) (int, bool) {
	if spec, ok := st.schema.Flags[tok]; ok {
		return st.applyFlag(tok, spec, i, "", false)
	}
	if st.schema.LongOptionPrefix {
		tok = st.expandLongPrefix(tok)
		if spec, ok := st.schema.Flags[tok]; ok {
			return st.applyFlag(tok, spec, i, "", false)
		}
	}
	// Obsolete "-NUM" count (head -20): inert, same as -n NUM (tc-kf5m0).
	if st.schema.NumericCount && isNumericCountFlag(tok) {
		return 0, true
	}
	// --flag=value
	if strings.HasPrefix(tok, "--") {
		if spec, name, val, ok := st.gluedFlag(tok); ok {
			return st.applyFlag(name, spec, i, val, true)
		}
		return st.unknownFlag(tok)
	}
	// -flag=value (slice 3x): the SAME glued convention as --flag=value, but
	// under a SINGLE leading dash — go's own CLI style (`go test -count=1`,
	// `go build -cpuprofile=prof.out`; `go help testflag`'s own worked
	// example uses exactly this spelling: "-cpuprofile=prof.out"), distinct
	// from getopt's single-dash SHORT-flag bundling just below (whose glued
	// values never contain "="). Checked only when the text before "=" is a
	// REGISTERED, value-taking flag NAME (gluedFlag requires an exact match
	// on the whole pre-"=" substring), so an ordinary short bundle can never
	// be misread as this form: no existing schema's bundled glued value (a
	// sed -i backup suffix, a pgrep -d delimiter, ...) is itself a
	// registered multi-character flag NAME followed by "=".
	if spec, name, val, ok := st.gluedFlag(tok); ok {
		return st.applyFlag(name, spec, i, val, true)
	}
	// Short bundle: -abc, -n5 (arity-1 short flag with glued value), or -i.bak
	// (optional-glued short flag: the rest of the bundle is its value, even
	// when empty).
	rest := tok[1:]
	for pos := 0; pos < len(rest); pos++ {
		name := "-" + string(rest[pos])
		spec, ok := st.schema.Flags[name]
		if !ok {
			return st.unknownFlag(tok)
		}
		if spec.Arity == ArityNone {
			st.applyFlag(name, spec, i, "", false)
			continue
		}
		glued := rest[pos+1:]
		if spec.Arity == ArityBool {
			// `-d=false` (pflag's =-glued short): the value follows an "=".
			if strings.HasPrefix(glued, "=") {
				return st.applyFlag(name, spec, i, glued[1:], true)
			}
			st.applyFlag(name, spec, i, "", false)
			continue
		}
		if glued == "" && spec.Arity == ArityOne {
			return st.applyFlag(name, spec, i, "", false)
		}
		return st.applyFlag(name, spec, i, glued, true)
	}
	return 0, true
}

// expandLongPrefix rewrites an abbreviated long option (`--m`, `--force-w=x`)
// to its full spelling when the text before any "=" is a unique prefix of
// exactly one long option of the schema (modeled or listed unmodeled), per
// gitcli(7). Anything else (an exact name, a short flag, an ambiguous or
// unmatched prefix) is returned unchanged.
func (st *interpState) expandLongPrefix(tok string) string {
	if !strings.HasPrefix(tok, "--") || len(tok) <= 2 {
		return tok
	}
	name, rest := tok, ""
	if eq := strings.IndexByte(tok, '='); eq > 0 {
		name, rest = tok[:eq], tok[eq:]
	}
	if _, ok := st.schema.Flags[name]; ok {
		return tok
	}
	var match string
	n := 0
	count := func(cand string) {
		if cand == name {
			n += 2 // exact match of an unmodeled option: never abbreviate
		} else if strings.HasPrefix(cand, name) {
			match = cand
			n++
		}
	}
	for cand := range st.schema.Flags {
		if strings.HasPrefix(cand, "--") {
			count(cand)
		}
	}
	for _, cand := range st.schema.UnmodeledLongFlags {
		count(cand)
	}
	if n != 1 {
		return tok
	}
	return match + rest
}

// gluedFlag splits tok at its first "=" and reports the flag spec, its name
// and the glued value when the text BEFORE "=" is an EXACT, registered flag
// name whose arity takes a value — the one check shared by both
// "--flag=value" (GNU long options) and "-flag=value" (go's own single-dash
// convention, slice 3x). ok is false when tok has no "=", or the pre-"="
// text is not a registered flag, or that flag takes no value (ArityNone) —
// every one of those falls through to the caller's existing handling
// unchanged.
func (st *interpState) gluedFlag(tok string) (FlagSpec, string, string, bool) {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return FlagSpec{}, "", "", false
	}
	name, val := tok[:eq], tok[eq+1:]
	spec, ok := st.schema.Flags[name]
	if !ok || spec.Arity == ArityNone {
		return FlagSpec{}, "", "", false
	}
	return spec, name, val, true
}

// applyFlag records a modeled flag (spelling seen, transform) and its operand
// per arity — the glued value, the next arg, or none.
func (st *interpState) applyFlag(name string, spec FlagSpec, i int, glued string, hasGlued bool) (int, bool) {
	if spec.Arity == ArityBool {
		return st.applyBoolFlag(name, spec, i, glued, hasGlued)
	}
	st.flagsSeen[name] = true
	st.transforms = append(st.transforms, spec.Transform)
	switch spec.Arity {
	case ArityNone:
		if hasGlued {
			st.fail("flag %s takes no value", name)
			return 0, false
		}
		return 0, true
	case ArityOne:
		if hasGlued {
			st.ops = append(st.ops, pendingOp{tok: glued, idx: i, flag: name, role: spec.Operand})
			return 0, true
		}
		if i+1 >= len(st.leaf.Args) {
			st.fail("flag %s is missing its value", name)
			return 0, false
		}
		st.ops = append(st.ops, pendingOp{tok: st.leaf.Args[i+1], idx: i + 1, flag: name, role: spec.Operand})
		return 1, true
	case ArityOptionalGlued:
		if hasGlued && glued != "" {
			st.ops = append(st.ops, pendingOp{tok: glued, idx: i, flag: name, role: spec.Operand})
		}
		return 0, true
	case ArityN:
		if hasGlued {
			st.fail("flag %s takes %d separate values, not a glued one", name, len(spec.Operands))
			return 0, false
		}
		n := len(spec.Operands)
		if i+n >= len(st.leaf.Args) {
			st.fail("flag %s is missing its values (needs %d)", name, n)
			return 0, false
		}
		for k, role := range spec.Operands {
			st.ops = append(st.ops, pendingOp{tok: st.leaf.Args[i+1+k], idx: i + 1 + k, flag: name, role: role})
		}
		return n, true
	default:
		st.fail("flag %s has unsupported arity %d", name, spec.Arity)
		return 0, false
	}
}

// applyBoolFlag records an ArityBool flag. No value (or a true value) is the
// flag being set: the spelling is seen and its transform applies. A false value
// UNSETS it: the spelling, and every alias spelling carrying the same non-empty
// Transform (`-d`/`--draft`), is forgotten along with its earlier transforms,
// so the last occurrence wins as in the command's own parser. Anything that is
// not a boolean literal, or a runtime expansion, fails closed.
func (st *interpState) applyBoolFlag(name string, spec FlagSpec, i int, glued string, hasGlued bool) (int, bool) {
	on := true
	if hasGlued {
		if st.leaf.ArgIsLiveExpansion(i) {
			st.fail("flag %s value at arg %d is a runtime expansion", name, i)
			return 0, false
		}
		v, err := strconv.ParseBool(glued)
		if err != nil {
			st.fail("flag %s takes true or false, not %q", name, glued)
			return 0, false
		}
		on = v
	}
	if on {
		st.flagsSeen[name] = true
		st.transforms = append(st.transforms, spec.Transform)
		return 0, true
	}
	delete(st.flagsSeen, name)
	if spec.Transform.Kind == TransformNone {
		return 0, true
	}
	for alias, as := range st.schema.Flags {
		if as.Transform == spec.Transform {
			delete(st.flagsSeen, alias)
		}
	}
	kept := st.transforms[:0:0]
	for _, t := range st.transforms {
		if t != spec.Transform {
			kept = append(kept, t)
		}
	}
	st.transforms = kept
	return 0, true
}

func (st *interpState) unknownFlag(tok string) (int, bool) {
	switch st.schema.UnknownFlag {
	case UnknownFlagInert:
		return 0, true
	default:
		st.fail("unknown flag %s", tok)
		return 0, false
	}
}

// implicit appends the effects the schema declares WITHOUT an operand (see
// ImplicitEffect): each fires either always, or only when the invocation
// resolved zero positionals (WhenNoPositionals) or zero REST positionals
// (WhenNoRestPositionals). It runs before stdio() and, like every other
// effect collected here, is subject to the flag transforms applied in
// result() — a dry-run flag strips an implicit delete exactly like an
// explicit one.
func (st *interpState) implicit() {
	n := len(st.positionals())
	for _, ie := range st.schema.ImplicitEffects {
		if ie.WhenNoPositionals && n > 0 {
			continue
		}
		if ie.WhenPositionals && n == 0 {
			continue
		}
		if ie.WhenNoRestPositionals && st.schema.Positionals.restCount(n, st.flagsSeen) > 0 {
			continue
		}
		if len(ie.WhenFlags) > 0 && !st.anyFlagSeen(ie.WhenFlags...) {
			continue
		}
		if len(ie.UnlessFlags) > 0 && st.anyFlagSeen(ie.UnlessFlags...) {
			continue
		}
		if ie.UnlessPiped && st.leaf.PipelineIndex > 0 && st.pathOps == 0 {
			continue
		}
		st.emitImplicit(ie)
	}
}

// emitImplicit builds the one effect an ImplicitEffect describes. An
// unmodeled role kind fails closed rather than silently doing nothing.
//
// An implicit path READ that stands in for the missing file operands
// (WhenNoRestPositionals — grep's recursive search of ".") counts as a
// path operand for the stdin rule: grep -r with no FILE searches the tree
// and does not read stdin, so pathOps is bumped exactly as an explicit
// operand would bump it. Every other implicit path effect (git status's
// always-on read of ".", git clean's delete of ".") leaves pathOps alone,
// as before — those schemas are StdinNever anyway.
func (st *interpState) emitImplicit(ie ImplicitEffect) {
	switch {
	case ie.Role.IsPath():
		st.effects = append(st.effects, Effect{
			Kind:    EffectPath,
			Path:    ie.Target,
			Access:  ie.Role.pathAccess(),
			Dynamic: ie.Dynamic,
			Source:  "implicit",
			GCRoot:  ie.Role.GCRoot,

			CommitCreating:   ie.CommitCreating,
			WorktreeCreating: ie.WorktreeCreating,
			RefMoving:        ie.RefMoving,
		})
		if ie.WhenNoRestPositionals && ie.Role.pathAccess() == AccessRead {
			st.pathOps++
		}
	case ie.Role.Kind == KindRemote:
		st.effects = append(st.effects, Effect{
			Kind:             EffectRemote,
			Resource:         ie.Target,
			Operation:        ie.Role.Operation,
			Dynamic:          ie.Dynamic,
			Family:           ie.RemoteFamily,
			RemotePersistent: ie.RemotePersistent,
			Source:           "implicit",
		})
	case ie.Role.Kind == KindChdir:
		st.chdir(ie.Target, ie.Dynamic, "implicit")
	case ie.Role.Kind == KindFlakeRef:
		st.configSource(ie.Target, ie.Dynamic, "implicit", FlakeRefDetail)
	case ie.Role.Kind == KindConfigSource:
		st.configSource(ie.Target, ie.Dynamic, "implicit", "")
	case ie.Role.Kind == KindExec:
		st.effects = append(st.effects, Effect{
			Kind:   EffectExec,
			Detail: "trusted checkout code",
			Source: ie.Target,
		})
	default:
		st.fail("unmodeled implicit effect role %d", ie.Role.Kind)
	}
}

// stdio appends the stream effects the schema declares.
func (st *interpState) stdio() {
	readsStdin := st.stdinToken
	switch st.schema.Stdin {
	case StdinAlways:
		readsStdin = true
	case StdinWhenNoPathOperands:
		if st.pathOps == 0 {
			readsStdin = true
		}
	}
	if readsStdin {
		st.effects = append(st.effects, Effect{Kind: EffectStdio, Stream: StreamStdin, Source: "stdin"})
	}
	switch st.schema.Stdout {
	case StdoutContent:
		st.effects = append(st.effects, Effect{Kind: EffectStdio, Stream: StreamStdout})
	case StdoutMetadata:
		st.effects = append(st.effects, Effect{Kind: EffectStdio, Stream: StreamStdout, Metadata: true})
	}
}

// result applies the collected transforms generically, in flag order, and
// packages the interpretation.
func (st *interpState) result() Interpretation {
	effects := st.rebaseUnderCommandDir(st.effects)
	effects = st.attachRefspecs(effects)
	for _, t := range st.transforms {
		var ok bool
		effects, ok = applyTransform(t, effects)
		if !ok {
			st.fail("unrecognised effect transform %d", t.Kind)
			break
		}
	}
	return Interpretation{
		Effects:       effects,
		Children:      st.children,
		Sufficient:    st.insuff == "",
		Insufficiency: st.insuff,
	}
}

// gitRefspec records one `git push` refspec operand (KindGitRefspec). A
// plain `src[:dst]` ref is inert and remembered; a `:dst` delete refspec is
// remembered as a deletion; a `+src:dst` force refspec, a glob, an
// option-shaped token or a runtime expansion is insufficient (closed set —
// P3). Source: git push(1) "<refspec>...": `+` forces, an empty <src>
// deletes, a `*` globs (verified against git 2.54.0 `git help push`).
func (st *interpState) gitRefspec(role OperandRole, tok string, live bool, source string) {
	switch {
	case live:
		st.fail("refspec at %s is a runtime expansion", source)
	case len(tok) > 1 && tok[0] == '+' && tok[1] != ':' && tok[1] != '-' && tok[1] != '+' && !strings.Contains(tok, "*"):
		// `+<src>[:<dst>]` is a force push of that ref (git push(1): "The + is
		// optional and does the same thing as --force"; ADR 0075 R6 rejects a
		// plain force push), so it takes the same Forbidden "force-push"
		// operation `--force` does, applied in attachRefspecs.
		st.refspecOp = role.Operation
		st.forceRefspec = true
		st.refspecs = append(st.refspecs, tok[1:])
	case tok == "" || strings.HasPrefix(tok, "+") || strings.HasPrefix(tok, "-") || strings.Contains(tok, "*"):
		st.fail("operand %q at %s is not accepted by the closed literal set git-plain-refspec", tok, source)
	case strings.HasPrefix(tok, ":"):
		if len(tok) == 1 {
			st.fail("refspec %q at %s is the matching-branches refspec", tok, source)
			return
		}
		st.refspecOp = role.Operation
		st.delRefspecs = append(st.delRefspecs, tok[1:])
	default:
		st.refspecOp = role.Operation
		st.refspecs = append(st.refspecs, tok)
	}
}

// attachRefspecs stamps the collected refspecs on the EffectRemote whose
// Operation the KindGitRefspec role named, BEFORE the flag transforms run
// (so TransformDeleteRef/TransformForce see them). `tag <name>` is git's
// shorthand for refs/tags/<name> (git push(1) "tag <tag>") and is expanded.
// A `:dst` refspec turns the effect into "delete-ref".
func (st *interpState) attachRefspecs(effects []Effect) []Effect {
	if st.refspecOp == "" {
		return effects
	}
	refs := expandTagShorthand(st.refspecs)
	out := make([]Effect, len(effects))
	copy(out, effects)
	for i, e := range out {
		if e.Kind != EffectRemote || e.Family != "" || e.Operation != st.refspecOp {
			continue
		}
		e.Refs = strings.Join(refs, "\n")
		e.DelRefs = strings.Join(st.delRefspecs, "\n")
		if len(st.delRefspecs) > 0 {
			e.Operation = "delete-ref"
		}
		if st.forceRefspec {
			// A forced ref dominates, as TransformForce does over a delete.
			e.Operation = "force-push"
		}
		out[i] = e
	}
	return out
}

func expandTagShorthand(refs []string) []string {
	var out []string
	for i := 0; i < len(refs); i++ {
		if refs[i] == "tag" && i+1 < len(refs) {
			out = append(out, "refs/tags/"+refs[i+1])
			i++
			continue
		}
		out = append(out, refs[i])
	}
	return out
}

// resolveStraightLine expands the in-command variable references of a shell
// program text (the operand of `bash -c`) and reports whether the result is the
// exact text the child shell will receive (bead pg2-niyyq). It is all-or-nothing
// and fails closed; every one of these MUST hold:
//
//   - the leaf carries Vars (cmdparse.StraightLineVars: unconditional literal
//     assignments earlier in the same expression, nothing else before the leaf);
//   - the leaf's source holds no single quote and no backslash. Words arrive
//     post-unquote, so `"cd $WT"' $WT'` and `"\$WT $WT"` are indistinguishable
//     from a plain double-quoted reference to the shell variable, yet the child
//     shell would see a literal `$WT` it resolves from ITS environment (the
//     variable is not exported, so empty). Refusing both quote forms makes every
//     `$` in the program text a reference the OUTER shell expands;
//   - every referenced name is bound to a path-ish value (StraightLineSafeValue),
//     so unquoted splitting and globbing cannot change the text;
//   - the whole token resolves (cmdparse.ExpandInCommand): an unknown name, a
//     `${NAME:-x}`, `$(...)`, `$1` or a glob leaves the operand a live expansion.
func (st *interpState) resolveStraightLine(tok string) (string, bool) {
	if len(st.ctx.Vars) == 0 || strings.ContainsAny(st.leaf.Raw, "'\\") {
		return "", false
	}
	safe := make(map[string]string, len(st.ctx.Vars))
	for name, value := range st.ctx.Vars {
		if cmdparse.StraightLineSafeValue(value) {
			safe[name] = value
		}
	}
	return cmdparse.ExpandInCommand(tok, safe)
}

// isNumericCountFlag reports whether tok is "-" followed by 1..18 decimal
// digits and nothing else: the obsolete "-NUM" count spelling (tc-kf5m0). The
// length cap keeps the value inside a signed 64-bit count.
func isNumericCountFlag(tok string) bool {
	d := strings.TrimPrefix(tok, "-")
	if len(d) == len(tok) || d == "" || len(d) > 18 {
		return false
	}
	for _, c := range d {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// gitPathspec emits the effect of one KindGitPathspec operand: a read of the
// path the operand names, or nothing when it names none. git decides whether
// a word is a revision or a pathspec by looking at the repository, which a
// spec cannot, so the rules are lexical and fail toward the plain-path
// reading:
//
//   - after `--` the operand is a pathspec, never a revision;
//   - a pathspec's leading magic is stripped (`:(glob)x`, `:(top,icase)x`,
//     `:/x`, `:0:x`, `:x`); an exclusion (`:!x`, `:^x`, `:(exclude)x`) names
//     nothing to read and is inert; `:(from-file=F)` reads pathspecs out of a
//     file and is insufficient; an unterminated `:(` is read as a plain path;
//   - before `--` (or with none) a `rev:path` word names the blob at path, so
//     the text after the first `:` is the path; a word without `:` is read as
//     a plain relative path, which a bare revision (`main`, `HEAD~2`) never
//     classifies as a secret;
//   - a runtime expansion stays inert apart from the option injection check:
//     `git log $(git merge-base a b)..b` is an ordinary revision and the
//     integrate-branch plugin instructs `git log -- $X`. A secret reached only
//     through an expansion (`f=.env; git log -p -- "$f"`) is therefore not
//     judged here.
//
// A glob (`*.pem`, `**/.env`) is left in the path text: the secret
// classifier is lexical, so the basename or component still names the secret.
// The revision form (`git diff HEAD~1`, `git log -p`) names no path and is not
// judged by file name here.
func (st *interpState) gitPathspec(op pendingOp, live bool, source string) {
	tok := op.tok
	if live {
		if st.liveOptionRisk(op, live) {
			st.fail("%s is a runtime expansion in a positional slot and could expand to an option (option injection); abstaining", source)
		}
		return
	}
	p := tok
	switch {
	case strings.HasPrefix(tok, ":"):
		rest, exclude, fromFile, ok := gitPathspecMagic(tok)
		switch {
		case ok && fromFile:
			st.fail("pathspec %q at %s reads pathspecs from a file; abstaining", tok, source)
			return
		case ok && exclude:
			return
		case ok:
			p = rest
		}
	case !op.afterOpts && !live:
		if i := strings.Index(tok, ":"); i > 0 {
			p = tok[i+1:]
		}
	}
	if p == "" {
		return
	}
	st.pathOps++
	st.effects = append(st.effects, Effect{
		Kind:           EffectPath,
		Path:           p,
		Access:         AccessRead,
		Dynamic:        live,
		Source:         source,
		FromPositional: op.positional,
	})
}

// gitPathspecMagic splits a pathspec that starts with `:` into its path and
// whether the magic excludes it or reads pathspecs from a file. ok is false
// for an unterminated `:(` group, which the caller reads as a plain path.
// Source: gitglossary(7) "pathspec": `:(magic,...)path`, the short forms `:/`,
// `:!` and `:^`, and the `:` that ends the short form.
func gitPathspecMagic(tok string) (rest string, exclude, fromFile, ok bool) {
	body := tok[1:]
	if strings.HasPrefix(body, "(") {
		end := strings.Index(body, ")")
		if end < 0 {
			return "", false, false, false
		}
		for _, w := range strings.Split(body[1:end], ",") {
			switch {
			case w == "exclude":
				exclude = true
			case strings.HasPrefix(w, "from-file="):
				fromFile = true
			}
		}
		return body[end+1:], exclude, fromFile, true
	}
	i := 0
	for i < len(body) && strings.IndexByte("!^/", body[i]) >= 0 {
		if body[i] != '/' {
			exclude = true
		}
		i++
	}
	body = body[i:]
	// `:0:path` and `:2:path` name an index stage; the bare `:path` index form
	// and the short-magic terminator `::` leave the path after the colon.
	if len(body) >= 2 && body[0] >= '0' && body[0] <= '3' && body[1] == ':' {
		body = body[2:]
	} else if strings.HasPrefix(body, ":") {
		body = body[1:]
	}
	return body, exclude, false, true
}
