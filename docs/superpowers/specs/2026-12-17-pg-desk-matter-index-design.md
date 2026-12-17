# pg-desk matter: the matter as the universal work identifier, read as a progressive-disclosure index

Status: draft 3, approved by the operator 2026-12-17, from the matters-first design session with the operator. Draft 2
folded in a review of the rule text against the rule conventions and a completeness, correctness
and UX review of draft 1 against the landed code; draft 3 applies the operator's answers to draft
2's three open questions. It amends
`docs/superpowers/specs/2026-11-18-pg-desk-matter-design.md` (draft 3, ADR 0138) and the behavior
doc `docs/behavior/pg-desk/matter.md`. Package: `packages/pg-desk`; skill:
`claude-marketplace/pg-desk/skills/matter`; rule: `home/programs/agent-rules/pgii-agent-rules.md`
(MT-1). Public repo: no employer-specific names, hosts or keys in code, tests, comments or docs.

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

## Goals, non-goals, anti-goals

Goals:

- Every target a matter shows (a direct member, a reached member, a related item, the parent, a
  child, a related matter, an external ref) can carry a one-line note that says when to open it.
- `matter show` presents each row with its note, or, when no note exists, with a line of the item's
  own text, marked as such.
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

Anti-goals (a failure even if it technically works):

- An agent that loads every member of a matter by default, so a large matter floods the context.
- An agent that calls `pg-desk` on every PR or ticket mention when the task needs no context beyond
  the item, or a drain whose workers each call it once per bead.
- A command named with a matter scope that runs unscoped because the matter could not be read.
- Notes that become a second, drifting copy of the links: a note never creates or implies a link.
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

How notes are keyed (chosen: one list keyed by target). A `note` field on each `links[]` entry was
rejected because beads that join through their own metadata and child matters (which join through
their own `parent` link) have no entry in the matter's `links[]` to hold a note.

## The design

### Notes in the facts

The `matter` section of the facts gains `notes[]`, written with `omitempty`: a matter with no note
carries no `notes` key, so its facts are byte-identical to today's and an older `pg-desk` still
reads it. Each entry is `{target, text}`:

- `target` is `{type, id}` in a link target's stored form, with the type one of `pr`, `issue`,
  `thread`, `matter` or `ref`:
  - `pr`: `<owner>/<repo>#<n>` for a PR of any configured repository (a reached member may be one);
  - `issue`: an id matching a configured ticket key pattern upper-cased, any other id (a bead id) as
    given;
  - `thread`: as given;
  - `matter`: the canonical decimal id;
  - `ref`: an external ref's URL exactly as stored in `external_refs[]`.
- `text` is trimmed, one line (no line break), 1 to 120 runes after trimming, counted as titles are
  (`internal/matter/facts.go`), and MUST NOT start with `~`. 120 keeps a note on one line under its
  row (see the read).
- `by`: who wrote the note, resolved as `create` and `close` resolve their actor (`--actor A`, else
  the configured actor; none is exit `7`, as for `create`). An agent passes `--actor <session-id>`
  (see Rule 4), so a note written by the operator and one written by an agent can be told apart.
- `at`: when the note was last set, an RFC 3339 time, taken from the write's one clock reading.
- Setting a note to the text it already holds changes neither `by` nor `at`.
- Entries are unique by target and kept sorted by type, then id, so exports stay byte-identical.

On the command line a note target is spelled as `matter list --member` accepts an item, plus
`matter:<n>` and `ref:<url>`: `pr:123`, `pr:acme/api#123`, the PR's URL, `issue:ABC-9`,
`issue:bd-a1b`, `thread:C1/1.5`, `matter:21`, `ref:https://example.com/design`. A PR of any
configured repository is accepted (a bare number resolves against the global `--repo`, else the
primary repository); one of a repository that is not configured is refused with `2`. An untyped
target (`21`, `ABC-9`) is refused with `2` and the typed-spelling remedy the link verbs give. A
`ref:` target is the text after `ref:` taken whole as the URL (no label split).

### Which targets may carry a note: "shown"

A target is **shown** by matter `n` when the read of `n` at depth 1, with `matter.reach_cap` applied,
lists it: a direct member, a reached member, a related item, the parent, a child, a related matter,
or an external ref. "Shown" ignores the `--depth` a caller passes; `notes_hidden` (below) uses the
same definition. Changing `matter.reach_cap` can therefore hide or show notes again.

- Setting a note requires the target to be shown **after** the write's own change, so
  `add <n> <ref> --note <text>` and `update --add-ref <url> --note <text>` can note the target they
  add.
- The check runs inside the write's transaction. `MatterTxn` gains the read methods
  `matterview.Build` needs (non-matter entity reads, outgoing and incoming link rows, the dependency
  reader), so the shown set is built from the transaction's own view of the store (the store has one
  writer connection, so the read cannot use a second handle). The view still built after the commit
  is unchanged.
- Setting a note on a target that is not shown is refused with exit `4`, naming the target, with a
  remedy for its kind:

  | Target kind                                           | Remedy                                                                                                                    |
  | ----------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------- |
  | a `pr`, `issue` or `thread` in the primary repository | `add it with its note: pg-desk matter add <n> <ref> --note <text>`                                                        |
  | a bead whose `source` metadata names the matter       | `the bead joins when pg-desk next gathers it: pg-desk issue refresh <id>`                                                 |
  | a PR of another configured repository                 | `it can only be a reached member; link the item that reaches it, or record it: pg-desk matter update <n> --add-ref <url>` |
  | a `matter`                                            | `relate it: pg-desk matter relate <n> <m> --note <text>, or make it a child or the parent`                                |
  | a `ref`                                               | `add it with its note: pg-desk matter update <n> --add-ref <url> --note <text>`                                           |
  | an item a hub member reaches beyond the cap           | `<from> reaches more than matter.reach_cap items by <relation>; link it directly to note it`                              |

  The bead row applies when the target is an `issue` the store holds with `source_type` `matter` and
  `source_id` naming `n`; the store has not linked it yet. Otherwise an `issue` gets the first row.

### When a target goes away

- A write that removes a link stored in a matter's facts removes, in the same write, the note of
  each target that is no longer shown after the write: `remove`, `unrelate` (the note on each side,
  since `unrelate` already writes both sides when needed), `update --no-parent` or a `--parent`
  change (the child's note for its old parent), `--remove-ref`. A `remove` of an `includes` target
  that stays shown (it is also reached, or also a `source` member) keeps its note.
- A target that stops being shown for a reason outside the matter's own write (a bead whose `source`
  metadata changed, a reached member whose connecting link went away, a child that moved to another
  parent, a change of `matter.reach_cap`) keeps its note in the facts, as a **hidden note**:
  - `matter show` does not print it, and counts it in `notes_hidden` (JSON on the matter object; the
    text line `notes hidden: <k> (pg-desk matter doctor lists them)` when `k > 0`);
  - it shows again if the target comes back;
  - `matter note <n> <target> --clear` removes it (the "shown" requirement applies to setting a note,
    never to clearing one);
  - `doctor`'s `matter:` block adds one `[report]` line per hidden note,
    `[report] hidden note: matter:<n> <target>`, after its existing lines; a report line never fails
    the doctor run (`docs/behavior/pg-desk/operator-commands.md`, the `[gate]`/`[report]` model).

### Verbs

- `pg-desk matter note <n> <target> <text>` sets the note (adds it, or replaces it). The text is one
  positional argument (quote it). Author call: positional, like `relate <n> <m>`, because the note is
  the verb's object.
- `pg-desk matter note <n> <target> --clear` removes it. Clearing an absent note exits `4`
  (`no note for <target> on matter:<n>`) and writes nothing.
- `--note <text>` sets the note of the one target a call adds or names:
  - `add <n> <ref> --note <text>`: exactly one ref;
  - `relate <n> <m> --note <text>`: exactly one `m`; the note is stored in `n` (it describes `m` in
    `n`'s index). The link is stored on the lower id, so when `m < n` the call writes two matters:
    two version bumps and two `matter_updated` records, in one transaction under the group lock;
  - `update <n> --add-ref <url>[=<label>] --note <text>`: exactly one `--add-ref` and no `--parent`;
  - `update <n> --parent <m> --note <text>`: no `--add-ref`;
  - `--note` is a usage error (`2`, `--note applies to the one target this call adds`) with more than
    one target, with none, alone on `update`, with `--no-parent`, and on `create` (a create is
    followed by `note` calls). Author call: `create` takes many refs, so a single `--note` there would
    be ambiguous.
- Setting a note to the text it already holds is `already_present`, writes nothing and exits `0`.
- `changes[]`: a note change is one entry `{ref: "note:<target ref>", result}`, `result` being
  `added`, `updated`, `removed` or `already_present`. A call with `--note` reports two entries, the
  link and the note, also when the link was `already_present`.
- Every note write follows the matter write rules: the group lock, a version bump and one
  `matter_updated` record per changed matter, all-or-nothing, and the exit-code precedence `2`, else
  `4`, else `11`.
- **Notes on a closed matter** (operator ruling, "1 yes"): `matter note <n> <target> <text>` and
  `matter note <n> <target> --clear` are accepted on a closed matter, so finished work's index can be
  corrected and its hidden notes cleared without reopening it. This is the one exception to "a closed
  matter is read-only" (INV-MATTER-37 gains it): the closed check is skipped for the `note` verb
  only. `--note` on `add`, `relate` and `update` is still refused with `11` on a closed matter,
  because those calls also change links. The write bumps the version and appends a `matter_updated`
  record as on an open matter; the matter stays closed.

### The read: the index

Each row the read lists gains `note` and `note_source`:

- `note`: the matter's note for that target when one exists; else the fallback line, when there is
  one; else absent.
- `note_source`: `matter` for a written note, `item` for the fallback, absent when there is neither.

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
  when not stored), so an agent can tell a bead from a tracker issue without a typed show per row;
- `notes_hidden` on the `matter` object, the count of hidden notes (absent when 0).

Human output keeps today's rows (`cmd/pg-desk/testdata/matter_show.golden.txt`) and prints a note on
its own indented line under the row it belongs to, `note: <text>` for a written note and
`item: <text>` for a fallback. The text form does not print `by` and `at` (author call: they are
for agents deciding whether to reword, and the JSON carries them; the operator reads the note). The parent, each child, each related matter and each ref with a note
moves to a line of its own so its note can follow it:

```text
matter:17 "Retry flaky client calls"  open  [client, reliability]
Client retries on 503 are missing; see the incident thread.
parent: matter:4 "API reliability" (open)
    note: the reliability umbrella; read only for priorities
children: matter:21 "Retry config flag" (open)
    note: the flag half; open for config work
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
children and related matters each take their own line whenever any of them has a note. The builder
updates the golden file and the behavior doc's sample together (the doc-conformance test compares
them).

The typed show of an item (`pg-desk pr show`, `issue show`, `thread show`, contract
`pg-desk.view/v1`) already lists the matters the item is a direct member of; each such entry gains
that matter's note for the item (`note`, `note_source` `matter` only; no fallback there). Author
call: this gives the item-to-matter path the same one-line hint.

### Export and import

`notes[]` travels in the facts, so export writes it and import reads it. The export contract stays
`pg-desk.matter-export/v1`: a file without `notes` still imports, and a matter without notes exports
as today. Import checks each matter's notes as a verb would, each a usage problem (`2`): sorted and
unique by target (as tags and links are checked), the canonical target forms above, the text rules.
Import does NOT require a note's target to be shown, nor a `matter` target to exist, because an export
may hold hidden notes.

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
  in an unattended run whose brief names no matter". The list of writing verbs gains `note`.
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
  than a written `matter` note; read a child or related matter only when the work touches it; a
  `notes_hidden` count is not a reason to open anything.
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
  A note never creates a link: link first (or in the same call), then note. Notes on a closed
  matter MAY be written with `note` alone (see "Verbs").

### Behavior doc, tldr and other contract text

`docs/behavior/pg-desk/matter.md`:

- "The record": `notes[]` in the facts; INV-MATTER-4's "exactly the fields above" gains it.
- A new "Notes" section: target forms, "shown", the refusal remedies, removal with the link, hidden
  notes, the verb rules; new invariants numbered from INV-MATTER-60 with no gap, each cited by a test
  (`internal/matter/doc_conformance_test.go`) and covered by a journey (a new
  `JOURNEY-MATTER-NOTE`, and a step in `JOURNEY-MATTER-WORK` where the agent adds a link with a
  note).
- "Reading a matter": `note`, `note_source`, `backend`, `notes_hidden`, the fallback table, the
  sample output; INV-MATTER-33 and INV-MATTER-34 gain the fields.
- "Changing a matter": the `note` verb and `--note`; INV-MATTER-16's exit table gains the note rows.
- The verb-set paragraph and INV-MATTER-54 ("exactly the thirteen verbs") become fourteen;
  INV-MATTER-59's list of writing verbs gains `note`.
- "Export and import": the notes rules and the no-downgrade note.
- "`status` and `doctor`": the hidden-note report line.

Also: `docs/behavior/pg-desk/operator-commands.md` (the doctor `matter:` block), the doc that defines
`pg-desk.view/v1`'s matter entries (the note on each), the tldr page `pg-desk-matter` (a `note`
example and an `add --note` example), and `docs/agent-rules-rationale.md` (an MT-1 entry with the
rulings above).

### Decision record

A new ADR in `docs/adr/` (the next free number at land time; recompute it, do not trust a number
written here) records: a matter is the operator's universal work identifier, defined by an always-on
rule and the matter skill rather than per-skill changes; a matter's read is an index whose rows carry
a note keyed by target, with the item's own text as the fallback; and there is no downgrade once a
note exists. It amends ADR 0138 (the facts gain `notes[]`).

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
  `already_present`; the not-shown refusal and its remedy for each kind in the table; `--note` with
  each accepted shape and each usage error; removal with each link-removing write, and a kept note
  when the target stays shown; `relate` with `m < n` writing two matters; hidden notes after a bead's
  metadata change, a lost reach and a `reach_cap` change, and clearing one; `note` set and clear
  accepted on a closed matter (version bump, record, the matter stays closed) while `--note` on
  `add`, `relate` and `update` there is `11`; `by` from `--actor`, else the configured actor, and
  exit `7` with neither; `by` and `at` unchanged by an `already_present` write; the lock, version and
  change-record rules; `changes[]` for `--note` calls; trimming and the rune-counted length; a
  leading `~` refused.
- Read tests: `note` and `note_source` on every row kind; the fallback per type (skipped heading,
  comment, rule and template lines; none for a thread, a ref, an absent description, a text with no
  meaningful line); `backend`; `notes_hidden`; the golden text output with notes, and today's output
  unchanged for a matter without notes; the note on the typed show's matter entries.
- Export and import: round trip with notes and hidden notes; byte-identical repeat export; a matter
  without notes exporting without a `notes` key; import refusing unsorted, duplicate, non-canonical
  and invalid notes; an old-format file importing.
- `doctor`: one `[report]` line per hidden note, none on a clean store, never a failure.
- Doc conformance: the new invariants are cited, the golden file matches the doc sample.
- Skill and rule changes are prose; the existing skill-lint, plugin parity and context-budget checks
  MUST pass.

## Left to the builder

- Column alignment of the human output beyond what the golden file pins.
- The small fixed list of template headings the fallback skips.
- How `MatterTxn` exposes the read methods (an interface it satisfies, or an adapter), as long as the
  shown check reads the transaction's view.

## Open questions for the operator

None. Draft 2's three questions are answered (see "Operator rulings").
