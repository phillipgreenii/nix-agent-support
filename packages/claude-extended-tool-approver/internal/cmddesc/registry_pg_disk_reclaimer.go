package cmddesc

// pg-disk-reclaimer (packages/pg-disk-reclaimer): the registry-driven disk
// reclaim CLI. Source: packages/pg-disk-reclaimer/pg-disk-reclaimer/
// pg-disk-reclaimer.bash (cmd_list, cmd_reclaim, the go-cache and auto
// subcommands) and its tldr page.
//
// Global agent rule C-3 says an agent "runs pg-disk-reclaimer reclaim only as a
// dry run with explicit item ids". This schema implements that rule; it adds no
// new grant. Only the read-only forms are modeled:
//
//	list [--aggressiveness N] [-v|--verbose]
//	reclaim [--aggressiveness N] [-v|--verbose] <item-id>...   (dry run, the default)
//	-h/--help
//
// Everything that can delete stays unmodeled, so it is insufficient and
// abstains: `--apply` (and the `--yes`/`--no` answers that only exist under
// it) is not a declared flag of `reclaim`, so it is an unknown flag in ANY
// argument position; `go-cache-trim`, `go-cache-wipe`, `auto`, `validate` and
// every other verb have no entry at all.
//
// Decision (a bare `reclaim --aggressiveness N` with no item ids): NOT
// approved. MinRest is 1 on reclaim. Reasons: (1) C-3 says "explicit item
// ids"; (2) a bare dry run executes every qualifying registry item's own
// display/size command (the whole machine, slow du and git scans), and the
// approver cannot see which commands those are; naming the ids (from `list`)
// bounds the dry run to what the agent chose; (3) the cost of abstaining is one
// extra `list` call. The live-hook rule (internal/rules/pgdiskreclaimer)
// makes the same decision. EndOfOptions is false so a `--` cannot smuggle a
// flag-shaped token in as an item id.

var pgDiskReclaimerSchema = func() CommandSchema {
	verb := func(name string, flags map[string]FlagSpec, pos PositionalSpec) CommandSchema {
		return CommandSchema{
			Name:        name,
			Provenance:  "packages/pg-disk-reclaimer/pg-disk-reclaimer/pg-disk-reclaimer.bash cmd_" + name + " and pg-disk-reclaimer.md, this repo 2026-12-07",
			Flags:       mergeFlags(map[string]FlagSpec{"-h": inert, "--help": inert}, flags),
			Positionals: pos,
			Stdin:       StdinNever,
			Stdout:      StdoutContent,
			UnknownFlag: UnknownFlagInsufficient,
		}
	}
	common := map[string]FlagSpec{"--aggressiveness": literal1, "-v": inert, "--verbose": inert}
	return CommandSchema{
		Name:        "pg-disk-reclaimer",
		Provenance:  "packages/pg-disk-reclaimer/pg-disk-reclaimer/pg-disk-reclaimer.md, this repo 2026-12-07",
		Flags:       map[string]FlagSpec{"-h": inert, "--help": inert},
		UnknownFlag: UnknownFlagInsufficient,
		Subcommands: map[string]CommandSchema{
			"list": verb("list", common, PositionalSpec{}),
			"reclaim": verb("reclaim", common, PositionalSpec{
				// One leading item id is required (the bare-reclaim decision above),
				// unless a help flag was seen.
				Leading:               []OperandRole{Literal},
				LeadingSkippedByFlags: []string{"-h", "--help"},
				Rest:                  Literal,
			}),
		},
	}
}()

// pgDiskReclaimerToolSchemas lists the schemas this file contributes to DefaultRegistry.
func pgDiskReclaimerToolSchemas() []CommandSchema {
	return []CommandSchema{pgDiskReclaimerSchema}
}
