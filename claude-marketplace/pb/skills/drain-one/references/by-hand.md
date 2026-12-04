# drain-one reference: by-hand fallbacks

Read in full ONLY when a `pb drain` verb that `SKILL.md` names is missing from this machine's `pb` or errors, and you must do the same read by hand. `ID`, `<work-branch>` and the release policy are defined in `SKILL.md`. Bead JSON reads follow rule J-1: unwrap `.data` when the output is an object that has it, else the bare array.

## Precondition (instead of `pb drain show`)

The bead MUST be `in_progress` with the assignee equal to the actor; otherwise change NOTHING and return `not-mine`:

```bash
bd show <id> --json | jq -r '(if type=="object" and has("data") then .data else . end)[0] | "\(.status) \(.assignee)"'
```

## Container probe (instead of `pb drain show --probe`)

Run both checks, in this order, on a claimed bead that is not of type `epic`; the probe is READ-ONLY:

1. Container-note check: the bead's `notes` contain "Do NOT claim this container bead for direct work" or start with `[container note`.
2. Children-existence probe, only when check 1 did not match (a decomposed parent was never marked). `--status all` is load-bearing, since a closed child still proves the bead was decomposed. A non-empty result means the bead has children and is a container:

```bash
bd list --parent <id> --status all -n 0 --json
```

## UNDERSTAND projection (instead of `pb drain show`)

Prints every comment untruncated and only the LENGTH of the design. Plain `bd show <id>` prints a COMMENTS section, but `bd show <id> --json` omits them, so `--include-comments` is required with `--json`. When the description, acceptance criteria and notes do not settle the target repos, single versus multi repo, or whether a check needs the change live, read `.design` too with one more projected read of the same `--json` output.

```bash
bd show <id> --json --include-comments | jq -r '(if type=="object" and has("data") then .data else . end)[0] | "\(.id) [\(.issue_type)] \(.status) P\(.priority) \(.title)\nlabels: \(.labels // [] | join(", "))\ndeps: \(.dependencies // [] | map("\(.dependency_type) \(.id)") | join(", "))\ndesign: \(if (.design // "") == "" then "none" else "present, \(.design | length) chars" end)\n\nDESCRIPTION\n\(.description // "")\n\nACCEPTANCE CRITERIA\n\(.acceptance_criteria // "")\n\nNOTES\n\(.notes // "")\n\nCOMMENTS (\(.comments // [] | length))", (.comments // [] | .[] | "--- \(.created_at) \(.author)\n\(.text)")'
```

## Stamp reads (instead of `pb drain stamp-check` and `pb drain stamp-refuse`)

**Curated-packet check (first action of step 4):**
`bd show <id> --json | jq -c '(if type=="object" and has("data") then .data else . end)[0].metadata.pd_curated_rev'`.
A non-null result means a `plan-decompose` work packet (take the CURATED PATH in `delegate-curated.md`); `null` means uncurated.

A stamp refusal is the implementer's report saying its stamp check refused the packet, or your own two metadata reads (`bd show <id> --json | jq -c '(if type=="object" and has("data") then .data else . end)[0] | {parent, metadata}'`, then the same `.metadata` read on that parent, the docket; never a design read) finding `pd_curated_rev` different from the docket's `pd_rev` (compare as numbers), `pd_stale` set, or a malformed stamp. The release is then the three steps of STAMP REFUSAL in `delegate-curated.md`, done by hand: `pb drain reclaim`, one deferred release that also clears the assignee, and the docket comment.
