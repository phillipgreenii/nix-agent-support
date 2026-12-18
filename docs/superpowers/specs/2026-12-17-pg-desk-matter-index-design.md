# pg-desk matter: the matter as the universal work identifier, read as a progressive-disclosure index

Status: draft 4, from the matters-first design session with the operator, 2026-12-17. Draft 1 was
approved by the operator that day; draft 2 folded in a review of the rule text against the rule
conventions and a completeness, correctness and UX review against the landed code; draft 3 applied
the operator's answers to draft 2's three open questions; draft 4 applies the operator's seven
rulings from the planning session (see "Operator rulings"), which move the note from a keyed list
onto the link itself. It amends
`docs/superpowers/specs/2026-11-18-pg-desk-matter-design.md` (draft 3, ADR 0138) and the behavior
doc `docs/behavior/pg-desk/matter.md`, which wins on disagreement once the work lands. Package:
`packages/pg-desk`; skill: `claude-marketplace/pg-desk/skills/matter`; rule:
`home/programs/agent-rules/pgii-agent-rules.md` (MT-1). Public repo: no employer-specific names,
hosts or keys in code, tests, comments or docs.

## Intent

The operator tracks work as matters. Naming a matter MUST be enough for an agent to find everything
the work involves: the PRs, tracker issues, beads, threads and sub-matters it links to, and what
those link to. Naming one item MUST be enough too: the agent goes up from the item to its matters
and back down to their other items. Today the matter feature (ADR 0138) stores the links and returns
them all in one read, but nothing tells an agent which of them matter for the task in hand, and no
skill accepts a matter as its subject.

This design makes two changes:

1. **The matter read becomes an index**, in the pattern of the skill listing and of a rule pack's
   "Before you... / Read" table: one row per link or reference, each with a line that says when to
   open it, so an agent loads only what its task needs (progressive disclosure).
2. **A matter becomes a universal identifier** that every skill and command accepts without being
   changed: the always-on rule MT-1 sends the agent to the matter skill, which says what
   `matter:<n>` means wherever an item or a scope is expected.

## Operator rulings (Phillip, 2026-12-17, verbatim)

From the matters-first design session:

- "a matter is how i want to track things. ie, i should be able to refer to a matter and the agents
  will know and understand that anything related to that matter, via links or references, should be
  considered as well. similarly, if i mention a PR, then the agent should know to follow it to its
  related matters and from the matters, it should pull in any related jira issues, threads, prs, ..."
- "In order to prevent from bloating the context, i think we need some way of a matter to describe
  the linked/references entities for agents to use Progressive Disclosure from matters to know what
  to pull in."
- "while the matter will become the primary grouping concept, we should continue to use labels with
  entities which support them. we may also still need to create the stand-in beads for external
  references."
- "i would like the skills to accept matters as the primary input, but if a matter isn't specified,
  then the agent should know to map through the associated matter as needed."
- "there is a pattern for skills and rules in which there is a table/list with title,description,
  links and the agents decided to load the linked files or not. i would like to mirror that in
  theory."
- On where the when-to-open line comes from: "Lets do A + B for now." (A: a note written on the
  link; B: the item's own text as the fallback.)
- "Each link or reference can carry a note. this shouldn't limited to a fixed set. matter show
  should support depth, but should default to 1."
- "i want it to be a universal identifier, when possible. however, I don't want to have to update
  and change all skills."
- On where the identifier rule lives: "1 for sure, 3 for specific situations, perhaps. i dn't think
  drain-beads is one of those situations though. it is focused on beads." (1: an always-on rule;
  3: a `--matter` selector on a tool that picks work by script.)
- "today if i run `/drain-beads any bead which contains 'research' in the subject` works. i would
  expect `/drain-beads matter:17` to work as well as it does."
- On the note rules of draft 1: "note rule is fine".
- On draft 2's open questions (1: may a note be written on a closed matter; 2: does a note record
  who wrote it and when): "1 yes 2 yes".
- On draft 2's open question 3 (a MUST to look up an item's matters): "there shouldn't be a hard
  rule that agents must always follow or lookup related matters. If an agent needs something
  outside of what is on entity itself, then it should bring in the matter to help with a full
  context. Ie, agents should still consider following any links/references on a given entity, but
  bringin in the reference lookup from the matter seems like a good thing to have if considering
  things outside of the specific entity (which in your question was a PR)".
- Planning surfaces (daily focus, attention, My Work, the pgd Focus pane) are discussed in a
  separate design session; this design does not change them.

From the planning session, which supersede draft 3 where they differ:

1. "a matter only tracks things for which it links to. its a direct link. there wouldnt' be a note
   for pr:130 if that isn't linked directly from the matter." and "an agent could follow hops, but
   a matter will only hold links/refrences for direct connections and only notes for those."
2. "we get caught up that beads can link to a matter. that can stay, but i the way we need to think
   aobut it is optional. ie, when determing links for a matter, it should consider pulling from the
   entities and from itself. ie, a bead might link to a matter and the matter might link to the
   bead. if there is matter-> entity, then it should be checked for a note. if only
   entity->matter, then we can use the fall back for the description. if no note on matter ->
   entity, then it can use fallback."
3. "a link can only be on the entity side or the matter side or both. each side is responsible for
   managing their own fields. i would not object to an agent who sees a link/ref only on the entity
   side to also create the matter side link in order to specify fields."
4. On each matter holding its own related link (shown if either side holds one, the note on the
   holder's link, amending ADR 0138's stored-once rule with no migration): "yes".
5. On a general link contract across pg-desk and pg-connector: discuss it later in a separate
   design session; this work proceeds meanwhile.
6. On the design's standalone `note` verb: "if we don't need note subacommand, then lets continue
   without it".
7. On whether `relate` and `unrelate` write the other matter's link: "just one side each. the
   descrition on either side would be different, so we keep them separate".

## Goals, non-goals, anti-goals

Goals:

- Every link and reference a matter holds (an `includes` member, the parent, a related matter whose
  link the matter holds, an external ref) can carry a one-line note that says when to open it. A
  matter holds links and notes for direct connections only.
- `matter show` presents each row with the note the matter wrote on its own link, or, when the
  matter holds no note for the row, with a line of the item's own text, marked as such.
- MT-1 makes `matter:<n>` acceptable wherever a skill, command or brief expects an item or a scope,
  and points an agent that needs context beyond an item (after that item's own links) to the item's
  matters, as a SHOULD, never a MUST.
- The matter skill becomes the navigation protocol: read the index, open the rows the task needs,
  translate a matter named as a scope, write and correct notes as the work teaches the agent why an
  item matters.

Non-goals:

- No change to any skill or command other than the matter skill. `/drain-beads matter:17` uses the
  command's existing id-targeted path (see Rule 6).
- No `--matter` selector on any tool in this design. One MAY be added later for a tool that picks
  work by script where no agent can translate the scope; none is in scope now.
- No change to labels, stand-in beads (PR anchors, `focus-item` beads), daily focus, attention, My
  Work or the pgd Focus pane.
- No generated (model-written) summaries. A later design MAY add them on top of notes.
- No change to the depth model: `--depth 0|1` stays, default `1`.
- No general link contract across `pg-desk` and `pg-connector` in this design: it is a later,
  separate design session (ruling 5). The note fields are named (`note`, `note_by`, `note_at`) so
  that such a contract can adopt them.

Anti-goals (a failure even if it technically works):

- An agent that loads every member of a matter by default, so a large matter floods the context.
- An agent that calls `pg-desk` on every PR or ticket mention when the task needs no context beyond
  the item, or a drain whose workers each call it once per bead.
- A command named with a matter scope that runs unscoped because the matter could not be read.
- Notes that become a second, drifting copy of the links: a note lives on its link, never apart
  from it, and a note never creates or implies a link.
- An unattended agent rewording a note the operator wrote.

## Approaches considered

Where the when-to-open line comes from (chosen: A with B as the fallback):

| Option                                                         | Trade-off                                                                       |
| -------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| A. A note written on the link, stored in the matter's facts    | Closest to the skill table and per matter; someone must write and maintain it   |
| B. The item's own text (the first meaningful line of its body) | No authoring, never stale; says what the item is, not when this matter needs it |
| C. A generated summary from an agent job                       | Fresh and automatic; needs a scheduled role and model tokens, outside pg-desk   |
| D. An index table in the matter's description                  | No schema change; duplicates the links and drifts from them                     |

How skills come to accept a matter (chosen: 1; 3 reserved for later, specific cases):

| Option                                                     | Trade-off                                                                      |
| ---------------------------------------------------------- | ------------------------------------------------------------------------------ |
| 1. An always-on rule, with the detail in the matter skill  | Touches no other skill; relies on the agent translating the scope              |
| 2. A prompt hook injecting the matter's index              | Deterministic trigger; hook code, and context added to every prompt with a ref |
| 3. A `--matter` selector on tools that pick work by script | Exact; changes those tools; only needed where no agent translates the scope    |

Where a note lives (chosen: on the entry of the matter's own `links[]` or `external_refs[]`). Draft
3 kept one list of notes keyed by target, because a `note` field on a link entry could not cover
beads that join through their own metadata and child matters, which join through their own `parent`
link: those have no entry in the matter's `links[]`. The operator's rulings removed the premise. A
matter holds links and notes for direct connections only (ruling 1); a bead that points at the
matter, a child, and a related matter that holds the only link are rows the matter does not hold,
so they carry no written note and show the fallback (rulings 2 and 3). With that, a note is a field
of the thing it describes, and the keyed list has nothing left to do: it needed a "shown" rule, a
refusal remedy per target kind, hidden notes with a count and a doctor line, a `MatterTxn` that
could rebuild the read inside the write transaction, and a standalone `note` verb, all to keep a
second list in step with the links. The note on the link entry removes the possibility of a note
without a link, and removing a link removes its note. The cost is that the link entry types gain
three optional fields, and that the note is written only by a call that creates or already holds
the link.

## The design

### Notes in the facts

A `links[]` entry and an `external_refs[]` entry of the matter's facts gain three optional fields,
written with `omitempty`: `note`, `note_by` and `note_at`. A matter with no note marshals
byte-identical to today, so an older `pg-desk` still reads it until the first note is written (see
"Export and import"). A link entry reads
`{"relation": "includes", "target": {"type": "pr", "id": "acme/api#123"}, "note": "the fix; open
for review feedback", "note_by": "example-actor", "note_at": "2026-12-17T10:00:00Z"}`.

- `note` is trimmed, one line (no line break), 1 to 120 runes after trimming, counted as titles are
  (`internal/matter/facts.go`), and MUST NOT start with `~`. 120 keeps a note on one line under its
  row (see the read).
- `note_by` is who wrote the note, resolved as `create` and `close` resolve their actor (`--actor A`,
  else the configured actor; none is exit `7`), and only on a call that carries `--note`. An agent
  passes `--actor <session-id>` (see Rule 4), so a note written by the operator and one written by
  an agent can be told apart.
- `note_at` is when the note was last set, an RFC 3339 time, taken from the write's one clock
  reading. `note_by` and `note_at` are present exactly when `note` is.
- Setting a note to the text it already holds changes neither `note_by` nor `note_at`.
- Every link or ref the matter holds can carry a note: an `includes` member, the parent, a related
  matter whose link this matter holds, an external ref. The matter holds a link only for a direct
  connection (ruling 1); an agent MAY follow hops, but the matter records none.
- A row the matter does not hold carries no written note and shows the fallback: a bead joined only
  through its own `source` metadata, a child matter (it holds the `parent` link, not the parent), a
  related matter that holds the only link, a reached member and a related item.
- Targets are spelled as `matter list --member` accepts an item, plus `matter:<n>` for a related
  matter or the parent and an external ref's URL: `pr:123`, `pr:acme/api#123`, the PR's URL,
  `issue:ABC-9`, `issue:bd-a1b`, `thread:C1/1.5`, `matter:21`. Every spelling of one item resolves
  to the one stored link (`pr:123` and the PR's URL; `issue:abc-9` and `ABC-9`).

### Who writes which side

A link between a matter and an entity can be held on the entity side (a bead's `source` metadata, a
child's `parent` link), on the matter side (an entry in the matter's `links[]`), or on both. Each
side manages its own fields (ruling 3). When determining a matter's rows, the read considers both
the matter's own entries and the entities that point at it (ruling 2):

| Held by                       | Row shows                                        |
| ----------------------------- | ------------------------------------------------ |
| the matter (matter to entity) | the matter's note on its link, else the fallback |
| only the entity               | the fallback                                     |
| both                          | the matter's note on its link, else the fallback |

An agent that sees a link only on the entity side MAY create the matter side in order to set a note
(ruling 3). `add <n> <ref>` therefore writes the matter's own `includes` link for a bead whose
`source` metadata already names the matter: it reports `added`, not `already_present` as it does
today. The bead stays a member while either side holds the link, and `remove` removes only the
matter's own link; a bead that is still a member through its `source` metadata stays listed, with
the fallback.

### Related links per side

A `related` link is held by each matter that wrote it (ruling 4, amending ADR 0138's rule that it
is stored once, on the lower id; no migration, because an existing link on the lower id stays valid):

- `relate n m` writes `n`'s link to `m` when `n` holds none, even when `m` already holds one to `n`,
  and only `n` is written (ruling 7: "the descrition on either side would be different, so we keep
  them separate"). `m` must exist; its status does not matter, because it is not written (this is
  inferred from ruling 7, not a ruling itself).
- `unrelate n m` removes `n`'s link and its note and leaves `m`'s. The pair stays related while `m`
  holds a link. When `n` holds none it exits `4`; when `m` holds one the remedy is
  `matter:<m> holds the link; remove it there: pg-desk matter unrelate <m> <n>`.
- A pair is related, and both matters' reads list the other, when either side holds a link. The note
  shown on a related row is the reading matter's own, when it holds the link; otherwise the row
  shows the fallback.
- Import's cross-line check that a related pair is stored once, on the lower id, goes away. A matter
  related to itself stays a usage problem.
- `relate` and `unrelate` need only `n` open (a closed `n` is refused with `11` unless the call is
  note-only; see "Verbs").

### Verbs

The `matter` group keeps its thirteen verbs: there is no `note` verb (ruling 6). A note is written
and cleared by flags on the verbs that create or already hold the link:

- `--note <text>`, `--clear-note` and `--actor A` go on `add`, `relate` and `update`, for the one
  target the call names:
  - `add <n> <ref> --note <text>`: exactly one ref;
  - `relate <n> <m> --note <text>`: exactly one `m`; the note is stored on `n`'s link to `m`;
  - `update <n> --add-ref <url>[=<label>] --note <text>`: exactly one `--add-ref` and no `--parent`;
  - `update <n> --parent <m> --note <text>`: no `--add-ref`;
  - other change flags on `update` (`--title`, `--add-tag`) MAY go with the one target; the call is
    then not note-only (see below);
  - `--note` or `--clear-note` is a usage error (`2`, `--note applies to the one target this call
adds`) with more than one target, with none, alone on `update`, with `--no-parent`, with a
    `--remove-ref`, and `--note` with `--clear-note` is `2`. `create` has neither flag (a note is
    written on a later call). Author call: `create` takes many refs, so a single `--note` there
    would be ambiguous.
- A note is set on the call that creates the link, or on a call whose link is `already_present`, so
  a note can never be set on a target the matter does not link to. `--clear-note` on a link or ref
  that is not already present is `4` for the whole call, and the link is not added.
- Setting a note to the text it already holds is `already_present`, writes nothing and exits `0`.
  Clearing an absent note is `4` (`no note on <ref> in matter:<n>`) and writes nothing.
- `changes[]`: a note change is one entry `{ref: "note:<target ref>", result}`, `result` being
  `added`, `updated`, `removed` or `already_present`. A call with `--note` reports two entries, the
  link and the note, also when the link was `already_present`.
- `--actor` without `--note` is accepted and has no effect. `--clear-note` needs no actor.
- Every note write follows the matter write rules: the group lock, a version bump and one
  `matter_updated` record per changed matter, all-or-nothing, and the exit-code precedence `2`, else
  `4`, else `11`. One clock reading serves the whole write.
- **Closed matters.** A call with `--note` or `--clear-note` is accepted on a closed matter when it
  changes nothing but the note, that is, the link or ref is already present and no other change is
  made; anything else stays `11`. This keeps the operator's ruling that a note may be written on a
  closed matter ("1 yes"), without a verb whose only job is the exception: finished work's index can
  be corrected without reopening it, and the matter stays closed. The write bumps the version and
  appends a `matter_updated` record as on an open matter.
- **A note goes with its link.** Removing a link or ref (`remove`, `unrelate`, `update --no-parent`,
  a `--parent` change, `--remove-ref`) removes its note; there is nothing left over. A `remove` of an
  `includes` link whose item is still a member through its `source` metadata keeps the member, with
  the fallback.

### The read: the index

Each row the read lists gains `note` and `note_source`:

- `note`: the note on the matter's own link or ref for that row when one exists; else the fallback
  line, when there is one; else absent.
- `note_source`: `matter` for a written note, `item` for the fallback, absent when there is neither.

Which rows can carry a written note: a direct member the matter holds an `includes` link to, the
parent, a related matter whose link this matter holds, and an external ref. Every other row (a bead
joined only through its `source` metadata, a child, a related matter that holds the only link, a
reached member, a related item) carries the fallback only.

The fallback is the first meaningful line of the item's stored text, trimmed and cut to 120 runes
with `…`:

| Target   | Stored text                              | Fallback                                    |
| -------- | ---------------------------------------- | ------------------------------------------- |
| `pr`     | `pr_show.body`                           | its first meaningful line                   |
| `issue`  | `issue_show.description` (may be absent) | its first meaningful line; none when absent |
| `thread` | `thread_show.text`                       | none: its first line is already the title   |
| `matter` | the matter's `description`               | its first meaningful line                   |
| `ref`    | —                                        | none: the label is already printed          |

A **meaningful line** is a non-empty line that is not only a Markdown heading marker line (a line
whose text after the `#` marks is a common template heading is still skipped: author call, the
builder keeps a small fixed list such as `Summary`, `Description`, `Context`, `Why`), an HTML
comment, a horizontal rule, or a checkbox template line. A text with no meaningful line has no
fallback.

JSON, all additive under `pg-desk.matter/v1`:

- `note` and `note_source` on each entry of `members[]`, `related_items[]`, `children[]`,
  `related[]`, on `parent`, and on each entry of `matter.external_refs`, plus `note_by` and `note_at`
  when `note_source` is `matter`;
- `backend` on each entry of `members[]` and `related_items[]` (the entity's stored backend; absent
  when not stored), so an agent can tell a bead from a tracker issue without a typed show per row.

There is no `notes_hidden` and no doctor line: a note cannot outlive its link.

Human output keeps today's rows (`cmd/pg-desk/testdata/matter_show.golden.txt`) and prints a note on
its own indented line under the row it belongs to, `note: <text>` for a written note and
`item: <text>` for a fallback. The text form does not print `note_by` and `note_at` (author call:
they are for agents deciding whether to reword, and the JSON carries them; the operator reads the
note). The parent, each child, each related matter and each ref with a note or fallback moves to a
line of its own so its note can follow it. In the sample, matter 17 holds a note on its link to the
parent and on its external ref; the child holds the only link to 17, so its row shows its
description as an `item:` line:

```text
matter:17 "Retry flaky client calls"  open  [client, reliability]
Client retries on 503 are missing; see the incident thread.
parent: matter:4 "API reliability" (open)
    note: the reliability umbrella; read only for priorities
children: matter:21 "Retry config flag" (open)
    item: Adds the RETRY_MAX flag to the client config
members: 4 direct, 2 reached
  pr     acme/api#123  Add retry to client   open    2h  direct
    note: the fix; open for review feedback
  issue  ABC-9         Client retry policy   open    1d  direct, truncated
    note: original report; repro steps in the description
  issue  ABC-77        -                     -       -   direct
  thread C1/1.5        503s from api         -       3d  direct
    note: decision on retry limits, 2026-12-10
  pr     acme/api#130  Retry config flag     merged  5h  via issue ABC-9 (jira)
    item: Adds RETRY_MAX to the client config
  issue  bd-x1y        Review acme/api#123   open    1h  via pr acme/api#123 (source)
    item: Review the retry wrapper PR for error handling
related (not members):
  pr     acme/api#101  Base client refactor  open        acme/api#123 depends on it
refs: https://example.com/design/retries "retry design"
    note: read before changing the API
not stored: issue ABC-77 (run pg-desk issue refresh ABC-77)
```

A matter with no notes and no fallback text prints exactly today's output, except that the parent,
children and related matters each take their own line whenever any of them has a note or fallback
line. The builder updates the golden file and the behavior doc's sample together (the doc-conformance
test compares them).

The typed show of an item (`pg-desk pr show`, `issue show`, `thread show`, contract
`pg-desk.view/v1`) already lists the matters the item is a direct member of; each such entry gains
the note on that matter's own `includes` link to the item (`note`, `note_source` `matter` only; no
fallback there, and none for a matter the item joins only through its own `source` metadata). Author
call: this gives the item-to-matter path the same one-line hint.

### Export and import

The notes ride inside the `links[]` and `external_refs[]` entries of the facts, so export writes
them and import reads them. The export contract stays `pg-desk.matter-export/v1`: a file without
notes still imports, and a matter without notes exports as today. Import checks each matter's notes
as a verb would, each a usage problem (`2`): the text rules, and `note_by` and `note_at` present
exactly when `note` is, `note_at` an RFC 3339 time. Import's related-pair rule changes with the
per-side links: a pair held on the higher id, or on both sides, is accepted; a matter related to
itself stays `2`.

**No downgrade after the first note.** `DecodeFacts` refuses unknown fields and is the read path of
every matter verb, so once any matter carries a note an older `pg-desk` fails to read that matter
(and, until the separate minor fix for one undecodable matter failing all of `matter list` lands, the
whole `list`). This is acceptable because there is no supported downgrade; the ADR records it.

### The always-on rule (MT-1)

MT-1 stays a short MUST-invoke stub under the repo's tripwire pattern (repo `CLAUDE.md`, "Claude
Code Rule / Skill / Plugin Delivery"). Its `matter:<n>` trigger is observable (the token in a prompt,
brief or command argument); its item trigger is a judgment ("the task needs context beyond that
item"), as today's "refers to a piece of work" is. The detail (translating a scope, reading the index,
choosing rows, the closed and empty cases) lives in the skill and loads only when invoked. The stub:

- keeps the `pg-desk` availability condition and the cheap fall-through, except for a matter named
  as a scope, which is reported and stops the command;
- adds the identifier meaning: a matter named as the scope or argument of a skill or command sends
  the agent to the skill, which translates it into that command's own arguments;
- carries one MUST, for a named matter (invoke the skill). Going from an item to its matters is a
  SHOULD, in attended and unattended runs alike, and only when the agent needs context beyond the
  item and the item's own links and references do not supply it (operator ruling: "there shouldn't
  be a hard rule that agents must always follow or lookup related matters"). This replaces today's
  attended MUST for "the operator refers to a piece of work" and the unattended exemption: both
  modes follow the same SHOULD, and an agent working one item that needs nothing beyond it (a drain
  worker, usually) never looks a matter up;
- leaves choosing which rows to open to a SHOULD in the skill, because no test can check it and a
  command that works every member of its kind (a drain) opens each one it works.

Text: "Rule text" below.

### The matter skill

`claude-marketplace/pg-desk/skills/matter/SKILL.md` is revised in the same change as the rule:

- **The description** (always-on, so part of the trigger) is rewritten to match MT-1: a matter named
  anywhere, including as a command's scope; an agent needing context beyond the item it works on,
  after that item's own links. It drops "reads its members as the scope of the work" and "Do NOT use
  in an unattended run whose brief names no matter".
- **Rule 1 (resolve) distinguishes two purposes.** For a context lookup (going up from an item),
  first follow the item's own links and references; when they do not supply what the task needs,
  read the `matter list --member <ref> --json` rows (title, tags, member count) and
  read the index of each matter whose title or tags bear on the task; every one of them counts as
  context. The existing "several fit: attended, ask which; unattended, pick none and report" applies
  only when the operator meant one matter: a scope, or a write. Unattended "never create a matter"
  (Rule 3) is unchanged.
- **Rule 2 (read it)** becomes the index protocol, replacing "members are the scope of the
  conversation": run `matter show <n> --json`; read the matter's description and each row's `note`;
  the agent SHOULD open an item (its typed show, `bd show`, the ticket, the thread) only when its
  note, else its title and fallback line, bears on the task; an `item` fallback is weaker evidence
  than a written `matter` note; read a child or related matter only when the work touches it.
- **A new Rule 6: a matter as a scope.**
  - Translate the matter into the command's own arguments as its members of the kind that command
    works on: beads for a bead command, PRs for a PR command, each kind for a command that takes
    several. Direct and reached members both count; child matters count only when the operator says
    so. A bead is a member whose `backend` is the agent tracker's.
  - For a command that takes one id per run on its id-targeted path (`/drain-beads`,
    `/unblock-human-beads`), run that path once per translated id, in the command's own order. This
    is the same path a named bead id takes today, so the command is unchanged. Author call: no
    id-set argument is added to `pb drain claim-next`, per the ruling that drain-beads is not a
    `--matter` case; if a later need shows the per-id loop is too slow, a selector is the option-3
    follow-up.
  - A looping command translates once at the start, as it reads any scope; a bead filed for the
    matter mid-run is picked up by the next run.
  - An orchestrator MUST NOT put `matter:<n>` in the brief of a worker it dispatches for one item;
    it passes the item. Otherwise MT-1 fires in every worker.
  - A command with no item or scope argument takes the matter as context only.
  - A scope that cannot be resolved (exit `3`, `4` or `7`, no member of the needed kind, or several
    matters fit in an unattended run) MUST be reported, and the command MUST NOT run unscoped.
    "Carry on without a matter" applies only to context lookups, never to a scope.
  - A closed matter still scopes reads; writes follow Rule 4's closed-matter line.
  - A command that works every member of its kind opens each one it works; Rule 2's SHOULD governs
    only reading for context.
- **Rule 4 (link items) gains notes.** When the agent links an item it SHOULD add a note saying when
  to open it (`add <n> <ref> --note <text> --actor <session-id>`). Every note write by an agent
  passes `--actor <session-id>`. An agent MAY add a note where none exists, and MAY reword a note
  whose `note_by` is its own session id. It MAY replace any other note only to correct a fact it
  verified this session (a state, a date, a superseded decision); attended, it MAY reword a note
  the operator asks it to; unattended, it MUST NOT reword a note written by another actor otherwise.
  A note lives on the matter's own link: link first (or in the same call), then note. An agent that
  sees an item linked only from the item's side (a bead whose `source` names the matter) MAY add the
  matter's side with `add` in order to write a note (ruling 3). A note on a closed matter MAY be
  written by a call whose link is already present and that changes nothing else (see "Verbs").

### Behavior doc, tldr and other contract text

`docs/behavior/pg-desk/matter.md`:

- "The record": the note fields on `links[]` and `external_refs[]` entries; INV-MATTER-4's "exactly
  the fields above" is unchanged in wording because the fields are those of the entries.
- "Links": related held per side, shown if either side holds a link; `relate` and `unrelate` change
  only the named matter's own link; `add` writes the matter's side for a bead that points at the
  matter.
- A new "Notes" section: where a note lives, which rows carry a written note and which the fallback,
  the flags, `note_by` and `note_at`, the closed-matter rule, a note goes with its link; new
  invariants numbered from INV-MATTER-60 with no gap, each cited by a test
  (`internal/matter/doc_conformance_test.go`) and covered by a journey (a new `JOURNEY-MATTER-NOTE`,
  and a step in `JOURNEY-MATTER-WORK` where the agent adds a link with a note).
- "Reading a matter": `note`, `note_source`, `note_by`, `note_at`, `backend`, the fallback table, the
  sample output; INV-MATTER-33 and INV-MATTER-34 gain the fields.
- "Changing a matter": `--note`, `--clear-note`, `--actor`; INV-MATTER-14, -15, -16, -19, -37, -38,
  -46, -50 and -59 and the exit table's `11` row are amended with the code and tests of the task
  that changes the behavior. The matter group keeps its thirteen verbs.
- "Export and import": notes inside links and refs, the per-side related rule, the no-downgrade note.

Each invariant definition, amendment and journey step lands in the commit of the task whose test
cites it, because the traceability test fails on a defined invariant no test cites.

Also: the doc that defines `pg-desk.view/v1`'s matter entries (`docs/behavior/pg-desk/show.md`, the
note on each), the tldr page `pg-desk-matter` (an `add --note` example), the approver's model of the
new flags, and `docs/agent-rules-rationale.md` (an MT-1 entry with the rulings above).

### Decision record

A new ADR in `docs/adr/` (the next free number at land time; recompute it, do not trust a number
written here) records: a matter is the operator's universal work identifier, defined by an always-on
rule and the matter skill rather than per-skill changes; a matter's read is an index whose rows carry
the note on the matter's own link, with the item's own text as the fallback; a link is managed by
the side that holds it, and related links are per side; and there is no downgrade once a note
exists. It amends ADR 0138 (the facts' link and ref entries gain note fields, and a related link is
no longer stored once) and names the general link contract as later work.

## Rule text

Revised after a review against the rule conventions, a second review of draft 1, and the
operator's ruling that following an item to its matters is not a hard rule:

```markdown
- **MT-1** When `pg-desk` is available, the agent MUST invoke the `pg-desk:matter` skill before acting when the operator or a brief names a matter (`matter:<n>`), including as the scope or argument of a skill or command; the skill translates a scope into that command's own arguments, and a scope it cannot resolve is reported, not run unscoped. When the agent needs context beyond an item it is working on (a PR, a ticket, a bead, a thread) that the item's own links and references do not supply, it SHOULD use the skill to bring in the item's matters. Finding no matter costs one `pg-desk matter list` call; the agent then carries on without one.
```

### Delivery obligations

- `scripts/drain-context-budget.table` pins the ceiling of `pgii-agent-rules.md` at exactly its
  current size (27574 bytes, equal to `wc -c` of the file). The same commit MUST set the ceiling to
  the file's new `wc -c` with a reason of the form `<old> to <new>: <why>`. (The rule-review draft
  measured 117 bytes more than today's MT-1; the text above is longer, so measure it.)
- `docs/agent-rules-rationale.md` gains the MT-1 entry (above).

## Testing

- CLI tests for every note invariant, as the existing matter tests do: set, replace, clear,
  `already_present`; `--note` with each accepted shape and each usage error; a note on each spelling
  of one item; `--clear-note` of an absent note and on a link that is not present; removal of a note
  with each link-removing write; `relate` and `unrelate` writing only the named matter, with the
  remedy when only the other side holds the link; `add` writing the matter's side for a bead that
  points at the matter; a note-only call accepted on a closed matter (version bump, record, the
  matter stays closed) while any other call there is `11`; `note_by` from `--actor`, else the
  configured actor, and exit `7` with neither; `--actor` without `--note` inert; `note_by` and
  `note_at` unchanged by an `already_present` write; the lock, version and change-record rules;
  `changes[]` for `--note` calls; trimming and the rune-counted length; a leading `~` refused; two
  agents noting one link at once.
- Read tests: `note` and `note_source` on every row kind that can carry one; the fallback per type
  (skipped heading, comment, rule and template lines; none for a thread, a ref, an absent
  description, a text with no meaningful line) and on every row the matter does not hold; `backend`;
  the golden text output with notes, and today's output unchanged for a matter without notes; the
  note on the typed show's matter entries.
- Export and import: round trip with notes; byte-identical repeat export; a matter without notes
  exporting without a note key; import refusing invalid notes; an old-format file importing; a
  related pair held on the higher id or on both sides accepted.
- Doc conformance: the new invariants are cited, the golden file matches the doc sample.
- Skill and rule changes are prose; the existing skill-lint, plugin parity and context-budget checks
  MUST pass.

## Left to the builder

- Column alignment of the human output beyond what the golden file pins.
- The small fixed list of template headings the fallback skips.

## Open questions for the operator

None. Draft 2's three questions are answered, the planning session's seven rulings are recorded
above, and the general link contract is a later, separate design session.
