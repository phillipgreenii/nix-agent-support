package cmddesc

// pg2-cjfpy.3: the CLIs the phillipg-nix-repo-base plugins (pn-workspace-rules:
// its skills, /pn-workspace-sync, /pn-workspace-update and the pnwf-runner /
// pnwf-update-runner agents) instruct an agent to run -- `pn workspace <verb>`
// and `pnwf <subcommand>`.
//
// Operator ruling (Phillip, 2026-10-04, parent epic pg2-cjfpy, verbatim): "any
// command which is supposed to work as part of a skill should be autoapproved
// ... pn workspace is approved, that is correct." ADR 0075 R6: "`pn workspace
// push|update` approvable."
//
// # Effect model
//
// The verbs that run the workspace's own code (flake builds, hooks, scripts,
// git operations in the member repos) declare ONE real fact: KindExec, judged
// by effectpolicy.TrustedCheckoutExec, exactly like `go test`. That policy is
// Permitted when CWD is inside a git/go checkout OR at/under a
// pn-workspace.toml (operator ruling, Phillip, 2026-10-12, bead pg2-qy5u8: the
// marker route), which is what makes the skills' real invocation shapes
// approvable: `cd <SETDIR> && pn workspace build` from a workforest set
// directory, and the non-git workspace root. Anywhere without such a marker
// the Exec fact abstains. The read-only introspection verbs (`pn workspace
// status|tree|discover|info`, `workforest list`, and pnwf's read-only probes)
// declare NO effect: they run no checkout code, so they stay approvable from
// any CWD exactly as the frozen old engine allowed
// (internal/rules/pnworkspace and internal/rules/pnwf approved them by
// basename + subcommand).
//
// History: pg2-cjfpy.3 first modeled every verb as an inert literal command
// because TrustedCheckoutExec did not yet know the pn-workspace.toml marker
// (every real invocation would have abstained). pg2-qy5u8 taught it the
// marker and replaced the inert modeling with the Exec fact above for the
// verbs that run workspace code. The widening is by directory, so it applies
// to every Exec-fact tool, not only pn/pnwf; its P15 reachability report is
// internal/effectpolicy/testdata/p15/pn-workspace-marker.md.
//
// Effects the tools perform that this model cannot see are STATED here, not
// hidden:
//   - They run the workspace repos' own flake/hook/script code (nix builds,
//     `update-locks.sh`, git hooks) and write inside the pn workspace. ADR 0075
//     R2 puts "members of the same pn-workspace workforest set" inside the
//     repo-trust boundary.
//   - `pn workspace apply` activates the host system (darwin-rebuild/
//     nixos-rebuild switch). No EffectKind models system activation and no
//     policy judges one; the operator ruling above approves it.
//   - `pn workspace push` and `pnwf sync-fetch` PUSH to a git remote. ADR 0075
//     R6 rules `pn workspace push|update` approvable, and the operator
//     re-confirmed it (2026-10-04). The push is deliberately NOT declared as a
//     Remote("push") effect: the remote is resolved at runtime by pn's
//     convention chain (--remote, single remote, branch.<b>.pushRemote,
//     remote.pushDefault, "origin"), so the effect would have to be Dynamic,
//     and RemoteMutation abstains on a Dynamic remote -- permanently, not just
//     until the R6 git-push policy (tc-o14i5.3.10) lands. Declaring it would
//     make the ruled-approvable verb unapprovable.
//   - `pn workspace update` / `pnwf update-relock` fetch flake inputs over the
//     network (`nix flake update`); ADR 0023 makes `update` local-only (no
//     remote WRITE), which is what R6 approves.
//
// Deliberately ABSENT (unmodeled -> abstain): `pn workspace init` (rewrites the
// user-only pn-workspace.toml), `allow`/`deny` (grant/revoke hook trust, ADR
// 0019), `upgrade` (update + apply, documented USER ONLY), `nix -- <args>`
// (arbitrary nix), `workforest remove`/`remove-repo` (explicitly NOT relieved by
// the 2026-09-17 operator ruling, pg2-4zyqf; pathspec.pnKind guards the set
// directory the same way), `push --no-verify`, `doctor --fix` (mutates the
// canonical clones; the skills forbid it), `--otlp-endpoint` (telemetry sink),
// and `pnwf cleanup --force-*` (operator-only per the cleanup-workforest skill).
//
// Flags and synopses were verified against the host's installed binaries
// (`pn workspace <verb> --help`, `pnwf --help`, 2026-10-05) and are cited per
// fact in internal/embeddedspecs/data/{pn,pnwf}.json.
//
// Merge note: pg2-cjfpy.2 (agent-support plugins) independently registers a
// narrower `pn` schema (push/update/apply/doctor/workforest list|prune|remove)
// for the verbs agent-support's skills instruct. NewRegistry keys by Name and
// the later entry silently wins, so whichever child lands second MUST fold the
// two `pn` schemas into one rather than leave both registered.

// pnWorkspaceGlobalFlags are the flags `pn workspace <verb>` accepts on every
// verb (cobra persistent/global flags). --otlp-endpoint is deliberately absent.
func pnWorkspaceGlobalFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--terminal": literal1, "--no-telemetry": inert,
		"-v": inert, "--verbose": inert, "-h": inert, "--help": inert,
	}
}

// pnWorkspaceExec is the Exec fact of a pn verb that runs the workspace's own
// code (see the file comment's "Effect model").
func pnWorkspaceExec(verb string) ImplicitEffect {
	return ImplicitEffect{Role: Exec, Target: "pn workspace " + verb}
}

// pnWorkspaceVerbSchema builds one verb. extra flags are merged over the global ones.
func pnWorkspaceVerbSchema(name string, extra map[string]FlagSpec, implicit ...ImplicitEffect) CommandSchema {
	return CommandSchema{
		Name:            name,
		Provenance:      "pn workspace " + name + " --help (pn 0.0.0-3367c0e5, this host 2026-10-05)",
		Flags:           mergeFlags(pnWorkspaceGlobalFlags(), extra),
		Positionals:     PositionalSpec{Rest: Literal},
		ImplicitEffects: implicit,
		Stdin:           StdinNever,
		Stdout:          StdoutMetadata,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// pnScopeFlag is `--scope siblings|flake|full` of `pn workspace update` and
// `pnwf update-relock`: it takes a value, and only the closed set is inert.
var pnScopeFlag = FlagSpec{Arity: ArityOne, Operand: AllowedLiteral("pn-update-scope")}

var pnWorkspacePush = pnWorkspaceVerbSchema(
	"push", map[string]FlagSpec{
		"--no-siblings": inert, "-u": inert, "--set-upstream": inert, "--remote": literal1,
	},
	pnWorkspaceExec("push"),
)

var pnWorkspaceWorkforest = CommandSchema{
	Name:         "workforest",
	Provenance:   "pn workspace workforest --help (pn 0.0.0-3367c0e5, this host 2026-10-05)",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"add":      pnWorkspaceVerbSchema("add", map[string]FlagSpec{"--repos": literal1}),
		"add-repo": pnWorkspaceVerbSchema("add-repo", nil),
		"list":     pnWorkspaceVerbSchema("list", nil),
		"prune":    pnWorkspaceVerbSchema("prune", nil),
	},
}

var repoBasePnSchema = CommandSchema{
	Name:         "pn",
	Provenance:   "pn --help (pn 0.0.0-3367c0e5, this host 2026-10-05)",
	Flags:        map[string]FlagSpec{"-v": inert, "--verbose": inert, "--no-telemetry": inert, "-h": inert, "--help": inert, "--version": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"workspace": {
			Name:         "workspace",
			Provenance:   "pn workspace --help (pn 0.0.0-3367c0e5, this host 2026-10-05)",
			Flags:        pnWorkspaceGlobalFlags(),
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				// Pure introspection: no effect.
				"status":   pnWorkspaceVerbSchema("status", nil),
				"tree":     pnWorkspaceVerbSchema("tree", nil),
				"discover": pnWorkspaceVerbSchema("discover", nil),
				"info":     pnWorkspaceVerbSchema("info", map[string]FlagSpec{"--json": inert}),
				// Runs workspace flake/hook/script code.
				"build":            pnWorkspaceVerbSchema("build", map[string]FlagSpec{"--wait": {Arity: ArityOptionalGlued, Operand: Literal}}, pnWorkspaceExec("build")),
				"flake-check":      pnWorkspaceVerbSchema("flake-check", nil, pnWorkspaceExec("flake-check")),
				"format":           pnWorkspaceVerbSchema("format", nil, pnWorkspaceExec("format")),
				"pre-commit-check": pnWorkspaceVerbSchema("pre-commit-check", nil, pnWorkspaceExec("pre-commit-check")),
				"doctor": pnWorkspaceVerbSchema("doctor", map[string]FlagSpec{
					"--json": inert, "--offline": inert, "--strict": inert,
				}, pnWorkspaceExec("doctor")),
				"lock":  pnWorkspaceVerbSchema("lock", map[string]FlagSpec{"--allow-missing-edges": inert}, pnWorkspaceExec("lock")),
				"clone": pnWorkspaceVerbSchema("clone", nil, pnWorkspaceExec("clone")),
				"update": pnWorkspaceVerbSchema("update", map[string]FlagSpec{
					"--in-place": inert, "--siblings-only": inert, "--scope": pnScopeFlag,
				}, pnWorkspaceExec("update")),
				// Read-only trace analysis (queries the telemetry backend); no effect.
				"explain": pnWorkspaceVerbSchema("explain", map[string]FlagSpec{
					"--json": inert, "--partial": inert, "--top": literal1,
				}),
				"rebase":     pnWorkspaceVerbSchema("rebase", nil, pnWorkspaceExec("rebase")),
				"apply":      pnWorkspaceVerbSchema("apply", map[string]FlagSpec{"--force": inert}, pnWorkspaceExec("apply")),
				"push":       pnWorkspacePush,
				"workforest": pnWorkspaceWorkforest,
			},
		},
	},
}

// pnwfVerb builds one pnwf subcommand; extra flags are merged over -h/--help.
func pnwfVerb(name string, extra map[string]FlagSpec, pos PositionalSpec, implicit ...ImplicitEffect) CommandSchema {
	flags := map[string]FlagSpec{"-h": inert, "--help": inert}
	return CommandSchema{
		Name:            name,
		Provenance:      "pnwf --help (pnwf, phillipg-nix-repo-base modules/pnwf, this host 2026-10-05)",
		Flags:           mergeFlags(flags, extra),
		Positionals:     pos,
		ImplicitEffects: implicit,
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// pnwfExec is the Exec fact of a pnwf verb that runs the workspace's own code
// (see the file comment's "Effect model").
func pnwfExec(verb string) ImplicitEffect {
	return ImplicitEffect{Role: Exec, Target: "pnwf " + verb}
}

var (
	pnwfSetFlag     = map[string]FlagSpec{"--set": inert}
	pnwfRelockFlags = map[string]FlagSpec{"--set": inert, "--scope": pnScopeFlag}
	pnwfNoPos       = PositionalSpec{}
	pnwfBranchPos   = PositionalSpec{Leading: []OperandRole{Literal}}
)

var repoBasePnwfSchema = CommandSchema{
	Name:         "pnwf",
	Provenance:   "pnwf --help (pnwf, phillipg-nix-repo-base modules/pnwf, this host 2026-10-05)",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert, "-v": inert, "--version": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		// Read-only probes ("Subcommands (read-only, implemented)").
		"resolve":        pnwfVerb("resolve", pnwfSetFlag, pnwfNoPos),
		"repos":          pnwfVerb("repos", pnwfSetFlag, pnwfNoPos),
		"stage":          pnwfVerb("stage", pnwfSetFlag, pnwfNoPos),
		"residue":        pnwfVerb("residue", pnwfSetFlag, pnwfNoPos),
		"fork-preflight": pnwfVerb("fork-preflight", map[string]FlagSpec{"--repos": literal1}, pnwfBranchPos),
		"land-plan":      pnwfVerb("land-plan", nil, pnwfBranchPos),
		"status":         pnwfVerb("status", nil, pnwfBranchPos),
		// Mutating WORK-recipe helpers. sync-fetch also publishes a member's
		// canonical primary to origin when it is ahead (never --force); see the
		// file comment for why that push is not a declared effect.
		"sync-fetch":    pnwfVerb("sync-fetch", pnwfSetFlag, pnwfNoPos, pnwfExec("sync-fetch")),
		"update-relock": pnwfVerb("update-relock", pnwfRelockFlags, pnwfNoPos, pnwfExec("update-relock")),
		// cleanup WITHOUT the two --force-* flags only removes members already
		// confirmed as ancestors of their primary (via wtdone). The force flags
		// are absent from Flags, so their presence is insufficient.
		"cleanup": pnwfVerb("cleanup", nil, pnwfBranchPos, pnwfExec("cleanup")),
	},
}

// ---- nix eval / nix fmt / darwin-rebuild build / pa-monitor (pg2-33slg) ----
//
// pg2-33slg re-graded the forms pn-workspace-rules and capability-model still
// instruct after pg2-cjfpy.2/.3 and models the ones that are safe. Same
// operator ruling as above (Phillip, 2026-10-04: "any command which is
// supposed to work as part of a skill should be autoapproved"), same
// restraint: every schema approves only the shape the skills use and every
// other flag stays insufficient.

// nixEvalSchema: `nix eval [--raw|--json] [.|.#attr]` -- evaluates an attribute
// of THIS directory's flake and prints it (capability-model:
// `nix eval ...darwinConfigurations.<host>...` to surface option/type errors
// before a build). The operand set is CLOSED to the local-flake spellings
// exactly like nixBuildSchema (a registry or URL flakeref can fetch remote
// code); evaluating runs the checkout's own nix code, which the KindExec
// implicit effect states so TrustedCheckoutExec judges the working directory.
// Deliberately absent (insufficient): `--expr`/`--file`/`--apply` (evaluate
// arbitrary text), `--impure`, `--write-to` (writes a directory tree),
// `--option`, `--override-input`.
var nixEvalSchema = CommandSchema{
	Name:       "eval",
	Provenance: "nix eval --help (Nix 2.34), this host 2026-10-05",
	Flags: map[string]FlagSpec{
		"--raw": inert, "--json": inert, "--show-trace": inert,
		"-L": inert, "--print-build-logs": inert, "--help": inert,
	},
	Positionals:     PositionalSpec{Rest: AllowedLiteral("local-flake-installable")},
	ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "nix eval"}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// nixFmtSchema: `nix fmt [-- paths...]` -- runs the formatter THIS directory's
// flake declares (`nix fmt` is an alias for `nix formatter run`). The formatter
// is checkout code (KindExec, judged by TrustedCheckoutExec) and it rewrites
// files in place, so the working tree is declared PathModify. Every positional
// is forwarded to the formatter, whose own flags this schema cannot see, so a
// positional is accepted only from the closed "relative-project-path" set (a
// plain relative file name: no leading `-`, no absolute/`~`/`$`/`..` spelling).
// A PathModify role would be wrong here: after `--` it would read a forwarded
// flag such as `--tree-root=/` as a file NAMED like the flag and approve it.
// No flag is modeled: nix's own options (`--json`, `--impure`, `--option`, ...)
// stay insufficient.
var nixFmtSchema = CommandSchema{
	Name:        "fmt",
	Provenance:  "nix fmt --help (Nix 2.34), this host 2026-10-05",
	Flags:       map[string]FlagSpec{},
	Positionals: PositionalSpec{Rest: AllowedLiteral("relative-project-path")},
	ImplicitEffects: []ImplicitEffect{
		{Role: Exec, Target: "nix fmt"},
		{Role: PathModify, Target: "."},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// darwinRebuildSchema: ONLY `darwin-rebuild build --flake <local flake>#<host>`
// -- the BUILD-only recipe pn-workspace-rules gives for a system-build-
// equivalent check ("or `darwin-rebuild build`"). switch/activate/check/edit/
// changelog are absent: switch and activate change the running system (a
// user-only step) and `check` needs root. --flake is REQUIRED (a bare build
// would evaluate whatever /etc/nix-darwin or NIX_PATH points at) and closed to
// "." / ".#attr" like nix build, because a flake elsewhere is code from outside
// the project. The first positional is Leading/Unmodeled and skipped only when
// --flake appeared, so no --flake (or a stray positional) is insufficient.
// `--override-input`, `--impure`, `--option`, `-I`, `--refresh` and `--offline`
// change what is evaluated or fetched and are unmodeled; the pn-workspace
// "replicate --override-input by hand" workaround therefore still abstains.
// The build writes the ./result symlink, a Nix GC root (declared PathCreateGCRoot,
// suppressed by --dry-run; --add-root stays unmodeled), and runs the checkout's nix code.
var darwinRebuildSchema = CommandSchema{
	Name:         "darwin-rebuild",
	Provenance:   "darwin-rebuild --help (nix-darwin), this host 2026-10-05",
	Flags:        rebuildGlobalFlags(),
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"switch":   systemActivationVerb("darwin-rebuild", "switch", "darwin-rebuild --help: darwin-rebuild [--help] {edit | switch | activate | build | check | changelog}"),
		"activate": systemActivationVerb("darwin-rebuild", "activate", "darwin-rebuild --help: darwin-rebuild [--help] {edit | switch | activate | build | check | changelog}"),
		"build":    rebuildBuildVerb("darwin-rebuild", "build", "darwin-rebuild --help (nix-darwin), this host 2026-10-05", true),
	},
}

// rebuildBuildVerb is the build-only operation of darwin-rebuild and
// nixos-rebuild: `<tool> build --flake <local flake>#<host>` (and, for
// nixos-rebuild, `dry-build`). It evaluates and builds the checkout's own nix
// code (KindExec, judged by TrustedCheckoutExec); `build` writes the ./result
// symlink (a Nix GC root), `dry-build` writes none. --flake is REQUIRED and
// closed to "." / ".#attr" (see darwinRebuildSchema); every other word is
// Unmodeled so a later action word cannot slip through.
func rebuildBuildVerb(tool, verb, provenance string, gcRoot bool) CommandSchema {
	flags := map[string]FlagSpec{
		"--flake":      {Arity: ArityOne, Operand: AllowedLiteral("local-flake-installable")},
		"--show-trace": inert,
		"-L":           inert, "--print-build-logs": inert,
	}
	if tool == "darwin-rebuild" {
		// darwin-rebuild's own build script accepts --dry-run; nixos-rebuild(8)
		// lists no such option, so it is not modeled there.
		flags["--dry-run"] = inert
	}
	effects := []ImplicitEffect{{Role: Exec, Target: tool + " " + verb}}
	if gcRoot {
		effects = append(effects, ImplicitEffect{Role: PathCreateGCRoot, Target: "result", UnlessFlags: []string{"--dry-run"}})
	}
	return CommandSchema{
		Name:       verb,
		Provenance: provenance,
		Flags:      flags,
		Positionals: PositionalSpec{
			Leading:               []OperandRole{Unmodeled},
			LeadingSkippedByFlags: []string{"--flake"},
			Rest:                  Unmodeled,
		},
		ImplicitEffects: effects,
		Stdin:           StdinNever,
		Stdout:          StdoutMetadata,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// preLandEvalSchema: `pre-land-eval [--no-ifd] <repo-path> <ref>` -- the eval-only
// pre-land check the drain landers run (usually as `bgrun NAME -- pre-land-eval
// <worktree> <branch>`). Its --help says it runs, from inside <repo-path>,
// `pn workspace flake-check --no-build --caller ff-1c [--no-ifd] --rev <ref>
// <repo-path>`, which evaluates the flake's Nix code and so executes it (and
// builds any import-from-derivation unless --no-ifd): not a pure read. The Exec
// fact therefore mirrors the `pn workspace flake-check` verb above and is judged
// by TrustedCheckoutExec on the working directory. Both operands are literals
// exactly like flake-check's, so a runtime expansion in either (for example
// "$PWD") is a dynamic literal and is judged as one; the exit-2 guard for a
// repo that is no workspace member is the tool's own. A third positional is
// unmodeled (abstain), and -h/--help/-v/--version drop the operand requirement. Every flag outside
// --no-ifd, -h/--help and -v/--version stays insufficient.
var preLandEvalSchema = CommandSchema{
	Name:       "pre-land-eval",
	Provenance: "pre-land-eval --help (pre-land-eval 26.11.12.65560+c890eb85, phillipg-nix-repo-base pgHooksScripts), this host 2026-11-17",
	Flags: map[string]FlagSpec{
		"--no-ifd": inert, "-h": inert, "--help": inert, "-v": inert, "--version": inert,
	},
	Positionals: PositionalSpec{
		Leading:               []OperandRole{Literal, Literal},
		LeadingSkippedByFlags: []string{"-h", "--help", "-v", "--version"},
		Rest:                  Unmodeled,
	},
	ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "pre-land-eval"}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// pgReconcileRepoSchema: `pg-reconcile-repo <repo-path>` -- the tool the
// pn-workspace-rules:reconcile-repo skill instructs (step 4), usually run as
// `cd <dir> && bgrun NAME -- pg-reconcile-repo <canonical clone path>`. It
// rebases a repo's diverged primary branch and runs the pre-land gate, so it
// executes the repo's own code: one Exec fact judged by TrustedCheckoutExec on
// the working directory, like pre-land-eval. The one operand is a literal (a
// runtime expansion abstains), a second positional is unmodeled (abstain), and
// -h/--help drop the operand requirement. --check-cmd CMD (runs an arbitrary
// command) and --no-check (skips the pre-land gate) are deliberately NOT
// modeled, so they stay insufficient (abstain); the skill uses neither.
var pgReconcileRepoSchema = CommandSchema{
	Name:       "pg-reconcile-repo",
	Provenance: "pg-reconcile-repo.sh surface (phillipg-nix-repo-base modules/pg-reconcile-repo: one positional repo path, -h|--help, --check-cmd CMD, --no-check), this host 2026-12-14",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert,
	},
	Positionals: PositionalSpec{
		Leading:               []OperandRole{Literal},
		LeadingSkippedByFlags: []string{"-h", "--help"},
		Rest:                  Unmodeled,
	},
	ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "pg-reconcile-repo"}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// pgGitLanderSchema: `pg-git-lander <status|log|config check|rebase|land>` -- the
// local rebase-then-fast-forward lander every land goes through
// (integrate-branch's ff-merge-to-main handler).
//
//   - status, log and `config check` are read-only (the --help marks status
//     read-only; log prints an operation's log; config check validates a file):
//     no Exec fact, so they approve from any working directory.
//   - rebase and land run the repository's configured hooks: post-rebase-fix
//     may change the tree (autofix commits) and pre-merge-verify runs commands
//     before the branch moves. Those commands come from the repo file only when
//     the XDG entry trust_repo_config is true (README configuration table), so
//     the tool runs checkout-controlled code exactly like `pn workspace
//     flake-check`: one Exec fact, judged by TrustedCheckoutExec on the working
//     directory. The resume forms (--continue, --skip, --abort, --quit) share the
//     rebase/land schema and the same fact.
//   - land deletes BRANCH and removes the source worktree unless
//     --keep-source-branch / --keep-source-worktree (--help "keep flags"): the
//     branch deletion is declared as PathModify of .git (git branch -d's
//     precedent) unconditionally (the keep flags only reduce it) and the
//     --source-worktree operand is PathDelete; --repo, --target-worktree and
//     --work-worktree are PathModify (the fast-forward and the rebase happen
//     there). BRANCH, REF, TARGET, DURATION and KEY=VALUE are literals.
//   - --no-verify (rebase, land, --continue, --skip) skips pre-merge-verify and
//     git's own hooks. It is deliberately NOT modeled, exactly like git's
//     --no-verify (operator ruling, Phillip, 2026-11-17: "no "ASK" for
//     --no-verify. we should handle --no-verify with it the same we have with
//     --no-verify for git."), so a call carrying it is insufficient and abstains.
//
// A call by absolute path abstains as an untrusted executable identity
// (internal/patheval/trustedexec.go), independent of this schema.
func pgGitLanderOps() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--continue": inert, "--skip": inert, "--abort": inert, "--quit": inert,
		"--json": inert, "--wait": literal1, "-h": inert, "--help": inert,
	}
}

func pgGitLanderVerb(name string, extra map[string]FlagSpec, pos PositionalSpec, implicit ...ImplicitEffect) CommandSchema {
	return CommandSchema{
		Name:            name,
		Provenance:      "pg-git-lander --help (pg-git-lander 0.0.0-32f61716, this repo packages/pg-git-lander), this host 2026-11-17",
		Flags:           extra,
		Positionals:     pos,
		ImplicitEffects: implicit,
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

var pgGitLanderSchema = func() CommandSchema {
	readOnly := func(extra map[string]FlagSpec) map[string]FlagSpec {
		return mergeFlags(map[string]FlagSpec{
			"--repo": {Arity: ArityOne, Operand: PathRead}, "--json": inert, "-h": inert, "--help": inert,
		}, extra)
	}
	mutating := func(extra map[string]FlagSpec) map[string]FlagSpec {
		return mergeFlags(mergeFlags(pgGitLanderOps(), map[string]FlagSpec{
			"--repo":            {Arity: ArityOne, Operand: PathModify},
			"--source-worktree": {Arity: ArityOne, Operand: PathDelete},
			"--work-worktree":   {Arity: ArityOne, Operand: PathModify},
			"--context":         literal1,
		}), extra)
	}
	exec := func(verb string) ImplicitEffect {
		return ImplicitEffect{Role: Exec, Target: "pg-git-lander " + verb}
	}
	branchPos := PositionalSpec{Rest: Literal}
	return CommandSchema{
		Name:         "pg-git-lander",
		Provenance:   "pg-git-lander --help (pg-git-lander 0.0.0-32f61716, this repo packages/pg-git-lander), this host 2026-11-17",
		Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
		Subcommands: map[string]CommandSchema{
			"status": pgGitLanderVerb("status", readOnly(nil), branchPos),
			"log":    pgGitLanderVerb("log", readOnly(map[string]FlagSpec{"--tail": literal1}), branchPos),
			"config": {
				Name:         "config",
				Provenance:   "pg-git-lander --help (pg-git-lander 0.0.0-32f61716, this repo packages/pg-git-lander), this host 2026-11-17",
				Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
				UnknownFlag:  UnknownFlagInsufficient,
				EndOfOptions: true,
				Subcommands: map[string]CommandSchema{
					"check": pgGitLanderVerb("check", map[string]FlagSpec{
						"--file": {Arity: ArityOne, Operand: PathRead}, "--repo": {Arity: ArityOne, Operand: PathRead}, "--json": inert, "-h": inert, "--help": inert,
					}, PositionalSpec{}),
				},
			},
			"rebase": pgGitLanderVerb("rebase", mutating(map[string]FlagSpec{"--onto": literal1}), branchPos, exec("rebase")),
			"land": pgGitLanderVerb("land", mutating(map[string]FlagSpec{
				"--into": literal1, "--target-worktree": {Arity: ArityOne, Operand: PathModify},
				"--keep-source-worktree": inert, "--keep-source-branch": inert,
			}), branchPos, exec("land"), ImplicitEffect{Role: PathModify, Target: ".git"}),
		},
	}
}()

// readsPaMonitor is the implicit effect of a pa-monitor query: a read over the
// local Unix-socket RPC to the user's own pa-monitor daemon, the same shape as
// readsBeads for bd.
var readsPaMonitor = ImplicitEffect{Role: Remote("read"), Target: "pa-monitor"}

// paMonitorSchema: ONLY the read-only queries `pa-monitor status [--json]` and
// `pa-monitor info <selector> [--json]` (pn-workspace-rules:audit-worktrees'
// informational liveness check). Source: packages/pa-monitor/cmd/pa-monitor/
// cli.go runStatus (GetState + per-session GetSessionInfo, no mutation) and
// control.go runInfo (GetPathInfo / GetSessionInfo). The selector
// (`session:<id>`, `path:<p>`, `cmux:<ws>`) is a daemon lookup key, not a
// filesystem operand: the daemon only matches it against known sessions. The
// other subcommands are absent: daemon, caffeinate, nudge, auto-resume and
// cmux-bridge change daemon or session state, and bare `pa-monitor` launches the TUI.
var paMonitorSchema = CommandSchema{
	Name:         "pa-monitor",
	Provenance:   "pa-monitor --help, packages/pa-monitor/cmd/pa-monitor/main.go usageText, this repo 2026-10-05",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"status": {
			Name:            "status",
			Provenance:      "packages/pa-monitor/cmd/pa-monitor/cli.go runStatus, this repo 2026-10-05",
			Flags:           map[string]FlagSpec{"--json": inert},
			Positionals:     PositionalSpec{Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{readsPaMonitor},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		"info": {
			Name:            "info",
			Provenance:      "packages/pa-monitor/cmd/pa-monitor/control.go runInfo, this repo 2026-10-05",
			Flags:           map[string]FlagSpec{"--json": inert},
			Positionals:     PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{readsPaMonitor},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		// sessions and search read the pg-claude-code-recorder store through the
		// pa-monitor facts layer (sessions.go runSessions, search.go runSearch):
		// no daemon or session state changes, and no transcript file is opened.
		// The value flags carry a time bound or a session id, never a path.
		"sessions": {
			Name:       "sessions",
			Provenance: "packages/pa-monitor/cmd/pa-monitor/sessions.go parseSessionsArgs, this repo 2026-11-04",
			Flags: map[string]FlagSpec{
				"--json": inert, "--stats": inert,
				"--since": {Arity: ArityOne, Operand: Literal}, "--before": {Arity: ArityOne, Operand: Literal},
			},
			Positionals:     PositionalSpec{Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{readsPaMonitor},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		"search": {
			Name:       "search",
			Provenance: "packages/pa-monitor/cmd/pa-monitor/search.go parseSearchArgs, this repo 2026-11-04",
			Flags: map[string]FlagSpec{
				"--json": inert, "--substring": inert,
				"--session": {Arity: ArityOne, Operand: Literal},
				"--since":   {Arity: ArityOne, Operand: Literal}, "--before": {Arity: ArityOne, Operand: Literal},
			},
			Positionals:     PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{readsPaMonitor},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
	},
}

// recorderSchema: ONLY the read-only `pg-claude-code-recorder status` and `conversations` queries
// (the recorder's post-apply verify beads run it). Source:
// packages/pg-claude-code-recorder/cmd/pg-claude-code-recorder/status.go: it
// asks the daemon over its socket, else reads the offline answer from disk, and
// writes nothing. --watch (polls, may never return) and the --socket/--config/
// --client path-or-name flags are NOT modeled, so they abstain. serve and every
// other unlisted subcommand are absent; coverage, query and search (reads)
// and remove, sweep and doctor (mutating) are modeled below.
var recorderSchema = CommandSchema{
	Name:         "pg-claude-code-recorder",
	Provenance:   "pg-claude-code-recorder --help, packages/pg-claude-code-recorder/cmd/pg-claude-code-recorder/main.go, this repo 2026-11-04",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"status": {
			Name:            "status",
			Provenance:      "packages/pg-claude-code-recorder/cmd/pg-claude-code-recorder/status.go status, this repo 2026-11-04",
			Flags:           map[string]FlagSpec{"--json": inert, "--short": inert, "--allow-partial": inert},
			Positionals:     PositionalSpec{Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "pg-claude-code-recorder"}},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		// conversations sends conversation.list to the daemon and prints rows
		// (lifecycle.go conversations): a read. --cwd (a path filter) and the
		// --socket/--config/--client flags are NOT modeled, so they abstain.
		"conversations": {
			Name:       "conversations",
			Provenance: "packages/pg-claude-code-recorder/cmd/pg-claude-code-recorder/lifecycle.go conversations, this repo 2026-11-14",
			Flags: map[string]FlagSpec{
				"--json": inert, "--crashed": inert, "--suspected-crash": inert, "--allow-partial": inert,
				"--ended": {Arity: ArityOne, Operand: Literal},
				"--since": {Arity: ArityOne, Operand: Literal},
				"--limit": {Arity: ArityOne, Operand: Literal},
			},
			Positionals:     PositionalSpec{Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "pg-claude-code-recorder"}},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		// where sends the where op (a query) to the daemon and prints the
		// Conversation's stage, blocked_by and next_eligible (removal.go where): a
		// read. It takes exactly one positional (a session id) and only the shared
		// flags; --socket/--config/--client stay unmodeled and abstain.
		"where": {
			Name:            "where",
			Provenance:      "packages/pg-claude-code-recorder/cmd/pg-claude-code-recorder/removal.go where, this repo 2026-12-07",
			Flags:           map[string]FlagSpec{"--json": inert, "--allow-partial": inert},
			Positionals:     PositionalSpec{Leading: []OperandRole{Literal}, Rest: Unmodeled},
			ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "pg-claude-code-recorder"}},
			Stdin:           StdinNever,
			Stdout:          StdoutContent,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		// coverage, query and search are read-only verbs of the installed tool's own
		// `pg-claude-code-recorder --help` usage block (2026-11-29, version 0.0.0): coverage
		// prints copy and parse offsets, query and search answer a request JSON (standard
		// input, or --request FILE), doctor compares each copy with its Claude file by hash.
		// --socket/--config/--client stay unmodeled and abstain.
		"coverage": recorderReadVerb("coverage", "pg-claude-code-recorder --help (0.0.0), this host 2026-11-29: coverage [--view summary|files] [--json] [--wait-caught-up] [--allow-partial]",
			map[string]FlagSpec{
				"--view": {Arity: ArityOne, Operand: Literal}, "--json": inert,
				"--wait-caught-up": inert, "--allow-partial": inert,
			}, StdinNever),
		"query": recorderReadVerb("query", "pg-claude-code-recorder --help (0.0.0), this host 2026-11-29: query [--request FILE] [--limit N] [--jsonl] [--json]   request JSON on standard input",
			recorderRequestFlags(), StdinAlways),
		"search": recorderReadVerb("search", "pg-claude-code-recorder --help (0.0.0), this host 2026-11-29: search [--request FILE] [--limit N] [--jsonl] [--json]   word or substring search",
			recorderRequestFlags(), StdinAlways),
		// doctor is not a pure read: it can finish a rolling cycle left half-way and start a
		// new generation for a repaired mismatch (removal.go:326-334), so it carries a mutate
		// effect and never auto-approves.
		"doctor": recorderMutatingVerb("doctor", "pg-claude-code-recorder --help (0.0.0), this host 2026-11-29: doctor [--json]   compare every copy with its Claude file by full hash",
			map[string]FlagSpec{"--json": inert}, PositionalSpec{}),
		// remove and sweep change recorder state: remove retires recorded Conversations,
		// sweep --force empties the skip cache and the seen table and ingests every file.
		// Both carry a mutate effect, never approved (an Ask), whatever the flags.
		"remove": recorderMutatingVerb("remove", "pg-claude-code-recorder --help (0.0.0), this host 2026-11-29: remove [<session>...] [--dry-run] [--yes] [--all-eligible] [--json]",
			map[string]FlagSpec{"--dry-run": inert, "--yes": inert, "--all-eligible": inert, "--json": inert},
			PositionalSpec{Rest: Literal}),
		"sweep": recorderMutatingVerb("sweep", "pg-claude-code-recorder --help (0.0.0), this host 2026-11-29: sweep --force [--wait] [--json]   empty the skip cache and the seen table and ingest every file now",
			map[string]FlagSpec{"--force": inert, "--wait": inert, "--json": inert},
			PositionalSpec{}),
	},
}

func recorderRequestFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--request": {Arity: ArityOne, Operand: PathRead},
		"--limit":   {Arity: ArityOne, Operand: Literal},
		"--jsonl":   inert, "--json": inert,
	}
}

func recorderReadVerb(name, provenance string, flags map[string]FlagSpec, stdin StdinSpec) CommandSchema {
	return CommandSchema{
		Name:            name,
		Provenance:      provenance,
		Flags:           flags,
		ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "pg-claude-code-recorder"}},
		Stdin:           stdin,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

func recorderMutatingVerb(name, provenance string, flags map[string]FlagSpec, pos PositionalSpec) CommandSchema {
	return CommandSchema{
		Name:            name,
		Provenance:      provenance,
		Flags:           flags,
		Positionals:     pos,
		ImplicitEffects: []ImplicitEffect{{Role: Remote("mutate"), Target: "pg-claude-code-recorder"}},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// repoBaseToolSchemas lists the schemas this file contributes to DefaultRegistry.
func repoBaseToolSchemas() []CommandSchema {
	return []CommandSchema{repoBasePnSchema, repoBasePnwfSchema, darwinRebuildSchema, paMonitorSchema, recorderSchema, preLandEvalSchema, pgReconcileRepoSchema, pgGitLanderSchema, worktreeScriptSchema}
}
