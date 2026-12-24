package cmddesc

// Workflow-tool schemas added by the workflow-tools spec packet: the read-only
// `gh` verbs that fetch GitHub data (issue view|list, release list|view, search,
// api GET), `pn workspace build --wait`, and the pg-wi-flow write verbs the
// bead workflow instructs (record-verdict, annotate, advance, create-child,
// close). Every schema here states FACTS (flags, operands, effects); verdicts
// come from the engine policies.

// ghReadVerb builds a `gh <resource> <name>` verb whose whole effect is a read
// of GitHub data. valueFlags take a literal value, boolFlags are inert. The
// browser flags (-w/--web) are deliberately absent, so a browser launch stays
// an unknown flag and abstains.
func ghReadVerb(resource, name string, valueFlags, boolFlags []string) CommandSchema {
	flags := map[string]FlagSpec{"-R": literal1, "--repo": literal1, "--help": inert}
	for _, f := range valueFlags {
		flags[f] = literal1
	}
	for _, f := range boolFlags {
		flags[f] = inert
	}
	return CommandSchema{
		Name:            name,
		Provenance:      "gh " + resource + " " + name + " --help (gh 2.105.0), this host 2026-11-28",
		Flags:           flags,
		Positionals:     PositionalSpec{Rest: Literal},
		ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "github"}},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// ghSearchReposVerb is `gh search repos`. Unlike its sibling search leaves it has no -R/--repo
// flag (gh 2.105.0 rejects it as an unknown flag), so the shared ghReadVerb repo flags are removed.
func ghSearchReposVerb() CommandSchema {
	s := ghReadVerb("search", "repos", append([]string{
		"--owner", "--language", "-L", "--limit", "--sort", "--order", "--topic", "--stars",
	}, ghJSONFlags...), nil)
	delete(s.Flags, "-R")
	delete(s.Flags, "--repo")
	return s
}

var ghJSONFlags = []string{"--json", "-q", "--jq", "-t", "--template"}

// ghIssueSchema: `gh issue view|list` (read-only).
var ghIssueSchema = CommandSchema{
	Name:         "issue",
	Provenance:   "gh issue --help (gh 2.105.0), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"-R": literal1, "--repo": literal1, "--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"view":   ghReadVerb("issue", "view", ghJSONFlags, []string{"-c", "--comments"}),
		"status": ghReadVerb("issue", "status", ghJSONFlags, nil),
		"list": ghReadVerb("issue", "list", append([]string{
			"-a", "--assignee", "-A", "--author", "-l", "--label", "-L", "--limit", "--mention",
			"-m", "--milestone", "-S", "--search", "-s", "--state", "--type", "--app",
		}, ghJSONFlags...), nil),
	},
}

// ghReleaseSchema: `gh release list|view` (read-only).
var ghReleaseSchema = CommandSchema{
	Name:         "release",
	Provenance:   "gh release --help (gh 2.105.0), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"-R": literal1, "--repo": literal1, "--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"list": ghReadVerb("release", "list", append([]string{"-L", "--limit", "-O", "--order"}, ghJSONFlags...),
			[]string{"--exclude-drafts", "--exclude-pre-releases"}),
		"view": ghReadVerb("release", "view", ghJSONFlags, nil),
	},
}

// ghSearchSchema: `gh search code|issues|prs|repos|commits` (read-only).
var ghSearchSchema = CommandSchema{
	Name:         "search",
	Provenance:   "gh search --help (gh 2.105.0), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"--help": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"code": ghReadVerb("search", "code", append([]string{
			"--extension", "--filename", "--language", "-L", "--limit", "--match", "--owner", "--size",
		}, ghJSONFlags...), nil),
		"issues": ghReadVerb("search", "issues", append([]string{
			"--author", "--assignee", "--label", "-L", "--limit", "--state", "--owner", "--language",
			"--match", "--sort", "--order",
		}, ghJSONFlags...), nil),
		"prs": ghReadVerb("search", "prs", append([]string{
			"--author", "--assignee", "--label", "-L", "--limit", "--state", "--owner", "--language",
			"--match", "--sort", "--order", "--base", "--head",
		}, ghJSONFlags...), nil),
		"repos": ghSearchReposVerb(),
		"commits": ghReadVerb("search", "commits", append([]string{
			"--author", "--committer", "-L", "--limit", "--owner", "--sort", "--order",
		}, ghJSONFlags...), nil),
	},
}

// ghAPISchema: `gh api <endpoint>`. Whether the request reads or writes depends
// on its method, its parameters and (for `graphql`) its document, so the
// "gh-api" interpreter (interpreter_ghapi.go) classifies it and emits the one
// remote effect itself: a GET/HEAD, or a GraphQL document that only holds
// queries, is a "read" of github; anything else (`-X POST`, `-f`/`-F` without an
// explicit GET, `--input`, a mutation) is "mutate", which abstains. Flags from
// `gh api --help` (gh 2.108.0): -X/--method, -f/--raw-field, -F/--field and
// --input are modeled so a write is RECOGNISED as one; --hostname selects the
// GitHub host. --verbose (prints request headers, which can carry the token)
// and --allow-escape-sequences stay unmodeled and abstain.
var ghAPISchema = CommandSchema{
	Name:        "api",
	Provenance:  "gh api --help (gh 2.108.0), this host 2026-12-24",
	Interpreter: "gh-api",
	Flags: map[string]FlagSpec{
		"-q": literal1, "--jq": literal1, "-t": literal1, "--template": literal1,
		"-H": literal1, "--header": literal1, "--cache": literal1, "-p": literal1, "--preview": literal1,
		"--hostname": literal1,
		"-X":         literal1, "--method": literal1,
		"-f": literal1, "--raw-field": literal1, "-F": literal1, "--field": literal1,
		"--input": {Arity: ArityOne, Operand: PathRead},
		"-i":      {Arity: ArityBool}, "--include": {Arity: ArityBool},
		"--paginate": {Arity: ArityBool}, "--slurp": {Arity: ArityBool}, "--silent": {Arity: ArityBool},
		"--help": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ghBoolFlags converts the named flags of a gh verb to ArityBool: gh help
// prints every boolean flag as `--flag[=true|false]`, so each accepts an
// explicit glued value.
func ghBoolFlags(s CommandSchema, names ...string) CommandSchema {
	for _, n := range names {
		s.Flags[n] = FlagSpec{Arity: ArityBool}
	}
	return s
}

// ghRunSchema: `gh run list|view|rerun` (gh run --help). list and view are
// reads of GitHub Actions data; the browser flag (view -w/--web), the log
// downloads and watch/cancel/delete/download are not modeled. rerun re-triggers
// an existing run ("Rerun an entire run, only failed jobs, or a specific job"):
// the "run-rerun" operation, which NO policy permits, so it abstains: the legacy
// gh rule approved a rerun only after a live check that the run belongs to the
// current branch, which the engine cannot make, and approving any branch's rerun
// is a policy widening nobody has ruled on. The flags stay modeled so the
// abstention is a policy one and a later ruling needs only a policy change.
var ghRunSchema = func() CommandSchema {
	list := ghBoolFlags(ghReadVerb("run", "list", append([]string{
		"-b", "--branch", "-c", "--commit", "--created", "-e", "--event", "-L", "--limit",
		"-s", "--status", "-u", "--user", "-w", "--workflow",
	}, ghJSONFlags...), nil), "-a", "--all")
	view := ghBoolFlags(ghReadVerb("run", "view", append([]string{"-a", "--attempt", "-j", "--job"}, ghJSONFlags...), nil),
		"--exit-status", "--log", "--log-failed", "-v", "--verbose")
	rerun := ghBoolFlags(ghReadVerb("run", "rerun", []string{"-j", "--job"}, nil), "-d", "--debug", "--failed")
	rerun.ImplicitEffects = []ImplicitEffect{{Role: Remote("run-rerun"), Target: "github"}}
	rerun.Stdout = StdoutMetadata
	rerun.Interpreter = "gh-run-rerun"
	return CommandSchema{
		Name:         "run",
		Provenance:   "gh run --help, gh run list|view|rerun --help (gh 2.108.0), this host 2026-12-24",
		Flags:        map[string]FlagSpec{"-R": literal1, "--repo": literal1, "--help": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
		Subcommands:  map[string]CommandSchema{"list": list, "view": view, "rerun": rerun, "ls": list},
	}
}()

// ghRepoSchema: `gh repo view|list` (read-only). gh repo --help lists no
// -R/--repo for these verbs (the repository is the positional), so it is removed
// from the shared read-verb flag table; view's -w/--web (a browser) is absent.
var ghRepoSchema = func() CommandSchema {
	noRepo := func(s CommandSchema) CommandSchema {
		delete(s.Flags, "-R")
		delete(s.Flags, "--repo")
		return s
	}
	view := noRepo(ghReadVerb("repo", "view", append([]string{"-b", "--branch"}, ghJSONFlags...), nil))
	list := ghBoolFlags(noRepo(ghReadVerb("repo", "list", append([]string{
		"-l", "--language", "-L", "--limit", "--topic", "--visibility",
	}, ghJSONFlags...), nil)), "--archived", "--fork", "--no-archived", "--source")
	return CommandSchema{
		Name:         "repo",
		Provenance:   "gh repo --help, gh repo view|list --help (gh 2.108.0), this host 2026-12-24",
		Flags:        map[string]FlagSpec{"--help": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
		Subcommands:  map[string]CommandSchema{"view": view, "list": list, "ls": list},
	}
}()

// ghStatusSchema: `gh status` (gh status --help): prints the user's issues, PRs,
// review requests and mentions across GitHub. A read; -e/--exclude and -o/--org
// take a value.
var ghStatusSchema = func() CommandSchema {
	s := ghReadVerb("", "status", []string{"-e", "--exclude", "-o", "--org"}, nil)
	delete(s.Flags, "-R")
	delete(s.Flags, "--repo")
	s.Provenance = "gh status --help (gh 2.108.0), this host 2026-12-24"
	return s
}()

// pgWiFlowRecordVerdict is the pg-wi-flow record-verdict verb: its --json flag names a file to
// read (or "-" for standard input).
func pgWiFlowRecordVerdict() CommandSchema {
	s := pgWiFlowVerb("record-verdict", true, []string{"--concern"}, nil)
	s.Flags["--json"] = FlagSpec{Arity: ArityOne, Operand: PathRead}
	return s
}
