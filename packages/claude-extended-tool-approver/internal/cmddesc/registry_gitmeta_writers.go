package cmddesc

// Schemas for three GNU coreutils programs that write or replace a file at a
// named destination: truncate, ln and install. They exist so a write into a
// repository's .git directory through them (a hook script installed, a ref
// truncated, a hook symlinked) is an ordinary path effect the engine judges,
// instead of an unspecced program that abstains. Every flag was read from the
// host's own `--help` (GNU coreutils 9.11); a flag not listed is insufficient,
// so it abstains.

func gitMetaWriterSchemas() []CommandSchema {
	return []CommandSchema{truncateSchema, lnSchema, installSchema}
}

// truncateSchema: `truncate OPTION... FILE...`; each FILE is shrunk or
// extended (created when absent unless -c), so it is PathTruncate. -r names a
// file whose size is copied (a read); -s gives the size.
var truncateSchema = CommandSchema{
	Name:       "truncate",
	Provenance: "truncate (GNU coreutils) 9.11, truncate --help",
	Flags: map[string]FlagSpec{
		"-c": inert, "--no-create": inert,
		"-o": inert, "--io-blocks": inert,
		"-r": {Arity: ArityOne, Operand: PathRead}, "--reference": {Arity: ArityOne, Operand: PathRead},
		"-s": literal1, "--size": literal1,
	},
	Positionals:  PositionalSpec{Rest: PathTruncate, MinRest: 1},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// lnSchema: `ln [OPTION]... TARGET... LINK_NAME` and `-t DIRECTORY TARGET...`.
// The TARGETs are read, the LAST positional is the link name (replaced under
// -f, so it is PathTruncate) unless -t named a directory, which is modified.
// The one-operand form (link in the current directory) needs the operand's
// name derived from the target and is not modeled: it abstains.
var lnSchema = CommandSchema{
	Name:       "ln",
	Provenance: "ln (GNU coreutils) 9.11, ln --help",
	Flags: map[string]FlagSpec{
		"-b": inert, "--backup": literalOpt,
		"-d": inert, "-F": inert, "--directory": inert,
		"-f": inert, "--force": inert,
		"-i": inert, "--interactive": inert,
		"-L": inert, "--logical": inert,
		"-n": inert, "--no-dereference": inert,
		"-P": inert, "--physical": inert,
		"-r": inert, "--relative": inert,
		"-s": inert, "--symbolic": inert,
		"-S": literal1, "--suffix": literal1,
		"-t": {Arity: ArityOne, Operand: PathModify}, "--target-directory": {Arity: ArityOne, Operand: PathModify},
		"-T": inert, "--no-target-directory": inert,
		"-v": inert, "--verbose": inert,
	},
	Positionals: PositionalSpec{
		Rest:                   PathRead,
		MinRest:                1,
		Trailing:               []OperandRole{PathTruncate},
		TrailingSkippedByFlags: []string{"-t", "--target-directory"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// installSchema: `install [OPTION]... SOURCE... DEST|DIRECTORY` and
// `-t DIRECTORY SOURCE...`. SOURCEs are read, the LAST positional is the
// destination (overwritten, so PathTruncate) unless -t named a directory,
// which is modified. The -d (directory creation) form, --strip-program,
// -Z, --context and --preserve-context are not modeled and abstain.
var installSchema = CommandSchema{
	Name:       "install",
	Provenance: "install (GNU coreutils) 9.11, install --help",
	Flags: map[string]FlagSpec{
		"-b": inert, "--backup": literalOpt,
		"-c": inert,
		"-C": inert, "--compare": inert,
		"-D":      inert,
		"--debug": inert,
		"-g":      literal1, "--group": literal1,
		"-m": literal1, "--mode": literal1,
		"-o": literal1, "--owner": literal1,
		"-p": inert, "--preserve-timestamps": inert,
		"-s": inert, "--strip": inert,
		"-S": literal1, "--suffix": literal1,
		"-t": {Arity: ArityOne, Operand: PathModify}, "--target-directory": {Arity: ArityOne, Operand: PathModify},
		"-T": inert, "--no-target-directory": inert,
		"-v": inert, "--verbose": inert,
	},
	Positionals: PositionalSpec{
		Rest:                   PathRead,
		MinRest:                1,
		Trailing:               []OperandRole{PathTruncate},
		TrailingSkippedByFlags: []string{"-t", "--target-directory"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}
