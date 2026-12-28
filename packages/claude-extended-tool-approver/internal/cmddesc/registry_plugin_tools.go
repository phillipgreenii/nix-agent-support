package cmddesc

// pg2-cjfpy.2: the CLIs the agent-support marketplace plugins' skills,
// commands and agents instruct (bgcheck, bgwait — bgrun is unwrapped by cmdparse — integrate-branch-support,
// wtdone, handoff-create, session-mode, pg-go-mutate, pg-ccaudit, pg-wi-flow,
// pg-hooks, prek, bats, gh, pn workspace, claude-extended-tool-approver, the
// plugins' own helper scripts) plus the ancillary read-only tools those
// skills call (rg, fd, du, lsof, launchctl list, man) and the `nix build` /
// `nix flake` verbs of their landing and validation recipes.
//
// Operator ruling (Phillip, 2026-10-04, parent epic pg2-cjfpy, verbatim):
// "any command which is supposed to work as part of a skill should be
// autoapproved". Every schema here still APPROVES only the shape the skills
// use: an unlisted flag is insufficient (UnknownFlagInsufficient everywhere
// below), and a subcommand the plugins do not instruct is simply absent
// (unmodeled subcommand → abstain). Where the OLD engine (internal/rules/*,
// frozen, ADR 0075 R1) already carried a reviewed classification for a tool,
// the schema ports that classification and names it; flags and synopses were
// verified against the host's installed binaries (2026-10-05) and are cited
// per fact in internal/embeddedspecs/data/*.json.
//
// Effects the tools perform that this model cannot see are stated, not
// hidden: a first-party tool that writes only its OWN state (session-mode's
// record, pg-ccaudit's index and ledger, bgrun's job directory) declares no
// path effect for it, exactly as the old engine's alwaysSafe entries did.

// flagBoth registers one flag under both Go-flag spellings (`-name` and
// `--name`): the pg-ccaudit subcommands are Go `flag`-package tools, which
// accept either dash count for every flag.
func flagBoth(m map[string]FlagSpec, name string, spec FlagSpec) {
	m["-"+name] = spec
	m["--"+name] = spec
}

// readsBeads / writesBeads are the implicit remote effects of a wrapper whose
// whole effect is a read of / bookkeeping write to the beads database (the
// same resource bdRemote uses), so RemoteMutation judges them identically.
var (
	readsBeads  = ImplicitEffect{Role: Remote("read"), Target: "beads"}
	writesBeads = ImplicitEffect{Role: Remote("tracker-write"), Target: "beads"}
)

// ---- bgrun / bgcheck (packages/bg-tools) -------------------------------

// bgcheckSchema: `bgcheck [OPTIONS] [NAME]` — "Strictly read-only (ps +
// tail)". Output includes the tail of the job's log, so it is content.
// Ported from the old engine's safecmds alwaysSafe entry ("a read-only
// wrapper over ps + tail designed for blanket approval").
var bgcheckSchema = CommandSchema{
	Name:       "bgcheck",
	Provenance: "bgcheck --help (bg-tools; 'Strictly read-only (ps + tail)'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-n": literal1, "--lines": literal1,
		"-d": {Arity: ArityOne, Operand: PathRead}, "--dir": {Arity: ArityOne, Operand: PathRead},
		"-h": inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// bgwaitSchema: `bgwait [OPTIONS] NAME` — the blocking sibling of bgcheck
// (pg2-027m0): it waits for the job's exit record (or the timeout), then
// prints bgcheck's report once. Like bgcheck it reads only the job's own state
// directory and never runs an inner command; output includes the log tail, so
// it is content.
var bgwaitSchema = CommandSchema{
	Name:       "bgwait",
	Provenance: "bgwait --help (bg-tools; 'Block until a background job finishes, then report it once'), this host 2026-10-14",
	Flags: map[string]FlagSpec{
		"-t": literal1, "--timeout": literal1,
		"-n": literal1, "--lines": literal1,
		"-d": {Arity: ArityOne, Operand: PathRead}, "--dir": {Arity: ArityOne, Operand: PathRead},
		"-h": inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ---- integrate-branch-support (packages/integrate-branch-support) ------

// integrateBranchSupportSchema: `integrate-branch-support [--facts |
// --prek-branch-diff | --bundle-refresh <old-sha>]`. The bare and --facts
// forms only read git plumbing (old engine: "no mutation surface at all",
// safecmds). --prek-branch-diff runs `pg-hooks run pre-land <FB>` (the repo's
// own hooks) and --bundle-refresh starts the clone's hook-bundle `reinstall`
// through bgrun: both execute checkout code, which the KindExec implicit
// effect states so TrustedCheckoutExec judges the working directory.
var integrateBranchSupportSchema = CommandSchema{
	Name:       "integrate-branch-support",
	Provenance: "integrate-branch-support --help ('Advisory: report a repo's integration facts + recommended strategy'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"--facts":            inert,
		"--prek-branch-diff": inert,
		"--bundle-refresh":   literal1,
		"-h":                 inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals: PositionalSpec{Rest: Unmodeled},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
		{Role: Exec, Target: "integrate-branch-support", WhenFlags: []string{"--prek-branch-diff", "--bundle-refresh"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ---- wtdone (packages/wtdone) -------------------------------------------

// wtdoneSchema: `wtdone <bead-or-branch> [--cc <canonical-dir>]` — guarded
// worktree teardown: a liveness guard (refuses while a process on its blocking
// allow-list is anchored in the worktree; the list is configured by the
// WTDONE_BLOCKING_COMMANDS environment variable, deliberately NOT a flag, so
// this schema models only --cc, -h and -v -- see ADR 0073), then `git worktree remove` (never forced; refuses a dirty
// worktree) and `git branch -d` (never -D). The worktree path is resolved
// from the branch INSIDE the tool, so no path operand exists to model.
// Ported from the old engine's safecmds alwaysSafe entry (pg2-hel4i): "safe-
// listed anyway because both effects are liveness-guarded and bounded to what
// a plain, non-force branch delete allows".
var wtdoneSchema = CommandSchema{
	Name:       "wtdone",
	Provenance: "wtdone --help ('Guarded worktree teardown'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"--cc": {Arity: ArityOne, Operand: PathRead},
		"-h":   inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ---- handoff-create (packages/handoff-create) ---------------------------

// handoffCreateSchema: `handoff-create (--attended|--unattended)
// --session-id ID --title TEXT --body-file FILE [--needs-human] [--label L]...
// [--actor ID] [--bd-dir DIR]` — one `bd create` (P0 handoff bead) plus a read-back. A
// beads bookkeeping write, plus a read of --body-file (copied into the bead
// body, so held to the path-read policy, as the old engine's
// handoffCreatePathIssue did) and of --bd-dir (the tracker root handed to
// `bd -C`).
var handoffCreateSchema = CommandSchema{
	Name:       "handoff-create",
	Provenance: "handoff-create --help ('Create a handoff bead correctly'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"--attended": inert, "--unattended": inert, "--needs-human": inert,
		"--session-id": literal1, "--title": literal1, "--label": literal1, "--actor": literal1,
		"--body-file": {Arity: ArityOne, Operand: PathRead},
		"--bd-dir":    {Arity: ArityOne, Operand: PathRead},
		"-h":          inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals:     PositionalSpec{Rest: Unmodeled},
	ImplicitEffects: []ImplicitEffect{writesBeads},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// ---- session-mode (packages/session-mode) --------------------------------

// sessionModeSchema: `session-mode start KIND [--detail TEXT] [--force]`,
// `set-status running|stopping|finished [--handoff-bead ID]`, `show`. Each
// "only starts/refreshes/reads a local status-line state file ... pure local
// state, no filesystem access outside that one record" (old engine, safecmds
// alwaysSafe, pg2-hel4i); the record's location is chosen by the tool, not by
// an argument, so no path effect is declared. The internal `hook
// session-end` form (fed by Claude Code's SessionEnd hook, never by an agent)
// is deliberately absent.
var sessionModeSchema = CommandSchema{
	Name:       "session-mode",
	Provenance: "session-mode --help ('Track which named mode is running in THIS Claude Code session'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert, "-v": inert, "--version": inert,
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"start": {
			Name:       "start",
			Provenance: "session-mode --help, start KIND [--detail TEXT] [--force]",
			Flags: map[string]FlagSpec{
				"--detail": literal1, "--force": inert,
			},
			Positionals:  PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled},
			Stdin:        StdinNever,
			Stdout:       StdoutMetadata,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"set-status": {
			Name:       "set-status",
			Provenance: "session-mode --help, set-status running|stopping|finished [--handoff-bead ID]",
			Flags: map[string]FlagSpec{
				"--handoff-bead": literal1,
			},
			Positionals:  PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled},
			Stdin:        StdinNever,
			Stdout:       StdoutMetadata,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"show": {
			Name:         "show",
			Provenance:   "session-mode --help, show",
			Flags:        map[string]FlagSpec{},
			Positionals:  PositionalSpec{Rest: Unmodeled},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// ---- pg-go-mutate (packages/pg-go-mutate) --------------------------------

// pgGoMutateSchema: `pg-go-mutate [PATH] [--tags L] [--json] [--timeout S]
// [--workers N] [--keep-report]` — a mutation-testing diagnostic: for each
// mutant it rewrites a source file under PATH, runs that package's tests and
// restores it ("reads the live worktree"). So PATH is a PathModify (default
// "."), and the tests it runs are checkout code (KindExec). Ported from the
// old engine's buildtools approved-by-basename entry (pg2-xu4aq).
var pgGoMutateSchema = CommandSchema{
	Name:       "pg-go-mutate",
	Provenance: "pg-go-mutate --help ('report which assertions a Go package's tests are missing'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"--tags": literal1, "--json": inert, "--timeout": literal1, "--workers": literal1,
		"--keep-report": inert,
		"-h":            inert, "--help": inert,
	},
	Positionals: PositionalSpec{
		Leading:         []OperandRole{PathModify},
		LeadingOptional: true,
		Rest:            Unmodeled,
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".", WhenNoPositionals: true},
		{Role: Exec, Target: "pg-go-mutate"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ---- pg-ccaudit (packages/pg-ccaudit) ------------------------------------

// pgCcauditSub is one pg-ccaudit subcommand with ITS OWN flag set (each
// subcommand's `-h` lists a different one), spelled both ways — Go's `flag`
// package accepts `-x` and `--x` alike. The path-taking flags (-db, -root,
// -gold, -ledger, -feedback, -memory-root) are deliberately absent from every
// subcommand: a caller-chosen database/ledger/gold path is a write to an
// arbitrary file, so they stay unmodeled → abstain.
func pgCcauditSub(name string, stdout StdoutKind, valueFlags, boolFlags []string) CommandSchema {
	m := map[string]FlagSpec{}
	for _, n := range valueFlags {
		flagBoth(m, n, literal1)
	}
	for _, n := range boolFlags {
		flagBoth(m, n, inert)
	}
	return CommandSchema{
		Name:         name,
		Provenance:   "pg-ccaudit " + name + " -h, this host 2026-10-05",
		Flags:        m,
		Positionals:  PositionalSpec{Rest: Literal},
		Stdin:        StdinNever,
		Stdout:       stdout,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// pgCcauditCensusValueFlags are the value flags the census tiers (candidates,
// classify, report, evaluate, gold) share.
var pgCcauditCensusValueFlags = []string{"batch", "churn-min", "classifier", "format", "max", "retry-gap", "signals", "since", "until"}

// pgCcauditSchema: the read-only band of `pg-ccaudit`'s own usage text
// ("MISTAKE CENSUS (read-only; the three tiers, in order)": candidates,
// classify, report, evaluate, gold, cost, plus status/query/queries/schema/
// version). classify/report spend model calls and `gold seed|sample` grow the
// gold-set cache, but all of it stays inside pg-ccaudit's own SQLite index
// and cost ledger (old engine, internal/rules/pgccaudit, pg2-xu4aq). `ingest`
// is DELIBERATELY ABSENT: the tool-error-waste-review skill requires the
// operator to authorize it ("do not run `pg-ccaudit ingest` yourself unless
// the operator asks"), which the old engine recorded as Ask — a ruling
// collision this schema does not override (unmodeled subcommand → abstain).
var pgCcauditSchema = CommandSchema{
	Name:         "pg-ccaudit",
	Provenance:   "pg-ccaudit --help ('index Claude Code transcripts into SQLite and query them'), this host 2026-10-05",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"status":     pgCcauditSub("status", StdoutMetadata, nil, []string{"json"}),
		"query":      pgCcauditSub("query", StdoutContent, []string{"format", "since", "until"}, []string{"no-staleness"}),
		"queries":    pgCcauditSub("queries", StdoutMetadata, nil, []string{"verbose"}),
		"schema":     pgCcauditSub("schema", StdoutMetadata, nil, nil),
		"version":    pgCcauditSub("version", StdoutMetadata, nil, nil),
		"candidates": pgCcauditSub("candidates", StdoutContent, pgCcauditCensusValueFlags, nil),
		"classify":   pgCcauditSub("classify", StdoutContent, pgCcauditCensusValueFlags, nil),
		"report":     pgCcauditSub("report", StdoutContent, pgCcauditCensusValueFlags, []string{"no-evaluation"}),
		"evaluate":   pgCcauditSub("evaluate", StdoutContent, pgCcauditCensusValueFlags, nil),
		"gold":       pgCcauditSub("gold", StdoutContent, append(append([]string(nil), pgCcauditCensusValueFlags...), "sample"), nil),
		"cost":       pgCcauditSub("cost", StdoutContent, []string{"since", "until"}, []string{"json"}),
	},
}

// ---- pg-wi-flow (packages/pg-wi-flow) ------------------------------------

// pgWiFlowVerb is one pg-wi-flow verb: every one routes its bead access
// through the tracker adapter (`bd`), so its whole effect is a read of, or a
// bookkeeping write to, the beads database — the same resource and
// operations bdRemote models. flags are the verb's own options (all
// value-taking options carry free text or ids, never paths).
func pgWiFlowVerb(name string, write bool, valueFlags, boolFlags []string) CommandSchema {
	flags := map[string]FlagSpec{"-h": inert, "--help": inert}
	for _, f := range valueFlags {
		flags[f] = literal1
	}
	for _, f := range boolFlags {
		flags[f] = inert
	}
	effect := readsBeads
	if write {
		effect = writesBeads
	}
	return CommandSchema{
		Name:            name,
		Provenance:      "pg-wi-flow --help, " + name + " (packages/pg-wi-flow/pg-wi-flow.sh), this repo 2026-10-05",
		Flags:           flags,
		Positionals:     PositionalSpec{Rest: Literal},
		ImplicitEffects: []ImplicitEffect{effect},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// pgWiFlowSchema: the verbs the /drain skill and the dispatcher / worker /
// resolver agents instruct (next, list, explain, claim, release, round,
// escalate, resolve) plus the read verbs beside them (query, history,
// duplicates, docs, context). The item-content and stage verbs the workflow
// stages run (annotate, record-verdict, advance, create-child, close) are
// modeled in the same way; merge and close-duplicate stay unmodeled.
var pgWiFlowSchema = CommandSchema{
	Name:       "pg-wi-flow",
	Provenance: "pg-wi-flow --help ('bead-workflow CLI framework'), packages/pg-wi-flow/pg-wi-flow.sh, this repo 2026-10-05",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert, "-v": inert, "--version": inert,
		"--actor": literal1,
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"query":      pgWiFlowVerb("query", false, []string{"--stage"}, []string{"--attended"}),
		"list":       pgWiFlowVerb("list", false, []string{"--stage", "--days", "--reserved-hours"}, []string{"--attended", "--questions", "--unpooled", "--stale"}),
		"explain":    pgWiFlowVerb("explain", false, nil, nil),
		"history":    pgWiFlowVerb("history", false, nil, nil),
		"duplicates": pgWiFlowVerb("duplicates", false, nil, nil),
		"docs":       pgWiFlowVerb("docs", false, nil, nil),
		"context":    pgWiFlowVerb("context", false, []string{"--role", "--concern", "--gap"}, []string{"--render"}),
		"next":       pgWiFlowVerb("next", true, []string{"--stage", "--id"}, []string{"--attended", "--questions"}),
		"claim":      pgWiFlowVerb("claim", true, nil, nil),
		"release":    pgWiFlowVerb("release", true, nil, nil),
		"round":      pgWiFlowVerb("round", true, nil, nil),
		"escalate":   pgWiFlowVerb("escalate", true, []string{"--question", "--trigger", "--concern"}, nil),
		"annotate": pgWiFlowVerb("annotate", true, []string{
			"--kind", "--component", "--premise", "--acceptance", "--append-description", "--append-notes", "--design", "--worktree",
		}, nil),
		"record-verdict": pgWiFlowRecordVerdict(),
		"advance":        pgWiFlowVerb("advance", true, []string{"--to", "--reason"}, nil),
		"create-child":   pgWiFlowVerb("create-child", true, []string{"--title", "--kind", "--stage", "--blocked-by", "--description"}, nil),
		"close":          pgWiFlowVerb("close", true, []string{"--reason", "--trace"}, nil),
		"resolve":        pgWiFlowVerb("resolve", true, []string{"--decision", "--rationale", "--authorizing-doc", "--answer", "--reason-code", "--defer"}, []string{"--abandon"}),
	},
}

// ---- pg-hooks / prek (the per-clone hook bundle) -------------------------

func hookSub(name string, flags map[string]FlagSpec, pos PositionalSpec, implicit []ImplicitEffect, stdout StdoutKind) CommandSchema {
	if flags == nil {
		flags = map[string]FlagSpec{}
	}
	return CommandSchema{
		Name:            name,
		Provenance:      "pg-hooks --help, " + name + ", this host 2026-10-05",
		Flags:           flags,
		Positionals:     pos,
		ImplicitEffects: implicit,
		Stdin:           StdinNever,
		Stdout:          stdout,
		UnknownFlag:     UnknownFlagInsufficient,
		// EndOfOptions is deliberately false for the hook-running verbs: a
		// literal `--` hands everything after it to prek ("-- prek-args"),
		// which includes `--config <file>` (hooks from an arbitrary file), so
		// it must stay an unknown flag → abstain. status/list/explain have no
		// such passthrough but share the shape.
	}
}

// prekRunFlags is the one flag table for `prek run`, shared by the prek spec
// and by the `-- <prek args>` tail of `pg-hooks run`. withCd adds -C/--cd (a
// chdir operand): the pg-hooks tail leaves it out, so a tail that moves prek
// into another directory abstains. --config/-c (hooks from an arbitrary
// file), --files0-from and --log-file are modeled in neither: each stays an
// unknown flag and abstains.
func prekRunFlags(withCd bool) map[string]FlagSpec {
	f := map[string]FlagSpec{
		"-a": inert, "--all-files": inert, "--files": inert,
		"-s": literal1, "--from-ref": literal1, "-o": literal1, "--to-ref": literal1,
		"--last-commit": inert, "--stage": literal1, "--skip": literal1,
		"--show-diff-on-failure": inert, "--fail-fast": inert, "--dry-run": inert,
		"-d": {Arity: ArityOne, Operand: PathRead}, "--directory": {Arity: ArityOne, Operand: PathRead},
		"--color": literal1, "--no-progress": inert, "--refresh": inert,
		"-q": inert, "--quiet": inert, "-v": inert, "--verbose": inert,
		"-h": inert, "--help": inert,
	}
	if withCd {
		f["-C"] = FlagSpec{Arity: ArityOne, Operand: CommandDir}
		f["--cd"] = FlagSpec{Arity: ArityOne, Operand: CommandDir}
	}
	return f
}

// pgHooksRunFlags: `pg-hooks run <stage> [files...] [-- <prek run args>]`.
// Everything after a literal `--` is handed to `prek run`, so the tail is
// parsed with prek run's own flag table (prekRunFlags, without -C/--cd).
// `--` itself is an inert flag here, which leaves the tail's tokens to be
// scanned as flags, so an unmodeled tail flag (--config, -c, -C, --cd,
// --files0-from, --log-file, anything unknown) makes the whole command
// abstain. The same flags are also accepted without a `--`; they are all
// inert or literal/read-only, so that is no wider than the tail form.
func pgHooksRunFlags() map[string]FlagSpec {
	f := prekRunFlags(false)
	f["--"] = inert
	return f
}

// pgHooksSchema: `pg-hooks status [--porcelain] | list | explain <stage> |
// run <stage> [files...|--all-files] | run pre-land [<ref>] | fix`. status/
// list/explain read the clone's bundle pointer; run executes the repo's
// configured hooks over files (checkout code, KindExec); fix applies the
// fixers to the staged files and restages them (a working-tree + index
// write). Ported from the old engine's buildtools entry (pg2-pla9d.17):
// "pg-hooks has exactly five ... approval is by basename".
var pgHooksSchema = CommandSchema{
	Name:       "pg-hooks",
	Provenance: "pg-hooks --help ('inspect and run the per-clone hook bundle'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert, "-v": inert, "--version": inert,
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: false,
	// Bare `pg-hooks` prints the usage text and exits 0 (observed on this
	// host, pg-hooks 2026-12-24: "pg-hooks: inspect and run the per-clone hook
	// bundle / Usage: pg-hooks [command] [args]"); zero arguments only.
	BareSubcommand: "help",
	Subcommands: map[string]CommandSchema{
		"help": hookSub("help", nil, PositionalSpec{Rest: Unmodeled}, nil, StdoutMetadata),
		"status": hookSub("status", map[string]FlagSpec{"--porcelain": inert},
			PositionalSpec{Rest: Unmodeled}, []ImplicitEffect{{Role: PathRead, Target: ".git"}}, StdoutMetadata),
		"list": hookSub("list", nil,
			PositionalSpec{Rest: Unmodeled}, []ImplicitEffect{{Role: PathRead, Target: ".git"}}, StdoutMetadata),
		"explain": hookSub("explain", nil,
			PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled}, []ImplicitEffect{{Role: PathRead, Target: ".git"}}, StdoutMetadata),
		"run": hookSub("run", pgHooksRunFlags(),
			PositionalSpec{Leading: []OperandRole{Literal}, Rest: PathRead},
			[]ImplicitEffect{{Role: PathRead, Target: "."}, {Role: Exec, Target: "pg-hooks run"}}, StdoutContent),
		"fix": hookSub("fix", nil,
			PositionalSpec{Rest: Unmodeled},
			[]ImplicitEffect{{Role: PathModify, Target: "."}, {Role: PathModify, Target: ".git"}, {Role: Exec, Target: "pg-hooks fix"}}, StdoutContent),
	},
}

// prekSchema: `prek run [--files F... | --all-files | -a | --from-ref R
// --to-ref R ...] [HOOK|PROJECT]...` and `prek list` — the hook runner behind
// pg-hooks. `run` executes the repo's configured hooks over the selected
// files (checkout code, KindExec). `--config/-c` (hooks from an arbitrary
// file) and `--log-file` are unmodeled → abstain. `--files` is modeled inert
// so the file names that follow it resolve as the verb's PathRead positionals
// (its only operand form). Old engine: buildtools approved-by-basename.
var prekSchema = CommandSchema{
	Name:       "prek",
	Provenance: "prek --help ('A fast Git hook manager written in Rust'), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"run": {
			Name:        "run",
			Provenance:  "prek run --help, this host 2026-10-05",
			Flags:       prekRunFlags(true),
			Positionals: PositionalSpec{Rest: PathRead},
			ImplicitEffects: []ImplicitEffect{
				{Role: PathRead, Target: "."},
				{Role: Exec, Target: "prek run"},
			},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"list": {
			Name:       "list",
			Provenance: "prek list --help, this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"-h": inert, "--help": inert,
			},
			Positionals:     PositionalSpec{Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{{Role: PathRead, Target: "."}},
			Stdin:           StdinNever,
			Stdout:          StdoutMetadata,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
	},
}

// pgTestRunnerSchema: `pg-test-runner [--labels <csv>] --files <file>... |
// [<path>...] | --all` — a label-driven direct test runner. It resolves each
// project directory or file to its owning project (read) and runs that
// project's configured test command, so the run is bounded local execution of
// checkout code (KindExec) over a read of the operand paths. `--labels` takes a
// literal CSV; `--files` and `--all` select the input mode and are inert (the
// file names after `--files` resolve as the PathRead positionals, the same
// shape as prek's `--files`). `--config <path>` swaps in an arbitrary
// configuration whose commands the runner executes, so it is left unmodeled
// and every unlisted flag stays insufficient (abstain).
var pgTestRunnerSchema = CommandSchema{
	Name:       "pg-test-runner",
	Provenance: "pg-test-runner --help ('label-driven, nix-free-at-runtime direct test runner'), pg-test-runner 26.12.18.52614, this host 2026-12-24",
	Flags: map[string]FlagSpec{
		"--labels": literal1, "--files": inert, "--all": inert,
		"-h": inert, "--help": inert,
	},
	Positionals: PositionalSpec{Rest: PathRead},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
		{Role: Exec, Target: "pg-test-runner"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: false,
}

// ---- bats ---------------------------------------------------------------

// batsSchema: `bats [options] <tests>...` — runs the named bats files/
// directories: checkout code (KindExec). Options modeled are the output and
// selection ones; `--formatter` (a custom formatter PATH is executed) and
// every unlisted flag are unmodeled → abstain.
var batsSchema = CommandSchema{
	Name:       "bats",
	Provenance: "bats --help (Bats 1.x), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-r": inert, "--recursive": inert, "-t": inert, "--tap": inert,
		"-T": inert, "--timing": inert, "--print-output-on-failure": inert,
		"--show-output-of-passing-tests": inert, "--verbose-run": inert,
		"-j": literal1, "--jobs": literal1, "-f": literal1, "--filter": literal1,
		"--no-parallelize-across-files": inert, "--no-parallelize-within-files": inert,
		"-h": inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals: PositionalSpec{Rest: PathRead},
	ImplicitEffects: []ImplicitEffect{
		{Role: Exec, Target: "bats"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ---- gh -----------------------------------------------------------------

// ghPrReadSchema: the pull-request READ verbs (view, list, status, diff,
// checks): a read of the "github" remote resource. Each verb carries only the
// flags its own `gh pr <verb> --help` lists (valueFlags take one argument,
// boolFlags none); `-R/--repo` is inherited by all of them. The browser-
// opening `-w/--web`, `checks --watch` and `diff --allow-escape-sequences`
// are unmodeled → abstain. Ported from the old engine's gh rule
// (readOnlyPR).
func ghPrReadSchema(name string, valueFlags, boolFlags []string) CommandSchema {
	flags := map[string]FlagSpec{"-R": literal1, "--repo": literal1, "--help": inert}
	for _, f := range valueFlags {
		flags[f] = literal1
	}
	for _, f := range boolFlags {
		flags[f] = inert
	}
	return CommandSchema{
		Name:            name,
		Provenance:      "gh pr " + name + " --help, this host 2026-10-05",
		Flags:           flags,
		Positionals:     PositionalSpec{Rest: Literal},
		ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "github"}},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// ghPrCreateSchema: `gh pr create`. DRAFT-FIRST landing (operator ruling,
// Phillip, 2026-07-30, pg2-4yy4r item 2 / pg2-25oru): `--draft` upgrades the
// "pr-create" remote operation to "pr-create-draft" (Permitted); WITHOUT it
// the operation stays "pr-create", which RemoteMutation Forbids — exactly the
// old engine's table (create --draft Approve; create without --draft Reject).
// `--web` (the human picks draft-or-not in a browser) is unmodeled → abstain.
// The title/body text flags are Message operands; `-F/--body-file` is a path
// read.
var ghPrCreateSchema = CommandSchema{
	Name:       "create",
	Provenance: "gh pr create --help, this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-d":      {Arity: ArityBool, Transform: EffectTransform{Kind: TransformRetargetRemote, From: "pr-create", To: "pr-create-draft"}},
		"--draft": {Arity: ArityBool, Transform: EffectTransform{Kind: TransformRetargetRemote, From: "pr-create", To: "pr-create-draft"}},
		// -w/--web: "Open the web browser to create a pull request" (gh pr create
		// --help): the human picks draft or not in the browser and submits, so the
		// CLI itself creates nothing. It retargets to its own operation, which
		// RemoteMutation permits; --web=false cancels it. --dry-run prints instead
		// of creating ("May still push git changes"); -e/--editor only opens the
		// text editor for the title and body.
		"-w":        {Arity: ArityBool, Transform: EffectTransform{Kind: TransformRetargetRemote, From: "pr-create", To: "pr-create-web"}},
		"--web":     {Arity: ArityBool, Transform: EffectTransform{Kind: TransformRetargetRemote, From: "pr-create", To: "pr-create-web"}},
		"--dry-run": {Arity: ArityBool}, "-e": {Arity: ArityBool}, "--editor": {Arity: ArityBool},
		"-H": literal1, "--head": literal1, "-B": literal1, "--base": literal1,
		"-t": {Arity: ArityOne, Operand: Message}, "--title": {Arity: ArityOne, Operand: Message},
		"-b": {Arity: ArityOne, Operand: Message}, "--body": {Arity: ArityOne, Operand: Message},
		"-F": {Arity: ArityOne, Operand: PathRead}, "--body-file": {Arity: ArityOne, Operand: PathRead},
		"-f": inert, "--fill": inert, "--fill-first": inert, "--fill-verbose": inert,
		"-l": literal1, "--label": literal1, "-r": literal1, "--reviewer": literal1,
		"-a": literal1, "--assignee": literal1, "-m": literal1, "--milestone": literal1,
		"-p": literal1, "--project": literal1, "--no-maintainer-edit": inert,
		// gh pr create --help (gh 2.108.0): "-T, --template file  Template file to
		// use as starting body text" and "--recover string  Recover input from a
		// failed run of create". Both take a value, so `--template -d` consumes
		// -d as the template and the create stays non-draft (rejected).
		"-T": {Arity: ArityOne, Operand: PathRead}, "--template": {Arity: ArityOne, Operand: PathRead},
		"--recover": literal1,
		"-R":        literal1, "--repo": literal1, "--help": inert,
	},
	Positionals:     PositionalSpec{Rest: Unmodeled},
	ImplicitEffects: []ImplicitEffect{{Role: Remote("pr-create"), Target: "github"}},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// ghPrMergeSchema: `gh pr merge [<number> | <url> | <branch>] [flags]`. Every
// spelling is an immediate merge, or a deferred one that still bypasses the
// draft-first landing flow, and the integrate-branch handler MUST NOT run it,
// so every modeled spelling is the "pr-merge" operation, which RemoteMutation
// Forbids (reject). The flags are modeled only so that a known flag does not
// fall back to abstain; an unlisted flag still abstains. Flags: gh pr merge
// --help (gh 2.108.0).
var ghPrMergeSchema = CommandSchema{
	Name:       "merge",
	Provenance: "gh pr merge --help (gh 2.108.0), this host 2026-12-24",
	Flags: map[string]FlagSpec{
		"--admin": {Arity: ArityBool}, "--auto": {Arity: ArityBool}, "--disable-auto": {Arity: ArityBool},
		"-d": {Arity: ArityBool}, "--delete-branch": {Arity: ArityBool},
		"-m": {Arity: ArityBool}, "--merge": {Arity: ArityBool},
		"-r": {Arity: ArityBool}, "--rebase": {Arity: ArityBool},
		"-s": {Arity: ArityBool}, "--squash": {Arity: ArityBool},
		"-A": literal1, "--author-email": literal1, "--match-head-commit": literal1,
		"-t": {Arity: ArityOne, Operand: Message}, "--subject": {Arity: ArityOne, Operand: Message},
		"-b": {Arity: ArityOne, Operand: Message}, "--body": {Arity: ArityOne, Operand: Message},
		"-F": {Arity: ArityOne, Operand: PathRead}, "--body-file": {Arity: ArityOne, Operand: PathRead},
		"-R": literal1, "--repo": literal1, "--help": inert,
	},
	Positionals:     PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{{Role: Remote("pr-merge"), Target: "github"}},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// ghPrReadySchema: `gh pr ready [<number> | <url> | <branch>] [--undo]`.
// Operator ruling (Phillip, 2026-10-05, recorded on pg2-xu7sz): "gh pr ready
// --undo <n>: APPROVE. Plain gh pr ready STAYS Abstain (pg2-psiqh,
// 2026-08-24, unchanged); only the draft-restoring --undo direction is
// approved." The implicit "mutate" operation on the "github" resource (which
// RemoteMutation leaves Unknown, i.e. Abstain) is what plain `gh pr ready`
// keeps; `--undo` retargets it to "pr-ready-undo" (Permitted on github): it
// converts a PR BACK to a draft, the safe direction of the draft-first
// landing, instructed by pb drain-beads LAND VERIFY. `--undo=false`/`=0` (a
// value on a no-argument flag) is not modeled and abstains, as does every
// flag not listed here.
var ghPrReadySchema = CommandSchema{
	Name:       "ready",
	Provenance: "gh pr ready --help, this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"--undo": {Arity: ArityBool, Transform: EffectTransform{Kind: TransformRetargetRemote, From: "mutate", To: "pr-ready-undo"}},
		"-R":     literal1, "--repo": literal1, "--help": inert,
	},
	Positionals:     PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{{Role: Remote("mutate"), Target: "github"}},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// ghPrEditSchema: `gh pr edit [<number> | <url> | <branch>] [flags]`, the PR
// METADATA write (pg2-19hdz, the class D form pg2-maars held for gate 5; P15
// report internal/effectpolicy/testdata/p15/gh-pr-edit.md). Operator ruling
// (Phillip, 2026-10-04 on pg2-cjfpy, applied to the class D forms 2026-10-05):
// a command a skill instructs is auto-approved. The instructed shapes are
// zr-refactor's rc-publish (`gh pr edit <n> --add-assignee @me`) and the
// gh-stack skill's "use `gh pr edit` to modify PR title and body", so ONLY
// those three flags were modeled first. Operator ruling (Phillip, 2026-12-09):
// "an unattended agent should be allowed to push a PR and update its title and
// description", so `-F/--body-file` (a path read, as in ghPrCreateSchema) and
// `-R/--repo` are modeled too. The implicit "pr-edit" operation on the
// "github" resource is what effectpolicy.RemoteMutation Permits. Every other
// flag of the verb stays unmodeled and abstains: `--base` (retargets the PR)
// and the reviewer, label, project and milestone flags.
var ghPrEditSchema = CommandSchema{
	Name:       "edit",
	Provenance: "gh pr edit --help text embedded in gh 2.102.0 (read from the binary), this host 2026-10-14",
	Flags: map[string]FlagSpec{
		"--add-assignee": literal1,
		"-t":             {Arity: ArityOne, Operand: Message}, "--title": {Arity: ArityOne, Operand: Message},
		"-b": {Arity: ArityOne, Operand: Message}, "--body": {Arity: ArityOne, Operand: Message},
		"-F": {Arity: ArityOne, Operand: PathRead}, "--body-file": {Arity: ArityOne, Operand: PathRead},
		"-R": literal1, "--repo": literal1,
		"--help": inert,
	},
	Positionals:     PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{{Role: Remote("pr-edit"), Target: "github"}},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// ghSchema is the ONE registered `gh` schema. It holds pg2-cjfpy.2's `gh pr
// view|list|status|diff|checks|create` and, folded in from
// registry_workplace.go (pg2-cjfpy.4), `gh auth status`, `gh extension
// list` and the local `gh stack` verbs (zrGhSubcommands). `gh pr merge`
// (human-only; the integrate-branch handler MUST NOT run it) is modeled only
// to be rejected (ghPrMergeSchema; a recommendation pending operator review,
// not an operator ruling). `gh pr ready` is modeled by ghPrReadySchema: ONLY the
// draft-restoring `--undo` direction approves (pg2-xu7sz); plain `gh pr ready`
// (Abstain, pg2-psiqh) is unchanged.
var ghSchema = CommandSchema{
	Name:       "gh",
	Provenance: "gh --help (GitHub CLI), this host 2026-10-05",
	// -R/--repo is accepted before the command path too (`gh --repo o/r stack
	// view`): the sub-groups list it themselves (gh run --help: "-R, --repo
	// [HOST/]OWNER/REPO  Select another repository"), and the root accepts it
	// for the extension commands, which the legacy gh rule treated as a global
	// flag. It only selects the repository the effect applies to.
	Flags:        map[string]FlagSpec{"-R": literal1, "--repo": literal1},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"pr": {
			Name:       "pr",
			Provenance: "gh pr --help, this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"-R": literal1, "--repo": literal1, "--help": inert,
			},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"view": ghPrReadSchema("view", []string{"--json", "-q", "--jq", "-t", "--template"}, []string{"-c", "--comments"}),
				"list": ghPrReadSchema("list", []string{
					"--json", "-q", "--jq", "-t", "--template", "-a", "--assignee", "-A", "--author",
					"-B", "--base", "-H", "--head", "-l", "--label", "-L", "--limit", "-S", "--search", "-s", "--state", "--app",
				}, []string{"-d", "--draft"}),
				"status": ghPrReadSchema("status", []string{"--json", "-q", "--jq", "-t", "--template"}, []string{"-c", "--conflict-status"}),
				"diff":   ghPrReadSchema("diff", []string{"--color", "-e", "--exclude"}, []string{"--name-only", "--patch"}),
				"checks": ghPrReadSchema("checks", []string{"--json", "-q", "--jq", "-t", "--template"}, []string{"--required"}),
				"create": ghPrCreateSchema,
				"new":    ghPrCreateSchema, // `gh pr create` ALIASES: gh pr new (gh pr create --help)
				"ready":  ghPrReadySchema,
				"merge":  ghPrMergeSchema,
				"edit":   ghPrEditSchema,
			},
		},
		"issue":     ghIssueSchema,
		"run":       ghRunSchema,
		"repo":      ghRepoSchema,
		"status":    ghStatusSchema,
		"release":   ghReleaseSchema,
		"search":    ghSearchSchema,
		"api":       ghAPISchema,
		"auth":      zrGhSubcommands["auth"],
		"extension": zrGhSubcommands["extension"],
		"stack":     zrGhSubcommands["stack"],
	},
}

// ---- pn workspace: NOT defined here ----------------------------------------
//
// pn / pnwf are registered once, in registry_repo_base.go (pg2-cjfpy.3, the
// repo-base plugin sweep). The agent-support skills' pn forms (session-wrapup,
// integrate-branch: push, update, apply, doctor, workforest list|prune) are
// covered by that schema; the two forms it deliberately omits stay abstain here
// too: workforest remove (pg2-4zyqf: NOT relieved by the 2026-09-17 operator
// ruling) and doctor --fix (session-wrapup forbids it).

// ---- claude-extended-tool-approver (this package's own CLI) ---------------

// cetaEvalSchema etc.: the evaluation subcommands the identify-hook-misses,
// absorb-settings-rules and ceta-spec-gen skills instruct. They READ the
// decision log (evaluate opens it read-only, pg2-cbihz) and the files named
// by --settings/--corpus/--user-dir/--repo-dir/lint paths. The decision-DB-
// mutating subcommands (archive, mark-excluded, set-correct-decision,
// baseline) and `spec-drift-check --record` (writes help-hashes) are absent,
// per P5 (every ceta asks.db write is REJECT/consent) — not instructed by
// any skill, and a ruling this schema does not touch. Old engine: safecmds
// alwaysSafe approved the basename wholesale (a broader, since-narrowed
// reading).
var cetaSchema = CommandSchema{
	Name:       "claude-extended-tool-approver",
	Provenance: "claude-extended-tool-approver --help, this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert,
	},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"evaluate": {
			Name:       "evaluate",
			Provenance: "claude-extended-tool-approver evaluate --help, this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"--days": literal1, "--since": literal1, "--format": literal1,
				"--approval-source": literal1, "--misses-only": inert,
				"--settings": {Arity: ArityOne, Operand: PathRead},
				"--corpus":   {Arity: ArityOne, Operand: PathRead},
				"-h":         inert, "--help": inert,
			},
			Positionals:  PositionalSpec{Rest: Unmodeled},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"show": {
			Name:       "show",
			Provenance: "claude-extended-tool-approver show --help, this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"--format": literal1, "-h": inert, "--help": inert,
			},
			Positionals:  PositionalSpec{Rest: Literal, MinRest: 1},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"lint": {
			Name:       "lint",
			Provenance: "claude-extended-tool-approver lint --help, this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"--embedded": inert, "--format": literal1,
				"--user-dir": {Arity: ArityOne, Operand: PathRead},
				"--repo-dir": {Arity: ArityOne, Operand: PathRead},
				"-h":         inert, "--help": inert,
			},
			Positionals:  PositionalSpec{Rest: PathRead},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"spec-drift-check": {
			Name:       "spec-drift-check",
			Provenance: "claude-extended-tool-approver spec-drift-check --help, this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"--embedded": inert, "-h": inert, "--help": inert,
			},
			Positionals:  PositionalSpec{Rest: Unmodeled},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// ---- plugin helper scripts, keyed by basename -----------------------------
//
// The plugins invoke their own helper scripts by REPO-RELATIVE path
// (`claude-marketplace/plan-decompose/scripts/create-packet.sh ...`). A
// relative argv0 is "exec of an in-checkout file" under R2 repo trust — the
// engine looks such a command up by basename and does NOT apply the P4
// absolute-path identity check to it (effectgraph/build.go) — so these
// schemas are registry entries by script name. An ABSOLUTE path to the same
// script is judged by the identity check: as measured 2026-10-14 (pg2-3gizb)
// it abstained in both the live rules chain and `evaluate --corpus`
// ("untrusted executable identity"); since pg2-yr90y (ADR 0099) an absolute
// path under the installed marketplace approves in the effect engine, and
// since pg2-zp3fl in the live chain too (safecmds'
// marketplace_packet_scripts.go). What was ALREADY allowed:
// historically, sed/ls/cat READS of the script and bare `create-packet.sh
// --help` calls (asks.db); the `--help` allow is generic code, not a script
// schema: internal/rules/safecmds/safecmds.go isHelpRequest (~778) approves
// exactly ONE argument `--help` (not `-h`) for any command name, confirmed by
// a live hook probe on all three scripts, not inferred from history).

// scriptSchema builds one helper-script schema. hasHelp says whether the
// script itself answers -h/--help (create-packet.sh, assemble-packet.sh,
// update-packet.sh, chunk-for-bd-field.sh,
// audit-docket-label-leak.sh, impl-traces.sh, name-collisions.sh,
// trace-extract.sh do; self-checks.sh, relocation-check.sh, resolve-imports.sh
// and capture-prefix-snapshots.sh take positionals only and treat `-h` as a bad
// option) — a flag the script does not have is not modeled.
func scriptSchema(name, summary string, hasHelp bool, flags map[string]FlagSpec, pos PositionalSpec, implicit []ImplicitEffect, stdout StdoutKind) CommandSchema {
	f := map[string]FlagSpec{}
	if hasHelp {
		f["-h"], f["--help"] = inert, inert
	}
	for k, v := range flags {
		f[k] = v
	}
	return CommandSchema{
		Name:            name,
		Provenance:      name + " --help / header comment (" + summary + "), this repo 2026-10-05",
		Flags:           f,
		Positionals:     pos,
		ImplicitEffects: implicit,
		Stdin:           StdinNever,
		Stdout:          stdout,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// pluginScriptSchemas: plan-decompose's bd-bookkeeping helpers and
// behavior-docs-conformance's read-only evaluators (+ the one fixture
// capture that writes a fresh --out-dir). resolve-links.sh (may fetch URLs)
// and reconcile-imports.sh are not instructed by a skill and stay unmodeled.
func pluginScriptSchemas() []CommandSchema {
	setDirs := PositionalSpec{Rest: PathRead, MinRest: 1}
	strict := map[string]FlagSpec{"--strict": inert}
	// impl-traces.sh also scans repeatable --extra-root paths and skips
	// repeatable --exclude paths; both only name read-only scan targets.
	implTracesFlags := map[string]FlagSpec{
		"--strict":     inert,
		"--extra-root": {Arity: ArityOne, Operand: PathRead},
		"--exclude":    {Arity: ArityOne, Operand: PathRead},
	}
	return []CommandSchema{
		scriptSchema("create-packet.sh", "creates one plan-decompose work-packet bead via bd create + bd defer", true,
			map[string]FlagSpec{
				"--parent": literal1, "--title": literal1, "--acceptance": literal1, "--label": literal1,
				"--actor": literal1, "--allow-inherit-labels": inert,
				"--body-file":       {Arity: ArityOne, Operand: PathRead},
				"--acceptance-file": {Arity: ArityOne, Operand: PathRead},
				"--metadata":        {Arity: ArityOne, Operand: DataOrAtFile},
			}, PositionalSpec{Rest: Unmodeled}, []ImplicitEffect{writesBeads}, StdoutMetadata),
		// assemble-packet.sh (P4): reads --design/--in, writes --out. Its
		// `@@file <path>` directives read files named INSIDE the draft, which this
		// schema cannot see; the script itself bounds them to the real path under
		// the git toplevel of the working directory (symlinks resolved, never
		// through a .git component), so the directive reads are not an
		// unbounded read channel. The bound is the toplevel MINUS .git only:
		// an in-repo gitignored secret file (e.g. .env) IS readable by a
		// directive and would be copied into --out. The script refuses an
		// out-of-bounds path with exit 3 and an unreadable file with exit 1.
		scriptSchema("assemble-packet.sh", "expands exact-excerpt directives of a packet draft into a body file", true,
			map[string]FlagSpec{
				"--design": {Arity: ArityOne, Operand: PathRead},
				"--in":     {Arity: ArityOne, Operand: PathRead},
				"--out":    {Arity: ArityOne, Operand: PathCreate},
			}, PositionalSpec{Rest: Unmodeled}, nil, StdoutMetadata),
		// update-packet.sh (P5): rewrites an existing packet's content through
		// bd update (writes beads; the stored-acceptance guard also reads them,
		// which writesBeads subsumes). Never touches metadata/labels/status.
		scriptSchema("update-packet.sh", "rewrites a work-packet bead's body/acceptance via the acceptance guard + bd update", true,
			map[string]FlagSpec{
				"--id": literal1, "--actor": literal1,
				"--body-file":       {Arity: ArityOne, Operand: PathRead},
				"--acceptance-file": {Arity: ArityOne, Operand: PathRead},
			}, PositionalSpec{Rest: Unmodeled}, []ImplicitEffect{writesBeads}, StdoutMetadata),
		scriptSchema("chunk-for-bd-field.sh", "splits a file into byte-capped chunks <output-prefix>.N", true,
			map[string]FlagSpec{"-m": literal1, "--max-bytes": literal1},
			PositionalSpec{Leading: []OperandRole{PathRead, PathCreate}, Rest: Unmodeled}, nil, StdoutMetadata),
		scriptSchema("audit-docket-label-leak.sh", "read-only: bd list --label docket, flags non-epic holders", true,
			map[string]FlagSpec{"-j": inert, "--json": inert},
			PositionalSpec{Rest: Unmodeled}, []ImplicitEffect{readsBeads}, StdoutContent),
		scriptSchema("impl-traces.sh", "behavior-docs IMPL evaluator: read-only doc<->code ID reconciliation", true,
			implTracesFlags, PositionalSpec{Leading: []OperandRole{PathRead, PathRead}, Rest: Unmodeled}, nil, StdoutContent),
		scriptSchema("resolve-imports.sh", "behavior-docs INTER evaluator: resolves an imports table by UUID, read-only", false,
			nil, PositionalSpec{Leading: []OperandRole{PathRead, PathRead}, Rest: Unmodeled}, nil, StdoutContent),
		scriptSchema("name-collisions.sh", "behavior-docs INTER evaluator: cross-set name collisions, read-only", true,
			strict, setDirs, nil, StdoutContent),
		scriptSchema("self-checks.sh", "behavior-docs INTRA evaluator: mechanical self-checks, read-only", false,
			nil, PositionalSpec{Leading: []OperandRole{PathRead}, Rest: Unmodeled}, nil, StdoutContent),
		scriptSchema("trace-extract.sh", "behavior-docs INTRA evaluator: INV-22 traceability extractor, read-only", true,
			strict, PositionalSpec{Leading: []OperandRole{PathRead}, Rest: Unmodeled}, nil, StdoutContent),
		scriptSchema("relocation-check.sh", "behavior-docs INTRA evaluator: USECASE-5 relocation check, read-only", false,
			nil, PositionalSpec{Leading: []OperandRole{PathRead}, Rest: Unmodeled}, nil, StdoutContent),
		scriptSchema("capture-prefix-snapshots.sh", "captures pre-fix git snapshots of behavior-docs sets into <out-dir>", false,
			nil, PositionalSpec{Leading: []OperandRole{PathCreate}, Rest: Unmodeled},
			[]ImplicitEffect{{Role: PathRead, Target: ".git"}}, StdoutMetadata),
	}
}

// ---- ancillary read-only tools the skills call ----------------------------

// rgSchema: ripgrep, the search form the beads-lifecycle premise-freshness
// probes use (`rg -uu -in PATTERN -g GLOB PATH`, `... | rg -o PATTERN`).
// Flags that run a program (--pre, -z/--search-zip's decompressors,
// --hostname-bin) or read a caller-chosen file (-f, --ignore-file) are NOT
// modeled → abstain. With no file operand rg searches "." (or stdin when
// piped), so both an implicit read of "." and the stdin rule are declared.
var rgSchema = CommandSchema{
	Name:       "rg",
	Provenance: "rg --help (ripgrep), this host 2026-10-05",
	Flags: func() map[string]FlagSpec {
		m := map[string]FlagSpec{}
		for _, f := range []string{
			"-i", "--ignore-case", "-S", "--smart-case", "-s", "--case-sensitive",
			"-n", "--line-number", "-N", "--no-line-number", "-H", "--with-filename",
			"-I", "--no-filename", "-o", "--only-matching", "-l", "--files-with-matches",
			"--files-without-match", "-c", "--count", "--count-matches", "-w", "--word-regexp",
			"-x", "--line-regexp", "-F", "--fixed-strings", "-v", "--invert-match",
			"-q", "--quiet", "-u", "--unrestricted", "--hidden", "--no-ignore", "-L", "--follow",
			"--no-messages", "--stats", "--json", "--no-heading", "--heading", "--column",
			"-0", "--null", "-a", "--text", "-U", "--multiline", "--vimgrep", "-p", "--pretty",
			"--trim", "-P", "--pcre2", "--no-config", "--files", "-h", "--help", "-V", "--version",
		} {
			m[f] = inert
		}
		for _, f := range []string{
			"-e", "--regexp", "-g", "--glob", "--iglob", "-t", "--type", "-T", "--type-not",
			"-m", "--max-count", "-A", "--after-context", "-B", "--before-context",
			"-C", "--context", "-d", "--max-depth", "-r", "--replace", "--color", "--sort", "--sortr",
		} {
			m[f] = literal1
		}
		return m
	}(),
	Positionals: PositionalSpec{
		Leading:               []OperandRole{Literal},
		LeadingSkippedByFlags: []string{"-e", "--regexp", "--files", "-h", "--help", "-V", "--version"},
		Rest:                  PathRead,
	},
	// A piped rg with no PATH searches stdin, not "." (UnlessPiped); --files
	// ignores stdin and lists "." either way.
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".", UnlessPiped: true, UnlessFlags: []string{"--files"}},
		{Role: PathRead, Target: ".", WhenFlags: []string{"--files"}},
	},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// fdSchema: `fd [flags] [PATTERN] [PATH...]`. The program-running options
// (-x/--exec, -X/--exec-batch) and the file-reading ones (--ignore-file) are
// unmodeled → abstain. Output is path names.
var fdSchema = CommandSchema{
	Name:       "fd",
	Provenance: "fd --help, this host 2026-10-05",
	Flags: func() map[string]FlagSpec {
		m := map[string]FlagSpec{}
		for _, f := range []string{
			"-H", "--hidden", "-I", "--no-ignore", "-u", "--unrestricted", "-a", "--absolute-path",
			"-L", "--follow", "-g", "--glob", "-s", "--case-sensitive", "-i", "--ignore-case",
			"-F", "--fixed-strings", "-p", "--full-path", "-0", "--print0", "-1", "-h", "--help",
			"-V", "--version",
		} {
			m[f] = inert
		}
		for _, f := range []string{
			"-t", "--type", "-e", "--extension", "-d", "--max-depth", "--min-depth", "-E", "--exclude",
			"-c", "--color", "-S", "--size", "--changed-within", "--changed-before",
		} {
			m[f] = literal1
		}
		return m
	}(),
	Positionals: PositionalSpec{
		Leading:         []OperandRole{Literal},
		LeadingOptional: true,
		Rest:            PathRead,
	},
	ImplicitEffects: []ImplicitEffect{{Role: PathRead, Target: "."}},
	Stdin:           StdinNever,
	Stdout:          StdoutMetadata,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// sdSchema: `sd [OPTIONS] <FIND> <REPLACE_WITH> [FILES]...`. FILES are edited
// IN PLACE by default (PathModify, the sed -i strictness), or read from stdin
// when none are given. -p/--preview prints the change instead of writing, so
// it downgrades the modify to a read (TransformPreview keeps the path effect,
// a secret path stays a read). FIND/REPLACE_WITH are plain strings or regexes,
// never a program (no dialect). Verified against the sd binary's --help
// (nixpkgs sd 1.1.0, which prints "sd v1.0.0"); flag names differ across sd
// versions (0.7 used -s for fixed strings), so the help-hash drift check
// guards this table.
var sdSchema = CommandSchema{
	Name:       "sd",
	Provenance: "sd v1.0.0 (nixpkgs sd 1.1.0), sd --help",
	Flags: map[string]FlagSpec{
		"-F": inert, "--fixed-strings": inert,
		"-A": inert, "--across": inert,
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
		"-n": literal1, "--max-replacements": literal1,
		"-f": literal1, "--flags": literal1,
		"-p":        {Transform: EffectTransform{Kind: TransformPreview}},
		"--preview": {Transform: EffectTransform{Kind: TransformPreview}},
	},
	Positionals: PositionalSpec{
		Leading: []OperandRole{Literal, Literal},
		Rest:    PathModify,
	},
	Stdin:        StdinWhenNoPathOperands,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// astGrepSearchFlags is the flag table shared by `ast-grep run` and the bare
// `ast-grep ...` form (run is the default command, so the parent and the run
// subcommand MUST share one table, like yq). Deliberately unmodeled (abstain):
// -i/--interactive (an edit session), --stdin, lsp/new/completions. -U
// rewrites every match in place: with a path operand it is TransformInPlace,
// with none the implicit "." search root is modified (astGrepImplicit).
func astGrepSearchFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"-p": literal1, "--pattern": literal1, "--selector": literal1,
		"-r": literal1, "--rewrite": literal1, "-l": literal1, "--lang": literal1,
		"--strictness": literal1, "--no-ignore": literal1, "--globs": literal1,
		"-j": literal1, "--threads": literal1, "--color": literal1, "--inspect": literal1,
		"-A": literal1, "--after": literal1, "-B": literal1, "--before": literal1,
		"-C": literal1, "--context": literal1, "--heading": literal1,
		"--debug-query": literalOpt, "--json": literalOpt,
		"--follow": inert, "--files-with-matches": inert,
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
		"-c": {Arity: ArityOne, Operand: PathRead}, "--config": {Arity: ArityOne, Operand: PathRead},
		"-U": {Transform: EffectTransform{Kind: TransformInPlace}}, "--update-all": {Transform: EffectTransform{Kind: TransformInPlace}},
	}
}

// astGrepImplicit: with no PATHS operand run/scan search "." (help: "[default:
// .]"); -U/--update-all then rewrites it, which no positional carries.
var astGrepImplicit = []ImplicitEffect{
	{Role: PathRead, Target: ".", WhenNoRestPositionals: true},
	{Role: PathModify, Target: ".", WhenNoRestPositionals: true, WhenFlags: []string{"-U", "--update-all"}},
}

var astGrepRunSchema = CommandSchema{
	Name:            "run",
	Provenance:      "ast-grep 0.42.1, ast-grep run --help",
	Flags:           astGrepSearchFlags(),
	Positionals:     PositionalSpec{Rest: PathRead},
	ImplicitEffects: astGrepImplicit,
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

var astGrepScanSchema = func() CommandSchema {
	f := astGrepSearchFlags()
	// scan's own table: -r is --rule (a file read), --pattern-family flags do
	// not exist here.
	for _, k := range []string{"-p", "--pattern", "--selector", "-r", "--rewrite", "-l", "--lang", "--strictness", "--debug-query", "--heading"} {
		delete(f, k)
	}
	f["-r"], f["--rule"] = FlagSpec{Arity: ArityOne, Operand: PathRead}, FlagSpec{Arity: ArityOne, Operand: PathRead}
	for _, k := range []string{"--inline-rules", "--format", "--report-style", "--filter", "--max-results"} {
		f[k] = literal1
	}
	for _, k := range []string{"--error", "--warning", "--info", "--hint", "--off"} {
		f[k] = literalOpt
	}
	f["--include-metadata"] = inert
	return CommandSchema{
		Name:            "scan",
		Provenance:      "ast-grep 0.42.1, ast-grep scan --help",
		Flags:           f,
		Positionals:     PositionalSpec{Rest: PathRead},
		ImplicitEffects: astGrepImplicit,
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}()

// astGrepTestSchema: `ast-grep test` reads sgconfig.yml and the rule/test
// directories under the working directory. Its -U/-i rewrite SNAPSHOT files
// (not a path operand), so they are unmodeled and abstain.
var astGrepTestSchema = CommandSchema{
	Name:       "test",
	Provenance: "ast-grep 0.42.1, ast-grep test --help",
	Flags: map[string]FlagSpec{
		"-t": {Arity: ArityOne, Operand: PathRead}, "--test-dir": {Arity: ArityOne, Operand: PathRead},
		"-c": {Arity: ArityOne, Operand: PathRead}, "--config": {Arity: ArityOne, Operand: PathRead},
		"--snapshot-dir": literal1, "-f": literal1, "--filter": literal1, "--color": literal1,
		"--skip-snapshot-tests": inert, "--include-off": inert, "-h": inert, "--help": inert,
	},
	ImplicitEffects: []ImplicitEffect{{Role: PathRead, Target: "."}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// astGrepUnmodeled stands for ast-grep's new, lsp, completions and help
// subcommands, which `ast-grep --help` lists but this schema does not model
// (new writes project files; lsp starts a server). Without an entry the word
// would fall through to the default `run` subcommand as a PATH operand and
// approve as a read. The single Unmodeled operand makes every form abstain.
var astGrepUnmodeled = CommandSchema{
	Name:         "unmodeled",
	Provenance:   "ast-grep 0.42.1, ast-grep --help (Commands list)",
	Positionals:  PositionalSpec{Leading: []OperandRole{Unmodeled}, Rest: Unmodeled},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// astGrepSchema: `ast-grep [run|scan|test] ...` with `run` implied when the
// first positional is not a subcommand (DefaultSubcommand; the parent shares
// run's flag table). Only `ast-grep` is registered, NOT `sg`: shadow-utils
// ships an unrelated `sg` on Linux, so an unregistered sg prompts by design.
// new, lsp, completions and help are unmodeled and abstain.
var astGrepSchema = CommandSchema{
	Name:              "ast-grep",
	Provenance:        "ast-grep 0.42.1, ast-grep --help",
	Flags:             astGrepSearchFlags(),
	UnknownFlag:       UnknownFlagInsufficient,
	EndOfOptions:      true,
	DefaultSubcommand: "run",
	Subcommands: map[string]CommandSchema{
		"run": astGrepRunSchema, "scan": astGrepScanSchema, "test": astGrepTestSchema,
		"new": renamed(astGrepUnmodeled, "new"), "lsp": renamed(astGrepUnmodeled, "lsp"),
		"completions": renamed(astGrepUnmodeled, "completions"), "help": renamed(astGrepUnmodeled, "help"),
	},
}

// pingSchema (tc-jlgi9, absorbing the settings rule Bash(ping:*)): ICMP echo
// to one host. Pinging contacts the network, so only a BOUNDED probe is
// modeled: the destination is a closed-set plain host/IP literal (no
// expansion, so no caller content rides in the name) and is accepted ONLY
// when -c <count> or -w <deadline> bounds the run; those and the other
// numeric flags take a small closed integer set. A bare `ping host` runs
// until interrupted, and -f (flood), -l (preload), -i (interval), -I (source
// interface), -p/-Q/-m/-M, -b and the rest stay unmodeled so they abstain.
var pingSchema = CommandSchema{
	Name:       "ping",
	Provenance: "ping from iputils 20250605, ping -h / ping(8)",
	Flags: map[string]FlagSpec{
		"-c": {Arity: ArityOne, Operand: AllowedLiteral("ping-bound")},
		"-w": {Arity: ArityOne, Operand: AllowedLiteral("ping-bound")},
		"-W": {Arity: ArityOne, Operand: AllowedLiteral("ping-bound")},
		"-s": {Arity: ArityOne, Operand: AllowedLiteral("ping-bound")},
		"-t": {Arity: ArityOne, Operand: AllowedLiteral("ping-bound")},
		"-n": inert, "-q": inert, "-v": inert, "-D": inert, "-O": inert,
		"-4": inert, "-6": inert, "-a": inert, "-U": inert,
	},
	Positionals: PositionalSpec{
		Rest:         Unmodeled,
		RestOverride: RestOverride{Flags: []string{"-c", "-w"}, Role: AllowedLiteral("ping-destination")},
	},
	Stdin:       StdinNever,
	Stdout:      StdoutMetadata,
	UnknownFlag: UnknownFlagInsufficient,
}

// duSchema: `du [-s] [-h] [-a] [-c] [-k|-m|-b] [-x] [-d N] [PATH...]` —
// disk usage; a metadata read of each PATH ("." when none).
var duSchema = CommandSchema{
	Name:       "du",
	Provenance: "du --help (GNU coreutils), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-s": inert, "--summarize": inert, "-h": inert, "--human-readable": inert,
		"-a": inert, "--all": inert, "-c": inert, "--total": inert,
		"-k": inert, "-m": inert, "-b": inert, "--bytes": inert, "-x": inert, "--one-file-system": inert,
		"-L": inert, "--dereference": inert, "-P": inert, "--apparent-size": inert,
		"-d": literal1, "--max-depth": literal1, "--help": inert, "--version": inert,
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

// lsofSchema: `lsof [-n] [-P] [-t] [-l] [-w] [-a] [-i[SPEC]] [-p PID] [NAME...]`
// — lists open files/sockets (the beads-dolt-doctor port-holder probe,
// `lsof -nP -iTCP:25252`). Read-only; the NAME operands only select which
// files to report. Output is process/file metadata.
var lsofSchema = CommandSchema{
	Name:       "lsof",
	Provenance: "lsof -h, this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"-n": inert, "-P": inert, "-t": inert, "-l": inert, "-w": inert, "-a": inert, "-h": inert,
		"-i": literalOpt, "-p": literal1, "-u": literal1,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// launchctlSchema: the read-only introspection verbs (`list [label]`,
// `print <target>`, `print-disabled <domain>`, `blame <target>`) plus
// `bootstrap <domain> <plist>...`, which the operator approved on 2026-12-28
// ("3 b"; a deliberate loosening: it starts whatever program the plist names).
// The other lifecycle verbs (bootout, kickstart, unload, load, submit, ...)
// are NOT modeled → abstain.
var launchctlSchema = CommandSchema{
	Name:         "launchctl",
	Provenance:   "launchctl help, this host 2026-10-05",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: func() map[string]CommandSchema {
		m := map[string]CommandSchema{}
		for _, v := range []string{"list", "print", "print-disabled", "blame"} {
			m[v] = CommandSchema{
				Name:         v,
				Provenance:   "launchctl help " + v + ", this host 2026-10-05",
				Flags:        map[string]FlagSpec{},
				Positionals:  PositionalSpec{Rest: Literal},
				Stdin:        StdinNever,
				Stdout:       StdoutContent,
				UnknownFlag:  UnknownFlagInsufficient,
				EndOfOptions: true,
			}
		}
		m["bootstrap"] = CommandSchema{
			Name:         "bootstrap",
			Provenance:   "launchctl help bootstrap (launchctl(1)), operator ruling 2026-12-28",
			Flags:        map[string]FlagSpec{},
			Positionals:  PositionalSpec{Leading: []OperandRole{Literal}, Rest: Literal, MinRest: 1},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		}
		return m
	}(),
}

// manSchema: `man [section] page...` — formats a manual page for reading.
// Every flag (notably -P pager, -M path, -C config) is unmodeled → abstain.
var manSchema = CommandSchema{
	Name:         "man",
	Provenance:   "man --help, this host 2026-10-05",
	Flags:        map[string]FlagSpec{},
	Positionals:  PositionalSpec{Rest: Literal, MinRest: 1},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ---- nix build / nix flake (the landing and validation recipes) -----------

// nixBuildSchema: `nix build [-L] [--no-link] [--print-out-paths] [--dry-run]
// [-j N] [-o LINK] [INSTALLABLE...]` — builds derivations from THIS
// directory's flake. The operand set is CLOSED to the local-flake spellings
// "." and ".#<attr>" (a path, registry or URL flakeref can point outside the
// project or fetch remote code → unmodeled → abstain); the evaluation runs
// the checkout's own nix code, which the KindExec implicit effect states so
// TrustedCheckoutExec judges the working directory. The default `result`
// symlink in the CWD is declared as a PathCreate (an explicit -o names its own
// path instead). `--impure`, `--option`, `--override-input`, `--expr`,
// `--file` change what is evaluated or trusted and are unmodeled. Old engine:
// nix rule approved `nix build` of local installables.
var nixBuildSchema = CommandSchema{
	Name:       "build",
	Provenance: "nix build --help (Nix 2.34), this host 2026-10-05",
	Flags: mergeFlags(nixExecSettingFlags, map[string]FlagSpec{
		"-L": inert, "--print-build-logs": inert, "--no-link": inert, "--print-out-paths": inert, "--show-trace": inert,
		"--dry-run": inert, "--json": inert,
		"-o": {Arity: ArityOne, Operand: PathCreateGCRoot}, "--out-link": {Arity: ArityOne, Operand: PathCreateGCRoot},
		"--help": inert,
	}),
	Positionals: PositionalSpec{Rest: AllowedLiteral("local-flake-installable")},
	ImplicitEffects: []ImplicitEffect{
		{Role: Exec, Target: "nix build"},
		// The default `result` link is a GC root; none is made under --no-link,
		// an explicit -o/--out-link (which names its own path) or --dry-run.
		{Role: PathCreateGCRoot, Target: "result", UnlessFlags: []string{"--no-link", "-o", "--out-link", "--dry-run"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// nixFlakeSchema: `nix flake check|update|lock`. `check` evaluates and builds
// every output of the local flake (checkout code, KindExec); `update` and
// `lock` rewrite flake.lock (PathModify) after fetching the named inputs.
// The old engine's nix rule approved `nix flake update` explicitly ("nix
// flake update is approved"); the landing skills run it (with the conflicted
// input names, or none) to repair a rebased flake.lock. `--commit-lock-file`,
// `--override-input`, `--impure` and every other flag are unmodeled →
// abstain.
var nixFlakeSchema = CommandSchema{
	Name:       "flake",
	Provenance: "nix flake --help (Nix 2.34), this host 2026-10-05",
	// --help: `nix flake --help` prints the group's manual and runs nothing
	// (help-only invocation, interpretSubcommand).
	Flags:        map[string]FlagSpec{"--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"check": {
			Name:       "check",
			Provenance: "nix flake check --help (Nix 2.34), this host 2026-10-05",
			Flags: map[string]FlagSpec{
				"-L": inert, "--print-build-logs": inert, "--no-build": inert, "--all-systems": inert,
				"--no-update-lock-file": inert,
				"--help":                inert,
			},
			Positionals:     PositionalSpec{Rest: AllowedLiteral("local-flake-installable")},
			ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "nix flake check"}},
			Stdin:           StdinNever,
			Stdout:          StdoutMetadata,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		"show": nixFlakeInspect("show"), "metadata": nixFlakeInspect("metadata"), "info": nixFlakeInspect("info"),
		"update": nixFlakeLockWriter("update"),
		"lock":   nixFlakeLockWriter("lock"),
	},
}

func nixFlakeLockWriter(name string) CommandSchema {
	return CommandSchema{
		Name:       name,
		Provenance: "nix flake " + name + " --help (Nix 2.34), this host 2026-10-05",
		Flags: map[string]FlagSpec{
			"-L": inert, "--print-build-logs": inert,
			"--help": inert,
		},
		Positionals:     PositionalSpec{Rest: Literal},
		ImplicitEffects: []ImplicitEffect{{Role: PathModify, Target: "flake.lock"}},
		Stdin:           StdinNever,
		Stdout:          StdoutMetadata,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// pluginToolSchemas lists every schema this file adds to DefaultRegistry().
func pluginToolSchemas() []CommandSchema {
	out := []CommandSchema{
		bgcheckSchema, bgwaitSchema, integrateBranchSupportSchema, wtdoneSchema,
		handoffCreateSchema, sessionModeSchema, pgGoMutateSchema, pgCcauditSchema,
		pgWiFlowSchema, pgHooksSchema, prekSchema, pgTestRunnerSchema, batsSchema, ghSchema,
		cetaSchema, rgSchema, fdSchema, sdSchema, astGrepSchema, duSchema, pingSchema, lsofSchema, launchctlSchema, manSchema,
		uuidgenSchema, trSchema,
	}
	out = append(out, pluginSupportToolSchemas()...)
	out = append(out, remoteExecSchemas()...)
	return append(out, pluginScriptSchemas()...)
}
