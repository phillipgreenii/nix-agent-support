# pg-desk matter: the tracked thing that everything else links to

Status: draft 3, approved by the operator 2026-12-16 with its author calls; decision recorded in
ADR 0138. Draft 3 narrows draft 2 (2026-11-18) to
the operator's 2026-12-15 rulings: a matter is a small record whose links live in the record
itself; find-or-create and search are deferred. Its claims about `pg-desk` were re-checked against
`main` on 2026-12-15. Package: `packages/pg-desk`. Public repo: no employer-specific names, hosts
or keys in code, tests, comments or docs; a deployment supplies them as configuration.

## Intent

The operator works on things: an idea, a problem, an improvement, a task. Each thing spreads over
several systems: pull requests, tracker issues, agent-tracker issues (beads), chat threads. Today
the operator tells an agent which kinds to look at ("find all PRs, issues, threads, beads ... for
this") and sometimes forgets a kind.

A **matter** is the record of one such thing. `pg-desk` owns it. It holds a title, a little
metadata and typed links; the detail lives in what it links to. The operator names the matter,
and an agent that reads it follows its links, without being told which kinds to check, and adds
links as the work produces new items.

## Operator rulings

All by Phillip, quoted verbatim.

2026-12-15 (this draft):

- "i think i want to simplify. a matter only needs to be a simple object with a title and some
  metadata. the deeper details and content will come from linked references."
- "matter will still have links, but the question is how are those links stored. the plan is that
  the matter becomes the central concept i will use to refer to things to work on. i should be
  able to refer to a matter and the agents will know implicitly to follow likes and to create
  links when appropriate. we can drop the pg-connector for notes for this session. i just want the
  matter concept define and put into use so that i can have better confidence that agents are
  finding the correctly related concepts and i don't have to list them off each time."
- On link storage, choosing "links stored in the matter's own facts, link rows derived from them"
  over "hand-written link rows": "A looks good. description can be kept."
- "we may want to consider tags for matters to help quickly identify which matters to look at.
  also if not mentioned, matters can link to other matters and there can be a hierarchy."
- "matters will need external refs. search is still wanted, but is out of scope of this work."
- On the hierarchy: "links can have types, so a parent link."
- On surviving a store move-aside: "they should be exportable/importable".
- "we can defer enure and search".

2026-11-18 (draft 1 and 2's session), still in force:

- "matters are going to be the primary thing i work with ... focus will be on matter entities.
  the other types should be linked as appropriate." and "what i want is to just talk about matter
  items and it would be implicit that the agent should know to check other items."
- "a matter is a central object which is managed directly within the pg-desk. (maybe not
  directly, but the matter is local enough that we have full control over it) the other entities
  can be linked to them."
- "we will have a concept of items planned/focused for a sprint/week/day. but that isn't a
  matter. the matter is the then being tracked."
- "i still feel that it remains core, it should be very simple."
- On review: "create opus subagents focused on verifying the completeness, correctness, ux, code
  coverage."

Earlier rulings this design builds on and does not reopen: the name (2026-10-22, "lets call them
a \"matter\""); the planning-period rulings of 2026-10-20 (they govern the later "plans select
matters" phase); and "an agent-tracker issue exists only when there is something for an agent to
do" (2026-10-20).

## Goals, non-goals, anti-goals

Goals:

- A `matter` record that `pg-desk` creates, updates and closes: title, description, status, tags,
  external refs, and typed links to PRs, issues, threads and other matters.
- A hierarchy of matters through a `parent` link.
- One read that returns a matter with everything it links to, plus what those items link to one
  step further, so an agent sees the work without being told which kinds to check.
- A way from any item to the matters that include it, so the operator can name a PR or a ticket
  and the agent finds the matter.
- Export and import of all matters, so they survive a store move-aside.
- One skill, with an always-on trigger, that sends an agent to the matter first and tells it when
  to add links.

Non-goals (this design):

- Search and find-or-create (`ensure`). Both are wanted and come next; see Later phases.
- Suggestions (candidate links awaiting confirmation) and a "members all done" hint.
- Plans selecting matters, and new linkable kinds (design docs, branches, sessions, notes, PRs in
  other repositories). External refs hold those until then.
- Any judgement by a language model inside `pg-desk`.

Anti-goals (a failure even if it technically works):

- A matter that needs upkeep to stay true: status or links the operator must keep in sync by hand
  with the linked items.
- A matter that an outside system can create, close or rename.
- A read so wide that it returns unrelated work, so the agent stops trusting it.
- Two records of the same link that can disagree.

## Current state (checked against `main`, 2026-12-15)

- The store has one `entity` table keyed by `(repo, entity_type, entity_id)` with a `facts` JSON
  document and a version (`internal/store/schema.go`), and a `change_log`. Types are `pr`, `issue`
  (tracker issues and beads) and `thread` (`cmd/pg-desk/typed.go`, `typedEntityTypes`). For
  non-PR types the `repo` column holds the configured primary repository.
- Links are `xref` rows with a relation and an origin: `derived:<extractor>`, `external:<actor>`
  or `derived:legacy`. `pg-desk <type> link add|remove` writes external rows (default relation
  `references`); `link remove` deletes only the acting actor's external rows. Derived rows are
  replaced as a set per entity by `ReplaceDerivedXrefsTx`, inside the persist transaction;
  nothing else deletes them.
- Extractors run only in the gather pipeline (`deriveLinks`, then `ReplaceDerivedXrefsTx`). No CLI
  verb calls them today. An entity write opens its own transaction, so a verb that writes the
  entity and its derived rows together goes through `WriteOptions.InTx`
  (`internal/store/gate.go`). There is no in-transaction primitive for a `meta` counter yet.
- A derived xref row carries one `repo`, the source entity's; a row is found from its target only
  under that same repo (`ListXrefLinksTo`). PR refs may name any configured repository
  (`resolvePRRef`, `cmd/pg-desk/desk.go`).
- `change_log` rows hold the entity key, version, kinds, origin and time; no actor and no facts.
- An issue whose metadata carries `source_type` and `source_id` gets a derived `source` link. The
  accepted types are a hardcoded set (`sourceEntityTypes` in `internal/pipeline/links.go`: `pr`,
  `issue`, `thread`); anything else yields no link and no error.
- Relations in use include `work`, `jira`, `source`, `mentions`, `references`, `parent` and
  `depends_on`. PR stack dependencies and a bead's blocking dependencies are derived at read time
  (`internal/dependency`) and are not `xref` rows.
- A change to an entity appends a `link_changed` record (one hop; `work_changed` for a PR's own
  work item) to every entity linked to it (`internal/classify/local.go`). A change to an entity's
  own derived link set also appends `link_changed` to both ends of each gained or lost link
  (`classify.LinkRecords`, called from `internal/pipeline/entity_change.go`,
  `internal/pipeline/feed_row.go` and `cmd/pg-desk/link.go`). Appending a change record does not
  bump the entity's version.
- The change log is pruned after a retention period (default 14 days): rows every live consumer
  has passed, and every old row of a type with no live consumer (`internal/store/cursor.go`).
- The typed verb groups are generated from `typedEntityTypes`, and about thirty code paths walk
  every entity type or every entity row: change-flow observation and `status`, the attention
  evaluator, link-change propagation, `show --refresh`, watch sets, orphan checks, feeds, polls,
  metrics, stack parents, dependency indexing, focus repair and load, the HTTP API, backfills,
  `open`, and several `doctor` checks.
- Additive schema changes need no schema-version bump; derived projections are kept by triggers
  guarded for non-JSON facts and backfilled at open (`internal/store/entity_focus.go`).
- Exit codes come from the shared `x/exitcode` scheme: 0 ok, 1 unexpected (never branchable),
  2 usage, 3 unavailable, 4 not found, 5 degraded, 7 config, 9 busy, 11 conflict (among others),
  and application codes 20 to 63,
  which MUST NOT duplicate a shared meaning (the focus verbs use 20 for a closed period).
- JSON contracts are named `pg-desk.<name>/v1` with a `contract` field; the focus envelopes also
  carry `verb`.
- There is no export, import, dump or restore verb, and no tags concept (annotations are the
  nearest thing). Nothing named `matter` exists yet.

## Approach

A matter is a fourth entity type in the `pg-desk` store (draft 2's approach A, chosen by the
operator 2026-11-18). Its links are stored **in its own facts**, and `pg-desk` derives `xref` rows
from them (chosen 2026-12-15). So the matter row alone is the whole record, and the rest of
`pg-desk` sees ordinary link rows.

Considered and not taken:

- Hand-written `external:<actor>` link rows (draft 2). The links would live outside the row, so an
  export would have to join them in, the generic link verbs would need reserved relations, and
  membership history would need its own change-record kinds.
- A `pg-connector` backend holding matters. It survives a store move-aside by construction, but
  splits a matter from its links across two stores, and the operator prefers core.

```mermaid
flowchart LR
    OP(["operator"]) -->|"names a matter or an item"| AG["agent + matter skill"]
    AG -->|"show, list, create, link"| D["pg-desk matter verbs"]
    D -->|"facts incl. links"| E[("entity row: matter")]
    D -->|"derived rows, same transaction"| X[("xref")]
    G["gather pipeline"] -->|"pr, issue, thread rows and their links"| X
    X -->|"matter + linked items"| AG
    D <-->|"export / import"| F[["matters.jsonl"]]
```

## Design

### The record

A matter is an `entity` row of type `matter`.

- **Id.** A positive integer that `pg-desk` assigns and never reuses. Verbs accept `17` and
  `matter:17`; output always writes `matter:17 "<title>"`, because a bare number reads like a PR
  number. `0`, negatives, leading zeros and non-numbers are refused. The counter lives in `meta`,
  holds the last id issued, and advances in the insert's transaction, so a failed create uses no
  id and two concurrent creates get different ids. The id MUST NOT match any configured ticket key
  pattern.
- **A matter write path in the store.** The existing entity write inserts only at version 1,
  stamps `first_seen_at` with the write time, and runs `WriteOptions.InTx` after the entity write,
  so it cannot allocate an id first or keep an imported version. The store gains one matter write
  primitive that, in a single transaction: allocates the id (create), writes the entity row at the
  next version or at an explicit version and `first_seen_at` (import), replaces the matter's
  derived rows, and appends the change-log record. Every matter verb and `import` writes through
  it.
- **Facts.** One section, `matter`:
  - `title` (required, one line) and `description` (free text, may be empty);
  - `status`: `open` or `closed`;
  - `tags[]`: short lowercase words (letters, digits, `-`), unique, kept sorted;
  - `external_refs[]`: each a URL and an optional label, for things `pg-desk` does not store;
  - `links[]`: each `{relation, target}` (next section);
  - `created_at`, `created_by`, and, while closed, `closed_at`, `closed_by`, `close_reason`.
    Reopening removes the three closed fields.
- **Columns.** `repo` is the configured primary repository, as `issue` and `thread` rows use.
  `as_of` is the time of the last write; `content_hash` is the hash of the facts; `active` is 1
  while open and 0 while closed; `first_seen_at` is `created_at`; `hydrated_at`, `backend`,
  `watched` and `list_fp` are NULL; `stale` is 0. Any other column takes its default, and the
  builder lists each in the behavior doc.
- **Versions.** Every verb write that changes the facts bumps the version and appends one
  change-log record, origin `pg-desk`, kind `matter_created`, `matter_updated`, `matter_closed` or
  `matter_reopened`. A write that changes nothing bumps nothing and appends nothing. A link change
  is a `matter_updated`. An import keeps the exported version and appends one `matter_imported`
  record at that version.
- **History is coarse.** `pg-desk matter history <n> [--limit N] [--json]` is the group's own
  verb: it shows the version, kind and time of each write, newest first, as the generic `history`
  does, but a missing matter exits 4 where the generic verb prints an empty list.
  `change_log` holds no actor and no facts, so it does not say who changed what or what the
  old value was. Change-log pruning MUST NOT prune records of type `matter`. A fuller history (a
  detail column on `change_log`) is left for later.

### Links

A link is a `{relation, target}` entry in the matter's `links[]`. The relations are a closed set:

| Relation   | Target                    | Meaning                                              |
| ---------- | ------------------------- | ---------------------------------------------------- |
| `includes` | `pr`, `issue` or `thread` | the item is part of this matter                      |
| `parent`   | `matter`, at most one     | this matter is a sub-matter of the target            |
| `related`  | `matter`                  | the target is related work, neither parent nor child |

- **Derived rows.** Every matter write, whether or not it changes `links[]`, replaces the
  matter's derived rows (origin `derived:matter`) through `ReplaceDerivedXrefsTx`, inside the
  matter write primitive. The facts are the source of truth; the rows are a projection used
  only for **reverse lookups**: children, the matters that include an item, and the other side of
  a `related` link. A matter's own links are always read from its facts. Nothing else writes
  these rows (no extractor and no older binary touches a `matter` row's derived set), so they can
  diverge only through direct tampering; `doctor` reports a matter whose rows disagree with its
  facts, and the next write to that matter, or an `import` of a file holding it, rewrites them.
  There is no repair at open.
- **Children are not stored.** A matter's children are the matters whose `parent` names it, found
  from the derived rows. A `parent` write that would make a cycle (the target is the matter or
  one of its descendants) is refused.
- **`related` is stored once.** The link lives on the lower-numbered of the two matters, whichever
  matter the verb names first, and both matters' reads show it.
- **Duplicates and absences, one rule.** Adding a link that already exists (an `includes` already
  in `links[]`, an issue already a member through `source`, a `related` pair already stored, the
  same parent) reports it as already present, writes nothing and exits 0. Removing a link that is
  not there exits 4 and writes nothing. The same rule covers the other list-like fields:
  `--add-tag` of a present tag and `--add-ref` of a present URL are no-ops (exit 0);
  `--remove-tag`, `--remove-ref` of an absent value and `--no-parent` on a matter with no parent
  exit 4.
- **Targets need not be stored yet.** A `pr`, `issue` or `thread` target `pg-desk` has never stored
  is accepted. A key that matches a configured ticket key pattern case-insensitively is
  upper-cased, so it meets the stored entity when that arrives. A `matter` target MUST exist.
- **PRs are limited to the primary repository.** A matter's rows carry the matter's repo, the
  primary one, and a row is found from its target only under that repo, so a PR in another
  configured repository could not find its matter. Such a PR, and a PR anywhere else, goes in
  `external_refs` until rows can cross repositories. `pg-desk` refuses it (usage, 2) with the
  remedy `record it with: pg-desk matter update <n> --add-ref <url>`; this is a new check, because
  PR ref resolution accepts any configured repository.
- **Beads join by themselves.** `matter` is added to the accepted `source_type` values, so an
  agent-tracker issue whose metadata has `source_type` `matter` and `source_id` `17` gets a
  derived `source` link to `matter:17`. The extractor accepts `17` and `matter:17` and normalizes
  them to `17`; a `source_id` that is not a canonical id (`017`, `x`) yields no link, as an unknown
  type does today. A `source_id` naming a closed or missing matter still yields the link. The
  typed `show` link entries gain an additive `known` field in `pg-desk.view/v1` (they have none
  today), false when the linked row is not stored, so the issue's `show` marks a missing matter. `matter show` counts the issue as a
  direct member (`via` `source`); it is not copied into `links[]`. `matter remove` of a
  `source`-only member is refused (conflict) with the remedy
  `it joined through its source metadata; change the issue's source_type or source_id`.
- **The generic link verbs refuse matters.** `pg-desk <type> link add|remove` MUST refuse a
  `matter:` end, with a remedy line naming the matter verb. Derived rows are already safe from
  `link remove`. So every link that involves a matter comes from a matter's facts or a bead's
  metadata, and there is one record of each.
- **Kept off the members, and members kept off the matter.** Linking an item to a matter is not a
  change to the item: a matter write appends no record to any PR, issue or thread. Nothing an item
  does appends a record to a matter: neither propagation from a member's change nor a bead gaining
  or losing its `source` link to the matter (see the next section). Only the matter verbs and
  `import` append `matter` records.

### Kept out of the pipeline

Nothing gathers or hydrates a matter. Every path that walks all entity types or all entity rows
(about thirty; see Current state) MUST skip `matter`, except: the matter verbs, `show` of a linked
item, `history`, `status`'s entity count, export and import, and `doctor`'s matter check. The
exclusion SHOULD sit in the store's listing helpers, as a default that a caller opts out of, so a
walk added later inherits it; the builder lists every walk it covers in the behavior doc. Five are
load-bearing, and the last two are filtered by link end rather than by a listing:

1. Change-flow observation: a never-hydrated row counts as due, so an open matter would sit in
   `status`'s due backlog and its metric forever.
2. The attention evaluator, which builds a view and a trace for every active non-PR entity.
3. `pg-desk <type> show --refresh`, which refreshes every stored linked entity; nothing can
   hydrate a matter.
4. Link-change propagation from a member's change (`internal/classify/local.go`).
5. Link-set records (`classify.LinkRecords`) at each of its call sites: when a bead's derived set
   gains or loses its `source` link to a matter, the matter end gets no record.

### Reading a matter

`pg-desk matter show <n> [--json] [--depth 0|1]` is the `matter` group's own `show` (no
`--refresh`). The read is local and offline: it opens the store read-only and MUST NOT call the
network or write the store. It reads the matter's own links from its facts and uses the derived
rows only for reverse lookups.

1. **Direct members:** every `includes` target, plus every issue whose `source` is the matter.
2. **Reached members** (depth 1, the default): every entity one link away from a direct member by
   a relation that means "the same work": `work`, `jira`, `source`, `mentions` and an external
   `references`. Expansion starts only from direct members and never continues from a reached
   one. An end of type `matter` is never a reached member (a bead's `source` link leads back to
   the matter itself). A direct member that reaches more than `matter.reach_cap` entities (default 20) by one
   relation contributes none by that relation and is flagged `truncated`; it is a hub, such as an
   epic or a digest thread. Links come in both directions, and an incoming link row lives under
   its source entity's repository, so the expansion's incoming lookups query every configured
   repository: an issue member reaches its `jira` and `work` PRs in any configured repository,
   even though only primary-repository PRs can be direct members.
3. **Related, not members:** entities a direct member depends on or is blocked by (stored and
   derived dependencies) and a direct member's own `parent`.
4. **Matters around it:** the parent, the children and the `related` matters, each with id, title,
   status and tags. Their links are NOT expanded: an agent that needs a child's items reads that
   child. This keeps a large parent's read small.

Each member carries type, id, title, state, URL, snapshot time, `stale`, `known` (false when the
store has no row) and `via`: empty for a direct member, else the one link that reached it as
`{from, relation, direction}`, chosen by the fixed order above and then id. Members are ordered
direct first, then by type and id. The view also carries the facts (title, description, status,
tags, external refs), counts, and the oldest member snapshot time as `as_of`.

Members that are not stored are also listed as `not_stored[]` objects `{type, id, remedy}`, where
`remedy` is the refresh command.

The JSON form is a new contract, `pg-desk.matter/v1`, additive-only, with `contract` and `verb`.
Every writing matter verb answers with the same document plus `version` and `changes[]`, one
`{ref, result}` per ref or field the call named, `result` being `added`, `already_present`,
`removed` or `updated`, so an agent needs no second call to learn what happened.

Human output, as a sketch:

```text
matter:17  "Retry flaky client calls"  open  [client, reliability]
Client retries on 503 are missing; see the incident thread.
parent: matter:4 "API reliability"   children: matter:21 "Retry config flag"
members: 3 direct, 2 reached
  pr     acme/api#123  Add retry to client   open    2h  direct
  issue  ABC-9         Client retry policy   open    1d  direct
  thread C1/1.5        503s from api         -       3d  direct
  issue  bd-x1y        Review acme/api#123   open    1h  via pr acme/api#123 (source)
  pr     acme/api#130  Retry config flag     merged  5h  via issue ABC-9 (jira)
related (not members):
  pr     acme/api#101  Base client refactor  open        acme/api#123 depends on it
refs: https://example.com/design/retries "retry design"
not stored: issue ABC-77 (run pg-desk issue refresh ABC-77)
```

### Finding a matter

`pg-desk matter list [--status open|closed|all] [--tag T ...] [--member <type>:<id>]
[--parent <n>] [--json]` (`pg-desk.matter-list/v1`, default `--status open`) lists matters with
id, title, status, tags, parent and member count. `--tag` given twice needs both. `--member`
answers "which matters is this item in", counting direct and reached membership; with `--member`
the default status is `all`, because a closed matter that holds the item is the answer, not a
reason to make a new one. `--parent` lists the children of a matter. `list` and `history` open
the store read-only. The typed `show` of a `pr`,
`issue` or `thread` lists, among its links, the matters it is a direct member of (an `includes`
row or its own `source` link); `matter list --member` is the wider question.

### Changing a matter

- `pg-desk matter create --title T [--description D] [--add-tag T ...] [--parent <n>]
[--add <type>:<id> ...] [--add-ref <url>[=<label>] ...]` (the same flag names as `update`;
  `--tag` and `--ref` are accepted as aliases)
- `pg-desk matter update <n> [--title T] [--description D] [--add-tag T] [--remove-tag T]
[--parent <n> | --no-parent] [--add-ref <url>[=<label>]] [--remove-ref <url>]`
- `pg-desk matter add <n> <type>:<id> ...` and `pg-desk matter remove <n> <type>:<id> ...` (an
  `includes` link)
- `pg-desk matter relate <n> <m> ...` and `pg-desk matter unrelate <n> <m> ...` (a `related` link;
  symmetric, so `relate 4 9` and `relate 9 4` are the same link, stored on the lower id)
- `pg-desk matter close <n> [--reason R]` and `pg-desk matter reopen <n>`

Rules:

- Only these verbs (and `import`) change a matter. `pg-desk` MUST NOT close, reopen or rename a
  matter because of anything a linked item does.
- A closed matter is read-only: every write but `reopen` is refused. Closing keeps the links.
- Closing a parent leaves its children as they are; the read and `list` show their status.
  Giving a matter a closed parent is refused; an open child MAY leave a closed parent
  (`update --no-parent` writes only the child). `relate` and `unrelate` need both matters open,
  because the link is stored on one of them.
- There is no delete. A matter created in error is closed with a reason.
- A verb that takes several refs is all or nothing: one refused ref fails the whole call, names
  every bad ref, and writes nothing (the id counter included). An already-present ref is not
  refused: `add 17 <present> <new>` adds the new one, reports both in `changes[]` and exits 0;
  `remove 17 <absent> <present>` exits 4 and removes nothing.
- Every matter write (the verbs and `import`) holds one lock key shared by the whole `matter`
  group, `(primary repository, matter, *)`, for its whole transaction, because id allocation, the
  cycle check and the `related` rule read other matters, and an entity write's version
  compare-and-set covers only the row it writes. The lock uses the store's `Locker` in the
  store's own directory, as `heartbeat_catchup.go` does, so two store handles share it. The wait
  is the store's default lock timeout (5 s). A lock wait that times out exits 9 (busy) and writes
  nothing; a caller MAY retry once.

### Export and import

- `pg-desk matter export [--output FILE]` writes every matter, open and closed, as JSON lines: a
  header line (`contract` `pg-desk.matter-export/v1` and the counter; no timestamp) and one line
  per matter with its id, version and facts. Derived rows and history are not exported; the rows
  are rebuilt from the facts. The output is sorted by id with stable key order, so two exports of
  the same store are byte-identical. Export records, in `meta` (`matter.last_export_at`), the time
  it took **before** reading the matters, so `status` can say how many matters changed since and a
  write that lands during the export counts as changed. That one write makes export a writing
  verb. If the file is complete but the stamp cannot be written (a damaged or read-only store
  during a move-aside), export still exits 0, keeps the file, and prints one stderr line:
  `export written; could not record its time: <error>`.
- `pg-desk matter import FILE [--dry-run]` writes the matters into the store, keeping ids, in one
  transaction, after checking the whole file first:
  - A matter whose id is absent is inserted with its exported version and one change-log record of
    kind `matter_imported`. One whose stored facts are identical is skipped. One whose facts differ
    is a conflict.
  - Each line MUST pass the per-line checks a verb makes, each a usage error (2), as the same
    input is from a verb: valid JSON, a known header contract, a canonical id, valid tags, only
    the three relations, at most one `parent`, no PR outside the primary repository.
  - The file MUST pass the cross-line checks, each a conflict (11): no id twice, each `related`
    pair stored once and on the lower id, facts that differ from a stored matter, and no parent
    cycle.
  - Every `parent` and `related` target MUST be a matter in the file or already in the store, in
    any order within the file (else 4). The verbs' closed-parent rule does not apply: an export
    may hold a closed parent with children.
  - Any problem fails the whole import and writes nothing; the answer lists every problem with
    its own code. The exit code is the most fundamental class present: 2 if any line is
    malformed, else 4 if any target is missing, else 11. `--dry-run` reports the same answer and
    writes nothing.
  - The counter (the last id issued) becomes the largest of its current value, the header's
    counter and the highest imported id.
  - Derived rows are rewritten for every matter in the file, inserted or skipped (a skipped matter
    gets no version bump and no record), so an import also repairs tampered rows. Links to items
    the store does not hold are kept (`known` false in the read).
  - The answer is a new contract, `pg-desk.matter-import/v1`: `contract`, `verb`, `dry_run`,
    `outcome` (`imported`, `nothing_to_do` or `failed`), `inserted[]` and `skipped[]` ids, and
    `problems[]`, each `{line, id, field, code, msg}`. A conflict on an id names both versions
    and the remedy `the store already holds a different matter <n>; import into an empty store`.
- Import is the recovery step after a store move-aside: export before moving the store aside, then
  import into the new one **before agents resume**, because a matter created in the empty store
  first takes id 1 and makes the import conflict. The behavior doc's move-aside runbook gains
  those steps, and `status` shows `matters: none, last id 0` on a store that has never held one.
- Export is manual. If the store file is damaged so badly that it cannot be read, matters written
  since the last export are lost. A scheduled export is a deployment choice and outside this
  design.

### Shared flags, exit codes and errors

- Every matter verb takes `--json` and honors `PG_DESK_OUTPUT=json`.
- `create` and `close` record an actor (`created_by`, `closed_by`) and take `--actor`: the
  configured actor unless `--actor` is given. With neither, they exit 7 (config) with the remedy
  `set the actor in the pg-desk config or pass --actor`. The other verbs record no actor (see
  History is coarse) and take no `--actor`.
- Exit codes are the shared `x/exitcode` values, with no application codes: 0 success, including
  an add of a link that is already present; 2 usage (a bad flag, a malformed ref, tag or import
  line, `--depth` outside 0 and 1, a PR outside the primary repository); 3 unavailable (the store
  cannot be opened); 4 not found (a matter id with no row, a `matter` link target with no row, a
  `remove` or `unrelate` of a link that is not there, a `--remove-tag` or `--remove-ref` of an
  absent value, `--no-parent` with no parent, an import target that is missing); 7 config (no actor for `create` or
  `close`); 9 busy (the matter lock wait timed out); 11 conflict (a write to a closed matter, a
  parent cycle or closed parent, removing a `source`-only member, a failed import cross-line
  check); 1 only for an unexpected error.
- Each error is one line with a remedy, for example
  `matter 99 does not exist; list them: pg-desk matter list`, or, for a PR outside the primary
  repository, `matter links take PRs in <primary> only; record it with: pg-desk matter update 17
--add-ref <url>`.

### What the `matter` group gets

`show` (its own), `list`, `create`, `update`, `add`, `remove`, `relate`, `unrelate`, `close`,
`reopen`, `export`, `import` and `history`. It does not get `link`, `refresh`, `open`,
`annotate`, `annotation-items`, `suppress`, `unsuppress`, `changes`, `changes-ack`, `consumer`,
`hide`, `unhide` or `wip`: nothing gathers a matter and nothing routes on it yet, and tags replace
annotations for matters.

### The skill and its trigger

A skill loads only when invoked; beforehand an agent sees only its name and description. The
operator will say "the retry thing" or a ticket key far more often than "matter". So:

- **An always-on rule** (in `home/programs/agent-rules/pgii-agent-rules.md`) says: when
  `pg-desk` is available and, in a session with the operator, the operator refers to a piece of
  work (a matter, an idea, a problem, a PR, a ticket, an agent-tracker issue, a thread), or, in an
  unattended run, the brief names a matter (`matter:<n>`), invoke the matter skill before acting
  on it. If the skill finds no matter, the agent carries on without one; the check costs one
  `matter list` call.
- **The skill** has these rules:
  1. Resolve what the operator named to a matter: by id; by item, with `matter list --member`
     (all statuses); by tag, with `matter list --tag`; or by title, reading
     `matter list --status all`. If several fit, ask. A closed match is offered as "reopen this
     one?" before a new matter is proposed.
  2. Read it with `matter show --json` and treat its members, refs and description as the scope
     of the conversation. Read a child or related matter only when the work touches it. Mention
     members that are not stored (offer `<type> refresh`).
  3. If nothing fits, attended: propose a title, tags, parent and the links backed by explicit
     references, and create it once the operator agrees. Unattended: do not create a matter;
     report the gap.
  4. Add links as the work produces items: a new PR, issue or thread for the matter is added with
     `matter add`; a bead filed for it carries the metadata `source_type=matter` and
     `source_id=<n>` (`bd create --metadata` or `bd update --set-metadata`), and appears in the
     matter after `pg-desk` next gathers it or after `pg-desk issue refresh <id>`, so the agent
     does not also `matter add` it. A link backed by
     an explicit reference (the operator named it, or the item's own text names it) MAY be added
     without asking. A link found by similarity alone MUST NOT be added silently: attended, ask;
     unattended, list it in the report.
  5. Offer to close the matter when the operator says the work is done; never close it on the
     members' state alone.
- The skill names no entity kinds beyond what `matter show` returns, so a kind added later
  changes `pg-desk` and not the skill.

### Telemetry and logs

The matter verbs emit nothing over OpenTelemetry or Prometheus and add no metric name, like every
`pg-desk` CLI verb except `serve`; the set README's telemetry declaration says so. Their record is
the change log.

`status` and `doctor` share a `matter:` block:

- `status` keeps matters in its `entities:` total and adds one line:
  `matters: <open> open, <closed> closed, last id <n>, last import <time|never>, last export
<time> (<k> changed since)` or `... last export never (<k> not exported)`, or
  `matters: none, last id 0`.
- `doctor` adds a `matter:` block in its gate and report model: a gate line for link-row
  consistency (`ok (<n> matters)`, or `FAIL matter:<n> link rows disagree with its facts` with the
  remedy `the next write to it, or an import, rewrites them`) and the `status` line as a report
  line.

### Behavior docs and other files the change must touch

Per this repo's rule, the behavior docs land first and the code follows them.

- New: `docs/behavior/pg-desk/matter.md`, with invariants `INV-MATTER-*`.
- Edited: the set's `README.md` (scope, docs table); `store-schema.md` (the type, the facts paths,
  the `derived:matter` origin, the pruning exemption, the listing exclusion and the walks it
  covers); `links.md` (the matter relations, the refusal in the generic verbs, `source_type`
  `matter`); `show.md` (matters among an item's links, the refresh skip); `history.md` (the type
  list); `attention.md` and `changes.md` (the exclusions, including link-set records);
  `config.md` (`matter.reach_cap`); `operator-commands.md` (`doctor`, `status`, the move-aside
  runbook's export and import step, the safe-verb list).
- A new ADR: a matter is a `pg-desk`-owned entity type whose links are stored in its facts and
  projected to derived rows; why not a connector backend; export and import as the recovery path.
  `docs/adr/index.md` gains its row.
- A tldr page for the matter verbs, registered as the focus page is.
- Every new leaf verb classified and the safe-verbs list regenerated.
- The tool approver's command registry models the new verbs and its pinned help hash for
  `pg-desk` is updated; otherwise unattended sessions cannot run them.
- The skill in a new `pg-desk` marketplace plugin whose manifest requires the `pg-desk` program;
  `pg-desk` joins the plugin check's owned commands.
- The always-on rule in the agent rules file.

## Tests the implementation MUST have

All are unit tests in the package's existing style: the real command tree in process against a
real SQLite store in a temporary directory, with golden files for the JSON contracts. None needs a
build tag. Each `INV-MATTER-*` id MUST be cited by a test, checked the way the focus set's
doc-conformance test checks its own.

| Behavior                 | The test proves                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Id allocation            | ids run 1, 2, 3; a failed create uses no id; two store handles creating at once get different ids; bad ids are refused; no configured key pattern matches an id                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| The record               | gather columns hold their defaults; facts sit under `matter`; tags are normalized, unique and sorted; a bad tag is a usage error                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| Versions and kinds       | each lifecycle verb adds one record of its kind; a link change is one `matter_updated`; a no-change write adds none                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| Derived rows             | each link write leaves the `derived:matter` rows equal to `links[]`, written in the entity's transaction; a tampered row is reported by `doctor` and rewritten by the next write; `show` reads links from facts even when rows are tampered                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| Generic link verbs       | `link add` and `link remove` refuse a `matter:` end with the remedy line and leave all rows untouched                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| Hierarchy                | one parent; `--no-parent` clears it; self and descendant parents are refused (11); children are listed from the rows; a closed parent is refused (11); an open child leaves a closed parent; closing a parent leaves its children open                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `related`                | `relate 4 9` and `relate 9 4` make one link, stored on 4; it shows on both reads; a repeated `relate` in either order reports already present and exits 0; `unrelate` from either side removes it; `unrelate` of an absent pair is 4; a closed side refuses both                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| Targets and keys         | a missing `matter` target is 4; an unknown `pr`, `issue` or `thread` target is accepted as not stored; a ticket-shaped key is upper-cased                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| Not found                | `show`, `update` and `remove` of a missing matter, `remove` of an absent link, `--remove-tag` and `--remove-ref` of an absent value, and `--no-parent` with no parent, exit 4 and write nothing                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| Duplicates               | `add` of an `includes` already present, of a `source` member, the same parent again, `--add-tag` of a present tag and `--add-ref` of a present URL each exit 0, report already present and append nothing                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| Lock                     | a matter write waiting on another holder of the group lock exits 9 after the timeout and writes nothing; two creates in parallel serialize                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| Shared flags             | `create` and `close` use the configured actor, `--actor` overrides it, and neither exits 7; other verbs reject `--actor`; a PR outside the primary repository exits 2 with the remedy; `PG_DESK_OUTPUT=json` gives the JSON form                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| All or nothing           | one bad ref in `create --add`, `add` or `relate` writes nothing, the counter included                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| PR in another repository | refused everywhere a link is given; the remedy line is printed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `source_type` `matter`   | the issue appears as a direct member via `source`, and leaves when the metadata goes; `matter:17` and `17` both link; `017` and `x` give no link; the gain and loss append no record on the matter; `add` of such an issue reports already present; `remove` of it is 11 with the remedy                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Typed show               | `pr show`, `issue show` and `thread show` list the matters the item is a direct member of, and not one it is only reached from; each link entry carries `known`, false for a `source` link to a missing matter                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| Config                   | `matter.reach_cap` parses, defaults to 20, and rejects a non-positive value                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| History verb             | `matter history` lists version, kind and time for each write, newest first, including `matter_imported`; a missing matter exits 4                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| The read                 | each followed relation and direction; an incoming `jira` link from a PR in a non-primary configured repository is reached; a `source` link back to the matter is not a member; depth 0 and 1; no expansion from a reached member; the hub cap and its flag; dependencies and parents under related; child and related matters listed but not expanded; cycles end; `via`; order; a not-stored member                                                                                                                                                                                                                                                                                                                                                                                                  |
| Finding                  | `list` by status, tag (two tags need both), member (direct and reached) and parent                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| Closed matters           | every write but `reopen` is refused with the conflict code                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| Export and import        | each per-line problem (bad JSON, bad tag, unknown relation, two parents, a PR outside the primary repository) fails the whole import with 2; each cross-line problem (an id twice, `related` on the higher id or on both sides, a parent cycle) with 11; a missing matter target with 4; a file with several kinds exits with the first of 2, 4, 11; an import over a store with tampered rows rewrites them; export is sorted and byte-stable; export then import into an empty store reproduces matters, ids, versions, counter and derived rows, with one `matter_imported` record each; parent and related targets resolve in any file order; a re-import is a no-op; a conflict, a missing matter target or a parent cycle fails the whole import and writes nothing; `--dry-run` writes nothing |
| History                  | matter records survive a prune that removes another type's old records                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| Offline and read-only    | `show` and `list` run with a connector fake that fails the test if called, and leave the store file byte-identical                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| JSON contracts           | goldens for `pg-desk.matter/v1` (including `changes[]` and `not_stored[]`), `pg-desk.matter-list/v1`, `pg-desk.matter-export/v1` and `pg-desk.matter-import/v1`, and for `pg-desk.view/v1` with `known`, using allowlisted placeholder actors                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |

Negative controls, each a test that fails if the exclusion is dropped:

- An open, never-hydrated matter yields no entry in the change-flow observation, `status`'s due
  backlog or any metric series labelled with the type.
- The attention projection over a matter row yields no view and no trace.
- `pr show --refresh` with an including matter makes no connector call for it and records no
  hydration.
- A member's pipeline change, and a bead gaining or losing its `source` link to a matter, append
  no `change_log` row of type `matter` (asserted on the rows, because a record does not bump the
  version); a matter write appends nothing on any member.
- Each other all-entity walk the builder lists skips a matter row (one table-driven test).
- Every verb the `matter` group does not get is not registered under it.

Existing tests that enumerate the three types or the store's tables need a `matter` case or an
update; the builder finds them by the type list and by the schema-shape golden.

## Review of the implementation

When the implementation exists, and before it lands, four independent reviews MUST be run on it,
each by a fresh reviewer that sees the code and this design and not the implementer's own
summary: completeness (every behavior here and in the behavior docs is built), correctness (the
code does what the behavior docs say, including the failure cases), user experience (verb names,
help, output and errors as an operator and an agent meet them) and test coverage (each behavior
and invariant has a test that fails without it). Operator instruction, 2026-11-18, quoted above.

## Later phases (outline only)

1. **Search and find-or-create.** Wanted (2026-12-15). A full-text index in the store over
   gathered entities and matters, kept by triggers; `pg-desk search`; and `matter ensure`, which
   creates, finds by exact title, or returns candidates without picking. Draft 2 of this file
   (in git history, commit "docs(specs): carry the recovered pg-desk matter design draft") holds a
   worked design. The skill's step 3 then runs search before proposing a new matter.
2. **Plans select matters.** The day, week and sprint plans, the daily focus and tracking select
   matters under the 2026-10-20 rulings (operator, 2026-12-16: "the dailying planning and focus
   flow and tracking will use matters, but that is out of scope of this session"). It carries the ADR that supersedes the affected parts of ADR 0087 and the rewrite of
   the planning-horizons touch-point table.
3. **More linkable kinds.** Notes (possibly a `pg-connector` backend), design docs, branches,
   sessions, and PRs in other repositories; each moves out of `external_refs` when it becomes an
   entity.

## Calls I made (author, not operator rulings)

Each is open to correction before approval; the first six matter most.

1. **Link relations are `includes`, `parent` and `related`.** `related` covers "matters can link
   to other matters" outside the hierarchy. Alternative: only `includes` and `parent`.
2. **The read lists parent, children and related matters without expanding them.** Alternative:
   a parent's read includes its children's members, at the cost of very wide reads.
3. **An unattended agent never creates a matter;** it reports the gap. Alternative: it creates one
   when the work names nothing existing.
4. **The ADR superseding parts of ADR 0087 and the planning-horizons rewrite move to "plans select
   matters",** because this design changes nothing in the focus flow, although the work item that
   asked for this design asked for them now.
5. **PRs are linkable only in the primary repository;** a PR in another configured repository is
   an external ref, because a link row is found from its target only under the row's repository.
   The read still reaches PRs in every configured repository through an issue member's incoming
   links, because it queries each repository for them.
6. **History is coarse** (version, kind, time; no actor, no old values), because `change_log`
   stores no more.
7. Tags are free-form lowercase words, not a configured vocabulary.
8. Export is manual; a damaged, unreadable store loses matters written since the last export.
9. The read goes one step past the direct members, with a hub cap.
10. A bead whose `source_type` is `matter` is a member with no agent step.
11. Status is `open` or `closed`, set by hand only; a closed matter is read-only.
12. No delete verb.
13. Matter history is exempt from change-log pruning.

## Left to the builder

- How the typed-verb loops give the `matter` group its own verb set, and where the store's
  listing exclusion sits.
- The JSON member names of the three contracts, following `pg-desk.view/v1`: one flat `members[]`
  list, explicit counts, every field named in "Reading a matter".
- The export line format beyond the fields named.
- Test file layout.
