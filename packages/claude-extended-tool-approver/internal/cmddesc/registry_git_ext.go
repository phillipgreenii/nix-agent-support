package cmddesc

// pg2-cjfpy.2: the git subcommands the agent-support plugins' skills instruct
// (integrate-branch's ff-merge-to-main / pull-request landing flow,
// beads-lifecycle's premise-freshness probes, session-wrapup's status checks,
// plan-decompose's patch bookkeeping) that registry.go's original fifteen did
// not model, plus git's two global options those skills pass: `-C <dir>` and
// `-c <key>=<value>`.
//
// Operator ruling (Phillip, 2026-10-04, parent epic pg2-cjfpy, verbatim):
// "any command which is supposed to work as part of a skill should be
// autoapproved". Each schema below still APPROVES only the shape the skills
// use and abstains on every neighbouring form (an unlisted flag is
// insufficient; a subcommand's mutating overload is Unmodeled), so the
// ruling widens approval to the instructed forms, not to the verb. Flags and
// synopses were verified against this host's git 2.54.0 (`git help <sub>`).
//
// Forms the skills instruct that this file deliberately does NOT model
// (they stay abstain; listed in the bead close report as ruling collisions
// or unmodelable): `git stash pop|apply|drop|clear|branch` and `git checkout
// <branch>` (the agent rule R3 forbids stashing/re-checking-out the canonical
// clone on its own initiative — the skills instruct them only after asking
// the operator; the ONE stash exception is `git stash push [-u] [-m <literal>]`,
// modeled by gitStashPushSchema per pg2-y9xc6), `git apply` (the paths a patch writes are inside the patch),
// `git config <key> <value>` (config writes are judged per key, P16 — a later
// phase), `git rebase -i`/`--exec` (editor / arbitrary commands).

// gitConfigPairFlag is git's global `-c <key>=<value>` (packet tc-o14i5.3.5): each
// pair is classified by K9's P16 table (LookupGitConfigKey), judged per key by
// effectpolicy.GitConfigKeyPolicy. An exec-sink pair (core.pager, core.fsmonitor=<program>,
// ...) is Forbidden, a provably inert one (core.fsmonitor=false, rerere.enabled=false, ...)
// is Permitted, an unlisted key abstains. Before this packet the flag accepted only the
// closed allowedLiteralSets["git-inert-config-pair"] set and made every other pair insufficient.
var gitConfigPairFlag = FlagSpec{Arity: ArityOne, Operand: OptionPair("git-config")}

// gitConfigEnvFlag is git's global `--config-env=<name>=<envvar>`: the key is
// classified by the same table, the value (read from the environment) is unknown.
var gitConfigEnvFlag = FlagSpec{Arity: ArityOne, Operand: OptionPair("git-config")}

// gitMergeBaseSchema: `git merge-base [--all] [--octopus] [--independent]
// [--fork-point] [--is-ancestor] <commit>...` — read-only ancestry queries
// over the object database (git help merge-base). Positionals are revisions.
var gitMergeBaseSchema = CommandSchema{
	Name:       "merge-base",
	Provenance: "git version 2.54.0, git help merge-base",
	Flags: map[string]FlagSpec{
		"--is-ancestor": inert, "--fork-point": inert,
		"-a": inert, "--all": inert,
		"--octopus": inert, "--independent": inert,
	},
	// RuntimeItemIsID: every option of merge-base is a read-only mode switch,
	// so an item xargs hands it cannot do more than name a commit.
	Positionals: PositionalSpec{Rest: Literal, RuntimeItemIsID: true},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitCherrySchema: `git cherry [-v] [<upstream> [<head> [<limit>]]]` —
// read-only: lists commits not yet applied upstream (git help cherry).
var gitCherrySchema = CommandSchema{
	Name:       "cherry",
	Provenance: "git version 2.54.0, git help cherry",
	Flags: map[string]FlagSpec{
		"-v": inert,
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

// gitRangeDiffSchema: `git range-diff <range1> <range2>` — read-only
// comparison of two commit ranges (git help range-diff). Output is diff
// content, so Stdout is content.
var gitRangeDiffSchema = CommandSchema{
	Name:       "range-diff",
	Provenance: "git version 2.54.0, git help range-diff",
	Flags: map[string]FlagSpec{
		"--no-color":        inert,
		"--stat":            inert,
		"--creation-factor": literalOpt,
	},
	Positionals: PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitLsTreeSchema: `git ls-tree [-d] [-r] [-t] [-l] [-z] [--name-only]
// [--name-status] [--full-name] [--full-tree] <tree-ish> [<path>...]` —
// lists the entries of a tree object; names and modes only, never blob
// content (git help ls-tree).
var gitLsTreeSchema = CommandSchema{
	Name:       "ls-tree",
	Provenance: "git version 2.54.0, git help ls-tree",
	Flags: map[string]FlagSpec{
		"-d": inert, "-r": inert, "-t": inert, "-l": inert, "--long": inert, "-z": inert,
		"--name-only": inert, "--name-status": inert,
		"--full-name": inert, "--full-tree": inert,
		"--abbrev": literalOpt,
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

// gitLsFilesSchema: `git ls-files [-c] [-o] [-m] [-d] [-s] [-z]
// [--exclude-standard] [--error-unmatch] [--full-name] [--] [<file>...]` —
// lists index / working-tree FILE NAMES (git help ls-files); the pathspecs
// only filter, so they are Literal. The ignore-file options that name a file
// to read (-x/-X/--exclude-from/--exclude-per-directory) are left unmodeled.
var gitLsFilesSchema = CommandSchema{
	Name:       "ls-files",
	Provenance: "git version 2.54.0, git help ls-files",
	Flags: map[string]FlagSpec{
		"-c": inert, "--cached": inert,
		"-o": inert, "--others": inert,
		"-m": inert, "--modified": inert,
		"-d": inert, "--deleted": inert,
		"-s": inert, "--stage": inert,
		"-z": inert, "--exclude-standard": inert,
		"--error-unmatch": inert, "--full-name": inert,
	},
	Positionals: PositionalSpec{Rest: GitPathspec},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitGrepSchema: `git grep [-c] [-n] [-l] [-L] [-i] [-w] [-F] [-E] [-h] [-I]
// [-v] [-q] [-e <pattern>] [--cached] [<tree>...] [--] [<pathspec>...]` —
// searches tracked files; the file CONTENT flows to stdout, so the implicit
// read of "." and Stdout content mirror gitShowSchema. Options that run a
// program (-O/--open-files-in-pager) or read a pattern file (-f), and
// --no-index (searches arbitrary directories), are left unmodeled.
var gitGrepSchema = CommandSchema{
	Name:       "grep",
	Provenance: "git version 2.54.0, git help grep",
	Flags: map[string]FlagSpec{
		"-c": inert, "--count": inert,
		"-n": inert, "--line-number": inert,
		"-l": inert, "--files-with-matches": inert, "--name-only": inert,
		"-L": inert, "--files-without-match": inert,
		"-i": inert, "--ignore-case": inert,
		"-w": inert, "--word-regexp": inert,
		"-F": inert, "--fixed-strings": inert,
		"-E": inert, "--extended-regexp": inert,
		"-G": inert, "--basic-regexp": inert,
		"-P": inert, "--perl-regexp": inert,
		"-h": inert, "-H": inert,
		"-I": inert, "-a": inert, "--text": inert,
		"-v": inert, "--invert-match": inert,
		"-q": inert, "--quiet": inert,
		"-z": inert, "--null": inert,
		"--cached": inert, "--untracked": inert,
		"--no-color": inert,
		"-e":         literal1,
		"-A":         literal1, "-B": literal1, "-C": literal1,
		"-m": literal1, "--max-count": literal1,
	},
	Positionals: PositionalSpec{
		// The first positional is the search pattern unless -e named one; the rest
		// are trees and pathspecs (git grep [<options>] [-e] <pattern> [<rev>...]
		// [[--] <path>...]).
		Leading:               []OperandRole{Literal},
		LeadingSkippedByFlags: []string{"-e"},
		LeadingOptional:       true,
		Rest:                  GitPathspec,
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: "."},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitSymbolicRefSchema: the READ form only — `git symbolic-ref [-q]
// [--short] <name>` prints where a symbolic ref points (git help
// symbolic-ref). The write form `git symbolic-ref <name> <ref>` has a SECOND
// positional, which is Unmodeled (abstain), and -d/--delete is unmodeled.
var gitSymbolicRefSchema = CommandSchema{
	Name:       "symbolic-ref",
	Provenance: "git version 2.54.0, git help symbolic-ref",
	Flags: map[string]FlagSpec{
		"-q": inert, "--quiet": inert,
		"--short": inert, "--no-recurse": inert,
		// Negations printed by `git symbolic-ref -h` (--[no-]quiet,
		// --[no-]short, --[no-]recurse, --[no-]delete). --no-delete only
		// cancels the unmodeled -d/--delete, so the form stays a read.
		"--no-quiet": inert, "--no-short": inert, "--recurse": inert, "--no-delete": inert,
	},
	Positionals: PositionalSpec{
		Leading: []OperandRole{Literal},
		Rest:    Unmodeled,
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitRemoteSchema: the listing form `git remote [-v]` plus four verbs, each
// verified against git 2.56.1 `git help remote`:
//
//   - `show [-n] [<name>...]` and `get-url [--push] [--all] <name>` READ a
//     configured remote NAME (the "remote-read" operation, which
//     effectpolicy.RemoteMutation permits only for a plain remote name: a URL
//     or path is not a configured name and stays Unknown; operator ruling
//     2026-09-26, D8: "only approve to configured remote names");
//   - `add <name> <url>` and `set-url [--push|--add] <name> <url>` WRITE
//     remote.<name>.url / .pushurl, so they are modeled as config-key writes
//     (gitRemoteURLWriteInterpreter) and judged by GitConfigKeyPolicy, which
//     rejects the push-fetch-redirect class (plan v16 P16, operator rulings
//     #4/#5, 2026-09-26; ADR 0053 section 3: set-url turns every later push
//     into a send to another host).
//
// `remove|rm|rename|set-head|set-branches <name>` rewrite or delete that
// remote's config section, so they are config-key writes too
// (gitRemoteConfigMutateInterpreter): the legacy chain rejected them as
// remote-config mutation. `add` models -f, --tags and --no-tags; update,
// prune, `set-url --delete` and the other flags of `add` (-t, -m, --mirror,
// ...) stay unmodeled and abstain.
var gitRemoteSchema = CommandSchema{
	Name:        "remote",
	Provenance:  "git version 2.56.1, git help remote",
	Interpreter: "git-remote",
	Flags: map[string]FlagSpec{
		"-v": inert, "--verbose": inert,
	},
	Positionals: PositionalSpec{Rest: Unmodeled},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathRead, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"show": {
			Name:            "show",
			Provenance:      "git version 2.56.1, git help remote",
			Flags:           map[string]FlagSpec{"-n": inert},
			Positionals:     PositionalSpec{Rest: Remote("remote-read")},
			ImplicitEffects: []ImplicitEffect{{Role: PathRead, Target: ".git"}},
			Stdin:           StdinNever,
			Stdout:          StdoutMetadata,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		"get-url": {
			Name:       "get-url",
			Provenance: "git version 2.56.1, git help remote",
			Flags:      map[string]FlagSpec{"--push": inert, "--all": inert},
			Positionals: PositionalSpec{
				Leading: []OperandRole{Remote("remote-read")},
				Rest:    Unmodeled,
			},
			ImplicitEffects: []ImplicitEffect{{Role: PathRead, Target: ".git"}},
			Stdin:           StdinNever,
			Stdout:          StdoutMetadata,
			UnknownFlag:     UnknownFlagInsufficient,
			EndOfOptions:    true,
		},
		"add": {
			Name:         "add",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-url-write",
			Flags:        map[string]FlagSpec{"-f": inert, "--tags": inert, "--no-tags": inert},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"remove": {
			Name:         "remove",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-config-mutate",
			Flags:        map[string]FlagSpec{},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"rm": {
			Name:         "rm",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-config-mutate",
			Flags:        map[string]FlagSpec{},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"rename": {
			Name:         "rename",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-config-mutate",
			Flags:        map[string]FlagSpec{},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"set-head": {
			Name:         "set-head",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-config-mutate",
			Flags:        map[string]FlagSpec{"-a": inert, "--auto": inert, "-d": inert, "--delete": inert},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"set-branches": {
			Name:         "set-branches",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-config-mutate",
			Flags:        map[string]FlagSpec{"--add": inert},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"set-url": {
			Name:         "set-url",
			Provenance:   "git version 2.56.1, git help remote",
			Interpreter:  "git-remote-url-write",
			Flags:        map[string]FlagSpec{"--push": inert, "--add": inert},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutNone,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
}

// gitLsRemoteSchema: `git ls-remote [--heads|--tags|--refs|-q] <name>
// [<pattern>...]` (git help ls-remote) lists the refs of a CONFIGURED remote
// NAME: the "remote-read" operation, Permitted only for a plain remote name
// (a URL or path stays Unknown). A bare `git ls-remote` reads the default
// remote from the repository's own config and is Permitted (see the implicit
// effect below).
// --upload-pack/--exec (a program run on the remote side), --get-url,
// --symref, -o/--server-option, --sort and every other flag stay unmodeled.
var gitLsRemoteSchema = CommandSchema{
	Name:       "ls-remote",
	Provenance: "git version 2.56.1, git help ls-remote",
	Flags: map[string]FlagSpec{
		"--heads": inert, "--tags": inert, "--refs": inert,
		"-q": inert, "--quiet": inert,
	},
	Positionals: PositionalSpec{
		Leading:         []OperandRole{Remote("remote-read")},
		LeadingOptional: true,
		Rest:            Literal,
	},
	ImplicitEffects: []ImplicitEffect{
		// A bare ls-remote reads the repository's own configured default
		// remote (operator ruling, agent session 59874cef, 2026-12-26:
		// approve everywhere).
		{Role: Remote("remote-read"), Target: "<default-remote>", Dynamic: true, WhenNoPositionals: true},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitReflogSchema: `git reflog [show] [<log-options>] [<ref>]` and `git
// reflog list` (git help reflog: show is the default and only lists). The
// log options modeled only select or format output; `expire`, `delete` and
// `exists` are refused by gitReflogInterpreter.
var gitReflogSchema = func() CommandSchema {
	s := gitMetaReadonly("reflog", "git help reflog", map[string]FlagSpec{
		"--oneline": inert, "--abbrev-commit": inert, "--no-abbrev-commit": inert,
		"--relative-date": inert, "--all": inert,
		"-n": literal1, "--max-count": literal1,
		"--date": literal1, "--format": literal1, "--pretty": literal1,
	})
	s.Interpreter = "git-reflog"
	s.NumericCount = true
	return s
}()

// gitFsckSchema: `git fsck` verifies the object database (git help fsck). The
// flags modeled only select what is checked or printed; --lost-found (writes
// into .git/lost-found), --name-objects and every other flag stay unmodeled.
var gitFsckSchema = gitMetaReadonly("fsck", "git help fsck", map[string]FlagSpec{
	"--full": inert, "--no-full": inert, "--strict": inert,
	"--unreachable": inert, "--no-reflogs": inert, "--root": inert,
	"--tags": inert, "--cache": inert,
	"--dangling": inert, "--no-dangling": inert,
	"--connectivity-only": inert,
	"-v":                  inert, "--verbose": inert,
	"--progress": inert, "--no-progress": inert,
})

// gitStashSchema: the LISTING form `git stash list [<log-options>]` plus the
// ONE stash-modifying form the pn-workspace-rules skills instruct, `git stash
// push [-u|--include-untracked] [-m <literal>]` (git help stash; pg2-y9xc6).
// pop/apply/drop/clear/branch/show/create/store and the bare `git stash [-u]`
// shorthand are NOT modeled and stay abstain: the agent rule R3 forbids
// stashing the canonical clone on the agent's own initiative, and only the
// push form is skill-instructed (pn-workspace-sync: `git -C <path> stash push
// -u -m "<unique-tag>"`) and covered by the operator's pg2-cjfpy ruling.
var gitStashSchema = CommandSchema{
	Name:         "stash",
	Provenance:   "git version 2.54.0, git help stash",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"list": {
			Name:        "list",
			Provenance:  "git version 2.54.0, git help stash",
			Flags:       map[string]FlagSpec{},
			Positionals: PositionalSpec{Rest: Literal},
			ImplicitEffects: []ImplicitEffect{
				{Role: PathRead, Target: ".git"},
			},
			Stdin:        StdinNever,
			Stdout:       StdoutMetadata,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"push": gitStashPushSchema,
	},
}

// gitStashPushSchema: `git stash push [-u | --include-untracked] [-m <msg>]`
// (git help stash) — exactly those flags. The stash moves tracked (and with
// -u, untracked) changes out of the working tree into a stash commit
// recoverable through refs/stash, which the implicit PathModify of "." (the
// working tree) and ".git" (the stash ref and objects) declares. Everything
// else is deliberately unmodeled so it abstains (ADR 0075 R5, approve only
// when sure): -k/--keep-index, -a/--all, -p/--patch, -q, -S/--staged and
// every other flag are unknown flags (insufficient); any pathspec positional
// (`-- <path>...`, which limits what is stashed) is Unmodeled; and -m takes
// only a closed-shape literal (allowedLiteralSets["git-stash-message"]) — a
// runtime expansion, an empty value or a `-`-prefixed value is insufficient.
var gitStashPushSchema = CommandSchema{
	Name:       "push",
	Provenance: "git version 2.54.0, git help stash",
	Flags: map[string]FlagSpec{
		"-u": inert, "--include-untracked": inert,
		"-m":        {Arity: ArityOne, Operand: AllowedLiteral("git-stash-message")},
		"--message": {Arity: ArityOne, Operand: AllowedLiteral("git-stash-message")},
	},
	Positionals: PositionalSpec{Rest: Unmodeled},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: "."},
		{Role: PathModify, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitFetchSchema: `git fetch [-q] [-p] [-t] [-a] [--depth <n>] [<remote>
// [<refspec>...]]` (git help fetch). The leading positional names the remote
// (KindRemote, Operation "fetch"): data flows INTO the clone's own refs and
// object store, and no flag modeled here runs a program (--upload-pack /
// --recurse-submodules / --server-option are unmodeled → abstain).
// effectpolicy.RemoteMutation permits "fetch" only for a plain remote NAME;
// a URL or path, and the dynamic default remote of a bare `git fetch`, are
// Unknown. The refspec positionals are Literal.
var gitFetchSchema = CommandSchema{
	Name:       "fetch",
	Provenance: "git version 2.54.0, git help fetch",
	Flags: map[string]FlagSpec{
		"-q": inert, "--quiet": inert,
		"-v": inert, "--verbose": inert,
		"-p": inert, "--prune": inert,
		"-t": inert, "--tags": inert, "--no-tags": inert,
		"-a": inert, "--append": inert,
		"--all":       inert,
		"--depth":     literal1,
		"--unshallow": inert,
		"--atomic":    inert,
		// `git fetch -h`: "-u, --[no-]update-head-ok" lifts only git's guard
		// against fetching into the checked-out branch; the fetch still only
		// writes the clone's own refs.
		"-u": inert, "--update-head-ok": inert,
	},
	Positionals: PositionalSpec{
		Leading:         []OperandRole{Remote("fetch")},
		LeadingOptional: true,
		Rest:            Literal,
	},
	ImplicitEffects: []ImplicitEffect{
		// A bare fetch uses the repository's own configured default remote
		// (operator ruling, agent session 59874cef, 2026-12-26: approve
		// everywhere). --all fans out to every remote and stays a runtime
		// expansion (abstain).
		{Role: Remote("fetch"), Target: "<default-remote>", Dynamic: true, WhenNoPositionals: true, UnlessFlags: []string{"--all"}},
		{Role: Remote("fetch"), Target: "<all-remotes>", Dynamic: true, WhenNoPositionals: true, WhenFlags: []string{"--all"}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutNone,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitRebaseSchema: `git rebase [--continue | --abort | --skip | --quit]
// [--autostash] [--onto <newbase>] [<upstream> [<branch>]]` (git help
// rebase) — the scripted landing step `git -c rerere.enabled=false -C <wt>
// rebase <primary>` and its recovery verbs. It rewrites the CURRENT branch
// and its working tree, which the implicit PathModify of "." and ".git"
// states (the same access class git commit/merge get). -i/--interactive
// (opens an editor), -x/--exec (runs commands), --no-verify and the
// strategy options are unmodeled → abstain. Positionals are revisions.
var gitRebaseSchema = CommandSchema{
	Name:       "rebase",
	Provenance: "git version 2.54.0, git help rebase",
	Flags: map[string]FlagSpec{
		"--continue": inert, "--abort": inert, "--skip": inert, "--quit": inert,
		"--autostash": inert, "--no-autostash": inert,
		"--onto": literal1,
		"--root": inert,
		"-q":     inert, "--quiet": inert,
		"-v": inert, "--verbose": inert,
		"--reapply-cherry-picks": inert, "--no-reapply-cherry-picks": inert,
		"--keep-base": inert,
	},
	Positionals: PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: "."},
		{Role: PathModify, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitMergeSchema: ONLY the fast-forward form — `git merge --ff-only
// <commit>` (git help merge): the landing step `git -C <canonical clone>
// merge --ff-only <feature branch>` and the post-push catch-up. The
// positional is Unmodeled unless --ff-only appeared (the gitBranchSchema
// RestOverride trick), so a plain `git merge x` (which may create a merge
// commit and open an editor) abstains; --ff-only cannot create a commit. The
// implicit PathModify of "." and ".git" states the working-tree and ref
// update.
var gitMergeSchema = CommandSchema{
	Name:       "merge",
	Provenance: "git version 2.54.0, git help merge",
	Flags: map[string]FlagSpec{
		"--ff-only": inert,
		"-q":        inert, "--quiet": inert,
		"-v": inert, "--verbose": inert,
		"--no-stat": inert,
	},
	Positionals: PositionalSpec{
		Rest:         Unmodeled,
		RestOverride: RestOverride{Flags: []string{"--ff-only"}, Role: Literal},
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: "."},
		{Role: PathModify, Target: ".git"},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutMetadata,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// gitCheckoutSchema: ONLY the path-restore form — `git checkout [--theirs |
// --ours] -- <path>...` (git help checkout): resolving a flake.lock rebase
// conflict, or discarding an experimental change to named files. The
// literal `--` is modeled as a (registered, inert) FLAG with EndOfOptions off
// so that its presence is observable: RestOverride then turns the positionals
// into PathModify ONLY when `--` appeared, and a branch switch (`git
// checkout main`, no `--`) stays Unmodeled → abstain (R3: the agent does not
// move the canonical clone off its branch). After `--`, a `-`-prefixed path
// is parsed as an unknown flag and abstains — fail closed.
var gitCheckoutSchema = CommandSchema{
	Name:       "checkout",
	Provenance: "git version 2.54.0, git help checkout",
	Flags: map[string]FlagSpec{
		"--":       inert,
		"--theirs": inert, "--ours": inert,
		// `-b <new>` creates a branch at HEAD and switches to it (operator
		// ruling, agent session 59874cef, 2026-12-26: approve except on the
		// canonical clone's primary branch). `-B`, a start-point and `-t`
		// stay unmodeled and abstain.
		"-b": literal1,
	},
	Positionals: PositionalSpec{
		Rest:         Unmodeled,
		RestOverride: RestOverride{Flags: []string{"--"}, Role: PathModify},
	},
	ImplicitEffects: []ImplicitEffect{
		{Role: PathModify, Target: ".git", RefMoving: true, WhenFlags: []string{"-b"}},
	},
	Stdin:       StdinNever,
	Stdout:      StdoutNone,
	UnknownFlag: UnknownFlagInsufficient,
	// EndOfOptions is deliberately false: see the doc comment.
}

// gitExtendedSubcommands are merged into gitSchema.Subcommands (registry.go).
func gitExtendedSubcommands() map[string]CommandSchema {
	m := gitReadonlySubcommands()
	for k, v := range map[string]CommandSchema{
		"merge-base":   gitMergeBaseSchema,
		"cherry":       gitCherrySchema,
		"range-diff":   gitRangeDiffSchema,
		"ls-tree":      gitLsTreeSchema,
		"ls-files":     gitLsFilesSchema,
		"grep":         gitGrepSchema,
		"symbolic-ref": gitSymbolicRefSchema,
		"remote":       gitRemoteSchema,
		"ls-remote":    gitLsRemoteSchema,
		"reflog":       gitReflogSchema,
		"fsck":         gitFsckSchema,
		"stash":        gitStashSchema,
		"fetch":        gitFetchSchema,
		"rebase":       gitRebaseSchema,
		"merge":        gitMergeSchema,
		"checkout":     gitCheckoutSchema,
	} {
		m[k] = v
	}
	return m
}

// withGitExtensions merges gitExtendedSubcommands into the base table; a name
// present in both is a programming error and panics at init so it cannot ship.
func withGitExtensions(base map[string]CommandSchema) map[string]CommandSchema {
	for name, sub := range gitExtendedSubcommands() {
		if _, dup := base[name]; dup {
			panic("cmddesc: git subcommand " + name + " defined in both registry.go and registry_git_ext.go")
		}
		base[name] = sub
	}
	return base
}
