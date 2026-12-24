package cmddesc

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"

// bareHelpRequest reports whether a subcommand's whole argv is exactly one
// literal `--help`: the tool then prints that subcommand's usage text and
// exits, so nothing else is run, read or contacted. Anything else (a second
// argument, `-h`, a glued value, a runtime expansion) is not a bare help
// request and falls through to the ordinary interpretation.
func bareHelpRequest(leaf cmdparse.ParsedCommand) bool {
	return len(leaf.Args) == 1 && leaf.Args[0] == "--help" && !leaf.ArgIsLiveExpansion(0)
}

// helpOnlyInterpreter models a subcommand whose ONLY approvable form is the
// bare `--help` request (`docker build --help`, `npm install --help`). The
// subcommand itself builds, installs or contacts a registry, so any other
// argv is insufficient and abstains; the bare help form prints usage and
// nothing else. The schema must declare no operand, so the interpreter
// never consults a flag table.
type helpOnlyInterpreter struct{}

// Interpret implements Interpreter.
func (helpOnlyInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := &interpState{schema: schema, leaf: leaf, ctx: ctx, flagsSeen: map[string]bool{}, scanned: true}
	if !bareHelpRequest(leaf) {
		st.fail("only the bare --help form of %s is modeled", schema.Name)
		return st.result()
	}
	st.effects = append(st.effects, Effect{Kind: EffectStdio, Stream: StreamStdout, Metadata: true})
	return st.result()
}
