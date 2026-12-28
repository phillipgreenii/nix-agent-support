package cmddesc

import "strings"

// Schemas for the nix and build-tool programs the old nix and build-tools
// rules decided by name. Each schema states facts about the program (which
// flags select a read-only query, which select a profile or system mutation,
// which operands are store paths); no verdict lives here. A mutation of the
// user profile or the running system is the Remote operation
// "profile-mutation" or "system-activation", judged Forbidden by
// effectpolicy.RemoteMutation exactly like the other host-level operations.
//
// The old nix rule approved several programs wholesale (nix-store by flag
// name, nix-instantiate, nix-hash, nix-prefetch-url, nix-prefetch-git). A
// schema here models only the form whose effect the help text proves
// read-only; the other forms are unmodeled and abstain.

// nixStoreSchema: `nix-store <operation> [options] [paths...]`. Only the
// operations the nix-store manual describes as reading the store are modeled:
// --query with its query selectors, --print-env, --dump, --export,
// --read-log and --dump-db. --realise, --gc, --delete, --add, --restore,
// --import, --optimise, --repair-path and --load-db change the store or build
// and stay unmodeled; --verify is unmodeled too because the manual says
// inconsistencies "are automatically repaired", and --force-realise/-f
// builds. --verify-path only reports.
var nixStoreSchema = CommandSchema{
	Name:       "nix-store",
	Provenance: "nix-store(1) and nix-store --query/--print-env/--dump/--export/--read-log/--dump-db/--verify-path manual pages (Nix 2.34.9), this host 2026-11-28",
	Flags: map[string]FlagSpec{
		"-q": inert, "--query": inert,
		"--outputs": inert, "--requisites": inert, "-R": inert, "--references": inert,
		"--referrers": inert, "--referrers-closure": inert, "--deriver": inert, "-d": inert,
		"--valid-derivers": inert, "--graph": inert, "--tree": inert,
		"--binding": literal1, "-b": literal1,
		"--hash": inert, "--size": inert, "--roots": inert,
		"--use-output": inert, "-u": inert, "--include-outputs": inert,
		"--print-env": inert, "--dump": inert, "--export": inert,
		"--read-log": inert, "-l": inert, "--dump-db": inert, "--verify-path": inert,
		"--help": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// nixEnvSchema: `nix-env <operation> [options] [arguments...]`. --query is a
// read of the profile; --install, --upgrade, --uninstall and --set rewrite the
// user profile (the old rule rejected exactly these four operations). The
// mutating operations are an implicit Remote("profile-mutation") effect keyed
// on the flag, so they are rejected whatever other flags or operands appear.
// --file/-f, --profile/-p, --switch-profile and every other operation are
// unmodeled.
var nixEnvSchema = CommandSchema{
	Name:       "nix-env",
	Provenance: "nix-env(1) and nix-env --query manual pages (Nix 2.34.9), this host 2026-11-28",
	Flags: map[string]FlagSpec{
		"-q": inert, "--query": inert,
		"--installed": inert, "-a": inert, "--available": inert, "-s": inert, "--status": inert,
		"--json": inert, "--attr-path": inert, "-P": inert, "--out-path": inert, "--drv-path": inert,
		"--no-name": inert, "--description": inert,
		"-i": inert, "--install": inert, "-u": inert, "--upgrade": inert,
		"-e": inert, "--uninstall": inert, "--set": inert,
		"--help": inert, "--version": inert,
	},
	Positionals: PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{
		{Role: Remote("profile-mutation"), Target: "nix-profile", WhenFlags: []string{
			"-i", "--install", "-u", "--upgrade", "-e", "--uninstall", "--set",
		}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// nixInstantiateSchema: ONLY `nix-instantiate --parse <files>`, which the
// manual says "Just parse the input files, and print their abstract syntax
// trees". The other modes (--eval, --expr, the default instantiation) evaluate
// Nix code, which can read arbitrary files and runs the checkout's expressions,
// so they stay unmodeled. --parse is required: without it the file operand is
// not safe to treat as a read.
var nixInstantiateSchema = CommandSchema{
	Name:       "nix-instantiate",
	Provenance: "nix-instantiate(1) manual page (Nix 2.34.9), this host 2026-11-28",
	Flags: map[string]FlagSpec{
		"--parse": inert, "--help": inert, "--version": inert,
	},
	Positionals: PositionalSpec{Rest: Unmodeled, RestOverride: RestOverride{Flags: []string{"--parse"}, Role: PathRead}},
	Stdin:       StdinNever,
	Stdout:      StdoutContent, UnknownFlag: UnknownFlagInsufficient,
	EndOfOptions: true,
}

// statixSchema: `statix check [TARGET]` and `statix explain <CODE>`. check
// only lints; the flags that select output or config are modeled, -s/--stdin
// is not. `fix` and `single` rewrite files and are absent.
var statixSchema = CommandSchema{
	Name:         "statix",
	Provenance:   "statix --help (statix 0.5.x), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"check": {
			Name:       "check",
			Provenance: "statix check --help, this host 2026-11-28",
			Flags: map[string]FlagSpec{
				"-i": literal1, "--ignore": literal1,
				"-u": inert, "--unrestricted": inert,
				"-o": literal1, "--format": literal1,
				"-h": inert, "--help": inert,
			},
			Positionals:     PositionalSpec{Rest: PathRead},
			ImplicitEffects: []ImplicitEffect{{Role: PathRead, Target: ".", WhenNoPositionals: true}},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		"explain": {
			Name:         "explain",
			Provenance:   "statix explain --help, this host 2026-11-28",
			Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// cueSchema: ONLY `cue vet [flags] <packages|files>`: validation that "is
// silent when it succeeds; otherwise it reports any errors found" and cannot
// run an external command (the one cue subcommand that can, `cue cmd`, is
// absent). Pre-verb flags are the root persistent output flags (-E, -i, -s)
// and vet's own -c/--concrete, -d/--schema and --list. Every other flag, and
// every other subcommand, is unmodeled.
var cueSchema = CommandSchema{
	Name:       "cue",
	Provenance: "cue vet --help (cue 0.16.x), this host 2026-11-28",
	Flags: map[string]FlagSpec{
		"-E": inert, "--all-errors": inert, "-i": inert, "--ignore": inert,
		"-s": inert, "--simplify": inert, "-h": inert, "--help": inert,
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"vet": {
			Name:       "vet",
			Provenance: "cue vet --help (cue 0.16.x), this host 2026-11-28",
			Flags: map[string]FlagSpec{
				"-E": inert, "--all-errors": inert, "-i": inert, "--ignore": inert,
				"-s": inert, "--simplify": inert,
				"-c": {Arity: ArityOptionalGlued, Operand: Literal}, "--concrete": {Arity: ArityOptionalGlued, Operand: Literal},
				"-d": literal1, "--schema": literal1, "--list": inert,
				"-h": inert, "--help": inert,
			},
			Positionals:  PositionalSpec{Rest: PathRead},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// systemActivationVerb builds a subcommand whose effect is to build and
// ACTIVATE a system configuration (switch, boot, test, activate): an implicit
// Remote("system-activation") effect, judged Forbidden by RemoteMutation. The
// positionals are inert data so that no operand can hide the effect.
func systemActivationVerb(tool, verb, provenance string) CommandSchema {
	return CommandSchema{
		Name:            verb,
		Provenance:      provenance,
		Flags:           mergeFlags(rebuildGlobalFlags(), map[string]FlagSpec{"--flake": literal1}),
		Positionals:     PositionalSpec{Rest: Literal},
		ImplicitEffects: []ImplicitEffect{{Role: Remote("system-activation"), Target: tool + " " + verb}},
		Stdin:           StdinNever,
		Stdout:          StdoutNone,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// nixosRebuildSchema: the activating operations of `nixos-rebuild`
// ({switch,boot,test}; the manual says switch "Build and activate the new
// configuration", boot makes it the boot default, test activates without a
// boot entry). The old rule rejected exactly these. Global options that take a
// value are listed so a verb after `--option NAME VALUE` or `--override-input
// A B` is still found. Only `build` and `dry-build` of the build-only operations
// are modeled (local flake, rebuildBuildVerb); the rest stay unmodeled.
var nixosRebuildSchema = CommandSchema{
	Name:       "nixos-rebuild",
	Provenance: "nixos-rebuild(8) (NixOS 26.x), this host 2026-11-28",
	Flags:      rebuildGlobalFlags(),
	Subcommands: map[string]CommandSchema{
		"switch": systemActivationVerb("nixos-rebuild", "switch", "nixos-rebuild(8): switch - Build and activate the new configuration, and make it the boot default"),
		"boot":   systemActivationVerb("nixos-rebuild", "boot", "nixos-rebuild(8): boot - Build the new configuration and make it the boot default without activating it"),
		"test":   systemActivationVerb("nixos-rebuild", "test", "nixos-rebuild(8): test - Build and activate the new configuration, but do not add it to the boot menu"),
		"build":  rebuildBuildVerb("nixos-rebuild", "build", "nixos-rebuild(8): build - Build the new configuration, but neither activate it nor add it to the GRUB boot menu; leaves a ./result symlink", true),
		// dry-build: "Show what store paths would be built or downloaded by any of the operations above, but otherwise do nothing" (nixos-rebuild(8)); no result link.
		"dry-build": rebuildBuildVerb("nixos-rebuild", "dry-build", "nixos-rebuild(8): dry-build - Show what store paths would be built or downloaded, but otherwise do nothing; no ./result link", false),
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// rebuildGlobalFlags are the options of nixos-rebuild and darwin-rebuild that
// may precede the operation word. Value-taking ones consume their values so
// the operation is the first positional.
func rebuildGlobalFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--flake":          {Arity: ArityOne, Operand: AllowedLiteral("local-flake-installable")},
		"--option":         {Arity: ArityN, Operands: []OperandRole{OptionName("nix-settings"), OptionValue("nix-settings")}},
		"--override-input": {Arity: ArityN, Operands: []OperandRole{Literal, Literal}},
		"--show-trace":     inert, "--print-build-logs": inert, "-L": inert, "--help": inert,
	}
}

// nixStorePathSet is the closed literal set of the read-only nix subcommands
// that take store paths: one component directly under /nix/store, optionally
// followed by a `^outputs` selector. It accepts no other directory, no `..`,
// no glob, no runtime expansion and no flake reference.
func nixStorePath(tok string) bool {
	const prefix = "/nix/store/"
	if !strings.HasPrefix(tok, prefix) {
		return false
	}
	rest := tok[len(prefix):]
	name, outputs, _ := strings.Cut(rest, "^")
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_', c == '+', c == '?', c == '=':
		default:
			return false
		}
	}
	for _, c := range outputs {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == ',', c == '*', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// nixStoreReadVerb builds a read-only `nix <verb>` over store paths.
func nixStoreReadVerb(name, provenance string, flags map[string]FlagSpec, stdout StdoutKind) CommandSchema {
	f := map[string]FlagSpec{"--help": inert, "-L": inert, "--print-build-logs": inert}
	for k, v := range flags {
		f[k] = v
	}
	return CommandSchema{
		Name:         name,
		Provenance:   provenance,
		Flags:        f,
		Positionals:  PositionalSpec{Rest: AllowedLiteral("nix-store-path")},
		Stdin:        StdinNever,
		Stdout:       stdout,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

var (
	nixPathInfoSchema = nixStoreReadVerb("path-info",
		"nix path-info --help (Nix 2.34.9), this host 2026-11-28",
		map[string]FlagSpec{
			"--closure-size": inert, "-S": inert, "--human-readable": inert, "-h": inert,
			"--json": inert, "--sigs": inert, "--size": inert, "-s": inert,
			"--recursive": inert, "-r": inert, "--derivation": inert,
		}, StdoutContent)
	nixLogSchema = nixStoreReadVerb("log",
		"nix log --help (Nix 2.34.9), this host 2026-11-28",
		map[string]FlagSpec{}, StdoutContent)
	nixShowDerivationSchema = nixStoreReadVerb("show-derivation",
		"nix show-derivation --help (Nix 2.34.9), this host 2026-11-28",
		map[string]FlagSpec{"--recursive": inert, "-r": inert}, StdoutContent)
	nixDerivationSchema = CommandSchema{
		Name:         "derivation",
		Provenance:   "nix derivation --help (Nix 2.34.9), this host 2026-11-28",
		Flags:        map[string]FlagSpec{"--help": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
		Subcommands: map[string]CommandSchema{
			"show": nixStoreReadVerb("show",
				"nix derivation show --help (Nix 2.34.9), this host 2026-11-28",
				map[string]FlagSpec{"--recursive": inert, "-r": inert}, StdoutContent),
		},
	}
	nixWhyDependsSchema = func() CommandSchema {
		s := nixStoreReadVerb("why-depends",
			"nix why-depends --help (Nix 2.34.9), this host 2026-11-28",
			map[string]FlagSpec{"--all": inert, "-a": inert, "--precise": inert, "--derivation": inert}, StdoutContent)
		return s
	}()
)

// nixConfigSchema: `nix config show [name]` and the deprecated `nix
// show-config`, which print the Nix settings. Read-only.
func nixConfigShow(name, provenance string) CommandSchema {
	return CommandSchema{
		Name:         name,
		Provenance:   provenance,
		Flags:        map[string]FlagSpec{"--json": inert, "--help": inert},
		Positionals:  PositionalSpec{Rest: Literal},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

var nixConfigSchema = CommandSchema{
	Name:         "config",
	Provenance:   "nix config --help (Nix 2.34.9), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"show": nixConfigShow("show", "nix config show --help (Nix 2.34.9), this host 2026-11-28"),
	},
}

// nixDoctorSchema: `nix doctor` runs the installation's health checks and
// takes no operand.
var nixDoctorSchema = CommandSchema{
	Name:         "doctor",
	Provenance:   "nix doctor --help (Nix 2.34.9), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"--help": inert},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// nixFlakeInspect: `nix flake show|metadata|info [flake]` of THIS directory's
// flake: evaluates (show) or reads (metadata) the local flake's own code, so
// the Exec fact makes TrustedCheckoutExec judge the working directory, like
// nix flake check.
func nixFlakeInspect(name string) CommandSchema {
	return CommandSchema{
		Name:       name,
		Provenance: "nix flake " + name + " --help (Nix 2.34.9), this host 2026-11-28",
		Flags: map[string]FlagSpec{
			"--json": inert, "-L": inert, "--print-build-logs": inert,
			"--no-update-lock-file": inert,
			"--help":                inert,
		},
		Positionals:     PositionalSpec{Rest: AllowedLiteral("local-flake-installable")},
		ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "nix flake " + name}},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// buildtoolsSchemas lists every top-level schema this file adds to
// DefaultRegistry(); the nix subcommands are wired in nixSchema itself.
func buildtoolsSchemas() []CommandSchema {
	return []CommandSchema{
		nixStoreSchema, nixEnvSchema, nixInstantiateSchema, statixSchema, cueSchema, nixosRebuildSchema,
	}
}

// nixStoreGroupSchema: `nix store info` (prints the store's URI and settings)
// plus the three store-maintenance verbs the operator approved on 2026-12-28
// ("3 b"): `gc`, `delete <path>` and `repair <path>`. The delete operand is
// closed to a single /nix/store component (nix-store-path); `--ignore-liveness`
// and every other flag stay unmodeled, so they abstain. The other `nix store`
// verbs (copy, add, ...) change the store and are unmodeled.
var nixStoreGroupSchema = CommandSchema{
	Name:         "store",
	Provenance:   "nix store --help (Nix 2.34.9), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"info": {
			Name:         "info",
			Provenance:   "nix store info --help (Nix 2.34.9), this host 2026-11-28",
			Flags:        map[string]FlagSpec{"--json": inert, "--help": inert},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"gc": {
			Name:         "gc",
			Provenance:   "nix store gc --help (Nix 2.34.9), this host 2026-12-28",
			Flags:        map[string]FlagSpec{"--dry-run": inert, "--max": literal1, "--help": inert},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"delete": {
			Name:         "delete",
			Provenance:   "nix store delete --help (Nix 2.34.9), this host 2026-12-28",
			Flags:        map[string]FlagSpec{"--skip-alive": inert, "--help": inert},
			Positionals:  PositionalSpec{Rest: AllowedLiteral("nix-store-path"), MinRest: 1},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"repair": {
			Name:         "repair",
			Provenance:   "nix store repair --help (Nix 2.34.9), this host 2026-12-28",
			Flags:        map[string]FlagSpec{"--help": inert},
			Positionals:  PositionalSpec{Rest: AllowedLiteral("nix-store-path"), MinRest: 1},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}
