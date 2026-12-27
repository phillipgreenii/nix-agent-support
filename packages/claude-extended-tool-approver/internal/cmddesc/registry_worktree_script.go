package cmddesc

// worktreeScriptSchema: a repository's own `bin/worktree create ...` script
// (the ZR monorepo ships one), which creates a git worktree. Only the verb that
// creates one is modeled: every other `worktree <verb>` stays unmodeled and
// abstains. Its flags and operands are not modeled either (UnknownFlagInert,
// positionals are literals): what matters is the one implicit effect, the
// worktree-creating write to the repository's git dir, which
// effectpolicy.PgGwmWorktree judges exactly like `git worktree add` (a
// repository pg-gwm manages must lease its worktrees through pg-gwm). The
// effect's target is resolved from the working directory like git's own, so the
// repository is the one enclosing it.
var worktreeScriptSchema = CommandSchema{
	Name:         "worktree",
	Provenance:   "a repository's own bin/worktree script (worktree create); the verb is recorded by the operator's pg-gwm worktree rule (R-4), flags are not modeled",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"create": {
			Name:        "create",
			Provenance:  "a repository's own bin/worktree script (worktree create); the verb is recorded by the operator's pg-gwm worktree rule (R-4), flags are not modeled",
			Flags:       map[string]FlagSpec{},
			Positionals: PositionalSpec{Rest: Literal},
			ImplicitEffects: []ImplicitEffect{
				{Role: PathModify, Target: ".git/worktrees", WorktreeCreating: true},
			},
			Stdin:        StdinNever,
			Stdout:       StdoutMetadata,
			UnknownFlag:  UnknownFlagInert,
			EndOfOptions: true,
		},
	},
}
