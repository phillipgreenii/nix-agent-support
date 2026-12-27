package cmddesc

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"

// nixExecCommandFlags are the spellings of the `nix develop` / `nix shell`
// flag that runs a command inside the environment (`--command / -c command
// args` in both `nix develop --help` and `nix shell --help`).
var nixExecCommandFlags = []string{"-c", "--command"}

// nixExecInterpreter gives `nix develop|shell -c ARGV...` its one extra
// meaning: everything after -c/--command is the argv of the command nix runs
// inside the environment, so it is handed to the graph builder as an `argv`
// child (the same mechanism xargs and find -exec use) and a violating inner
// command rejects the whole line.
//
// The wrapper itself is NEVER sufficient when -c is present: the flake's
// shellHook and the environment's packages (PATH) stay unseen, so the best
// result for the line is abstain. The child can therefore only add a reject;
// no command becomes approvable through this interpreter. Without -c it is the
// generic interpreter, unchanged.
//
// The scan runs on the arguments BEFORE -c only: nix stops parsing its own
// flags at -c, so a flag-looking token in the child (`-rf`) is the child's.
type nixExecInterpreter struct{}

// Interpret implements Interpreter.
func (nixExecInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	k := -1
	for i, a := range leaf.Args {
		if a == "--" {
			break
		}
		if a == nixExecCommandFlags[0] || a == nixExecCommandFlags[1] {
			k = i
			break
		}
	}
	if k < 0 {
		return GenericInterpreter{}.Interpret(leaf, schema, ctx)
	}
	own := leaf
	own.Args = leaf.Args[:k:k]
	if len(leaf.ArgLiveExpansion) >= k {
		own.ArgLiveExpansion = leaf.ArgLiveExpansion[:k:k]
	}
	st := scan(own, schema, ctx)
	st.finish()
	st.fail("%s %s: the environment's shellHook and packages are not visible, so the wrapper is never sufficient", st.baseName(), leaf.Args[k])
	argv := leaf.Args[k+1:]
	if len(argv) == 0 {
		return st.result()
	}
	dynamic := make([]bool, len(argv))
	for i := range argv {
		dynamic[i] = leaf.ArgIsLiveExpansion(k + 1 + i)
	}
	st.children = append(st.children, ChildInvocation{
		Dialect: "argv", Argv: append([]string(nil), argv...), ArgvDynamic: dynamic,
		Source: st.baseName() + " " + leaf.Args[k],
	})
	return st.result()
}
