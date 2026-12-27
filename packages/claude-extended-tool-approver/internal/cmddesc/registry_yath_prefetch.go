package cmddesc

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// yathSchema: only `yath test [files]` (Test2::Harness, yath --help lists
// `test: Run tests`; yath test --help: "Any command line argument that is not
// an option will be treated as a test file or directory of test files to be
// run."). The named files and directories are executed by the harness, so the
// verb carries an implicit Exec judged by TrustedCheckoutExec on the working
// directory, and the operands are path reads, exactly like prove. Left
// unmodeled, so they abstain: -I and every module-, plugin- and finder-loading
// flag (-p/--plugin, --finder, -D/--dev-lib), the persistence and log/output
// file flags (--persist-dir, --persist-file, --project), the coverage and
// collector flags beyond the two numeric limits below, and every other yath
// verb (run, start, replay, projects, ...). A flag before the verb (yath
// [YATH OPTIONS] test) is not modeled either.
var yathSchema = CommandSchema{
	Name:         "yath",
	Provenance:   "yath --help and yath test --help (perlPackages.Test2Harness 1.000161, nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662)",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"test": {
			Name:       "test",
			Provenance: "yath test --help (perlPackages.Test2Harness 1.000161, nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662)",
			Flags: map[string]FlagSpec{
				"--max-open-jobs":   literal1,
				"--max-poll-events": literal1,
			},
			Positionals:     PositionalSpec{Rest: PathRead},
			ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "yath test"}},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
	},
}

// homeManagerSchema: only `home-manager build --flake <local flake>` and the
// help verb (home-manager --help: "build  Build configuration into result
// directory"; "--flake flake-uri  Use Home Manager configuration at
// flake-uri"). It is the same build-only shape as darwin-rebuild build and
// nixos-rebuild build (rebuildBuildVerb): --flake is required and closed to
// "." / ".#attr", the checkout's nix code is evaluated (Exec, judged by
// TrustedCheckoutExec) and the ./result link is a Nix GC root. The help text
// lists "--no-out-link  Do not create a symlink to the output path" and "-n
// Do a dry run, only prints what actions would be taken", so either flag
// drops the GC-root effect; the plain form is judged by GcRootPlacement
// (ADR 0133). switch, edit, expire-generations, remove-generations, init,
// uninstall and every other verb, plus -f/-A/-I/-b/--impure/--arg/--option,
// stay unmodeled and abstain.
var homeManagerSchema = CommandSchema{
	Name:         "home-manager",
	Provenance:   "home-manager --help (home-manager 0-unstable-2026-08-06, nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662)",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"help": helpVerb("home-manager --help: \"help  Print this help\""),
		"build": {
			Name:       "build",
			Provenance: "home-manager --help (home-manager 0-unstable-2026-08-06): \"build  Build configuration into result directory\"",
			Flags: map[string]FlagSpec{
				"--flake":      {Arity: ArityOne, Operand: AllowedLiteral("local-flake-installable")},
				"--show-trace": inert,
				"-L":           inert, "--print-build-logs": inert,
				"--no-out-link": inert,
				"-n":            inert,
			},
			Positionals: PositionalSpec{
				Leading:               []OperandRole{Unmodeled},
				LeadingSkippedByFlags: []string{"--flake"},
				Rest:                  Unmodeled,
			},
			ImplicitEffects: []ImplicitEffect{
				{Role: Exec, Target: "home-manager build"},
				{Role: PathCreateGCRoot, Target: "result", UnlessFlags: []string{"--no-out-link", "-n"}},
			},
			Stdin:        StdinNever,
			Stdout:       StdoutMetadata,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// nixPrefetchURLSchema: `nix-prefetch-url url [hash] [--type hashAlgo]
// [--print-path] [--unpack] [--executable]` (man nix-prefetch-url(1): "copy a
// file from a URL into the store and print its hash"). The URL is fetched
// inbound from its host and the result is added to the content-addressed Nix
// store (an inert write: nothing is executed). The prefetch interpreter turns
// the URL into one inbound EffectNet, so NetworkAccess decides by host and an
// unvetted host abstains; only an http(s)/ftp URL is accepted (file://, a bare
// path and mirror:// abstain). --name stays unmodeled.
var nixPrefetchURLSchema = CommandSchema{
	Name:        "nix-prefetch-url",
	Provenance:  "man nix-prefetch-url(1) (Nix 2.35.6)",
	Interpreter: "prefetch",
	Flags: map[string]FlagSpec{
		"--type": literal1, "--print-path": inert, "--unpack": inert, "--executable": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// nixPrefetchGitSchema: `nix-prefetch-git [options] [URL [REVISION
// [EXPECTED-HASH]]]` (nix-prefetch-git --help). It clones the URL's repository
// into a temporary directory and adds the checkout to the store: an inbound
// fetch from the URL's host (decided by host, like nix-prefetch-url) plus a
// content-addressed store write. --fetch-submodules and --fetch-lfs (they
// contact other hosts the repository names), --out, --name, --builder,
// --root-dir, --leave-dotGit, --sparse-checkout, --non-cone-mode and --url stay
// unmodeled and abstain.
var nixPrefetchGitSchema = CommandSchema{
	Name:        "nix-prefetch-git",
	Provenance:  "nix-prefetch-git --help (nix-prefetch-git 26.05, nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662)",
	Interpreter: "prefetch",
	Flags: map[string]FlagSpec{
		"--rev": literal1, "--hash": literal1, "--branch-name": literal1,
		"--deepClone": inert, "--no-deepClone": inert, "--fetch-tags": inert,
		"--no-add-path": inert, "--quiet": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// prefetchInterpreter derives the single inbound EffectNet of a nix-prefetch-*
// invocation from its FIRST positional (the URL; the later positionals are the
// revision and hash literals). The URL must be a literal with an explicit
// http, https, git, ssh or ftp scheme: a runtime expansion, file:// (which
// would copy a local file into the world-readable store), a bare path, an
// scp-style address, mirror:// and git's ext:: transport (which runs a
// command) are all insufficient. More operands than the tool accepts is
// insufficient too.
type prefetchInterpreter struct{}

// Interpret implements Interpreter.
func (prefetchInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	ops := st.positionals()
	max := 2
	if schema.Name == "nix-prefetch-git" {
		max = 3
	}
	switch {
	case len(ops) == 0:
		st.fail("no URL operand")
		return st.result()
	case len(ops) > max:
		st.fail("more than %d operands", max)
		return st.result()
	}
	u := ops[0]
	if leaf.ArgIsLiveExpansion(u.idx) {
		st.fail("URL at arg %d is a runtime expansion", u.idx)
		return st.result()
	}
	ok := false
	for _, scheme := range []string{"http://", "https://", "git://", "ssh://", "ftp://"} {
		if strings.HasPrefix(u.tok, scheme) {
			ok = true
		}
	}
	host, hostOK := urlHost(u.tok)
	if !ok || !hostOK {
		st.fail("URL %q at arg %d is not a plain http, https, git, ssh or ftp URL", u.tok, u.idx)
		return st.result()
	}
	st.effects = append(st.effects, Effect{Kind: EffectNet, Direction: NetInbound, Method: "GET", Host: host, Source: fmt.Sprintf("arg %d", u.idx)})
	return st.result()
}

// yathPrefetchSchemas lists the schemas this file adds to DefaultRegistry().
func yathPrefetchSchemas() []CommandSchema {
	return []CommandSchema{yathSchema, homeManagerSchema, nixPrefetchURLSchema, nixPrefetchGitSchema}
}
