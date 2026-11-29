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
		"view": ghReadVerb("issue", "view", ghJSONFlags, []string{"-c", "--comments"}),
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

// ghAPISchema: `gh api <endpoint>` as a GET read. The method flag -X/--method,
// the body flags -f/-F/--raw-field/--field and --input, --hostname (another
// host) and --verbose (prints request headers) are absent, so any of them is an
// unknown flag and abstains: a request body or a non-GET method is never
// approved by this schema. A GraphQL call needs -f/-F to carry a query, so it
// abstains too.
var ghAPISchema = CommandSchema{
	Name:       "api",
	Provenance: "gh api --help (gh 2.105.0), this host 2026-11-28",
	Flags: map[string]FlagSpec{
		"-q": literal1, "--jq": literal1, "-t": literal1, "--template": literal1,
		"-H": literal1, "--header": literal1, "--cache": literal1, "-p": literal1, "--preview": literal1,
		"-i": inert, "--include": inert, "--paginate": inert, "--slurp": inert, "--silent": inert,
		"--help": inert,
	},
	Positionals:     PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "github"}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// pgWiFlowRecordVerdict is the pg-wi-flow record-verdict verb: its --json flag names a file to
// read (or "-" for standard input).
func pgWiFlowRecordVerdict() CommandSchema {
	s := pgWiFlowVerb("record-verdict", true, []string{"--concern"}, nil)
	s.Flags["--json"] = FlagSpec{Arity: ArityOne, Operand: PathRead}
	return s
}
