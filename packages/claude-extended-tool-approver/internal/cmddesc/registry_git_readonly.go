package cmddesc

// Read-only git query subcommands. Every schema below models only flags that
// select or format what is printed; each flag was read from this host's
// `git <subcommand> -h` (git version 2.54.0), quoted in the Provenance and the
// per-schema comment. A flag that reads a named file, reads a record list from
// stdin (--stdin, --batch*, --annotate-stdin), runs a configured helper
// (--textconv, --filters, --ext-diff) or writes (--output, --lost-found) is
// deliberately NOT modeled, so it stays an unknown flag and abstains.
//
// Positionals are revisions, refs, patterns or pathspecs, modeled Literal like
// the existing log/show/rev-parse family (registry.go); a read of the object
// store is the implicit PathRead of ".git", a read that can emit working-tree
// or blob content is the implicit PathRead of ".".

// gitMetaReadonly builds a schema whose output is history/ref metadata.
func gitMetaReadonly(name, help string, flags map[string]FlagSpec) CommandSchema {
	return CommandSchema{
		Name:        name,
		Provenance:  "git version 2.54.0, " + help,
		Flags:       flags,
		Positionals: PositionalSpec{Rest: Literal},
		ImplicitEffects: []ImplicitEffect{
			{Role: PathRead, Target: ".git"},
		},
		Stdin:        StdinNever,
		Stdout:       StdoutMetadata,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// withGitPathspecs makes a schema's positionals revisions-or-pathspecs (see
// KindGitPathspec) so a secret-named operand reaches the path policy.
func withGitPathspecs(s CommandSchema) CommandSchema {
	s.Positionals = PositionalSpec{Rest: GitPathspec}
	return s
}

// gitContentReadonly builds a schema whose output can carry file or blob
// content (the implicit read is the working tree, as for show and diff).
func gitContentReadonly(name, help string, flags map[string]FlagSpec) CommandSchema {
	s := gitMetaReadonly(name, help, flags)
	s.ImplicitEffects = []ImplicitEffect{{Role: PathRead, Target: "."}}
	s.Stdout = StdoutContent
	return s
}

// diffPlumbingFlags are the "common diff options" printed by
// `git diff-files -h` / `git diff-index -h` / `git diff-tree -h` that only
// select the output format.
func diffPlumbingFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"-z": inert, "-p": inert, "-u": inert, "--patch": inert,
		"--stat": inert, "--numstat": inert, "--name-only": inert,
		"--name-status": inert, "--full-index": inert,
		"--abbrev": literalOpt, "-R": inert, "-M": inert, "-C": inert,
		"--raw": inert, "--no-renames": inert,
	}
}

var gitBlameSchema = withGitPathspecs(gitContentReadonly("blame", "git blame -h", map[string]FlagSpec{
	"-b": inert, "-f": inert, "--show-name": inert, "-n": inert, "--show-number": inert,
	"-p": inert, "--porcelain": inert, "--line-porcelain": inert,
	"-t": inert, "-l": inert, "-s": inert, "-e": inert, "--show-email": inert, "-w": inert,
	"-L": literal1, "--root": inert, "--incremental": inert,
}))

var gitCatFileSchema = withGitPathspecs(gitContentReadonly("cat-file", "git cat-file -h", map[string]FlagSpec{
	"-e": inert, "-p": inert, "-t": inert, "-s": inert,
}))

var gitCheckAttrSchema = gitContentReadonly("check-attr", "git check-attr -h", map[string]FlagSpec{
	"-a": inert, "--all": inert, "--cached": inert,
})

var gitCheckIgnoreSchema = gitMetaReadonly("check-ignore", "git check-ignore -h", map[string]FlagSpec{
	"-q": inert, "--quiet": inert, "-v": inert, "--verbose": inert,
	"-n": inert, "--non-matching": inert, "--no-index": inert,
})

var gitCheckMailmapSchema = gitMetaReadonly("check-mailmap", "git check-mailmap -h", map[string]FlagSpec{})

var gitCheckRefFormatSchema = gitMetaReadonly("check-ref-format", "git check-ref-format -h", map[string]FlagSpec{
	"--normalize": inert, "--allow-onelevel": inert, "--refspec-pattern": inert,
})

var gitCountObjectsSchema = gitMetaReadonly("count-objects", "git count-objects -h", map[string]FlagSpec{
	"-v": inert, "--verbose": inert, "-H": inert, "--human-readable": inert,
})

var gitDescribeSchema = gitMetaReadonly("describe", "git describe -h", map[string]FlagSpec{
	"--contains": inert, "--all": inert, "--tags": inert, "--long": inert,
	"--first-parent": inert, "--abbrev": literalOpt, "--exact-match": inert,
	"--candidates": literal1, "--match": literal1, "--exclude": literal1,
	"--always": inert, "--dirty": literalOpt, "--broken": literalOpt,
})

var gitDiffFilesSchema = withGitPathspecs(gitContentReadonly("diff-files", "git diff-files -h", diffPlumbingFlags()))

var gitDiffIndexSchema = withGitPathspecs(gitContentReadonly("diff-index", "git diff-index -h", func() map[string]FlagSpec {
	f := diffPlumbingFlags()
	f["--cached"] = inert
	return f
}()))

var gitDiffTreeSchema = withGitPathspecs(gitContentReadonly("diff-tree", "git diff-tree -h", func() map[string]FlagSpec {
	f := diffPlumbingFlags()
	f["-r"] = inert
	f["-t"] = inert
	f["--no-commit-id"] = inert
	f["--root"] = inert
	return f
}()))

var gitForEachRefSchema = gitMetaReadonly("for-each-ref", "git for-each-ref -h", map[string]FlagSpec{
	"--count": literal1, "--format": literal1, "--sort": literal1,
	"--points-at": literal1, "--merged": literal1, "--no-merged": literal1,
	"--contains": literal1, "--no-contains": literal1,
	"--omit-empty": inert, "--ignore-case": inert, "--exclude": literal1,
})

var gitNameRevSchema = gitMetaReadonly("name-rev", "git name-rev -h", map[string]FlagSpec{
	"--name-only": inert, "--tags": inert, "--all": inert, "--always": inert,
	"--undefined": inert, "--refs": literal1, "--exclude": literal1,
})

// git patch-id reads a patch from stdin (usage: git patch-id [--stable |
// --unstable | --verbatim]).
var gitPatchIDSchema = func() CommandSchema {
	s := gitMetaReadonly("patch-id", "git patch-id -h", map[string]FlagSpec{
		"--stable": inert, "--unstable": inert, "--verbatim": inert,
	})
	s.Stdin = StdinAlways
	s.ImplicitEffects = nil
	return s
}()

var gitShortlogSchema = gitMetaReadonly("shortlog", "git shortlog -h", map[string]FlagSpec{
	"-c": inert, "--committer": inert, "-n": inert, "--numbered": inert,
	"-s": inert, "--summary": inert, "-e": inert, "--email": inert,
	"--group": literal1,
})

var gitShowBranchSchema = gitMetaReadonly("show-branch", "git show-branch -h", map[string]FlagSpec{
	"-a": inert, "--all": inert, "-r": inert, "--remotes": inert,
	"--list": inert, "--current": inert, "--sha1-name": inert, "--no-name": inert,
	"--merge-base": inert, "--independent": inert, "--topo-order": inert,
	"--date-order": inert, "--topics": inert, "--sparse": inert,
})

var gitShowRefSchema = gitMetaReadonly("show-ref", "git show-ref -h", map[string]FlagSpec{
	"--tags": inert, "--branches": inert, "--head": inert, "--verify": inert,
	"--exists": inert, "-d": inert, "--dereference": inert, "-s": inert,
	"--hash": literalOpt, "--abbrev": literalOpt, "-q": inert, "--quiet": inert,
})

var gitVerifyCommitSchema = gitMetaReadonly("verify-commit", "git verify-commit -h", map[string]FlagSpec{
	"-v": inert, "--verbose": inert, "--raw": inert,
})

var gitVerifyTagSchema = gitMetaReadonly("verify-tag", "git verify-tag -h", map[string]FlagSpec{
	"-v": inert, "--verbose": inert, "--raw": inert, "--format": literal1,
})

// git whatchanged is a deprecated alias for `git log --raw --no-merges`
// (git help whatchanged); it takes log's revision/pathspec positionals.
var gitWhatchangedSchema = withGitPathspecs(gitMetaReadonly("whatchanged", "git help whatchanged (usage block of git whatchanged -h)", map[string]FlagSpec{}))

func gitReadonlySubcommands() map[string]CommandSchema {
	return map[string]CommandSchema{
		"blame":            gitBlameSchema,
		"cat-file":         gitCatFileSchema,
		"check-attr":       gitCheckAttrSchema,
		"check-ignore":     gitCheckIgnoreSchema,
		"check-mailmap":    gitCheckMailmapSchema,
		"check-ref-format": gitCheckRefFormatSchema,
		"count-objects":    gitCountObjectsSchema,
		"describe":         gitDescribeSchema,
		"diff-files":       gitDiffFilesSchema,
		"diff-index":       gitDiffIndexSchema,
		"diff-tree":        gitDiffTreeSchema,
		"for-each-ref":     gitForEachRefSchema,
		"name-rev":         gitNameRevSchema,
		"patch-id":         gitPatchIDSchema,
		"shortlog":         gitShortlogSchema,
		"show-branch":      gitShowBranchSchema,
		"show-ref":         gitShowRefSchema,
		"verify-commit":    gitVerifyCommitSchema,
		"verify-tag":       gitVerifyTagSchema,
		"whatchanged":      gitWhatchangedSchema,
	}
}
