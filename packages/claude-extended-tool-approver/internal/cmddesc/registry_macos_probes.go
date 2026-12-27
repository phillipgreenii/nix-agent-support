package cmddesc

import (
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// macOS-side read-only probes the legacy safe-commands rules approved by name:
// colima (status, list, version, help and ssh -- CMD), pmset -g, log
// show/stream/stats and sw_vers. Each schema models only the documented read
// forms; every other verb or flag (colima start/stop/delete, pmset settings,
// log collect/config/erase/emit/repack, log show --pager) is unmodeled and
// abstains. Evidence per fact is cited in internal/embeddedspecs/data/<name>.json.

func init() {
	// "pmset-g-argument": the report arguments pmset(1) lists for `pmset -g`
	// (keith.github.io/xcode-man-pages/pmset.1.html). Every other form changes
	// state, so nothing outside this closed list is accepted.
	allowedLiteralSets["pmset-g-argument"] = inSet(
		"live", "custom", "cap", "sched", "ups", "ps", "batt", "pslog", "rawlog", "therm", "thermlog",
		"assertions", "assertionslog", "sysload", "sysloadlog", "ac", "adapter", "log", "uuid", "uuidlog",
		"history", "historydetailed", "powerstate", "powerstatelog", "stats", "systemstate", "everything",
	)
	interpreters["pmset-g"] = pmsetGInterpreter{}
	interpreters["colima-ssh"] = colimaSSHInterpreter{}
}

// colimaGlobalFlags are colima's persistent flags (colima --help: "Flags" and
// "Global Flags"), accepted before and after the verb.
func colimaGlobalFlags(extra map[string]FlagSpec) map[string]FlagSpec {
	flags := map[string]FlagSpec{
		"-p": literal1, "--profile": literal1,
		"-v": inert, "--verbose": inert, "--very-verbose": inert,
		"-h": inert, "--help": inert,
	}
	for k, v := range extra {
		flags[k] = v
	}
	return flags
}

func colimaVerb(name, provenance string, extra map[string]FlagSpec, pos PositionalSpec) CommandSchema {
	return CommandSchema{
		Name:         name,
		Provenance:   provenance,
		Flags:        colimaGlobalFlags(extra),
		Positionals:  pos,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// colimaSchema models the read verbs status, list (alias ls), version and help
// plus `ssh -- CMD`. start, stop, restart, delete, prune, update, template,
// kubernetes, model, nerdctl, completion, ssh-config and the ssh aliases
// exec and x are unmodeled and abstain.
var colimaSchema = CommandSchema{
	Name:         "colima",
	Provenance:   "colima version 0.10.3 (git commit 00f6c29), colima --help; nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662",
	Flags:        colimaGlobalFlags(map[string]FlagSpec{"--version": inert}),
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"status": colimaVerb("status", "colima-status --help (colima 0.10.3): colima status [profile] [flags]",
			map[string]FlagSpec{"-e": inert, "--extended": inert, "-j": inert, "--json": inert},
			PositionalSpec{Rest: Literal}),
		"list": colimaVerb("list", "colima-list --help (colima 0.10.3): colima list [flags]",
			map[string]FlagSpec{"-j": inert, "--json": inert}, PositionalSpec{Rest: Unmodeled}),
		"ls": colimaVerb("ls", "colima-list --help (colima 0.10.3): Aliases: list, ls",
			map[string]FlagSpec{"-j": inert, "--json": inert}, PositionalSpec{Rest: Unmodeled}),
		"version": colimaVerb("version", "colima --help (colima 0.10.3): \"version  print the version of Colima\"",
			nil, PositionalSpec{Rest: Unmodeled}),
		"help": helpVerb("colima --help (colima 0.10.3): \"help  Help about any command\""),
		"ssh": {
			Name:         "ssh",
			Provenance:   "colima-ssh --help (colima 0.10.3): colima ssh [flags]; \"Appending additional command runs the command instead\"",
			Flags:        colimaGlobalFlags(nil),
			Positionals:  PositionalSpec{Rest: Literal},
			Interpreter:  "colima-ssh",
			Stdin:        StdinAlways,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// colimaSSHInterpreter handles `colima ssh [flags] -- CMD...` (operator ruling,
// Phillip, 2026-10-28, verbatim: "colima ssh -- cmd recurse on the inner
// command."). The words after `--` are joined and judged as one shell-dialect
// child, exactly like ssh's remote command, tagged Remote so the paths in it
// (which name files inside the VM) are never judged as local paths. A bare
// `colima ssh` (an interactive shell), a command not introduced by `--`, and
// an empty command after `--` are insufficient.
type colimaSSHInterpreter struct{}

// Interpret implements Interpreter.
func (colimaSSHInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	pos := st.positionals()
	if len(pos) == 0 {
		st.fail("colima ssh: no command after -- (interactive session)")
		return st.result()
	}
	toks := make([]string, len(pos))
	for i, w := range pos {
		if !w.afterOpts {
			st.fail("colima ssh: operand %q at arg %d is not introduced by --", w.tok, w.idx)
			return st.result()
		}
		toks[i] = w.tok
	}
	st.children = append(st.children, ChildInvocation{
		Dialect: "shell",
		Program: strings.Join(toks, " "),
		Source:  "colima ssh",
		Remote:  "colima",
	})
	return st.result()
}

// pmsetSchema: only `pmset -g [argument]`, which reports (pmset(1)).
var pmsetSchema = CommandSchema{
	Name:         "pmset",
	Provenance:   "pmset(1), keith.github.io/xcode-man-pages/pmset.1.html (dated November 9, 2012)",
	Flags:        map[string]FlagSpec{"-g": inert},
	Positionals:  PositionalSpec{Rest: AllowedLiteral("pmset-g-argument")},
	Interpreter:  "pmset-g",
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// pmsetGInterpreter accepts exactly `pmset -g` or `pmset -g ARGUMENT` with the
// argument in the closed report list: -g must be the first argument, so a
// settings flag, a schedule, sleepnow and a bare argument never qualify.
type pmsetGInterpreter struct{}

// Interpret implements Interpreter.
func (pmsetGInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	n := len(leaf.Args)
	if n == 0 || n > 2 || leaf.Args[0] != "-g" || leaf.ArgIsLiveExpansion(0) {
		st.fail("pmset: only -g or -g with one report argument is modeled")
	}
	return st.result()
}

// logSchema: show, stream and stats read the unified log. collect, config,
// erase, emit and repack write, change settings or delete data and stay
// unmodeled; show's --pager (its default runs less) and every other flag also
// stay unmodeled.
var logSchema = CommandSchema{
	Name:         "log",
	Provenance:   "log(1), keith.github.io/xcode-man-pages/log.1.html (May 10, 2016)",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"show": logVerb("show", "log(1) show: reads the log; --archive, --file and --directory name a path to read", map[string]FlagSpec{
			"--last": literal1,
		}),
		"stream": logVerb("stream", "log(1) stream: reads the live log", map[string]FlagSpec{
			"--level": literal1,
		}),
		"stats": logVerb("stats", "log(1) stats: reads log statistics; --archive, --file and --directory name a path to read", nil),
	},
}

func logVerb(name, provenance string, extra map[string]FlagSpec) CommandSchema {
	flags := map[string]FlagSpec{}
	if name != "stream" {
		flags["--archive"] = FlagSpec{Arity: ArityOne, Operand: PathRead}
		flags["--file"] = FlagSpec{Arity: ArityOne, Operand: PathRead}
		flags["--directory"] = FlagSpec{Arity: ArityOne, Operand: PathRead}
	}
	for k, v := range extra {
		flags[k] = v
	}
	return CommandSchema{
		Name:         name,
		Provenance:   provenance,
		Flags:        flags,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// swVersSchema: sw_vers prints the macOS version and takes no operand
// (sw_vers(1), keith.github.io/xcode-man-pages/sw_vers.1.html, May 3, 2021).
var swVersSchema = CommandSchema{
	Name:       "sw_vers",
	Provenance: "sw_vers(1), keith.github.io/xcode-man-pages/sw_vers.1.html (May 3, 2021)",
	Flags: map[string]FlagSpec{
		"--productName": inert, "--productVersion": inert, "--productVersionExtra": inert, "--buildVersion": inert,
		"-productName": inert, "-productVersion": inert, "-buildVersion": inert,
	},
	Positionals:  PositionalSpec{Rest: Unmodeled},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// macosProbeSchemas lists the schemas this file adds to DefaultRegistry().
func macosProbeSchemas() []CommandSchema {
	return []CommandSchema{colimaSchema, pmsetSchema, logSchema, swVersSchema}
}
