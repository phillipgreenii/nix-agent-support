package cmddesc

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// interpretSubcommand implements the subcommand-dispatch SHAPE described on
// CommandSchema.Subcommands: schema.Flags is scanned as the GLOBAL-option
// table until the first positional, that positional is the subcommand key,
// and the remainder of argv is interpreted under the subcommand's own
// CommandSchema — recursively through LookupInterpreter, so a Subcommands
// value that itself has Subcommands works the same way, one level or many.
// The two schemas' effects are concatenated (global effects first) and the
// PARENT's own flag transforms are applied over the combined list, in
// argument order, exactly like a flat schema's transforms — a global flag
// that transformed something would see the subcommand's effects too, though
// no schema in this slice has one.
func interpretSubcommand(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st, subIdx := scanGlobal(leaf, schema, ctx)
	if !st.scanned {
		return st.result()
	}
	// scanGlobal only COLLECTS the global flags' operands (st.ops); without
	// this resolve() a global flag's operand effect (git -C <dir>, bd --db
	// <path>, git -c <pair>) was silently dropped — neither emitted as an
	// effect nor judged by its role. Resolving is safe here: scanGlobal stops
	// at the first positional, so st.ops holds flag operands only.
	st.resolve()
	if subIdx < 0 && len(leaf.Args) > 0 && schema.DefaultSubcommand != "" && !helpOnlyInvocation(leaf, schema) {
		// No positional at all (`ast-grep -p x`): when the parent and the
		// default subcommand share ONE flag table the default subcommand owns
		// the whole argv, exactly as in the first-positional case below.
		if def, ok := schema.Subcommands[schema.DefaultSubcommand]; ok && reflect.DeepEqual(def.Flags, schema.Flags) {
			subIdx = 0
			st = &interpState{schema: schema, leaf: leaf, ctx: ctx, flagsSeen: map[string]bool{}, scanned: true}
		}
	}
	var (
		name      string
		start     int
		subSchema CommandSchema
		ok        bool
	)
	if subIdx < 0 && len(leaf.Args) == 0 && schema.BareSubcommand != "" && schema.DefaultSubcommand == "" {
		// Zero arguments: the program itself implies the named subcommand with
		// no operands. Only this exact shape qualifies (see BareSubcommand).
		name = schema.BareSubcommand
		subSchema, ok = schema.Subcommands[name]
	} else {
		if subIdx < 0 {
			if helpOnlyInvocation(leaf, schema) {
				// `pb gate --help`, `git --version`: the group prints its usage or
				// version text and exits. Nothing else is run or touched.
				st.effects = append(st.effects, Effect{Kind: EffectStdio, Stream: StreamStdout, Metadata: true})
				return st.result()
			}
			st.fail("no subcommand given")
			return st.result()
		}
		if leaf.ArgIsLiveExpansion(subIdx) {
			st.fail("subcommand token at arg %d is a runtime expansion", subIdx)
			return st.result()
		}
		name = leaf.Args[subIdx]
		start = subIdx + 1 // first arg handed to the subcommand
		subSchema, ok = schema.Subcommands[name]
		if !ok && schema.DefaultSubcommand != "" {
			// The first positional is not a subcommand key: it is the default
			// subcommand's own first positional (yq's bare `yq '.a' f.yaml` is
			// `yq eval '.a' f.yaml`), so it is handed down, not consumed.
			name = schema.DefaultSubcommand
			subSchema, ok = schema.Subcommands[name]
			start = subIdx
			if ok && reflect.DeepEqual(subSchema.Flags, schema.Flags) {
				// The parent and the default subcommand share ONE flag table (yq's
				// flags are accepted before or after the subcommand word), so the
				// subcommand owns the WHOLE argv: scanning the global flags at the
				// parent AND handing down only the tail would hide a global flag
				// from the subcommand (`yq --from-file x.yml data.yml` read `data.yml`
				// as the expression and dropped its file read; found by Phase 2f,
				// tc-o14i5.3.6). The parent contributes nothing of its own.
				start = 0
				st = &interpState{schema: schema, leaf: leaf, ctx: ctx, flagsSeen: map[string]bool{}, scanned: true}
			}
		}
	}
	if !ok {
		st.fail("unmodeled subcommand %s", name)
		return st.result()
	}
	subIn, ok := LookupInterpreter(subSchema.Interpreter)
	if !ok {
		st.fail("unknown interpreter %s for subcommand %s", subSchema.Interpreter, name)
		return st.result()
	}

	childArgs := append([]string(nil), leaf.Args[start:]...)
	childLive := make([]bool, len(childArgs))
	for i := range childArgs {
		childLive[i] = leaf.ArgIsLiveExpansion(start + i)
	}
	var childRuntime []bool
	if len(leaf.ArgRuntimeItem) > start {
		childRuntime = leaf.ArgRuntimeItem[start:]
	}
	childLeaf := cmdparse.ParsedCommand{
		Executable:       name,
		Args:             childArgs,
		ArgLiveExpansion: childLive,
		ArgRuntimeItem:   childRuntime,
		// Raw is the parent statement's verbatim source: startsWithExpansion reads
		// it to confirm a `[`-opening word was quoted (pg2-i4lbg).
		Raw: leaf.Raw,
	}
	sub := subIn.Interpret(childLeaf, subSchema, ctx)

	// A per-command working directory (`git -C <dir> <sub>`, KindCommandDir)
	// set at THIS level applies to the subcommand's relative paths too.
	effects := append(append([]Effect(nil), st.effects...), st.rebaseUnderCommandDir(sub.Effects)...)
	for _, t := range st.transforms {
		var ok bool
		effects, ok = applyTransform(t, effects)
		if !ok {
			st.fail("unrecognised effect transform %d", t.Kind)
			break
		}
	}

	insufficiency := st.insuff
	if insufficiency == "" {
		insufficiency = sub.Insufficiency
	}
	return Interpretation{
		Effects: effects,
		// The parent's own children (a global flag such as git -c alias.x=!cmd)
		// ride along with the subcommand's.
		Children:      append(append([]ChildInvocation(nil), st.children...), sub.Children...),
		Sufficient:    st.insuff == "" && sub.Sufficient,
		Insufficiency: insufficiency,
	}
}

// helpVersionFlagNames are the spellings treated as a group's help/version
// request. `-v` is deliberately absent: it is `--version` for some tools (pb,
// pnwf) but `--verbose` for others (pn, bd), so the spelling alone cannot say.
var helpVersionFlagNames = map[string]bool{"-h": true, "--help": true, "-V": true, "--version": true}

// helpOnlyInvocation reports whether the whole argv of a subcommand group is
// help/version requests and nothing else (pg2-7z71z): at least one argument,
// and EVERY argument an exact, literal help/version spelling that the group's
// own schema declares as an inert, no-value, transform-free flag. Anything
// more — another flag (git -c core.pager=x --help), a bundle (-hV), a glued
// value, an `--` terminator, a subcommand or any operand, a runtime expansion —
// is not help-only, so the caller's existing "no subcommand given" (or its
// subcommand dispatch) applies unchanged. A spelling the schema does not declare never
// qualifies (scanGlobal already made an undeclared flag insufficient), so this
// cannot approve an unrecognised flag.
func helpOnlyInvocation(leaf cmdparse.ParsedCommand, schema CommandSchema) bool {
	if len(leaf.Args) == 0 {
		return false
	}
	for i, tok := range leaf.Args {
		if !helpVersionFlagNames[tok] || leaf.ArgIsLiveExpansion(i) {
			return false
		}
		spec, ok := schema.Flags[tok]
		if !ok || spec.Arity != ArityNone || len(spec.Operands) > 0 || spec.Transform.Kind != TransformNone {
			return false
		}
	}
	return true
}

// interpretVerbDispatch implements the BUILD-TOOL VERB-DISPATCH shape
// (CommandSchema.VerbFamily; tc-8og1 item 3 sub-slice 4; tc-vn5z Q4, ruled
// 2026-09-08): a WRAPPER whose child is spelled as a single ARGV-SHAPED verb
// positional — `just <verb> [args...]`, `npm run <verb> [-- args...]`,
// `devbox run <verb> [-- args...]` (the three targets slice 3ag's workspace
// verb-discovery facet covers). It reuses scanGlobal UNCHANGED — the SAME
// "scan the global-option table, stop at the first positional" shape
// interpretSubcommand already uses — per Q4's ruling ("reuse interpreter_
// subcommand.go's recursion... for argv-shaped children"). Where
// interpretSubcommand looks the positional up in a STATIC
// map[string]CommandSchema (Subcommands) and recurses into a further
// schema, this dispatch does not: the verb name is OPEN, project-defined
// data (there is no fixed per-verb schema to recurse into — the verb's
// BODY is opaque, defined by a justfile recipe/package.json script/
// devbox.json script this package cannot see the contents of), so
// interpretation stops at CAPTURING the verb itself as a single EffectExec
// naming (Family, Operation) — the two fields effectpolicy.
// judgeBuildToolVerb (slice 3ai) already reads, and the SAME two fields
// deletable.DiscoveredVerbs (slice 3ag) / evalcontract.VerbScopedApproval
// (slice 3ai) compare it against.
//
// EVERYTHING after the verb positional — further tokens, even ones shaped
// like flags (`just deploy --prod`, `npm run test -- --grep=x`) — is INERT
// to this model: it is an argument to the verb's own opaque body, which
// this package has no visibility into, exactly like KindLiteral. No further
// flag/path/program interpretation is attempted on it, which is WHY
// scanGlobal (not the ordinary interleaved scan()) is the right tool to
// reuse: scanGlobal stops scanning at the first positional instead of
// continuing to look for MORE flags afterward, so a recipe's own
// `--prod`-shaped argument is never mistaken for an unmodeled flag of the
// WRAPPER and never makes the whole invocation Insufficient.
//
// A live-expansion verb token is captured as a DYNAMIC EffectExec (Family
// set, Operation empty) rather than failing the interpretation closed — the
// SAME "well-understood shape, unknown value" treatment every other Dynamic
// effect in this package gets (a dynamic path, a dynamic chdir target):
// judgeBuildToolVerb's own first check (e.Dynamic -> Unknown) exists
// specifically to consume this. The interpretation stays Sufficient either
// way: what changes is the EFFECT's own Dynamic/Operation fields, not
// whether the model understood the shape — mirrors how a dynamic path
// operand stays Sufficient elsewhere in this package.
//
// No verb positional at all (a bare `just`, or `npm run` alone) does NOT
// dispatch: the schema's OWN top-level Positionals/ImplicitEffects/Stdin/
// Stdout describe that case instead (those fields are otherwise UNUSED by a
// VerbFamily-shaped schema, exactly like Subcommands' own documented
// convention of repurposing them to the subcommand — see VerbFamily's own
// doc comment, schema.go) — see justSchema/npmRunSchema's own doc comments
// (registry_breadth.go) for the worked bare-invocation cases.
//
// UNLESS schema.DefaultVerb is set (tc-8og1 item 3 sub-slice 5; tc-vn5z Q4):
// nix run is a wrapper whose bare form does NOT merely introspect — it
// still DISPATCHES, to a schema-declared default verb (see DefaultVerb's own
// doc comment, schema.go) — so after the ordinary top-level fallback runs
// (st.finish(), unchanged), an additional EffectExec captures that implicit
// default the SAME way an explicit verb positional would, so it reaches
// effectpolicy.judgeBuildToolVerb (and, for a genuinely dynamic bare
// invocation, there is none to be dynamic about — DefaultVerb is
// schema-declared text, never argv-derived, so no live-expansion check
// applies to it).
func interpretVerbDispatch(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st, verbIdx := scanGlobal(leaf, schema, ctx)
	if !st.scanned {
		return st.result()
	}
	if verbIdx >= 0 {
		st.resolve() // the wrapper's own flag operands; see interpretSubcommand
	}
	if verbIdx < 0 {
		st.finish() // resolves the flag operands itself; resolving twice duplicated their effects
		if schema.DefaultVerb != "" {
			st.effects = append(st.effects, Effect{Kind: EffectExec, Family: schema.VerbFamily, Operation: schema.DefaultVerb, Source: "implicit"})
		}
		return st.result()
	}
	source := fmt.Sprintf("arg %d", verbIdx)
	if leaf.ArgIsLiveExpansion(verbIdx) {
		st.effects = append(st.effects, Effect{Kind: EffectExec, Family: schema.VerbFamily, Dynamic: true, Source: source})
		return st.result()
	}
	st.effects = append(st.effects, Effect{Kind: EffectExec, Family: schema.VerbFamily, Operation: leaf.Args[verbIdx], Source: source})
	return st.result()
}

// scanGlobal scans schema.Flags exactly like scan() does — bundling, glued
// values, arities, transforms, EndOfOptions, the unknown-flag policy — but
// STOPS at the first positional token instead of deferring it: the caller
// treats that index as the subcommand key and hands everything after it to
// the subcommand's own schema, so a later `-x` belongs to the SUBCOMMAND, not
// to this table. It returns -1 for the positional index when the scan never
// found one (every token was consumed as a global flag, or the scan failed).
func scanGlobal(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) (*interpState, int) {
	st := &interpState{schema: schema, leaf: leaf, ctx: ctx, flagsSeen: map[string]bool{}, scanned: true}
	args := leaf.Args
	optionsEnded := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		isFlag := !optionsEnded && strings.HasPrefix(tok, "-") && tok != "-"
		if !isFlag {
			return st, i
		}
		if tok == "--" && schema.EndOfOptions {
			optionsEnded = true
			continue
		}
		consumed, ok := st.flag(tok, i)
		if !ok {
			st.scanned = false
			return st, -1
		}
		i += consumed
	}
	return st, -1
}
