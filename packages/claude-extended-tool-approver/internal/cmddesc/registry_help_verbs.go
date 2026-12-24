package cmddesc

// helpVerb is a `<tool> help [topic...]` subcommand: it prints the tool's own
// documentation and runs nothing else. The topic operands are inert literals
// (a command name or help topic, never a path). No flag is modeled, so an
// option such as `npm help --viewer <program>` (which names a program to run)
// stays an unknown flag and abstains.
func helpVerb(provenance string) CommandSchema {
	return CommandSchema{
		Name:         "help",
		Provenance:   provenance,
		Positionals:  PositionalSpec{Rest: Literal},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// nixPrintDevEnvSchema: `nix print-dev-env [installable]` prints the bash code
// that reproduces a derivation's build environment (nix print-dev-env --help,
// Nix 2.35.6: "print shell code that can be sourced by bash to reproduce the
// build environment of a derivation"). It evaluates the flake, so the
// operand set is closed to the local-flake spellings exactly like `nix eval`
// and the KindExec effect makes the trusted-checkout policy judge the working
// directory. A bare `nix print-dev-env` resolves to the flake in the current
// directory, so the same Exec effect covers it. It runs no shellHook (the
// output is text the caller would have to source). `--impure`, `--expr`,
// `--file`, `--override-input` and every other flag stay unmodeled.
var nixPrintDevEnvSchema = CommandSchema{
	Name:       "print-dev-env",
	Provenance: "nix print-dev-env --help (Nix 2.35.6), this host 2026-12-24",
	Flags: map[string]FlagSpec{
		"--json": inert, "--show-trace": inert,
		"-L": inert, "--print-build-logs": inert, "--help": inert,
	},
	Positionals:     PositionalSpec{Rest: AllowedLiteral("local-flake-installable")},
	ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "nix print-dev-env"}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// nixHashSchema: `nix hash path|file <path>...` prints the cryptographic hash
// of the NAR serialisation of a path or of a regular file (nix hash --help,
// Nix 2.35.6: "nix hash file - print cryptographic hash of a regular file",
// "nix hash path - print cryptographic hash of the NAR serialisation of a
// path"). Each operand is read, so it is a PathRead and the secret policy
// judges it like `cat`. The conversion verbs (convert, to-base16, ...) take a
// hash string, not a file, and stay unmodeled.
var nixHashSchema = CommandSchema{
	Name:         "hash",
	Provenance:   "nix hash --help (Nix 2.35.6), this host 2026-12-24",
	Flags:        map[string]FlagSpec{"--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"path": nixHashReadVerb("path", "nix hash path --help (Nix 2.35.6), this host 2026-12-24"),
		"file": nixHashReadVerb("file", "nix hash file --help (Nix 2.35.6), this host 2026-12-24"),
	},
}

func nixHashReadVerb(name, provenance string) CommandSchema {
	return CommandSchema{
		Name:       name,
		Provenance: provenance,
		Flags: map[string]FlagSpec{
			"--base16": inert, "--base32": inert, "--base64": inert, "--sri": inert,
			"--type": literal1, "--mode": literal1, "--help": inert,
		},
		Positionals:  PositionalSpec{Rest: PathRead},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// helpOnlyVerb is a subcommand of a tool whose only approvable form is the bare
// `<tool> <verb> --help` request (usage text on stdout, nothing run). The verb
// itself builds, installs or reaches a registry, so every other argv abstains
// (helpOnlyInterpreter). The flag table lists only `--help`; the interpreter
// never reads it.
func helpOnlyVerb(name, provenance string) CommandSchema {
	return CommandSchema{
		Name:         name,
		Provenance:   provenance,
		Flags:        map[string]FlagSpec{"--help": inert},
		Interpreter:  "help-only",
		Stdin:        StdinNever,
		Stdout:       StdoutMetadata,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}
