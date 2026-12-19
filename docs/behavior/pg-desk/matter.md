# pg-desk — matter

A **matter** is the record of one thing the operator works on: an idea, a problem, an improvement,
a task. The thing spreads over several systems (pull requests, tracker issues, agent-tracker issues,
chat threads); the matter holds a title, a little metadata and typed links to those items, and the
detail lives in what it links to. `pg-desk` owns the matter: only the `pg-desk matter` verbs and
`pg-desk matter import` create or change one, and nothing an outside system or a linked item does
can create, close or rename it (ADR 0138).

The operator names a matter, or names an item that belongs to one, and an agent reads the matter to
learn the scope of the work without being told which kinds of item to check. As the work produces
new items, the agent links them. This document is the contract of the `pg-desk matter` command
group, of the matter record in the store, and of how the rest of `pg-desk` treats a matter. The agent
skill and the always-on agent rule that send an agent to a matter are delivered outside `pg-desk`
and are not described here.

```mermaid
flowchart LR
    OP(["operator"]) -->|"names a matter or an item"| AG["agent"]
    AG -->|"show, list, create, add, relate"| D["pg-desk matter verbs"]
    D -->|"facts, links included"| E[("entity row of type matter")]
    D -->|"derived link rows, same transaction"| X[("xref")]
    G["gather pipeline"] -->|"pr, issue and thread rows and their links"| X
    X -->|"the matter and what it links to"| AG
    D <-->|"export and import"| F[["matters.jsonl"]]
```

The words used below:

- **direct member**: an item the matter includes (an `includes` link in its facts), or an
  agent-tracker issue whose own metadata names the matter as its source;
- **reached member**: an item one link away from a direct member by a relation that means "the
  same work";
- **the primary repository**: the first entry of `repos[]` (see [`config.md`](config.md),
  "Repositories"). Every matter lives under it, and a global `--repo` naming another repository
  does not move a matter verb's reads or writes. As in every `pg-desk` verb, a bare pull-request
  number (`pr:7`, `pr:#7`) resolves against the `--repo` repository when one is given.

## Stories

- **`STORY-MATTER-NAME`** <!-- uuid: 2b2fc4ab-7da3-41b6-a282-9f1270287a3b --> — As the operator, I want to name a matter and
  have an agent see every item of the work, one step past what I linked, so I stop listing the kinds
  of item to check and stop forgetting one. _(→ `JOURNEY-MATTER-WORK`; `INV-MATTER-2`,
  `INV-MATTER-27`, `INV-MATTER-28`, `INV-MATTER-29`, `INV-MATTER-30`, `INV-MATTER-31`,
  `INV-MATTER-32`, `INV-MATTER-33`, `INV-MATTER-34`.)_
- **`STORY-MATTER-FROM-ITEM`** <!-- uuid: 614e4a8b-825d-43ce-85b2-994522d3d631 --> — As the operator, I want to name a pull
  request, a ticket or a thread and have the agent find the matter it belongs to, including a closed
  one, so I never make a second matter for the same work. _(→ `JOURNEY-MATTER-FIND`;
  `INV-MATTER-26`, `INV-MATTER-35`.)_
- **`STORY-MATTER-LINK`** <!-- uuid: 2102b9fe-ccf7-4bfd-93e5-edaa37e0298e --> — As an agent, I want to add a link the moment
  the work produces an item, to have a bead join the matter through its own metadata, and to be told
  plainly when a link was already there, so two agents linking at once never make two records or an
  error. _(→ `JOURNEY-MATTER-WORK`, `JOURNEY-MATTER-REFUSALS`; `INV-MATTER-11`, `INV-MATTER-12`,
  `INV-MATTER-15`, `INV-MATTER-17`, `INV-MATTER-18`, `INV-MATTER-19`, `INV-MATTER-20`,
  `INV-MATTER-21`, `INV-MATTER-41`.)_
- **`STORY-MATTER-TREE`** <!-- uuid: d958243b-283c-423f-afe5-31546b0725dc --> — As the operator, I want to split a large
  matter into sub-matters and to mark two matters as related, and to read a parent without its read
  growing with every child's items. _(→ `JOURNEY-MATTER-TREE`; `INV-MATTER-13`, `INV-MATTER-14`,
  `INV-MATTER-32`, `INV-MATTER-38`.)_
- **`STORY-MATTER-NO-UPKEEP`** <!-- uuid: 561b55a8-7d25-4c91-8862-892ceb67f00b --> — As the operator, I want a matter to
  change only when I or an agent change it, to stay readable after it is closed, and to show when
  and how it changed, so it never needs keeping in sync by hand. _(→ `JOURNEY-MATTER-WORK`,
  `JOURNEY-MATTER-TREE`; `INV-MATTER-1`, `INV-MATTER-3`, `INV-MATTER-4`, `INV-MATTER-5`,
  `INV-MATTER-6`, `INV-MATTER-7`, `INV-MATTER-8`, `INV-MATTER-9`, `INV-MATTER-10`, `INV-MATTER-16`,
  `INV-MATTER-36`, `INV-MATTER-37`, `INV-MATTER-39`.)_
- **`STORY-MATTER-SURVIVE`** <!-- uuid: 62fbb979-991d-49a1-a84d-87d07dc81629 --> — As the operator moving a damaged store
  aside, I want to carry every matter into the new store with its id, and to be told how many
  matters changed since my last export. _(→ `JOURNEY-MATTER-MOVE-ASIDE`; `INV-MATTER-42`,
  `INV-MATTER-43`, `INV-MATTER-44`, `INV-MATTER-45`, `INV-MATTER-46`, `INV-MATTER-47`,
  `INV-MATTER-48`, `INV-MATTER-49`, `INV-MATTER-55`, `INV-MATTER-58`, `INV-MATTER-59`.)_
- **`STORY-MATTER-QUIET`** <!-- uuid: 6973efd2-6c61-4082-b1bf-1e143d241014 --> — As the operator, I want the rest of
  `pg-desk` (the change flow, attention, the focus rank, the dashboard, the metrics, `doctor`) to
  behave as if matters did not exist, because nothing gathers a matter and nothing must wait for one.
  _(→ `JOURNEY-MATTER-WORK`; `INV-MATTER-21`, `INV-MATTER-22`, `INV-MATTER-23`, `INV-MATTER-24`,
  `INV-MATTER-25`, `INV-MATTER-57`.)_
- **`STORY-MATTER-SCRIPT`** <!-- uuid: da58caaa-cdb3-415f-a47d-433e6dc465a8 --> — As an agent or a script, I want one JSON
  document per call that already says what the call did, exit codes I can branch on, and one line
  naming the way out of every refusal. _(→ `JOURNEY-MATTER-REFUSALS`; `INV-MATTER-2`,
  `INV-MATTER-34`, `INV-MATTER-40`, `INV-MATTER-50`, `INV-MATTER-51`, `INV-MATTER-52`,
  `INV-MATTER-53`, `INV-MATTER-54`.)_
- **`STORY-MATTER-HEALTH`** <!-- uuid: 57ba9430-0139-469c-9fd8-e86892960095 --> — As the operator, I want `status` to count
  my matters and say when I last exported them, and `doctor` to tell me when a matter's link rows
  no longer match its record. _(→ `JOURNEY-MATTER-MOVE-ASIDE`; `INV-MATTER-12`, `INV-MATTER-55`,
  `INV-MATTER-56`.)_

## Journeys

### `JOURNEY-MATTER-WORK` — start a matter and work it <!-- uuid: e35f68ce-0bcf-4f0f-91f9-166b9813f50b -->

**Primary actor:** the operator. **Other actors:** an agent, the gather pipeline. _Requires:_
`INV-MATTER-1`, `INV-MATTER-2`, `INV-MATTER-4`, `INV-MATTER-5`, `INV-MATTER-7`,
`INV-MATTER-8`, `INV-MATTER-9`, `INV-MATTER-11`, `INV-MATTER-12`, `INV-MATTER-15`, `INV-MATTER-17`,
`INV-MATTER-19`, `INV-MATTER-21`, `INV-MATTER-22`, `INV-MATTER-23`, `INV-MATTER-24`,
`INV-MATTER-25`, `INV-MATTER-27`, `INV-MATTER-28`, `INV-MATTER-29`, `INV-MATTER-30`,
`INV-MATTER-31`, `INV-MATTER-33`, `INV-MATTER-34`, `INV-MATTER-36`, `INV-MATTER-37`,
`INV-MATTER-50`, `INV-MATTER-51`. _Includes:_ none.

1. The operator asks for a matter for the missing client retries. The agent runs
   `pg-desk matter create --title "Retry flaky client calls" --add-tag reliability --add pr:123
--add issue:abc-9`. `pg-desk` gives it the next id, 17, stores the PR as `acme/api#123` and the
   ticket as `ABC-9`, and answers with the matter's view and `changes[]` (`INV-MATTER-1`,
   `INV-MATTER-4`, `INV-MATTER-5`, `INV-MATTER-17`, `INV-MATTER-34`, `INV-MATTER-36`, `INV-MATTER-51`).
2. One version and one `matter_created` record are written, with the matter's link rows, in one
   transaction; no record is appended to the PR or the ticket (`INV-MATTER-7`, `INV-MATTER-8`,
   `INV-MATTER-12`, `INV-MATTER-21`).
3. The agent files a bead for a review of the PR with the metadata `source_type=matter` and
   `source_id=17`. After `pg-desk` next gathers the bead, it is a direct member, with no
   `matter add` (`INV-MATTER-19`).
4. The agent later adds a chat thread with `matter add 17 thread:C1/1.5`, and adds it again by
   mistake: the second call reports `already_present`, writes nothing and exits `0`
   (`INV-MATTER-11`, `INV-MATTER-15`).
5. The operator says "the retry thing". The agent runs `matter show 17 --json`: the three direct
   members, the bead, and the pull request the ticket's `jira` link reaches in another configured
   repository, each with how it was reached (`INV-MATTER-27`, `INV-MATTER-28`, `INV-MATTER-29`,
   `INV-MATTER-31`, `INV-MATTER-33`, `INV-MATTER-34`).
6. Meanwhile the change flow, the attention evaluator, the focus rank and the metrics never see the
   matter row, and a change to a member appends nothing to the matter (`INV-MATTER-22`,
   `INV-MATTER-23`, `INV-MATTER-24`, `INV-MATTER-25`).
7. The work is done; the operator says so and the agent runs `matter close 17 --reason shipped`. The
   configured actor is recorded, the links are kept, and `matter history 17` shows the writes
   (`INV-MATTER-9`, `INV-MATTER-37`, `INV-MATTER-50`).

Extensions:

- 3a. The bead's `source_id` is written `017`: no link is made, as for an unknown type
  (`INV-MATTER-19`).
- 5a. The operator asks only for what was linked: `matter show 17 --depth 0` lists the direct members
  (`INV-MATTER-27`).
- 5b. A member is not stored yet: it is listed with `known` false and the refresh command in
  `not_stored[]`, and the read still exits `0` (`INV-MATTER-33`).
- 5c. A direct member is an epic linked to fifty pull requests by `jira`: it reaches none by that
  relation and is flagged `truncated` (`INV-MATTER-30`).

### `JOURNEY-MATTER-FIND` — from an item to its matter <!-- uuid: f6b4708f-43fa-4379-9fbd-689fe4f203c1 -->

**Primary actor:** the operator. **Other actors:** an agent. _Requires:_ `INV-MATTER-26`,
`INV-MATTER-27`, `INV-MATTER-35`, `INV-MATTER-37`. _Includes:_ none.

1. The operator names `ABC-9`. The agent runs `matter list --member issue:ABC-9`; with `--member`
   every status is listed, so a closed matter that holds the ticket is found (`INV-MATTER-35`).
2. The match is closed. The agent offers to reopen it rather than make a new matter; the operator
   agrees and the agent runs `matter reopen 17`, which removes the closed fields (`INV-MATTER-37`).
3. The operator looks at the ticket itself with `pg-desk issue show ABC-9`: its links list matter 17
   with its title, because the matter includes it directly (`INV-MATTER-26`).

Extensions:

- 1a. The ticket is only reached by the matter (through a pull request that names it): `matter list
--member` still finds the matter, and the ticket's own `show` does not list it (`INV-MATTER-26`,
  `INV-MATTER-35`).
- 1b. Nothing holds the item: the list is empty, exit `0`, and the agent carries on without a matter
  (`INV-MATTER-35`).

### `JOURNEY-MATTER-TREE` — sub-matters and related work <!-- uuid: 1a6f5d54-37b0-450f-827f-70a3803790b3 -->

**Primary actor:** the operator. **Other actors:** an agent. _Requires:_ `INV-MATTER-10`,
`INV-MATTER-13`, `INV-MATTER-14`, `INV-MATTER-16`, `INV-MATTER-32`, `INV-MATTER-37`,
`INV-MATTER-38`, `INV-MATTER-39`, `INV-MATTER-71`. _Includes:_ none.

1. The agent creates matter 21 with `--parent 17`. Matter 17's read lists 21 among its children,
   with id, title, status and tags, and does not list 21's members (`INV-MATTER-13`,
   `INV-MATTER-32`).
2. The agent runs `matter relate 9 4`; matter 9 holds its own link to 4, only matter 9 is written
   (matter 4 may even be closed), and both reads show the pair while either side holds a link
   (`INV-MATTER-14`, `INV-MATTER-71`).
3. Matter 17 is closed. Its child 21 stays open, and 21 may still leave its closed parent with
   `update 21 --no-parent` (`INV-MATTER-38`).
4. The agent tries to give a new matter the closed 17 as parent: refused with `11`
   (`INV-MATTER-38`).
5. A matter created in error has no delete verb; the agent closes it with a reason
   (`INV-MATTER-39`).

Extensions:

- 1a. The agent tries `update 17 --parent 21`: 21 is a descendant of 17, so the cycle is refused
  with `11` (`INV-MATTER-13`).
- 3a. The agent runs `update 17 --title ...` on the closed matter: refused with `11`; only `reopen`
  writes to a closed matter (`INV-MATTER-37`).
- 3b. `update 21 --no-parent` on a matter with no parent exits `4` (`INV-MATTER-16`).
- 4a. `relate 4 9` with matter 9 closed is refused with `11`, because the link is stored on one of
  the two (`INV-MATTER-38`).

### `JOURNEY-MATTER-MOVE-ASIDE` — carry the matters into a new store <!-- uuid: 176f3784-9d31-4e22-9139-52c7b14cf7c3 -->

**Primary actor:** the operator. **Other actors:** none. _Requires:_ `INV-MATTER-43`,
`INV-MATTER-44`, `INV-MATTER-45`, `INV-MATTER-46`, `INV-MATTER-47`, `INV-MATTER-48`,
`INV-MATTER-49`, `INV-MATTER-55`, `INV-MATTER-56`, `INV-MATTER-58`, `INV-MATTER-59`. _Includes:_
none.

1. The store is damaged. Before moving it aside, the operator runs `pg-desk matter export --output
matters.jsonl`: a header line and one line per matter, sorted by id (`INV-MATTER-43`).
2. The store is read-only, so the export time cannot be recorded: the file is kept, one stderr line
   says so, and the export exits `0` (`INV-MATTER-44`).
3. The operator moves the store aside and, before any agent resumes, runs `pg-desk matter import
matters.jsonl --dry-run`, then without `--dry-run`. Every matter is inserted with its id and
   version and one `matter_imported` record, the counter is raised past the highest id, and the link
   rows are rebuilt. The new store did not exist yet: the import creates it, as every writing verb
   does (`INV-MATTER-45`, `INV-MATTER-48`, `INV-MATTER-49`, `INV-MATTER-59`).
4. `pg-desk status` prints `matters: 5 open, 2 closed, last id 7, last import <time>, last export
never (7 not exported)` (`INV-MATTER-55`).
5. `pg-desk doctor` prints its `matter:` block with the link rows `ok (7 matters)` (`INV-MATTER-56`).

Extensions:

- 3a. An agent created a matter in the new store first, so id 1 is taken by a different matter: the
  import fails as a whole with `11`, names both versions, and writes nothing (`INV-MATTER-46`,
  `INV-MATTER-48`).
- 3b. The file was edited by hand and a line has a `parent` naming a matter neither the file nor the
  store holds: the import fails with `4` and writes nothing (`INV-MATTER-47`, `INV-MATTER-48`).
- 3c. The file has Windows line endings and a trailing blank line: both are accepted
  (`INV-MATTER-45`, `INV-MATTER-58`).
- 3d. A hand edit left a blank line between two matter lines: the import fails with `2`, the blank
  line is listed in `problems[]` with its line number, and nothing is written (`INV-MATTER-58`).

### `JOURNEY-MATTER-REFUSALS` — refused calls and races <!-- uuid: b8b378d1-2664-4a1b-a3e6-4e717bf259bf -->

**Primary actor:** an agent. **Other actors:** a second agent, the operator. _Requires:_
`INV-MATTER-2`, `INV-MATTER-5`, `INV-MATTER-11`, `INV-MATTER-15`, `INV-MATTER-16`, `INV-MATTER-18`,
`INV-MATTER-19`, `INV-MATTER-20`, `INV-MATTER-40`, `INV-MATTER-41`, `INV-MATTER-50`,
`INV-MATTER-51`, `INV-MATTER-52`, `INV-MATTER-53`, `INV-MATTER-54`. _Includes:_ none.

1. Two agents run `matter add 17 pr:123` at once. The writes serialize on the matter lock: one
   reports `added`, the other `already_present`, both exit `0`, and the facts hold one link
   (`INV-MATTER-15`, `INV-MATTER-41`).
2. An agent runs `matter add 17 pr:other/repo#5` for a pull request of a second configured
   repository: refused with `2` and the remedy to record it as an external ref (`INV-MATTER-18`).
3. An agent runs `matter add 17 pr:124 issue:ABC-10 widget:1`: the whole call is refused with `2`
   naming `widget:1`, and nothing is written (`INV-MATTER-11`, `INV-MATTER-40`).
4. An agent runs `pg-desk pr link add 123 matter:17`: refused with `2` and a line naming the matter
   verb (`INV-MATTER-20`).
5. An agent removes a bead that joined through its metadata with `matter remove 17 issue:bd-x1y`:
   refused with `11` and the remedy to change the bead's metadata (`INV-MATTER-19`).
6. An agent runs `matter show 99`: exit `4` and `matter 99 does not exist; list them: pg-desk matter
list --status all` (`INV-MATTER-16`, `INV-MATTER-52`, `INV-MATTER-53`).
7. An agent runs `matter create --title X` on a machine with no configured actor and no `--actor`:
   exit `7` with the remedy (`INV-MATTER-50`).
8. Another process holds the matter lock past the wait: exit `9`, nothing written; the agent MAY retry
   once (`INV-MATTER-41`).

Extensions:

- 1a. Each answer is the matter's JSON view with `changes[]`, so neither agent needs a second call to
  learn what happened (`INV-MATTER-34`, `INV-MATTER-51`).
- 3a. The ref is spelled `#17` or `017`: refused with `2` (`INV-MATTER-2`).
- 6a. Every verb the `matter` group does not have (`matter refresh`, `matter link`, ...) is an
  unknown command (`INV-MATTER-54`).

### `JOURNEY-MATTER-NOTE` — tell the next agent when to open a link <!-- uuid: 0c91e5b8-4a7d-42f3-86b1-d7e2a35f9c60 -->

**Primary actor:** an agent. **Other actors:** a second agent. _Requires:_ `INV-MATTER-4`,
`INV-MATTER-60`, `INV-MATTER-61`, `INV-MATTER-62`, `INV-MATTER-63`, `INV-MATTER-64`,
`INV-MATTER-65`, `INV-MATTER-66`, `INV-MATTER-67`, `INV-MATTER-68`, `INV-MATTER-69`,
`INV-MATTER-70`, `INV-MATTER-72`, `INV-MATTER-73`, `INV-MATTER-74`, `INV-MATTER-75`, `INV-MATTER-76`,
`INV-MATTER-77`, `INV-MATTER-78`, `INV-MATTER-79`, `INV-MATTER-80`, `INV-MATTER-81`,
`INV-MATTER-82`. _Includes:_ none.

1. A matter holds `pr:123` and no note. Its facts carry no note field, byte for byte as before
   notes existed (`INV-MATTER-4`, `INV-MATTER-64`).
2. The agent notes the link with the text `  read first  `: the stored note is `read first`, with
   the actor and the time, and the result is `added` (`INV-MATTER-60`, `INV-MATTER-61`).
3. A second agent notes it again with the same text: `already_present`, and the first agent's
   `note_by` and `note_at` stay. With other text the result is `updated` and both change
   (`INV-MATTER-61`).
4. Someone adds `pr:123` again: nothing changes and the note stays, because a link is identified by
   its relation and target alone (`INV-MATTER-63`).
5. The agent clears the note: the three fields leave the entry. Clearing again says no note was
   there (`INV-MATTER-62`).
6. The agent removes the link and its note goes with it (`INV-MATTER-63`).
7. A second agent reads the matter with `matter show 17 --json`: each row the matter holds shows its
   written note (`note_source` `matter`), each other row the first meaningful line of its own text
   (`note_source` `item`), and a stored issue shows its `backend`; the text form prints a `note:` or
   `item:` line under the row (`INV-MATTER-75`, `INV-MATTER-76`, `INV-MATTER-77`, `INV-MATTER-78`).
8. Starting from the item instead, the agent runs `pr show 123`: the link to matter 17 carries that
   matter's `note` with `note_source` `matter`; a matter whose link has no note, or that holds the PR
   only through its own `source` metadata, shows neither field (`INV-MATTER-26`, `INV-MATTER-79`).
9. The operator exports the matters and imports the file into a new store: every note comes back,
   and a second export is byte-identical to the first; a matter without notes exports as it did
   before notes existed (`INV-MATTER-80`, `INV-MATTER-81`).

Extensions:

- 2a. The text is empty, has a line break, starts with `~` or is longer than 120 characters: refused
  naming `links` (`INV-MATTER-60`).
- 2b. The target is not a link the matter holds: nothing changes and the answer says so
  (`INV-MATTER-61`).
- 2c. The call names more than one target, or none, or `--note` with `--clear-note`: refused with `2`
  (`INV-MATTER-67`). The call is `add 17 pr:123 --note "the fix" --actor <session-id>`, and the
  reply lists the link and then `note:pr:acme/api#123` (`INV-MATTER-68`); with no actor it is `7`
  (`INV-MATTER-70`).
- 2d. The agent writes `add 17 https://github.com/acme/api/pull/123 --clear-note` or notes
  `issue:abc-9` where the store holds `ABC-9`: every spelling reaches the one stored link
  (`INV-MATTER-74`).
- 2e. The target is a bead that points at the matter through its `source` metadata: the call writes
  the matter's own link, so the note has a link to sit on (`INV-MATTER-72`).
- 2f. The matter's parent has since closed: noting the unchanged parent link still works, while
  naming a different closed parent is refused (`INV-MATTER-73`).
- 6a. An import line whose note lacks `note_by` or `note_at`, or whose `note_at` is not an RFC 3339
  time, is refused (`INV-MATTER-65`).
- 6b. A write on a closed matter that changes nothing but a note is told apart from other writes by
  comparing the facts with every note removed (`INV-MATTER-66`); it is accepted and the matter stays
  closed, while a note on a link the matter does not hold is `11` (`INV-MATTER-69`).
- 9a. A hand-edited import line has a note that is too long, starts with `~`, has no `note_by` or has
  a `note_at` that is not a time: the import fails with `2` naming `links` or `external_refs` and
  writes nothing (`INV-MATTER-82`).

## The record

A matter is an `entity` row of type `matter`, keyed like every entity by its repository (the primary
repository), its type and its id.

- **Id.** A positive integer that `pg-desk` assigns and never reuses. The counter is the `meta` key
  `matter.last_id`, which holds the last id issued (0 on a store that never held a matter) and
  advances in the transaction that inserts the matter, so a create that fails uses no id and two
  concurrent creates get different ids. An id is at most 2^53-1 (9007199254740991), the largest
  integer every JSON reader reads exactly: an import refuses an id or a header counter above it, and
  a create once the counter has reached it is refused and writes nothing, so the counter never
  wraps to a negative id.
- **Ref spellings.** Every verb that takes a matter accepts `17`, `matter:17` and `MATTER:17` (the
  prefix in any case), with surrounding spaces ignored. It refuses `0`, a negative number, a number
  with a leading zero (`017`), `#17`, `matter:` with nothing after it and anything that is not a
  number, with exit `2`. Output always writes a matter as `matter:17 "<title>"` (JSON carries both
  the number `id` and the string `ref` `matter:17`), because a bare number reads like a pull-request
  number. A matter ref is recognized by its own spelling before any ticket key pattern is consulted,
  so a configured ticket key pattern never reinterprets it as a ticket key.
- **Facts.** The facts document has one section, `matter`, holding:
  - `title`: required, 1 to 200 characters, one line (no line break);
  - `description`: free text, MAY be empty and MAY span lines;
  - `status`: `open` or `closed`;
  - `tags[]`: each lowercased on input, then 1 to 40 characters of lowercase letters, digits and
    `-`, starting with a letter or a digit; unique and kept sorted;
  - `external_refs[]`: each `{url, label}` and, when the matter carries a note on it, `note`,
    `note_by` and `note_at` (see "Notes"), for things `pg-desk` does not store (a design document, a
    branch, a pull request outside the primary repository); `url` is an absolute URL with a scheme and
    a host, `label` MAY be empty, and two refs never share a URL;
  - `links[]`: each `{relation, target}`, target `{type, id}` (see "Links"), and, when the matter
    carries a note on the link, `note`, `note_by` and `note_at` (see "Notes"); a matter with no note
    has facts byte-identical to those of a store that predates notes;
  - `created_at` (required, an RFC 3339 time) and `created_by` (required, not blank), and, only while the matter is closed, `closed_at`, `closed_by` and
    `close_reason` (absent when no reason was given). Reopening removes the three closed fields.

  A field the section does not define is refused wherever facts are read from input (an import line).

- **Columns.** `repo` is the primary repository; `entity_type` is `matter` and `entity_id` the
  decimal id; `facts` is the facts document; `as_of` is the time of the last write; `content_hash` is
  the hash of the facts; `active` is 1 while open and 0 while closed; `first_seen_at` is `created_at`;
  `stale` is 0; `version` is the matter's version; `head_sha`, `hydrated_at`, `backend`, `watched`,
  `list_fp`, `read_attempt_at` and `read_ok_at` are NULL; the narrow projection column is whatever its
  trigger writes (see [`store-schema.md`](store-schema.md), "The narrow entity projection").
- **Versions and change records.** Every verb write that changes the facts bumps the version and
  appends one change-log record, origin `pg-desk`, of kind `matter_created`, `matter_updated`,
  `matter_closed` or `matter_reopened`. A link change is a `matter_updated`. A write that changes
  nothing bumps nothing and appends nothing. An import keeps the exported version and appends one
  `matter_imported` record at that version.
- **History is coarse.** `pg-desk matter history <n> [--limit N] [--json]` is the group's own verb:
  it prints the matter's change records newest first in the JSON of the generic `history` (see
  [`history.md`](history.md)) and in the generic line with the version added after the sequence,
  `<seq>  v<version>  <time>  <kinds>  origin=<origin>`, so each shows its version, kind and time. A missing matter exits
  `4`, where the generic verb prints an empty list. The change log holds no actor and no facts, so the
  history does not say who changed what or what the old value was.
- **Pruning.** Change-log pruning never deletes a record of type `matter`, so a matter's history is
  kept for its whole life.

- **INV-MATTER-1.** <!-- uuid: 9ee793a7-b68d-4b99-a871-ef573f39d721 --> A matter id MUST be a positive integer assigned by
  `pg-desk` and never reused. The counter `matter.last_id` MUST hold the last id issued and MUST
  advance in the same transaction as the insert, so a failed create uses no id and two concurrent
  creates, from two store handles, get different ids. An id MUST NOT exceed 2^53-1: `import` MUST
  refuse with `2` an id or a header counter above it, and an allocation past it MUST be refused
  with nothing written.
- **INV-MATTER-2.** <!-- uuid: 03c4b25e-ebac-4c27-88e3-b610cd62c100 --> Every verb that takes a matter MUST accept `17`,
  `matter:17` with the prefix in any case, and either with surrounding spaces, as id 17, and MUST
  refuse `0`, a negative number, a leading zero, `#17`, an empty id and a non-number with exit `2`.
  Human output MUST write a matter as `matter:<n> "<title>"` wherever it names a matter in a heading
  line or in a matters-around list (parent, children, related); the answer lines that only count or
  confirm (an `import` answer, the `parent` column of a `list` line, a `history` header) MAY name a
  matter by its bare `matter:<n>`.
- **INV-MATTER-3.** <!-- uuid: 2be95c2e-ea7b-403c-988e-a4d9d60f411d --> A matter ref MUST be recognized by its own spelling
  (bare digits, or the `matter:` prefix in any case) before any ticket key pattern is consulted, so a
  configured ticket key pattern MUST NOT reinterpret a matter ref; and the id spellings (`17`,
  `matter:17`, `MATTER:17`) MUST NOT match any ticket key pattern of the shipped example
  configuration.
- **INV-MATTER-4.** <!-- uuid: 9becd399-2388-4f4c-8403-001a59207174 --> A matter's facts MUST sit under one `matter` section
  holding exactly the fields above. A title MUST be 1 to 200 characters with no line break, the
  status MUST be `open` or `closed`, the three closed fields MUST be present only while the matter is
  closed, `created_at` MUST be present as an RFC 3339 time and `created_by` MUST be present and not
  blank, and a title, status or field that breaks this MUST be refused with exit `2` naming the
  field. A link or external ref MAY also carry the note fields `note`, `note_by` and `note_at`
  (`INV-MATTER-60` to `INV-MATTER-65`); an entry without a note MUST NOT carry any of the three.
- **INV-MATTER-5.** <!-- uuid: 9ad384d5-ec56-4d0c-8ccd-95db0c753eea --> A tag MUST be lowercased on input and then MUST be 1 to
  40 characters of `a`-`z`, `0`-`9` and `-` starting with a letter or digit, else it is refused with
  exit `2`; the stored tags MUST be unique and sorted.
- **INV-MATTER-6.** <!-- uuid: cdf23248-5109-44b7-b053-99e0eb340499 --> An external ref MUST carry an absolute URL with a scheme
  and a host, else it is refused with exit `2`, and the stored refs MUST NOT share a URL. A
  `--add-ref` value MUST be split at its last `=` into URL and label when the text before that `=` is
  an absolute URL, and taken whole as the URL otherwise.
- **INV-MATTER-7.** <!-- uuid: 4f87f6c8-90a9-4a26-9aa0-eddfa6e9aad8 --> A matter row MUST carry the columns listed above:
  `repo` the primary repository, `as_of` the last write's time, `content_hash` the hash of the
  facts, `active` 1 while open and 0 while closed, `first_seen_at` equal to `created_at`, `stale` 0,
  and `head_sha`, `hydrated_at`, `backend`, `watched`, `list_fp`, `read_attempt_at` and `read_ok_at`
  NULL. A global `--repo` MUST NOT move a matter verb's reads or writes off the primary repository;
  it only selects the repository a bare pull-request number resolves against (`INV-MATTER-18`).
- **INV-MATTER-8.** <!-- uuid: 99ad36d7-959c-4919-b063-33461ebb83b6 --> Every verb write that changes the facts MUST bump the
  version by one and append exactly one change-log record, origin `pg-desk`, of the verb's kind
  (`matter_created`, `matter_updated` for every other change including a link change,
  `matter_closed`, `matter_reopened`), in the same transaction; a write that changes nothing MUST
  bump nothing and append nothing.
- **INV-MATTER-9.** <!-- uuid: 799c7c74-ec62-408a-b5af-7caef03d4b68 --> `matter history <n>` MUST list the matter's change
  records newest first, `matter_imported` included, with version, kind and time (on each text line
  and in the JSON), MUST honor `--limit`, and MUST exit `4` for a matter that does not exist.
- **INV-MATTER-10.** <!-- uuid: 05ccf139-57e8-489a-879d-df6cebf2bbf3 --> Change-log pruning MUST NOT delete a record of type
  `matter`, whatever its age and whatever consumers exist.

## Links

A link is a `{relation, target}` entry in the matter's `links[]`. The relations are a closed set:

| Relation   | Target                    | Meaning                                              |
| ---------- | ------------------------- | ---------------------------------------------------- |
| `includes` | `pr`, `issue` or `thread` | the item is part of this matter                      |
| `parent`   | `matter`, at most one     | this matter is a sub-matter of the target            |
| `related`  | `matter`                  | the target is related work, neither parent nor child |

- **Derived rows.** Every matter write, whether or not it changes `links[]`, replaces the matter's
  cross-reference rows of origin `derived:matter`, in the same transaction, so that they equal
  `links[]`: one row per link, from the matter to the target, with the link's relation. The facts
  are the record; the rows exist only for reverse lookups (the children of a matter, the matters
  that include an item, the other side of a `related` link). A matter's own links are always read
  from its facts. Nothing else writes these rows (no extractor reads a matter, and the hydration
  that replaces an entity's derived rows never runs for a matter), so they can disagree with the
  facts only through direct tampering; `doctor` reports such a matter, and the next write that changes it, or
  an import (`pg-desk matter export --output f`, then `pg-desk matter import f`), rewrites them. A
  call that changes nothing writes nothing, so it repairs nothing (`INV-MATTER-15`). Nothing repairs them when the store opens.
- **Children are not stored.** A matter's children are the matters whose `parent` names it, found
  from the derived rows. A `parent` that would make a cycle (the target is the matter itself or one
  of its descendants) is refused.
- **`related` is held per side.** Each matter holds its own link to the other, because the note on
  either side describes the other matter differently. `relate 4 9` writes 4's link to 9 when 4 holds
  none, even when 9 already holds one to 4, and writes only matter 4; `relate 9 4` writes 9's own
  link. A pair is related when either side holds a link, and both matters' reads list the other.
  `unrelate 4 9` removes 4's link and its note and leaves 9's, so the pair stays related while 9
  holds a link; when 4 holds none it exits `4`, and when 9 holds one the remedy says so:
  `matter:9 holds the link; remove it there: pg-desk matter unrelate 9 4`. The other matter must
  exist, and its status does not matter because it is not written. A link stored on the lower id by
  an earlier version stays valid with no migration. A matter cannot be related to itself. (This
  amends ADR 0138's rule that the link is stored once, on the lower id.)
- **Duplicates and absences, one rule.** On an open matter, adding what is already there reports it as
  `already_present`, writes nothing for it and exits `0`: an `includes` already in `links[]`, a
  `related` link the named matter already holds, the same parent again, a `--add-tag` of a present tag, a `--add-ref` of a present URL (the stored label
  is kept). Removing what is not there exits `4` and writes nothing: a `remove` of an absent
  `includes`, an `unrelate` of a link the named matter does not hold, a `--remove-tag` or `--remove-ref` of an
  absent value, `--no-parent` on a matter with no parent. A write to a closed matter is refused with
  `11` before this rule applies, even when every value it names is already present, except a call
  that changes nothing but a note (see "Changing a matter" and "Notes").
- **Targets need not be stored yet.** A `pr`, `issue` or `thread` target that `pg-desk` has never
  stored is accepted. An issue key that matches a configured ticket key pattern, compared without
  regard to case, is upper-cased (`issue:abc-9` is stored as `ABC-9`), so it meets the stored entity
  when that arrives; any other issue id (a bead id) and a thread id are kept as given. A `matter`
  target MUST exist.
- **Pull requests in the primary repository only.** A matter's rows carry the primary repository,
  and a row is found from its target only under the row's own repository, so a pull request of
  another configured repository could not find its matter. A pull request is accepted as `pr:123`,
  `pr:#123`, `pr:acme/api#123` or its URL when it resolves to the primary repository; one in any other
  repository, configured or not, is refused with exit `2` and the remedy
  `matter links take PRs in <primary> only; record it with: pg-desk matter update <n> --add-ref <url>`.
  It goes in `external_refs` until rows can cross repositories. A bare number (`pr:7`, `pr:#7`)
  resolves against the global `--repo` when one is given, as in every `pg-desk` verb, so under
  `--repo` naming another repository it is that repository's pull request and is refused the same
  way; a ref that names its repository is not moved by `--repo`.
- **Typed refs only.** An item ref carries its type. One given without it is refused with exit `2`
  and a remedy naming the typed spelling of what it looks like: `123` and `acme/api#123` give
  `write the type first: pr:123` (`pr:acme/api#123`), a ticket key such as `ABC-10` gives
  `issue:ABC-10`, and anything else names the `<type>:<id>` form.
- **Beads join by themselves.** `matter` is an accepted `source_type` for the derived `source` link
  (see [`links.md`](links.md), "Derived `source` links"). An agent-tracker issue whose metadata has
  `source_type` `matter` and a `source_id` in exactly a spelling a matter ref accepts (`17`,
  `matter:17`, `MATTER:17`, any of them with surrounding spaces) gets one derived `source` link to
  `matter:17`, its id normalized to `17`. A `source_id` that is not
  such a spelling (`017`, `x`) yields no link, as an unknown type does. A `source_id` naming a closed
  or missing matter still yields the link. The issue is a direct member of the matter (`via`
  `source`) and is not copied into `links[]`. `matter add` of such an issue writes the matter's
  own `includes` link (so a note can be set on it) and reports `added`; once both sides hold a link,
  `matter remove` removes only the matter's own link and the issue stays a member through its
  `source`, with the item's own text in place of a note. `matter remove` of an issue that is a member
  only through `source` is refused
  with exit `11` and the remedy
  `it joined through its source metadata; change the issue's source_type or source_id`.
- **The generic link verbs refuse matters.** `pg-desk <type> link add` and `link remove` refuse a
  `matter:` end with exit `2` and the remedy
  `a matter's links live in the matter; use pg-desk matter add, remove, relate or update --parent`,
  and change no row. So every link that involves a matter comes from a matter's facts or from a
  bead's metadata, and there is one record of each.
- **A matter holds direct connections only.** A matter's `links[]` and `external_refs[]` hold what
  the matter connects to directly, and a note is written only for those. The matter records no hop:
  an agent MAY follow a link from a member to what that member links to, but there is no entry or
  note for it in the matter.
- **Who holds a link.** A link between a matter and an entity is held by the entity side (a bead's
  `source` metadata, a child's own `parent` link), by the matter side (an entry in the matter's
  `links[]`), or by both; each side manages its own fields. A matter's read draws on both: where the
  matter holds the link, the note on it is used, and where only the entity side holds it, the item's
  own text is used. An agent that sees a link only on the entity side MAY add the matter's side in
  order to write a note.
- **Kept off the members, and members kept off the matter.** Linking an item to a matter is not a
  change to the item: a matter write appends no record to any pull request, issue or thread. Nothing
  an item does appends a record to a matter (see "Kept out of the pipeline"). Only the matter verbs
  and `import` append records of type `matter`.

- **INV-MATTER-11.** <!-- uuid: a1b84bc6-5b8e-4996-a42b-97e281c17b42 --> A link's relation MUST be `includes` with a `pr`,
  `issue` or `thread` target, `parent` with a `matter` target, or `related` with a `matter` target; a
  matter MUST have at most one `parent`; anything else (another relation, an `includes` of a matter,
  an unknown target type) MUST be refused with exit `2`.
- **INV-MATTER-12.** <!-- uuid: a37e4a3e-c5ae-4f66-9ace-087125ff94ae --> Every matter write, including one that leaves `links[]`
  unchanged and including an import, MUST leave the matter's `derived:matter` rows equal to its
  `links[]`, written in the same transaction as the row. A matter's own links MUST be read from its
  facts, never from the rows. A path other than a matter write MUST NOT write those rows, and opening
  the store MUST NOT repair them.
- **INV-MATTER-13.** <!-- uuid: 692d61ea-c409-4a86-8349-048750b7d97b --> A matter's children MUST be the matters whose `parent`
  names it, read from the derived rows. A `parent` naming the matter itself or one of its descendants
  MUST be refused with exit `11`.
- **INV-MATTER-14.** <!-- uuid: ebd30abb-fdf2-42fc-8c3f-0b7404b854ae --> A `related` link MUST be held per side: each
  matter MAY hold its own link to the other, and a pair MUST count as related while either side holds
  one, so both matters' reads MUST show it (`INV-MATTER-71`); a matter related to itself MUST be
  refused with exit `2`.
- **INV-MATTER-15.** <!-- uuid: 2701244c-8164-4ee8-aee8-e559f7d0a5e3 --> On an open matter, adding an `includes` already present,
  a `related` link the matter already holds, the current parent, a present tag or a present URL MUST
  report `already_present`, MUST write nothing for it and MUST exit `0`; a call in which every named
  value is already present MUST append no record. An issue that points at the matter only through
  `source` is not already present (`INV-MATTER-72`). On a closed matter the closed rule of
  `INV-MATTER-37` comes first.
- **INV-MATTER-16.** <!-- uuid: 690515f4-ec96-40b3-bf73-2657edcb2aa2 --> A verb naming a matter that does not exist, a `remove`
  of an absent `includes`, an `unrelate` of a link the named matter does not hold, a `--remove-tag` or
  `--remove-ref` of an absent value, a `--no-parent` on a matter with no parent and a `--clear-note` of
  an absent note or on a link or ref the matter does not hold MUST exit `4` and write nothing.
- **INV-MATTER-17.** <!-- uuid: 6186f234-0d0c-4214-a78c-7f1a6dfaabd4 --> A `pr`, `issue` or `thread` target MUST be accepted
  whether or not the store holds it; an issue key matching a configured ticket key pattern without
  regard to case MUST be upper-cased; a `matter` target that does not exist MUST be refused with exit
  `4`.
- **INV-MATTER-18.** <!-- uuid: bedafc33-532e-4275-a0e4-3a880a90cd70 --> A `pr` target MUST be accepted as `<n>`, `#<n>`,
  `<owner>/<repo>#<n>` or its URL when it resolves to the primary repository, and a pull request of
  any other repository MUST be refused with exit `2` and the remedy line naming `--add-ref`,
  wherever a link is given (`create --add`, `add`, an import line). A bare `<n>` or `#<n>` MUST
  resolve against the global `--repo` when one is given (so it is refused when that is not the
  primary repository), and `list --member` MUST resolve it the same way. An item ref given without
  its `<type>:` MUST be refused with exit `2` and a remedy naming its typed spelling.
- **INV-MATTER-19.** <!-- uuid: 82337299-1c55-4d53-bc67-27150bd508de --> An issue whose metadata has `source_type` `matter` and a
  `source_id` in exactly a spelling a matter ref accepts (`INV-MATTER-2`: `17`, `matter:17`,
  `MATTER:17`, with or without surrounding spaces) MUST get one derived `source` link to that matter,
  normalized to the bare id, whether the matter is open, closed or missing; any other `source_id`
  MUST yield no link and no error. Such an issue MUST be a direct member via `source`, MUST NOT be
  copied into `links[]` by the metadata, MUST leave the matter when the metadata goes unless the
  matter holds its own `includes` link (`matter add` writes it, `INV-MATTER-72`), and a `matter remove`
  of it while it is a member only through `source` MUST be refused with exit `11` and its remedy.
- **INV-MATTER-20.** <!-- uuid: ddd07525-15b3-43c9-9233-29d662b03b0b --> `pg-desk <type> link add` and `link remove` MUST refuse
  a `matter:` end with exit `2` and the remedy line naming the matter verbs, and MUST change no row.
- **INV-MATTER-21.** <!-- uuid: da9cabcb-28e5-48a1-b60d-3c58d376fa70 --> A matter write MUST append no change-log record to any
  pull request, issue or thread, and records of type `matter` MUST be appended only by the matter
  verbs and `import`.

## Notes

A **note** is one line that tells an agent when to open what a matter links to, so the read of a
matter works as an index. It is a field of the link or ref it describes, not a record of its own.

- **Where a note lives.** On an entry of the matter's own `links[]` or `external_refs[]`, as
  `note`, `note_by` and `note_at`. There is no separate list of notes, and a note cannot exist
  without the link or ref it sits on. Removing a link or ref (`remove`, `unrelate`,
  `update --no-parent`, a change of `--parent`, `--remove-ref`) removes its note with it.
- **Which rows carry a written note.** Every link and ref the matter holds: an `includes` member,
  the parent, a related matter whose link this matter holds, and an external ref. A row the matter
  does not hold shows the item's own text instead (see "Reading a matter"): a bead joined only
  through its `source` metadata, a child matter, a related matter that holds the only link, a
  reached member and a related item.
- **The text.** Trimmed, valid UTF-8, one line (no CR, LF, VT, FF, NEL, LS or PS inside), 1 to 120 runes after trimming (counted as titles are), and it
  MUST NOT start with `~`; a text that breaks this is a usage problem (`2`). `note_by` and `note_at`
  are present exactly when `note` is.
- **`note_by` and `note_at`.** `note_by` is the actor, resolved as `create` and `close` resolve
  theirs: `--actor A`, else the configured actor, else exit `7`, and only on a call that carries
  `--note`. `note_at` is the time of the write's single clock reading. Setting a note to the text it
  already holds changes neither.
- **The flags.** `--note <text>` sets the note, and `--clear-note` removes it, for the one target a
  call names, on `add`, `relate` and `update` only (see "Changing a matter"). A note is set on the
  call that creates the link, or on a call whose link is already present, so a note can never be set
  on a target the matter does not link to. `--note` and `--clear-note` together are a usage problem.
  A target is spelled as the link verbs spell it, and every spelling of one item reaches the one
  stored link (`pr:123` and the pull request's URL; `issue:abc-9` and `ABC-9`).
- **A closed matter.** A call with `--note` or `--clear-note` is accepted on a closed matter when it
  changes nothing but the note, that is, when the link or ref is already present and the call makes
  no other change. The matter stays closed; the write bumps the version and appends a
  `matter_updated` record. Any other write on a closed matter stays refused with `11`.
- **No downgrade.** Once any matter carries a note, an older `pg-desk` cannot read that matter (see
  "Export and import").

## Kept out of the pipeline

Nothing gathers or hydrates a matter. Every path that walks all entity types or all entity rows
skips `matter` rows, and the skip is the default of the store's listing of entity rows, so a walk
added later inherits it. These see matters: the matter verbs, a typed `show` of a linked item (its
links list), the `history` of a matter, `status`'s entity count, export and import, and `doctor`'s
`matter:` block.

The walks the exclusion covers, by what the operator or the system sees:

1. **Change-flow observation**: the per-type active counts, the due backlog, the change-log record
   counts by kind and the consumer figures that `status`'s `change_flow` section and the `/metrics`
   change-flow families show. A never-hydrated row counts as due, so an open matter would otherwise
   sit in the due backlog forever.
2. **The attention evaluator's projection**, behind `attention list`, `attention explain`, the
   attention plugin and the dashboard payload, which builds a view and a trace for every active
   entity that is not a pull request.
3. **Attention grouping's read of a repository's link rows**: no group is keyed or joined through a
   link with a `matter` end.
4. **`pg-desk <type> show --refresh`**, which refreshes every stored linked entity: a `matter` end is
   skipped, with no connector call and no hydration recorded.
5. **Link-change propagation from a member's change**: the records a change to an entity appends to
   every entity linked to it skip a `matter` end.
6. **Link-set records** at each place an entity's own derived link set changes (a hydration, a
   change-feed row, the generic link verbs): when a bead gains or loses its `source` link to a
   matter, the matter end gets no record.
7. **The issue poll's listing diff**, which picks the added and changed entities of a listing.
8. **The remote age sweep**, which re-hydrates active entities by age.
9. **The local reconcile tier**, which re-emits a `reconcile` record for an entity whose last record
   is old.
10. **The `--reset` replay** of `<type> changes`, which replays active entities to the consumer.
11. **The unflagged-member count** of a backend instance, both its owning and its listed half.
12. **The owning backend's held and watched entity sets**.
13. **The orphan reads** (watched issues no watched query lists) and the oldest orphan read age series
    built on them.
14. **The watched-entity count series**, by type and backend.
15. **Stack parents** looked up while a pull request is gathered.
16. **The pull-request dependency index** (stack dependencies derived at read time).
17. **The issue dependents index** (an agent-tracker issue's blocking dependencies).
18. **The focus rank's load** of entities and their interpretations, annotations and links.
19. **`pg-desk focus select --repair`**'s list of candidate entities.
20. **The dashboard and HTTP API payload**, including its hidden and WIP read.
21. **`pg-desk issue backfill-backend`**.
22. **The `open` lists**: the typed `<type> open` list of every active stored entity of a type, and
    the bare `open`.
23. **`doctor`'s count of Jira issues lacking a status category**.
24. **`doctor`'s issue change-flow gates and reports**.
25. **`doctor`'s list of the members that keep a baseline open**.
26. **`doctor`'s choice of the entity its focus view-contract probe runs on**.

- **INV-MATTER-22.** <!-- uuid: 2e9edbf2-edab-4146-a058-c9729b19ddb9 --> Every walk listed above MUST skip a matter row: its
  output and effects MUST be what they would be with no matter in the store. `status`'s entity count
  MUST still count matters.
- **INV-MATTER-23.** <!-- uuid: 33ad7f89-e6b2-4d78-9dd8-3430d471717c --> An open, never-hydrated matter MUST yield no entry in
  the change-flow observation, in `status`'s due backlog or in any metric series labelled with the
  type `matter`.
- **INV-MATTER-24.** <!-- uuid: 6a65fadc-0eaf-4038-a70c-b7f22dcd5efe --> The attention evaluator MUST yield no view and no trace
  for a matter row.
- **INV-MATTER-25.** <!-- uuid: a7b21456-e495-488e-8318-f3058bc92462 --> A change to a member (through a hydration, a feed row
  or `show --refresh`) and a bead gaining or losing its `source` link to a matter MUST append no
  change-log row of type `matter`, and `show --refresh` MUST make no connector call and record no
  hydration for a `matter` end.

## The typed show of a linked item

The typed `show` of a pull request, an issue or a thread (see [`show.md`](show.md)) lists, among its
links, each matter the item is a direct member of: through an `includes` link (relation `includes`,
origin `derived:matter`) or through the item's own `source` link (relation `source`). Each such link
entry carries the matter's title and, when the matter's own `includes` link to the item carries a
note, that note (`note`, with `note_source` `matter`); there is no fallback line there, and a matter
the item joins only through its own `source` metadata shows no note. A matter that only reaches the item is not listed there;
`matter list --member` answers that wider question. Every link entry of `pg-desk.view/v1` carries
`known`, false when the store has no row for the linked entity, so a bead whose `source` names a
missing matter shows it.

- **INV-MATTER-26.** <!-- uuid: 44c37ced-2447-4e8e-bcd2-d2bff57c1ebc --> `pr show`, `issue show` and `thread show` MUST list the
  matters the item is a direct member of, with each matter's title, and MUST NOT list a matter that
  only reaches it. Every link entry of `pg-desk.view/v1` MUST carry `known`, false when the linked
  entity has no stored row. A matter link MAY also carry the matter's note (`INV-MATTER-79`).
- **INV-MATTER-79.** <!-- uuid: 21ea9d62-5a73-4744-a7e7-b16a3dcb8099 --> A matter link of the typed show MUST carry `note` and `note_source` `matter` exactly when
  that matter's own `includes` link to the shown item carries a note, and MUST carry neither field
  otherwise: for a noteless link, for a matter the item joins only through its own `source` metadata,
  and for every other link. `note_source` MUST NOT take any other value, so a fallback line is never
  shown there, and the two fields MUST be omitted from the JSON when empty.

## Reading a matter

`pg-desk matter show <n> [--json] [--depth 0|1]` is the `matter` group's own `show`; it has no
`--refresh`. The read is local and offline: it opens the store read-only, calls no network and
writes nothing. It reads the matter's own links from its facts and uses the derived rows only for
reverse lookups.

1. **Direct members**: every `includes` target, and every issue whose `source` link names the matter.
2. **Reached members** (`--depth 1`, the default; `--depth 0` lists none): every entity one link away
   from a direct member by a relation that means "the same work": `work`, `jira`, `source`, `mentions`
   and a `references` link of external origin. Links are followed in both directions. An incoming
   link row lives under its source entity's repository, so the incoming lookups query every
   configured repository: an issue member reaches its `jira` and `work` pull requests in any
   configured repository, although only primary-repository pull requests can be direct members.
   Expansion starts only from direct members and never continues from a reached one. An entity of
   type `matter` is never a reached member (a bead's `source` link leads back to the matter itself),
   and an entity that is a direct member is not also a reached one.
3. **The hub cap.** A direct member that reaches more than `matter.reach_cap` entities (default 20,
   see [`config.md`](config.md)) by one relation contributes none by that relation and is flagged
   `truncated`; it is a hub, such as an epic or a digest thread.
4. **Related items, not members**: the entities a direct member depends on or is blocked by (stored
   links and the dependencies derived at read time) and a direct member's own `parent`, unless they
   are members themselves: such an entity is listed only as a member, never also as a related item.
5. **Matters around it**: the parent, the children and the `related` matters (a related matter
   appears when either side holds a link), each with id, ref, title, status and tags. Their links
   are not expanded: an agent that needs a child's items reads that child, which keeps a large
   parent's read small.

The read is an index: each row says when to open it. A row the matter holds (see "Notes") shows the
note on the matter's own link or ref; any other row, and a held row without a note, shows a
fallback line taken from the item's own text, marked as such. The fallback is the first meaningful
line of the item's stored text, trimmed and cut to 120 runes with `…`:

| Row      | Stored text                             | Fallback                                    |
| -------- | --------------------------------------- | ------------------------------------------- |
| `pr`     | the pull request's body                 | its first meaningful line                   |
| `issue`  | the issue's description (may be absent) | its first meaningful line; none when absent |
| `thread` | the thread's text                       | none: its first line is already the title   |
| `matter` | the matter's `description`              | its first meaningful line                   |
| `ref`    | none                                    | none: the label is already printed          |

A **meaningful line** is a non-empty line that is not only Markdown heading marks, not a heading
whose text is a common template word (`Summary`, `Description`, `Context`, `Why`, and a few like
them), not an HTML comment, not a horizontal rule and not an empty checkbox template line. A text
with no meaningful line has no fallback.

Each row, the parent, each child, each related matter and each external ref carries `note` (the
written note, else the fallback, else absent) and `note_source` (`matter` for a written note, `item`
for the fallback, absent when there is neither); a written note adds `note_by` and `note_at`. Each
member and related item also carries `backend`, the entity's stored backend (absent when it is not
stored), so an agent can tell an agent-tracker issue from a tracker issue without a typed show per
row. All of these are additive under `pg-desk.matter/v1`, and a read of a matter with no note and no
fallback text is unchanged. In the human form a note prints on its own indented line under its row,
`note: <text>` for a written note and `item: <text>` for a fallback, without `note_by` and
`note_at`.

Each member carries `type`, `id`, `title`, `state`, `url`, `snapshot_at` (its snapshot time),
`stale`, `known` (false when the store has no row), `truncated` and `via`: null for a direct member,
else the one link that reached it as `{from, relation, direction}`, where `from` is the direct
member's ref and `direction` is `out` (the link runs from the direct member) or `in`. When several
links reach an entity, `via` is the first by the relation order of item 2 and then by the direct
member's id. Members are ordered direct first, then by type (`pr`, `issue`, `thread`), then by id.
A member the store does not hold is also listed in `not_stored[]` as `{type, id, remedy}`, `remedy`
being `pg-desk <type> refresh <id>`. A related item carries the same fields, its `via` naming the
direct member and the link that relates it: `depends_on` (`out`) for a dependency, `blocks` (`in`)
for a bead that blocks the member, and `parent` (`out`) for the member's parent; when several links
relate it, `via` is the first in that order and then by the direct member's id. Related items are
ordered as members are.

The JSON form is the contract `pg-desk.matter/v1`, additive-only: `contract`, `verb`, `version`,
`matter` (`id`, `ref`, `title`, `description`, `status`, `tags`, `external_refs`, `created_at`,
`created_by` and the closed fields), `parent`, `children[]`, `related[]`, `members[]`,
`related_items[]`, `not_stored[]`, `counts` (`direct` and `reached` members, `related` items, `not_stored`) and
`as_of`, the oldest snapshot time among the stored members (absent when none is stored). Every
writing matter verb answers with the same document, its `version` the version after the write, plus
`changes[]`: one `{ref, result}` per ref or field the call named, `result` being `added`,
`already_present`, `removed` or `updated` (a field set to the value it already holds is
`already_present`), so an agent needs no second call to learn what happened.

Human output:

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

A matter with no note and no fallback text prints the same lines without the `note:` and `item:`
lines, the parent, children and related matters on one line. The parent, each child and each related
matter moves to a line of its own, later entries of one label indented under the first, as soon as
any of them has a note or fallback line.

Each member row gives the type, id, title, state, the age of its snapshot (minutes, hours or days;
`-` when not stored) and how it is a member: `direct` (`direct, truncated` for a hub) or the link
that reached it. A related item's row ends with how it relates to the direct member:
`<id> depends on it`, `it blocks <id>` or `parent of <id>`. A closed matter adds the line
`closed <time> by <actor>[: <reason>]` after its description, and a writing verb adds
`changes: <ref> <result>, ...`. The parent, each child and each related matter is written as
`matter:<n> "<title>" (<status>)`, so a closed sub-matter reads as done.

- **INV-MATTER-27.** <!-- uuid: 86b06ef1-5efe-45b9-9b4f-d4fdf1acedbd --> `matter show`, `matter list` and `matter history` MUST
  open the store read-only, MUST NOT call the network and MUST leave the store file byte-identical.
  `show` MUST read the matter's own links from its facts, even when its derived rows disagree, and
  `--depth` MUST accept `0` and `1` only (another value exits `2`), `1` being the default and `0`
  listing no reached member.
- **INV-MATTER-28.** <!-- uuid: 0c997e9f-f027-493a-b312-c88eda4be035 --> The direct members MUST be exactly the `includes`
  targets plus the issues whose `source` link names the matter.
- **INV-MATTER-29.** <!-- uuid: 1810a15b-942d-4266-897e-a6879ed52e8d --> At depth 1 the reached members MUST be the entities one
  link away from a direct member by `work`, `jira`, `source`, `mentions` or an externally recorded
  `references`, in either direction, the incoming links read under every configured repository;
  expansion MUST NOT continue from a reached member; a `matter` entity MUST NOT be a reached member;
  and a direct member MUST NOT also be listed as reached.
- **INV-MATTER-30.** <!-- uuid: 2c74757c-1deb-463f-94cf-fcca48865233 --> A direct member that reaches more than
  `matter.reach_cap` entities by one relation MUST contribute none by that relation and MUST be
  flagged `truncated`; one that reaches exactly the cap MUST contribute them all. `matter.reach_cap`
  MUST default to 20 when unset, and a zero, negative or non-integer value MUST fail the
  configuration load with an error naming the key.
- **INV-MATTER-31.** <!-- uuid: 4f816153-94d2-404e-a680-2082967cbacd --> The entities a direct member depends on or is blocked
  by, stored or derived at read time, and a direct member's `parent` MUST be listed as related items
  and MUST NOT be members, unless such an entity is a member itself (direct or reached), in which case
  it MUST be listed only as a member and never also as a related item.
- **INV-MATTER-32.** <!-- uuid: 53dd4f8e-18b6-487d-bd8d-49857fcae6e1 --> The read MUST list the parent, the children and the
  related matters with id, title, status and tags, and MUST NOT expand their links.
- **INV-MATTER-33.** <!-- uuid: 89ff219b-dd6c-4d76-9248-1050cc91f2f9 --> Each member MUST carry type, id, title, state, URL,
  snapshot time, `stale`, `known`, `truncated` and `via` as described above; members MUST be ordered
  direct first, then `pr`, `issue`, `thread`, then id; `via` MUST be chosen by the relation order and
  then the direct member's id; a member the store does not hold MUST be listed with `known` false and
  in `not_stored[]` with its refresh command, and the read MUST still exit `0`. A stored member MUST
  also carry its `backend` when it has one (`INV-MATTER-77`), and each member MAY carry the note
  fields of `INV-MATTER-75`.
- **INV-MATTER-34.** <!-- uuid: c01426fb-08ff-4410-a0e3-5e84bdcab9cd --> The JSON form MUST be `pg-desk.matter/v1`, additive-only,
  carrying `contract` and `verb`, and every writing matter verb MUST answer with that document plus
  `version` and `changes[]`, one `{ref, result}` per ref or field the call named. The note fields
  (`note`, `note_source`, `note_by`, `note_at`) and `backend` MUST be additive and omitted when
  empty, so a read of a matter with no note, no fallback text and no backend is unchanged
  (`INV-MATTER-75`, `INV-MATTER-77`).

## Finding a matter

`pg-desk matter list [--status open|closed|all] [--tag T ...] [--member <type>:<id>]
[--parent <n>] [--json]` lists matters, ordered by id, each with `id`, `ref`, `title`, `status`,
`tags`, `parent` and `members` (its direct member count); the JSON form is the contract
`pg-desk.matter-list/v1` (`contract`, `verb`, `matters[]`), additive-only. The default status is
`open`. `--tag` given twice needs both tags. `--member` answers "which matters is this item in",
counting direct and reached membership; with `--member` the default status is `all`, because a closed
matter that holds the item is the answer, not a reason to make a new one. The item is spelled as a
link target is (see "Links") and need not be stored; a pull request of any configured repository is
accepted, because a reached member may belong to one, and a bare number resolves against the global
`--repo` when one is given (else the primary repository). `--parent <n>` lists the children of matter `n`,
and exits `4` when it does not exist. An empty answer is exit `0`; the human form then prints the one
line `no matters`, so an empty answer is never silent (the JSON form carries an empty `matters` array).

- **INV-MATTER-35.** <!-- uuid: 4dfe834c-75a2-454e-967e-eca001b178b9 --> `matter list` MUST default to `--status open`, or to
  `all` when `--member` is given; repeated `--tag` MUST require every tag; `--member` MUST find the
  matters that hold the item directly or as a reached member, whether or not the item is stored;
  `--parent` MUST list exactly that matter's children; and the JSON form MUST be
  `pg-desk.matter-list/v1`.

## Changing a matter

- `pg-desk matter create --title T [--description D] [--add-tag T ...] [--parent <n>]
[--add <type>:<id> ...] [--add-ref <url>[=<label>] ...] [--actor A]`, with `--tag` and `--ref`
  accepted as aliases of `--add-tag` and `--add-ref`. It writes version 1 with every link, tag and
  ref it names.
- `pg-desk matter update <n> [--title T] [--description D] [--add-tag T] [--remove-tag T]
[--parent <n> | --no-parent] [--add-ref <url>[=<label>]] [--remove-ref <url>]`; the list flags MAY
  repeat. `update` with none of them, and `--parent` with `--no-parent`, exit `2`.
- `pg-desk matter add <n> <type>:<id> ...` and `pg-desk matter remove <n> <type>:<id> ...` (an
  `includes` link).
- `pg-desk matter relate <n> <m> ...` and `pg-desk matter unrelate <n> <m> ...` (a `related` link
  held by `n`; neither verb writes `m`).
- `--note <text>`, `--clear-note` and `--actor A` on `add`, `relate` and `update`, for the one
  target the call names:
  - `add <n> <ref> --note <text>`: exactly one ref;
  - `relate <n> <m> --note <text>`: exactly one `m`; the note is on `n`'s link;
  - `update <n> --add-ref <url>[=<label>] --note <text>`: exactly one `--add-ref` and no `--parent`;
  - `update <n> --parent <m> --note <text>`: no `--add-ref`; other change flags such as `--title` or
    `--add-tag` MAY go with the one target, and the call is then not note-only;
  - `--note` or `--clear-note` with more than one target, with none, alone on `update`, with
    `--no-parent` or with `--remove-ref` is a usage problem (`2`, `--note applies to the one target
this call adds`); `create` takes neither flag.
    Each reports the link and the note as two entries of `changes[]`, the note's `ref` being
    `note:<target ref>` and its result `added`, `updated`, `removed` or `already_present`.
    `--clear-note` of an absent note, or on a link or ref that is not already present, exits `4` and
    writes nothing. `--actor` without `--note` is accepted and has no effect.
- `pg-desk matter close <n> [--reason R] [--actor A]` and `pg-desk matter reopen <n>`. A `reopen` of
  an open matter reports `already_present`, writes nothing and exits `0`.

A `--add-ref` value is split at its last `=` when the text before it is an absolute URL:
`https://example.com/design=retry design` is the URL `https://example.com/design` with the label
`retry design`. A URL that itself holds `=` (a query string) is therefore given with a label, or with
a trailing `=` for none: `https://example.com/q?a=b=`.

Rules:

- Only these verbs and `import` change a matter. `pg-desk` MUST NOT close, reopen or rename a matter
  because of anything a linked item does.
- A closed matter is read-only: every write but `reopen` is refused with exit `11`, `close`
  included, with one exception: a call with `--note` or `--clear-note` that changes nothing but the
  note (its link or ref is already present, and it makes no other change) is accepted, and the
  matter stays closed (see "Notes"). The closed check comes before the duplicate rule, so the write is refused even when every
  value it names is already present (`add 17 <present>` on a closed matter 17 exits `11`, not `0`).
  On a closed matter the argument problems are checked first (a usage problem, `2`; a named matter
  or a `matter` target that does not exist, `4`), and the state checks of the links and values
  (already present, absent) are not evaluated, so such a call answers `11`: `remove 17 <absent>` on
  a closed matter 17 exits `11`, not `4`. Closing keeps the links.
- Closing a parent leaves its children as they are; the read and `list` show each child's own
  status.
  Giving a matter a closed parent is refused with exit `11`; an open child MAY leave a closed parent
  (`update --no-parent` writes only the child). `relate` and `unrelate` need `n` open, because
  only `n` is written; the other matter must exist, and may be closed.
- There is no delete. A matter created in error is closed with a reason.
- A verb that takes several refs is all or nothing: one refused ref fails the whole call, every bad
  ref is named, and nothing is written, the id counter included. An already-present ref is not
  refused: `add 17 <present> <new>` adds the new one, reports both in `changes[]` and exits `0`;
  `remove 17 <absent> <present>` exits `4` and removes nothing. When a call has problems of several
  classes, the exit code is the most fundamental one present: `2`, else `4`, else `11`.
- Every matter write (the verbs and `import`) holds one lock shared by the whole group, keyed
  `(primary repository, matter, *)`, for its whole transaction, because id allocation, the cycle
  check and the `related` rule read other matters. It is the store's cross-process lock in the
  store's own directory, so two processes and two store handles share it. The wait is the store's
  default lock timeout, 5 seconds. A wait that times out exits `9` and writes nothing; a caller MAY
  retry once. Reading verbs take no lock, and neither does `export`: it reads the matters and then
  writes only its one `meta` key, changing no matter.

- **INV-MATTER-36.** <!-- uuid: b90a7081-fc6d-4720-88cf-71209afc2658 --> A path other than the matter verbs and `import` MUST NOT
  change a matter, and `pg-desk` MUST NOT create, close, reopen or rename a matter because of anything
  a linked item does. `create` MUST write version 1
  with every link, tag and ref it names, and `update` with no change flag, or with both `--parent`
  and `--no-parent`, MUST exit `2`.
- **INV-MATTER-37.** <!-- uuid: 795f155f-1da8-4c29-b70b-d4cb0eecf423 --> On a closed matter every write but `reopen` MUST be
  refused with exit `11` and write nothing, even when every value it names is already present, except
  a call that changes only a note (`INV-MATTER-69`): the closed check MUST come before the duplicate
  rule of `INV-MATTER-15`; closing MUST keep the links; reopening MUST remove
  `closed_at`, `closed_by` and `close_reason`; a `reopen` of an open matter MUST exit `0` and write
  nothing.
- **INV-MATTER-38.** <!-- uuid: afa2d6da-3bb8-4855-9389-5ce54054bfe5 --> Closing a parent MUST leave its children unchanged, and
  the read and `list` MUST show each child's own status;
  giving a matter a closed parent MUST be refused with exit `11`; `update --no-parent` of an open
  child of a closed parent MUST succeed and write only the child; `relate` and `unrelate` of a closed
  first matter MUST be refused with exit `11` (unless the call is note-only), while a closed second
  matter MUST NOT matter because it is not written (`INV-MATTER-71`).
- **INV-MATTER-39.** <!-- uuid: 8474acd8-01c0-4e85-87b8-77a673feda10 --> The `matter` group MUST have no delete verb.
- **INV-MATTER-40.** <!-- uuid: a53a4e83-77bb-49fc-97cf-63bb362e3bf4 --> A call naming several refs MUST be all or nothing: one
  refused ref MUST fail the whole call, name every refused ref of the most fundamental class
  present (a usage problem is found before the store is read, so a missing matter is named only when
  no ref has a usage problem) and write nothing, the counter included, while an already-present ref
  is not refused; with problems of several classes the exit
  code MUST be `2`, else `4`, else `11`.
- **INV-MATTER-41.** <!-- uuid: 06d8b4c7-7a39-473c-90f4-08d2e68353f5 --> Every matter write, `import` included, MUST hold the one
  group lock `(primary repository, matter, *)`, shared across processes and store handles, for its
  whole transaction, waiting at most the store's default 5 seconds; a wait that times out MUST exit
  `9` and write nothing, and so MUST a transaction that cannot take the store's write lock because
  another process (`serve`, a sweep) holds it past the busy timeout; `export`, which changes no matter, MUST NOT take it. Two calls adding the
  same link at once MUST leave one link, one answering `added` and the other `already_present`, both
  exiting `0`.

## Export and import

- **Export.** `pg-desk matter export [--output FILE]` writes every matter, open and closed, as JSON
  lines, to `FILE` or else standard output: a header line `{"contract":
"pg-desk.matter-export/v1", "verb": "export", "counter": <last id issued>}` (no timestamp), then one line
  `{"id", "version", "facts"}` per matter. Derived rows and history are not exported; the rows are
  rebuilt from the facts. Lines are sorted by id and keys are written in a fixed order, so two exports
  of the same store are byte-identical. Export reads the store without needing to write it, even in
  a directory it cannot write (a read-only mount, a store set aside into a read-only location): when
  SQLite cannot create the store's side files there, export and the read verbs read the main file as
  immutable, provided no non-empty `-wal` file beside it holds writes the main file lacks (the
  retry belongs to the store's read-only open, so every read-only caller of the store has it, not
  only these verbs). With
  `--output` it prints one summary line, `exported <n> matters to <FILE>` (nothing under `--json`).
- **The export time.** Export takes the time **before** reading the matters and, once the file is
  complete, records that time in the `meta` key `matter.last_export_at`; that one write makes export a
  writing verb, and a matter written while the export runs counts as changed since. If the file is
  complete but the time cannot be recorded (a damaged or read-only store during a move-aside), export
  still exits `0`, keeps the file and prints one stderr line:
  `export written; could not record its time: <error>`. An output that cannot be written exits `3` and
  records no time.
- **Import.** `pg-desk matter import FILE [--dry-run]` writes the matters into the store, keeping their
  ids, in one transaction under the matter lock, after checking the whole file:
  - **Per-line checks**, each a usage problem (`2`), the same a verb makes for the same input: the
    first line is a header with a known contract (`pg-desk.matter-export/v1`; another version is
    refused naming it) and a counter that is a whole number; every other line is valid JSON with
    only the fields `id`, `version` and `facts`, a canonical id, a positive version, and facts that
    pass the facts rules (no unknown field, named), valid tags, only the three relations, at most one
    `parent`, no pull request outside the primary repository, and every `pr` target in the stored form
    `<owner>/<repo>#<n>` (the form export writes; any other spelling, such as a bare `123`, is a usage
    problem). Lines MAY end in CRLF, and the file MAY
    end with a newline and blank lines; a blank line before the last matter line is a usage problem
    (`2`), listed in `problems[]` with its line number.
  - **Cross-line checks**, each a conflict (`11`): no id twice; no matter whose facts differ from
    the stored matter with that id; no parent cycle. A `related` link on the higher id, or on both
    sides, is accepted.
  - **Targets**: every `parent` and `related` target is a matter in the file or already in the store,
    in any order within the file, else a not-found problem (`4`). The verbs' closed-parent rule does
    not apply: an export may hold a closed parent with open children. `includes` targets need not be
    stored, and links to items the store does not hold are kept (`known` false in the read).
  - **All or nothing.** Any problem fails the whole import and writes nothing. The answer lists every
    problem found, each with its own code. The exit code is the most fundamental class present: `2` if
    any line is malformed, else `4` if any target is missing, else `11`. `--dry-run` gives the same
    answer and exit code and writes nothing. On a missing store a failed or dry-run import MAY create
    the empty store schema, as every writing open does (creating the schema writes only its own
    schema version key), but it writes no matter, no change record and no matter `meta` key.
  - **What is written.** A matter whose id is absent is inserted at its exported version, with
    `first_seen_at` its `created_at` and `as_of` the import time, and one `matter_imported` record at
    that version. A matter whose stored facts are identical is skipped: no version bump, no record.
    The counter becomes the largest of its current value, the header's counter and the highest id in
    the file. The derived rows of every matter in the file, inserted or skipped, are rewritten from its
    facts, so an import also repairs tampered rows.
  - **The answer** is the contract `pg-desk.matter-import/v1`, additive-only: `contract`, `verb`,
    `dry_run`, `outcome` (`imported`, `nothing_to_do` or `failed`), `inserted[]` and `skipped[]` ids,
    and `problems[]`, each `{line, id, field, code, msg}`. A conflict on an id names both versions and
    the remedy `the store already holds a different matter <n>; import into an empty store`. A
    re-import of the same file is `nothing_to_do` and exits `0`.
- **Notes in an export.** The notes ride inside the `links[]` and `external_refs[]` entries of the
  facts, so export writes them and import reads them. The contract stays `pg-desk.matter-export/v1`:
  a file without notes still imports, and a matter without notes exports as before. Import checks a
  note as a verb does (a usage problem, `2`): the text rules, `note_by` and `note_at` present
  exactly when `note` is, and `note_at` an RFC 3339 time. A `related` pair held on the higher id, or
  on both sides, is accepted (see "Links"); a matter related to itself stays a usage problem.
- **No downgrade after the first note.** The facts decoder refuses a field it does not know and is
  the read path of every matter verb, so once any matter carries a note an older `pg-desk` fails to
  read that matter. There is no supported downgrade.
- **The recovery step.** Import is how matters survive a store move-aside: export before moving the
  store aside, then import into the new store **before agents resume**, because a matter created in
  the empty store first takes id 1 and makes the import conflict (see
  [`operator-commands.md`](operator-commands.md), "Store move-aside runbook").
- Export is manual. If the store is damaged so badly that it cannot be read, the matters written since
  the last export are lost. A scheduled export is a deployment choice.

- **INV-MATTER-42.** <!-- uuid: 31aa9c83-dafe-4248-9734-e8360d2290bb --> `matter export` MUST write to `--output FILE`, or to
  standard output without it, MUST read the store without needing to write it, so it works on a
  read-only store, including a read-only store file in a directory it cannot write (then exiting `0`
  with the one stderr line, its time not recorded), and MUST exit `3` and record no time when its
  output cannot be written.
- **INV-MATTER-43.** <!-- uuid: 4bb42a1d-bcf7-4719-be2e-7a3cc5e111b1 --> `matter export` MUST write a header line with `contract`
  `pg-desk.matter-export/v1`, `verb` `export` and the `counter`, and no timestamp, then one `{id, version, facts}` line per
  matter, open and closed, sorted by id in a fixed key order, so two exports of one store are
  byte-identical; it MUST NOT export derived rows or history.
- **INV-MATTER-44.** <!-- uuid: 14054581-447a-4b23-a235-cf76df6430d4 --> `matter export` MUST take its time before reading the
  matters and record it in `matter.last_export_at` only after the file is complete, writing no other
  key; when the time cannot be recorded it MUST exit `0`, keep the file and print one stderr line
  `export written; could not record its time: <error>`.
- **INV-MATTER-45.** <!-- uuid: 4cee98fd-772c-4d78-931b-ad3d11ef9930 --> `matter import` MUST refuse with `2` a line that is not
  valid JSON, an unknown header contract or version, an unknown field (naming it), a non-canonical id,
  an invalid tag, an unknown relation, two parents, a pull request outside the primary repository and a
  `pr` target not in the stored form `<owner>/<repo>#<n>`, and MUST accept CRLF line endings and a trailing newline or blank lines.
- **INV-MATTER-46.** <!-- uuid: 200aec9d-c13d-4f32-8bae-dc1570a4d074 --> `matter import` MUST refuse with `11` an id given twice,
  a matter whose facts differ from the stored one (naming both versions and the remedy), and a parent
  cycle; it MUST accept a `related` link on the higher id or on both sides (`INV-MATTER-71`).
- **INV-MATTER-47.** <!-- uuid: 4e93f08d-37cc-4a03-93a5-094cfa7e1798 --> `matter import` MUST resolve `parent` and `related`
  targets against the file and the store in any file order, refuse a missing one with `4`, and accept
  a closed parent with open children.
- **INV-MATTER-48.** <!-- uuid: 0780f177-5bfd-4ae8-85a8-b938183791e0 --> Any import problem MUST fail the whole import and write
  nothing; the answer MUST list every problem with its own code and the exit code MUST be `2`, else
  `4`, else `11`; `--dry-run` MUST give the same answer and write nothing.
- **INV-MATTER-49.** <!-- uuid: 85e50932-5148-4e69-aff6-0780c1a85107 --> A successful import MUST insert each absent matter at its
  exported version with `first_seen_at` its `created_at` and one `matter_imported` record, MUST skip
  an identical one with no bump and no record, MUST raise the counter to the largest of its value, the
  header's and the highest imported id, MUST rewrite the derived rows of every matter in the file, and
  MUST answer with `pg-desk.matter-import/v1`; an export imported into an empty store MUST reproduce
  the matters, ids, versions, counter and derived rows.
- **INV-MATTER-58.** <!-- uuid: ce666299-e1e8-49e7-bb42-7c583bad1ca9 --> In an import file, a blank line before the last matter
  line MUST be a per-line usage problem: it MUST fail the import with exit `2` and MUST be listed in
  `problems[]` with its line number, while blank lines after the last matter line MUST be accepted.

## Shared flags, exit codes and errors

- Every matter verb takes `--json` and honors `PG_DESK_OUTPUT=json`.
- `create` and `close` record an actor (`created_by`, `closed_by`) and take `--actor`: the configured
  actor unless `--actor` is given. With neither they exit `7` with the remedy
  `set the actor in the pg-desk config or pass --actor`. `add`, `relate` and `update` take `--actor`
  as the author of a `--note` (the same resolution and exit `7`), and accept it with no effect on a
  call without `--note`. The other verbs record no actor and take no `--actor` (given, it is a usage
  error).
- A missing store is created by the writing verbs, `import` included, exactly as every ordinary
  store open creates one (see [`store-schema.md`](store-schema.md), "The schema version"). The
  read-only verbs (`show`, `list`, `history`) and `export` never create a store: for them a missing
  store is unavailable (`3`).
- Exit codes are the shared ones of the workspace's exit-code package, with no application code:

| Exit | Meaning                                                                                                                                                                                                                                                                                                                                       |
| ---- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`  | Done, including an add of something already present on an open matter, an empty `list` and a read with members not stored.                                                                                                                                                                                                                    |
| `1`  | An unexpected error only; never a branchable outcome.                                                                                                                                                                                                                                                                                         |
| `2`  | Usage: a bad or missing flag, a malformed ref, tag, title or import line, `--depth` outside `0` and `1`, a pull request outside the primary repository, an unknown relation or target type, a `matter:` end given to a generic link verb.                                                                                                     |
| `3`  | Unavailable: the store cannot be opened (unreadable, on the retired schema 1 or newer than the binary, or, for `show`, `list`, `history` and `export` only, missing), or an export output cannot be written.                                                                                                                                  |
| `4`  | Not found: a matter id with no row, a `matter` link target with no row, a `remove` or `unrelate` of a link that is not there, a `--remove-tag` or `--remove-ref` of an absent value, a `--clear-note` of an absent note or on a link or ref not held, `--no-parent` with no parent, a missing `--parent` of `list`, an import target missing. |
| `7`  | Config: the configuration cannot be loaded, or no actor for `create`, `close` or a `--note`.                                                                                                                                                                                                                                                  |
| `9`  | Busy: the matter lock wait, or the wait for the store's write lock, timed out.                                                                                                                                                                                                                                                                |
| `11` | Conflict: a write to a closed matter (a call that changes only a note excepted), a parent cycle or a closed parent, removing a `source`-only member, a failed import cross-line check.                                                                                                                                                        |

- Every non-zero exit prints one line on stderr that names the problem and the way out, for example
  `matter 99 does not exist; list them: pg-desk matter list --status all`, or, for a pull request outside the
  primary repository, `matter links take PRs in acme/api only; record it with: pg-desk matter update
17 --add-ref <url>`. A remove of something that is not there names the read that lists what the
  matter holds (`tag nope is not on matter:17; nothing to remove; see its tags: pg-desk matter show
17`), and an unexpected error (`1`) ends `this is unexpected: report this line, do not retry`.
  A read of a store that does not exist yet names the store and the command that creates it
  (`no pg-desk store at <path> yet; a read never creates it; a write does: pg-desk matter create
--title T`), and the generic link verbs' refusal of a matter end is that one line alone, with no
  usage block. A call that gives a stray argument to a verb that takes none (`matter create "My
title"`) is refused with `2` and the way out (`pass the title as --title`), never cobra's
  unknown-command text.
- Each verb's help lists the exit codes it can return, each with the causes that verb can have (only
  `create` and `close` name `--actor`; the read verbs and `export` name the missing store), and an
  example.

**The verb set.** The `matter` group has `show`, `list`, `create`, `update`, `add`, `remove`,
`relate`, `unrelate`, `close`, `reopen`, `export`, `import` and `history`, thirteen verbs. It does not
have `link`, `refresh`, `open`, `annotate`, `annotation-items`, `suppress`, `unsuppress`, `changes`,
`changes-ack`, `consumer`, `hide`, `unhide` or `wip`: nothing gathers a matter, nothing routes on one,
and tags replace annotations for matters. Run bare, `pg-desk matter` prints its help.

- **INV-MATTER-50.** <!-- uuid: 7768e92f-ab73-4378-a39e-f9f7e4dc8640 --> `create` and `close` MUST record the configured actor,
  or `--actor` when given, and with neither MUST exit `7` with the remedy; `add`, `relate` and `update`
  MUST take `--actor` as the author of a `--note` and accept it with no effect otherwise
  (`INV-MATTER-70`); every other matter verb MUST refuse `--actor` with exit `2`.
- **INV-MATTER-51.** <!-- uuid: 3e02e287-60f7-431d-be15-d95fedf8bbff --> Every matter verb MUST take `--json` and MUST print its
  JSON form when `PG_DESK_OUTPUT=json` is set.
- **INV-MATTER-52.** <!-- uuid: 935979b0-babe-4a62-983c-d820239eac99 --> A matter verb MUST exit only with `0`, `1`, `2`, `3`,
  `4`, `7`, `9` or `11`, each with the meaning in the table; `1` MUST mean only an unexpected error.
- **INV-MATTER-53.** <!-- uuid: b1f35c35-78d7-4b51-9131-0865ed939746 --> Every non-zero exit of a matter verb MUST print one line
  on stderr naming the problem and the way out.
- **INV-MATTER-54.** <!-- uuid: bfbc9238-e6c9-452f-a3ef-146172a99bc9 --> The `matter` group MUST register exactly the thirteen
  verbs above and none of the verbs it does not have.
- **INV-MATTER-59.** <!-- uuid: bcc0a5d5-c6f3-446e-bee0-69011365b669 --> A writing matter verb (`create`, `update`, `add`,
  `remove`, `relate`, `unrelate`, `close`, `reopen`) and `import` MUST create a missing store as every
  ordinary store open does (a call carrying `--note` or `--clear-note` included), and MUST NOT exit
  `3` because the store is missing; `show`, `list`,
  `history` and `export` MUST NOT create a store and MUST exit `3` when it is missing.
- **INV-MATTER-60.** <!-- uuid: 6867bf59-0cdc-4970-acdd-d1d718f08321 --> A note text MUST be trimmed, one line, 1 to 120
  runes after trimming (counted as titles are) and MUST NOT start with `~`; a text that breaks this
  MUST be refused naming the field the note sits on (`links` or `external_refs`).
- **INV-MATTER-61.** <!-- uuid: 5d0f1c3e-8a52-4b7e-9f16-2c4a7e91b305 --> Setting a note on a link or ref the matter holds MUST
  report `added` (none before), `updated` (other text, with a new `note_by` and `note_at`) or
  `already_present` (equal text, keeping the stored `note_by` and `note_at`); setting one on a link
  or ref the matter does not hold MUST change nothing and report that it is not held.
- **INV-MATTER-62.** <!-- uuid: c4e8a2d7-3b19-4f60-a5d2-7e1b9c08f463 --> Clearing a note MUST remove the note and its
  `note_by` and `note_at`; clearing an absent note MUST report that none was there, and clearing on a
  link or ref the matter does not hold MUST report that it is not held.
- **INV-MATTER-63.** <!-- uuid: e19b7a40-62d3-4c85-8b3f-0a5d4c7e2f91 --> A link MUST be identified by its relation and target
  alone, never by its note: adding a link already held (with or without a note) changes nothing and
  keeps its note, removing a link removes its note with it, `SetParent` with an unchanged parent keeps
  the parent link's note and a changed parent drops it, and two links with one relation and target are
  refused whatever their notes.
- **INV-MATTER-64.** <!-- uuid: 83a6d1f2-9c47-4e0b-b8a5-d36f2e7c1094 --> The note fields `note`, `note_by` and `note_at` MUST be
  omitted from an entry that carries no note, so the facts of a matter with no note are byte-identical
  to those of a store that predates notes, and facts with notes MUST round-trip through decoding.
- **INV-MATTER-65.** <!-- uuid: 2f7c9e18-d5a4-43b6-91e0-b8c3a6d70e52 --> Facts MUST be refused naming `links` or
  `external_refs` when an entry's note text breaks `INV-MATTER-60`, when `note` lacks `note_by` or
  `note_at`, when `note_by` or `note_at` is present without `note`, or when `note_at` is not an RFC 3339
  time.
- **INV-MATTER-66.** <!-- uuid: a0d35b64-7e21-4c98-bf4d-5916e8c2a7d3 --> The facts of a matter with every note removed MUST be
  computable without changing the original or sharing its link and ref lists, so a write can be
  compared with its before state apart from notes (the closed-matter note-only rule).
- **INV-MATTER-67.** <!-- uuid: 4b8e1d93-7a52-4c06-9d1f-e3a05c72b8d4 --> `--note`, `--clear-note` and `--actor` MUST be accepted
  by `add`, `relate` and `update` and by no other verb, so the `matter` group keeps its thirteen verbs.
  A call carrying `--note` or `--clear-note` MUST name exactly one target (`add` one ref, `relate` one
  matter, `update` exactly one `--add-ref` or one `--parent` with no `--no-parent` and no
  `--remove-ref`) and otherwise MUST exit `2` with `--note applies to the one target this call adds`;
  `--note` together with `--clear-note`, and a note text that breaks `INV-MATTER-60`, MUST exit `2`
  before the store opens.
- **INV-MATTER-68.** <!-- uuid: d7a2f60c-1e84-4b39-a5c7-08f9b3e46d12 --> A call with `--note` MUST report the link's own change and
  then the note as `note:<target ref>` (`added`, `updated` or `already_present`), in one write with one
  version and one record; a call with `--clear-note` MUST report the link `already_present` and the
  note `removed`; `--clear-note` on a link or ref the matter does not hold, or whose note is absent, MUST
  exit `4` and write nothing, adding no link.
- **INV-MATTER-69.** <!-- uuid: 91c35e7f-b0d4-4a28-8e61-5f7a2c9d03b6 --> On a closed matter a call with `--note` or `--clear-note`
  MUST be accepted exactly when the facts with every note removed are byte-equal before and after it
  (the link or ref is already present and nothing else changes); it then MUST bump the version, append
  one `matter_updated` record and leave the matter closed. Any other call MUST be refused with `11`,
  also when it changed nothing, and a usage or not-found problem the call raises MUST be reported
  before `11`.
- **INV-MATTER-70.** <!-- uuid: 2e6f8b14-c93a-45d7-b0e2-a71d54c8f396 --> `note_by` MUST be `--actor`, else the configured actor, and a
  call with `--note` and neither MUST exit `7` with the remedy and write nothing; `--clear-note` MUST
  need no actor; `--actor` on a call without `--note` MUST be accepted and MUST record nothing.
- **INV-MATTER-71.** <!-- uuid: 6a09d3b5-f4c1-4e78-92a6-d8b1e50c7f23 --> `relate n m` MUST write only `n`'s own `related` link,
  also when `m` already holds one to `n`, and `unrelate n m` MUST remove only `n`'s link and its note;
  both matters' reads MUST list the other while either side holds a link; `m` MUST exist and MAY be
  closed because it is not written; an `unrelate` when `n` holds no link MUST exit `4`, naming
  `pg-desk matter unrelate <m> <n>` when `m` holds one; a closed `n` MUST be refused with `11` unless the
  call is note-only; and `import` MUST accept a `related` link on the higher id or on both sides while
  still refusing a matter related to itself with `2`.
- **INV-MATTER-72.** <!-- uuid: b3d48f07-5c26-4a91-87e0-1f9a6c2d5e48 --> `add` of an issue that already points at the matter through
  its `source` metadata MUST write the matter's own `includes` link and report `added` (with the note,
  when given); the link and its note MUST outlive the metadata, and `remove` MUST drop only the
  matter's own link, leaving the issue a member through its metadata.
- **INV-MATTER-73.** <!-- uuid: f05c7a29-8d13-4b6e-a4f8-3c91d0e7b265 --> `update --parent` MUST check the parent (exists, open, no
  cycle) only when it differs from the current parent, so a note can be set on a parent that has since
  closed; a changed parent MUST still be checked.
- **INV-MATTER-74.** <!-- uuid: 18e9a4c6-2b75-4d03-9f8a-c6d17b30e5a9 --> Every spelling of one target MUST reach the one stored link or
  ref for `--note` and `--clear-note`: a pull request by number or URL, an issue key in either case, and
  an external-ref URL that holds `=` given with a trailing `=` or a label.
- **INV-MATTER-75.** <!-- uuid: 3da0fd58-80e4-4968-a3b6-c2b905e247c7 --> A read row the matter holds a link or ref for (an `includes`
  member, the parent, a related matter whose link this matter holds, an external ref) MUST carry the
  written note of that link or ref as `note`, with `note_source` `matter`, `note_by` and `note_at`; a
  held row without a note and every other row (a bead joined only through its `source` metadata, a
  child, a related matter that holds the only link, a reached member, a related item) MUST carry the
  fallback line, when it has one, as `note` with `note_source` `item` and no `note_by` or `note_at`;
  a row with neither MUST carry none of the four fields, and a written note MUST NOT be shown on a row
  the matter does not hold.
- **INV-MATTER-76.** <!-- uuid: 3f6719fe-13de-42bc-a812-45a09e12faf3 --> The fallback line MUST be the first meaningful line of a
  pull request's body, an issue's description or a matter's description, and MUST be none for a
  thread and for facts that cannot be read. A line that is empty, only Markdown heading marks, a
  heading of a template word (`Summary`, `Description`, `Context`, `Why`, `Background`, `Overview`, in
  any case), an HTML comment, a horizontal rule or an empty checkbox MUST be skipped; a heading with
  other text MUST count, without its marks; a text with CRLF line breaks MUST read as one with LF; and
  a line over 120 runes MUST be cut to 119 runes plus `…`.
- **INV-MATTER-77.** <!-- uuid: e4f1f33c-025e-4f96-b9ba-6377a5431a4b --> A stored member or related item MUST carry the `backend` the
  store holds for it, and one the store does not hold MUST carry none.
- **INV-MATTER-78.** <!-- uuid: 80ee303f-6a02-42cc-ae24-c2b881b1e735 --> The human form MUST print a note line under its row, `note: <text>`
  for a written note and `item: <text>` for a fallback, without `note_by` or `note_at`; MUST print the
  parent, children and related matters on one joined line while none of them has a note line, else
  each on a line of its own with later entries of a label aligned under the first; and MUST print
  today's output byte for byte for a matter with no note and no fallback text.
- **INV-MATTER-80.** <!-- uuid: 5b2e9c71-d4a8-4f36-a1e7-93c06b8d2f15 --> `export` MUST carry each link's and ref's `note`, `note_by` and
  `note_at` inside its entry, and exporting a store, importing the file into a fresh store and
  exporting again MUST give byte-identical files with every note kept.
- **INV-MATTER-81.** <!-- uuid: c8f30a6d-1e59-4b72-8d04-7a2b6e9f1c38 --> A matter with no note MUST export with no note key, byte for byte as
  before notes existed, and `import` MUST accept a file written before notes existed.
- **INV-MATTER-82.** <!-- uuid: 07d6b4e9-a3c2-45f1-9e8b-2c5a1d7f6034 --> `import` MUST refuse with `2`, naming `links` or `external_refs`, a line whose
  note is over 120 runes, starts with `~`, lacks `note_by` or has a `note_at` that is not an RFC 3339
  time, and MUST write nothing (`INV-MATTER-48`).

## `status` and `doctor`

`status` keeps matters in its entity total and adds one line, read from the store only:

```text
matters: <open> open, <closed> closed, last id <n>, last import <time|never>, last export <time> (<k> changed since)
matters: <open> open, <closed> closed, last id <n>, last import <time|never>, last export never (<k> not exported)
matters: none, last id 0
```

`last import` is the time of the newest `matter_imported` record. `<k> changed since` counts the
matters whose last write is at or after the recorded export time; with no export recorded every
matter counts as not exported. The last form is a store that has never held a matter.

`doctor` adds a `matter:` block in its gate and report model:

```text
matter:
  [gate] link rows: ok (7 matters)
  [report] matters: 5 open, 2 closed, last id 7, last import never, last export 2026-12-16T09:00:00Z (1 changed since)
```

The gate compares each matter's `derived:matter` rows with its `links[]`. A matter whose rows
disagree prints `[gate] link rows: FAIL matter:<n> link rows disagree with its facts; remedy: the next
write that changes it, or an import (pg-desk matter export --output f, then pg-desk matter import f),
rewrites them`, one line per such matter, and fails `doctor` like any
tripped gate. The report line is the `status` line and never fails. On a store with no schema yet the
block is the single line `matter: no data (the store has no schema yet)`.

- **INV-MATTER-55.** <!-- uuid: 42f09f45-0128-4e9b-827f-6bbe4551c88f --> `status` MUST count matters in its entity total and MUST
  print the `matters:` line in the forms above, counting as changed since the export every matter
  whose last write is at or after the recorded export time, and printing `matters: none, last id 0`
  for a store that never held a matter.
- **INV-MATTER-56.** <!-- uuid: bca985b8-a888-4d74-a9e8-272c39181094 --> `doctor` MUST print a `matter:` block whose gate fails
  `doctor`, naming each matter whose `derived:matter` rows disagree with its `links[]` with the
  remedy, and is `ok (<n> matters)` otherwise; its report line MUST be the `status` line and MUST NOT
  fail `doctor`.

## Telemetry and logs

The matter verbs emit nothing over OpenTelemetry or Prometheus and add no metric name, like every
`pg-desk` CLI verb except `serve`. Their record is the change log: one record per write, with no
actor (the actor lives in the facts, for `create` and `close` only). They log only the one-line error
text of a refusal and, for export, the one stderr line when its time cannot be recorded.

- **INV-MATTER-57.** <!-- uuid: 8e68c1da-fbf5-4a10-8d83-c8cad87578c6 --> The matter verbs MUST emit nothing over OpenTelemetry or
  Prometheus and MUST add no metric name.
