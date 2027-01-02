# pg-wi-flow

Bead-workflow CLI framework: query/list/reserve/claim/release work items, render their working
context, annotate/record-verdict/advance/create-child/merge/close them, and escalate/resolve
attention-axis blockers -- driven by a two-layer JSON config and the built-in null workflow
(one stage, work: entry AND closing, concerns: `[]`) until a real workflow is configured.

This package (bead tc-q25wo, docket tc-9ddu3.1) ships two components: the `pg-wi-flow` CLI itself
and `pg-wi-flow-identity`, a `claude-extended-tool-approver` input processor. See
`packages/pg-wi-flow/pg-wi-flow-identity/pg-wi-flow-identity.md` for the identity processor's own
tldr page; this README covers the CLI.

## Verb surface

Every verb routes its `bd` calls through `lib/tracker.bash` (the Adapter -- the only file in this
package that invokes `bd`), and composes its actor via `lib/actor.bash` (`$PG_WI_FLOW_IDENT-<stage>`
inside Claude Code; an explicit `--actor` override only outside it).

### Read / reservation core (tc-9ddu3.1.1)

- **`query [--stage S]... [--attended]`** -- print the fully built `bd` filter set for the
  requested query shape, one flag/value per line.
- **`list [--stage S]... [--attended] [--questions] [--unpooled] [--stale --days N | --stale --reserved-hours H]`**
  -- print (as a JSON array) the items the query would admit, or one of the special
  `--unpooled`/`--stale` views. Each row of the first form carries `wi_class` (see "What is a
  container"). A container row also carries `wi_open_children`, and `wi_waiting`: true when none of
  its open children is ready, so `next` skips it.
- **`next [--stage S]...`** -- reserve the next claimable item (leaf, or a container's descent
  per the state model), printing `ID STAGE WORKFLOW` or `none`.
- **`claim ID`** -- transfer a reservation to the caller's identity, printing
  `ID STAGE WORKFLOW` followed by the full assembled prompt.
- **`release ID`** -- release `ID`, clearing the assignee in the same call as the status change.

### What is a container

An item with children, open or closed, is a container (`WI_CLASS=container`), whether or not it
carries the `container` label: an epic that predates this CLI is never relabeled. `next` treats it
like this:

- Open children: `next` descends to the highest-ranked ready descendant. When none is ready
  (blocked, deferred, or excluded by label), the container is skipped.
- Children, all closed: the container itself is reserved at its workflow's closing stage, whose
  instructions (`stages/learn.md`) check every acceptance criterion before the close. A
  `--stage`-restricted `next` does this only when the closing stage was asked for.
- No children: an epic is undecomposed work and is reserved as an ordinary item. Two labels change
  that: an item labeled `container` counts as finished, and an epic labeled `docket` (config key
  `labels.docket`) is skipped, because plan-decompose writes its children.

A task labeled `phase-trigger` (config key `labels.phase_trigger`) has `WI_CLASS=phase-trigger`: the
dispatcher hands it to `plan-decompose:phase-decomposer` and no worker grooms it.

An item labeled `human` is the thing the operator is asked about, so it is never descended into,
even when it has children. `next --id ID` reserves `ID` itself only when `ID` is ready.

### Render engine (tc-9ddu3.1.2)

- **`context [--render] ID [--role reviewer --concern C | --role researcher --gap G]`** --
  classify `ID` and resolve its kind/instructions/checklist/concerns/duplicates/applicable
  docs/lessons/premise/siblings/workflow. Without `--render`, prints `WI_*` lines; with
  `--render`, prints the fully assembled prompt.
- **`explain ID`** -- classification, stage, workflow, kind, component, premise state, open
  questions, round count, and the current holder.
- **`history ID`** -- the verdict and round trail (every `wi_verdict_r<round>_<concern>` record, with its round).
- **`duplicates ID`** -- title/key-term duplicate candidates plus same-component related
  candidates.
- **`docs ID`** -- the applicable-docs candidate search on its own.

### Item-content and stage-transition write verbs (tc-9ddu3.1.3)

- **`annotate ID [--kind K] [--component C] [--premise P] [--acceptance T] [--append-description T] [--append-notes T] [--design T]`**
  -- the only way to write item content; flags are combinable in one call.
- **`record-verdict ID --concern C --json <file|->`** -- run by a reviewer leaf; records `C`'s
  verdict for the current round in item metadata. Stdin allowed via `-`.
- **`round ID`** -- reads every verdict recorded for the current round, merges them, increments
  the round counter, and prints the merged verdict (`ready`, `gaps`, `blocked`, `duplicate ID`, or
  `related IDs`) plus `WI_MUST_ESCALATE=true` when the counter reaches `iteration_bound` without
  `ready`.
- **`advance ID --to STAGE [--reason TEXT]`** -- validates the target stage exists in `ID`'s
  workflow (a move to a lower-order stage requires `--reason`), swaps the stage label, and adds
  the container label if `ID` has any children, then releases this session's claim on `ID` (assignee cleared, status open) so `next` can hand it to the new stage's worker; a claim held by another session is left alone. Never creates a land bead.
- **`create-child PARENT --title T [--kind K] [--stage S] [--blocked-by ID]... [--description T]`**
  -- new child at the workflow's entry stage (or `--stage`, validated against the child's
  inherited workflow). `PARENT` gains the container label in the same call and stays open. Each
  `--blocked-by` adds a blocking edge from the child to `ID` (repeatable).
- **`merge ID... --into SURVIVOR`** -- closes each listed `ID` as a duplicate of `SURVIVOR` with
  related links; `SURVIVOR` gets a note listing the merged symptoms.
- **`close ID --reason TEXT [--trace "BULLET=DISPOSITION"]...`** -- closes `ID`. With `--trace`,
  refuses unless every bullet parsed from `ID`'s description has a disposition (an existing id, a
  plain label, or `filed:TITLE` to file a new entry-stage item). A plain close (no `--trace`) of a
  `kind:pointer` item that has bullets is refused, naming the bullets and pointing at `--trace`.
- **`close-duplicate ID --of OF`** -- refuses unless `ID` is newer than `OF` and `OF` is open on a
  fresh read; adds a related link.

### Attention-axis write verbs (tc-9ddu3.1.4)

- **`escalate ID [--question T --trigger t]...`** -- with `--question`/`--trigger` pairs: `ID` is
  the blocked work item. Computes a fingerprint per pair; reuses an OPEN question already carrying
  it (blocking edge added, nothing created) or creates a new question (labeled
  `question`+`escalated`+the trigger) that blocks `ID` through a real `blocks` edge. The question is
  NOT a bd child of `ID` (bd 1.3.1 refuses a parent blocked by its own child); its
  `originating_item` metadata names `ID` and is followed wherever the question's parent is needed
  (stage, workflow, `WI_PARENT`, `WI_SIBLINGS`). `WI_QUESTIONS` lists the open questions blocking an
  item. With no `--question` at all: `ID` must already be a
  question -- bumps it from `escalated` to `human` + `attention` in one update (the resolver could not
  settle it; bead `pg2-ikkpk`, vocabulary in nix-agent-support `docs/guides/bead-label-vocabulary.md`;
  the label names come from the workflow config's `labels.human`/`labels.attention`/`labels.escalated`).
- **`resolve ID (--decision D --rationale R | --answer A | --abandon --reason-code r | --defer d)`**
  -- exactly one outcome. `--decision`/`--answer` record and close (the parent resumes);
  `--decision`, `--answer` and `--abandon` refuse a `q:intent` question unless the actor's role is
  `main` (`--defer` settles nothing and is unguarded). `--abandon
--reason-code <moot-premise|superseded|wont-do|duplicate>` records and closes; `moot-premise` also
  files a groom-stage follow-up; if this was the parent's last open blocker, the parent is closed
  too. `--defer` defers. A legacy `human` item (not a question) is accepted too: `--answer` appends
  to notes, removes `human`, releases; `--abandon` closes; `--defer` defers.

### Global options (before `COMMAND`)

- **`--actor NAME`** -- explicit actor override. Accepted ONLY outside Claude Code (refused when
  `PG_WI_FLOW_IDENT` is already set -- inside Claude Code the actor always composes from
  `PG_WI_FLOW_IDENT` plus the item's stage).
- **`-h, --help`** -- show the help message.
- **`-v, --version`** -- show version information.

`pg-wi-flow --help` is the authoritative, always-current copy of this surface; this README exists
for browsing without a checkout.

## Configuration

Two-layer JSON config, machine layer deep-merged under a repo layer (repo wins):
`$XDG_CONFIG_HOME/pg-wi-flow/config.json`, then `<repo>/.claude/wi-flow/config.json`. See
`packages/pg-wi-flow/data/README.md` for the `paths.defaults` plugin-data-root contract, and
`packages/pg-wi-flow/lib/config.bash` for the loader itself.
