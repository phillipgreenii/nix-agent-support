package cmddesc

// shellcheckSchema: `shellcheck [OPTIONS...] FILES...`, a read-only static
// analyser of shell scripts (ShellCheck 0.11.0, shellcheck --help and
// shellcheck(1)). It never writes: results go to stdout, and even `-f diff`
// only PRINTS a patch. Every FILES operand is a read ("-" is stdin);
// --rcfile reads a configuration file. -P/--source-path and -x/--external-sources
// only widen which files it may read while following `source`. Any flag not
// listed here stays insufficient (UnknownFlagInsufficient), so it abstains.
var shellcheckSchema = CommandSchema{
	Name:       "shellcheck",
	Provenance: "ShellCheck 0.11.0, shellcheck --help and shellcheck(1)",
	Flags: map[string]FlagSpec{
		"-a": inert, "--check-sourced": inert,
		"-C": literalOpt, "--color": literalOpt,
		"-i": literal1, "--include": literal1,
		"-e": literal1, "--exclude": literal1,
		"--extended-analysis": literal1,
		"-f":                  literal1, "--format": literal1,
		"--list-optional": inert,
		"--norc":          inert,
		"--rcfile":        {Arity: ArityOne, Operand: PathRead},
		"-o":              literal1, "--enable": literal1,
		"-P": literal1, "--source-path": literal1,
		"-s": literal1, "--shell": literal1,
		"-S": literal1, "--severity": literal1,
		"-V": inert, "--version": inert,
		"-W": literal1, "--wiki-link-count": literal1,
		"-x": inert, "--external-sources": inert,
		"--help": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead, StdinToken: "-"},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}
