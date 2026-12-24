package cmddesc

import "strings"

// Archive, temp-file and host-probe tools the legacy safe-commands rules
// approved by name (tar, unzip, jar, mktemp, sysctl, xxd, strings). Each schema
// models only the shapes the legacy rule approved or documented read forms:
// extraction and listing for the archive tools, a template-creating mktemp, a
// read-only sysctl, and a read-only xxd and strings. Every write-capable form
// (tar -c/-r/-u/--delete, jar c, sysctl -w/-p, xxd -r or an outfile) is an
// unmodeled flag or operand and abstains.
//
// Evidence per fact is cited in internal/embeddedspecs/data/<name>.json.

func init() {
	// "archive-member-name": a member operand of an extraction or listing: a
	// plain relative name with no `..` segment, no leading `-`, `~`, `$`, and no
	// `@` (jar and strings read options or names from an @file). It names an
	// entry INSIDE the archive, not a file on disk, and the legacy rule refused
	// an absolute or climbing member for the same reason.
	allowedLiteralSets["archive-member-name"] = func(tok string) bool {
		return !strings.HasPrefix(tok, "@") && allowedLiteralSets["relative-project-path"](tok)
	}
	// "sysctl-read-key": a bare sysctl variable name: a letter, then letters,
	// digits, `_`, `.` and `/` only. A `=` (the write form `name=value`), a `:`
	// or a leading `-` never matches.
	allowedLiteralSets["sysctl-read-key"] = func(tok string) bool {
		if tok == "" || (tok[0] < 'a' || tok[0] > 'z') && (tok[0] < 'A' || tok[0] > 'Z') {
			return false
		}
		for _, c := range tok {
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '.', c == '/':
			default:
				return false
			}
		}
		return true
	}
	// "jar-read-mode": the dash-less first argument of `jar` limited to the
	// two read/extract operations the legacy rule approved.
	allowedLiteralSets["jar-read-mode"] = inSet("tf", "xf")
}

// tarModeClusters returns the bundled short-option spellings of tar's list and
// extract operations that take the archive as their next operand
// (`-xf a.tar`, `-xzvf a.tgz`, `-tf a.tar`). The interpreter does not split
// bundled short options, so each accepted spelling is registered whole; any
// other bundle stays an unknown flag and abstains.
func tarModeClusters(mode string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, "-"+s)
		}
	}
	for _, comp := range []string{"", "z", "j", "J"} {
		add(mode + "f")
		add(mode + "v" + "f")
		add(mode + comp + "f")
		add(mode + "v" + comp + "f")
		add(mode + comp + "v" + "f")
	}
	return out
}

var tarExtractFlags = func() []string {
	out := []string{"-x", "--extract", "--get"}
	return append(out, tarModeClusters("x")...)
}()

// tarSchema: GNU tar 1.35 `tar --help`. Only extraction (-x) and listing (-t)
// are modeled. The archive (-f) is read; the extraction destination is the
// -C/--directory operand, else the working directory (implicit create).
var tarSchema = func() CommandSchema {
	flags := map[string]FlagSpec{
		"-x": inert, "--extract": inert, "--get": inert,
		"-t": inert, "--list": inert,
		"-v": inert, "--verbose": inert,
		"-z": inert, "--gzip": inert, "--gunzip": inert, "--ungzip": inert,
		"-j": inert, "--bzip2": inert,
		"-J": inert, "--xz": inert,
		"-k": inert, "--keep-old-files": inert,
		"-m": inert, "--touch": inert,
		"--strip-components": literal1,
		"-f":                 {Arity: ArityOne, Operand: PathRead},
		"--file":             {Arity: ArityOne, Operand: PathRead},
		"-C":                 {Arity: ArityOne, Operand: PathCreate},
		"--directory":        {Arity: ArityOne, Operand: PathCreate},
		"--help":             inert, "--usage": inert, "--version": inert,
	}
	for _, c := range append(tarModeClusters("x"), tarModeClusters("t")...) {
		flags[c] = FlagSpec{Arity: ArityOne, Operand: PathRead}
	}
	return CommandSchema{
		Name:        "tar",
		Provenance:  "tar (GNU tar) --help, tar(1) on this host",
		Flags:       flags,
		Positionals: PositionalSpec{Rest: AllowedLiteral("archive-member-name")},
		ImplicitEffects: []ImplicitEffect{
			{Role: PathCreate, Target: ".", WhenFlags: tarExtractFlags, UnlessFlags: []string{"-C", "--directory"}},
		},
		Stdin:        StdinNever,
		Stdout:       StdoutMetadata,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}()

// mktempSchema: GNU coreutils mktemp --help. The template (or, with none,
// $TMPDIR else /tmp) is created, so it is a PathCreate; -p/--tmpdir names the
// directory and is a PathCreate too.
var mktempSchema = CommandSchema{
	Name:       "mktemp",
	Provenance: "mktemp (GNU coreutils) --help",
	Flags: map[string]FlagSpec{
		"-d": inert, "--directory": inert,
		"-q": inert, "--quiet": inert,
		"-u": inert, "--dry-run": inert,
		"-t":     inert,
		"-p":     {Arity: ArityOne, Operand: PathCreate},
		"--help": inert, "--version": inert,
	},
	Positionals: PositionalSpec{Rest: PathCreate},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathCreate, Target: "/tmp", WhenNoPositionals: true, UnlessFlags: []string{"-p", "-u", "--dry-run"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// unzipSchema: Info-ZIP unzip (linux.die.net/man/1/unzip, UnZip 6.0).
var unzipSchema = CommandSchema{
	Name:       "unzip",
	Provenance: "unzip(1) Info-ZIP v6.0 (linux.die.net/man/1/unzip)",
	Flags: map[string]FlagSpec{
		"-l": inert, "-t": inert, "-v": inert, "-p": inert,
		"-o": inert, "-n": inert, "-q": inert, "-qq": inert, "-j": inert,
		"-d": {Arity: ArityOne, Operand: PathCreate},
	},
	Positionals: PositionalSpec{
		Leading: []OperandRole{PathRead},
		Rest:    AllowedLiteral("archive-member-name"),
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathCreate, Target: ".", UnlessFlags: []string{"-d", "-l", "-t", "-v", "-p"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: false,
}

// jarSchema: JDK 8 jar(1): `jar x[vf] [jarfile] file ...`. Only the dash-less
// `tf` and `xf` first argument is modeled; extraction writes the working directory.
var jarSchema = CommandSchema{
	Name:       "jar",
	Provenance: "jar tool documentation, JDK 8 (docs.oracle.com/javase/8/docs/technotes/tools/unix/jar.html)",
	Flags:      map[string]FlagSpec{},
	Positionals: PositionalSpec{
		Leading: []OperandRole{AllowedLiteral("jar-read-mode"), PathRead},
		Rest:    AllowedLiteral("archive-member-name"),
	},
	ImplicitEffects: []ImplicitEffect{{Role: PathCreate, Target: "."}},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    false,
}

// sysctlSchema: sysctl [-n] name... (procps `sysctl --help`; BSD sysctl(8) -n
// is the same). -w, -p, -f, -a and the other flags stay unmodeled.
var sysctlSchema = CommandSchema{
	Name:       "sysctl",
	Provenance: "sysctl (procps-ng) --help",
	Flags: map[string]FlagSpec{
		"-n": inert, "--values": inert,
		"-N": inert, "--names": inert,
		"-h": inert, "--help": inert,
		"-V": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: AllowedLiteral("sysctl-read-key"), MinRest: 1},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// xxdSchema: xxd --help. Only the input file is a path; a second positional
// (the outfile) and -r (reverse/patch) are unmodeled.
var xxdSchema = CommandSchema{
	Name:       "xxd",
	Provenance: "xxd --help (xxd 2026-06-16)",
	Flags: map[string]FlagSpec{
		"-a": inert, "-b": inert, "-C": inert, "-E": inert, "-e": inert,
		"-i": inert, "-t": inert, "-d": inert, "-u": inert, "-ps": inert,
		"-c": literal1, "-g": literal1, "-l": literal1, "-n": literal1,
		"-o": literal1, "-s": literal1, "-R": literal1,
		"-h": inert, "-v": inert,
	},
	Positionals:  PositionalSpec{Leading: []OperandRole{PathRead}, LeadingOptional: true, Rest: Unmodeled},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: false,
}

// stringsSchema: GNU binutils strings --help.
var stringsSchema = CommandSchema{
	Name:       "strings",
	Provenance: "strings (GNU binutils) --help",
	Flags: map[string]FlagSpec{
		"-a": inert, "--all": inert, "-d": inert, "--data": inert,
		"-f": inert, "--print-file-name": inert, "-w": inert, "--include-all-whitespace": inert,
		"-n": literal1, "--bytes": literal1,
		"-t": literal1, "--radix": literal1, "-o": inert,
		"-e": literal1, "--encoding": literal1,
		"-s": literal1, "--output-separator": literal1,
		"-h": inert, "--help": inert, "-v": inert, "-V": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: PathRead},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// hostprobeToolSchemas lists the schemas this file adds to DefaultRegistry().
func hostprobeToolSchemas() []CommandSchema {
	return []CommandSchema{tarSchema, mktempSchema, unzipSchema, jarSchema, sysctlSchema, xxdSchema, stringsSchema, proveSchema, preCommitSchema}
}

// proveSchema: Perl `prove --help` (TAP::Harness v3.50). Test files named on
// the command line are executed by the harness, so the schema carries an
// implicit Exec, like bats. Only the output, ordering and parallelism switches
// are modeled. -e/--exec (names the interpreter), --harness, --formatter,
// --source, -M, -P, -I (module and plugin loading), -a/--archive and
// --state/--statefile/--rc (write or read named files) stay unmodeled flags
// and abstain.
var proveSchema = CommandSchema{
	Name:       "prove",
	Provenance: "prove --help (TAP::Harness v3.50, Perl v5.42.3), this host 2026-12-24",
	Flags: map[string]FlagSpec{
		"-v": inert, "--verbose": inert, "-l": inert, "--lib": inert,
		"-b": inert, "--blib": inert, "-s": inert, "--shuffle": inert,
		"-c": inert, "--color": inert, "--nocolor": inert,
		"--count": inert, "--nocount": inert, "-D": inert, "--dry": inert,
		"-f": inert, "--failures": inert, "-o": inert, "--comments": inert,
		"--ignore-exit": inert, "-m": inert, "--merge": inert,
		"-r": inert, "--recurse": inert, "--reverse": inert,
		"-q": inert, "--quiet": inert, "-Q": inert, "--QUIET": inert,
		"-p": inert, "--parse": inert, "--directives": inert,
		"--timer": inert, "--trap": inert, "--normalize": inert,
		"-T": inert, "-t": inert, "-W": inert, "-w": inert,
		"--norc": inert,
		"-j":     literal1, "--jobs": literal1, "--ext": literal1,
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
	},
	Positionals: PositionalSpec{Rest: PathRead},
	ImplicitEffects: []ImplicitEffect{
		{Role: Exec, Target: "prove", UnlessFlags: []string{"-D", "--dry", "-h", "--help", "-V", "--version"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// preCommitSchema: `pre-commit --help` and `pre-commit run --help`
// (pre-commit 4.5.1). Only `run` is modeled: it runs the hooks the checkout's
// .pre-commit-config.yaml names (an implicit Exec) and may rewrite the files
// the hooks fix (an implicit PathModify of the working directory, judged
// against the path zones). The config override -c, --files, ref and stage
// options are unmodeled and abstain, as is every other subcommand (install,
// autoupdate, clean, gc, try-repo and uninstall change hooks, config or the
// cache).
var preCommitSchema = CommandSchema{
	Name:         "pre-commit",
	Provenance:   "pre-commit --help (pre-commit 4.5.1), this host 2026-12-24",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert, "-V": inert, "--version": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"run": {
			Name:       "run",
			Provenance: "pre-commit run --help (pre-commit 4.5.1), this host 2026-12-24",
			Flags: map[string]FlagSpec{
				"-a": inert, "--all-files": inert,
				"-v": inert, "--verbose": inert,
				"--show-diff-on-failure": inert, "--fail-fast": inert,
				"--color": literal1,
				"-h":      inert, "--help": inert,
			},
			Positionals: PositionalSpec{Rest: Literal},
			ImplicitEffects: []ImplicitEffect{
				{Role: Exec, Target: "pre-commit", UnlessFlags: []string{"-h", "--help"}},
				{Role: PathModify, Target: ".", UnlessFlags: []string{"-h", "--help"}},
			},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}
