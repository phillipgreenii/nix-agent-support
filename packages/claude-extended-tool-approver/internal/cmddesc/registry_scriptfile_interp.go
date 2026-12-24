package cmddesc

// Script-file interpreters: python3 and perl, modeled ONLY for running an
// existing script FILE (`python3 [-I] path/to/script.py ARGS`,
// `perl path/to/script.pl ARGS`). Operator ruling (Phillip, 2026-12-24,
// verbatim): "perl and python approval discussions should be scheduled for
// another session. unless, the approval is to run existing python or perl
// script files, then we can approve it."
//
// Trust decision (what a script file inside a trusted zone means). The file's
// content is never judged: running it is an execute-a-file effect. The schema
// therefore declares two facts and nothing else:
//   - the script operand is a PathRead, so the ordinary path policies decide
//     whether the file may be read at all (readable zones, secret-named files
//     abstain exactly as for `cat`);
//   - an implicit KindExec, judged by TrustedCheckoutExec: approved only when
//     the working directory (after any `cd X &&`) is inside a recognised
//     git/go/pn workspace, the same "executing trusted checkout code" class
//     `go test` already gets (ADR 0053). Outside such a directory it abstains.
//
// Inline code is never approved: -c/-m/-i (python3) and -e/-E/-i/-p/-n/-x
// (perl) are unlisted flags, so they are insufficient and abstain; with no
// script operand (heredoc, stdin script, bare interpreter) Leading is
// unsatisfied and it abstains; the `-` operand (script read from stdin) is
// refused by ProgramStdinToken. Options end at the script operand
// (PositionalsEndOptions), so a script's own arguments (`s.py -c x`) are
// never parsed as interpreter flags. Every unlisted flag stays insufficient.

var scriptFileImplicit = []ImplicitEffect{{Role: Exec, Target: "script file"}}

// python3Schema: `python3 [option] ... file [arg] ...` (python3 --help).
var python3Schema = CommandSchema{
	Name:       "python3",
	Provenance: "Python 3 interpreter, python3 --help",
	Flags: map[string]FlagSpec{
		"-b": inert, "-B": inert, "-E": inert, "-I": inert, "-O": inert, "-OO": inert,
		"-P": inert, "-q": inert, "-s": inert, "-S": inert, "-u": inert, "-v": inert,
		"-x": inert,
		"-W": literal1, "-X": literal1,
		"--check-hash-based-pycs": literal1,
	},
	Positionals: PositionalSpec{
		Leading:           []OperandRole{PathRead},
		Rest:              Literal,
		ProgramStdinToken: "-",
	},
	ImplicitEffects:       scriptFileImplicit,
	Stdin:                 StdinAlways,
	Stdout:                StdoutContent,
	UnknownFlag:           UnknownFlagInsufficient,
	PositionalsEndOptions: true,
}

// perlSchema: `perl [switches] [--] [programfile] [arguments]` (perl --help).
var perlSchema = CommandSchema{
	Name:       "perl",
	Provenance: "perl 5, perl --help",
	Flags: map[string]FlagSpec{
		"-w": inert, "-W": inert, "-X": inert, "-t": inert, "-T": inert, "-f": inert,
	},
	Positionals: PositionalSpec{
		Leading:           []OperandRole{PathRead},
		Rest:              Literal,
		ProgramStdinToken: "-",
	},
	ImplicitEffects:       scriptFileImplicit,
	Stdin:                 StdinAlways,
	Stdout:                StdoutContent,
	UnknownFlag:           UnknownFlagInsufficient,
	PositionalsEndOptions: true,
}
