> Status: unreviewed draft recovered from a reaped work-in-progress branch dated 2026-11-19; not approved and not checked against current main.

# pg-desk matter: the tracked thing that everything else links to

Status: draft 2 (2026-11-18), awaiting operator approval. Draft 2 folds in a builder review of
draft 1 and four independent reviews (completeness, correctness, user experience, test coverage)
read against the `pg-desk` code. Package: `packages/pg-desk`. Public repo: no employer-specific
names, hosts or keys in code, tests, comments or docs; a deployment supplies them as
configuration.

## Intent

The operator works on things: an idea, a problem, an improvement, a task. Each thing spreads over
several systems: pull requests, tracker issues, agent-tracker issues (beads), chat threads. Today
the operator tells an agent which kinds to look at ("find all PRs, issues, threads, beads ... for
this") and sometimes forgets a kind.

A **matter** is the record of one such thing. `pg-desk` owns it. The other entities link to it.
The operator talks about the matter, and an agent that reads the matter gets everything linked to
it without being told which kinds to check.

## Operator rulings

All by Phillip. Quoted verbatim; later sections cite them by date.

2026-11-18 (this design's session):

- On the purpose: "matters are going to be the primary thing i work with ... focus will be on
  matter entities. the other types should be linked as appropriate." and "what i want is to just
  talk about matter items and it would be implicit that the agent should know to check other
  items."
- On ownership: "a matter is a central object which is managed directly within the pg-desk. (maybe
  not directly, but the matter is local enough that we have full control over it) the other
  entities can be linked to them."
- On plans: "we will have a concept of items planned/focused for a sprint/week/day. but that isn't
  a matter. the matter is the then being tracked."
- On creation: "how they are created is one thing we need to iterate on. one use case is that i
  have an idea/problem/improvement/task/... and i tell the agent about it, it should ensure a
  matter exists for it. this implies the agent would try to determine if any existing matters,
  jira issues, beads, slack threads, ..."
- On search: "i don't think we will be doing open search on pg-connector soon. i think the more
  likely situation is that from within pg-desk, it could store some kind of search index and as
  the entities are pulled in, their content is added to the search index and then creation of
  mater could use that."
- On the index's reach: "\"index knows only what pg-desk has pulled in\" is fine for now."
- On core or connector: "i'm still waffling back and forth if a mater must be part of core pg-desk
  or perhaps it is a new pg-connector implementation. i still feel that it remains core, it should
  be very simple."
- On the build approach: option A (see Approaches).
- On review: "create opus subagents focused on verifying the completeness, correctness, ux, code
  coverage."

Earlier rulings this design builds on and does not reopen:

- 2026-10-22, the name: "lets call them a \"matter\"".
- 2026-10-20, on planning periods: a selection is a link between a period and an item; planning
  adds and removes links of one period only; periods are day, week and sprint; a period's range is
  timestamps; no removal tracking; selecting creates no agent-tracker issue and the
  `focus_selected` annotation is dropped. These govern phase 3 below.
- 2026-10-20: an agent-tracker issue exists only when there is something for an agent to do.

## Goals, non-goals, anti-goals

Goals:

- A `matter` record that `pg-desk` creates, updates and closes, with `pr`, `issue` and `thread`
  entities as its members.
- One read that returns a matter with everything that belongs to it, including items nobody
  linked by hand but that the stored links reach.
- A way from any item to the matters it belongs to, so the operator can name a PR or a ticket and
  the agent finds the matter.
- A full-text index inside the `pg-desk` store over matters and gathered entities, and an
  `ensure` path (find or create) an agent can use when the operator describes something.
- One skill, with an always-on trigger, that tells an agent to read the matter first, so the
  list of kinds lives in `pg-desk` and not in a prompt.

Non-goals (this design):

- Free-text search in `pg-connector` or in any outside system. The index covers only what
  `pg-desk` has pulled in (ruling above).
- Plans selecting matters. That is phase 3; this design only keeps it possible.
- New linkable kinds (design docs, branches, agent sessions), and PRs outside the configured
  repository as members. That is phase 4.
- Any judgement by a language model inside `pg-desk`. Similarity decisions belong to the agent.

Anti-goals (a failure even if it technically works):

- A matter that needs upkeep to stay true: status or membership the operator must keep in sync
  by hand with the linked items.
- A matter that an outside system can create, close or rename.
- A read so wide that it returns unrelated work, so the agent stops trusting it.
- A duplicate matter for the same thing, created because a lookup quietly found nothing.
- A second copy of the link graph.

## Current state

- The store (`docs/behavior/pg-desk/store-schema.md`) has one `entity` table keyed by
  `(repo, entity_type, entity_id)` with a `facts` JSON document, a version and a change log.
  Types today are `pr`, `issue` (tracker issues and agent-tracker issues) and `thread`. For
  `issue` and `thread` the `repo` column holds the one configured repository as a constant.
- Links are rows of `xref` with a relation and an origin (`derived:<extractor>` or
  `external:<actor>`). `pg-desk <type> link add|remove` writes external links (default relation
  `references`); `link remove` removes only the acting actor's claims, across all relations.
  Stack dependencies between PRs and an agent-tracker issue's blocking dependencies are derived
  at read time and are not `xref` rows.
- The typed verb groups are generated from one list of entity types (`cmd/pg-desk/typed.go`).
- A change to an entity appends a `link_changed` record to every entity linked to it.
- The change log is pruned after a retention period for a type that has no live consumer.
- Nothing groups the graph: each entity knows its direct neighbours only.
- `pg-connector` offers `list` of a named query and `show` by id; it has no free-text search.
- The store opens through the shared SQLite helper and the pure-Go driver, which has full-text
  search. The store already maintains derived data with triggers on `entity`, guarded for facts
  that are empty or not JSON, and backfills them when the store is opened.
- Moving the store file aside and starting an empty one is a documented recovery step.
- The day-focus flow selects single entities. Its `focus_selection` rows reference `entity` by
  `(repo, entity_type, entity_id)`, so a matter stored as an entity fits that row shape.

## Approaches

A. **A fourth entity type in the `pg-desk` store (chosen by the operator, 2026-11-18).**
`matter` sits beside `pr`, `issue` and `thread`; `pg-desk` writes its row itself and no connector
is involved. It reuses the entity table, the link table, history and the change log. Trade-off:
several code paths walk every entity type and need a `matter` exclusion (listed below), and the
gather bookkeeping columns stay at their defaults.

B. Its own `matter` and `matter_link` tables in the same store. Trade-off: the cleanest record,
but the verbs, the view and the change records are built a second time for one type, and reading
a matter joins two link tables. This is the fallback if A meets a special case the code cannot
absorb. The exclusions listed below are expected under A and are not such a case.

C. A `pg-connector` backend with its own small store, pulled into `pg-desk` like a tracker
issue. Trade-off: a clean boundary, and matters would survive a move-aside of the `pg-desk`
store, but the links and the index live in `pg-desk`, so a matter and its links would sit in two
stores, and a local record would travel through a change feed built for remote systems. The verbs
below would not change if this were done later.

## Design (approach A)

```mermaid
flowchart LR
    OP(["operator"]) -->|"names or describes a thing"| AG["agent + matter skill"]
    AG -->|"search, ensure, add, show"| D["pg-desk"]
    D --> S[("store: entity, xref, search index")]
    D --> J[("matter journal")]
    G["gather / hydration"] -->|"pr, issue, thread rows"| S
    S -->|"matter + members"| AG
```

### The record

A matter is an `entity` row of type `matter`.

- **Id.** A positive integer that `pg-desk` assigns, never reused. Verbs accept `17` and
  `matter:17`; output always writes `matter:17 "<title>"`, because a bare number reads like a PR
  number. `0`, negatives, leading zeros and non-numbers are refused. The counter lives in `meta`
  and is advanced in the same transaction as the insert, so a failed create uses up no id and two
  concurrent creates get different ids. The id MUST NOT be shaped like a tracker key.
- **Facts.** One section, `matter`, holding `title` (required, one line), `description` (free
  text, may be empty), `status` (`open` or `closed`), `external_refs[]` (each a URL and an
  optional label, for things that cannot be members yet), `created_at`, `created_by`, and, while
  closed, `closed_at`, `closed_by` and `close_reason`. Reopening removes the three closed fields;
  the history keeps them.
- **Repo column.** The configured repository constant, as `issue` and `thread` rows use it.
- **Gather columns.** `backend` is NULL, `watched` is NULL, `stale` is 0, `list_fp` is NULL.
- **Versions.** Every write that changes the facts bumps the version and appends one change-log
  record, origin `pg-desk`, with one kind of `matter_created`, `matter_updated`, `matter_closed`
  or `matter_reopened`. A write that changes nothing (the same title, closing a closed matter,
  reopening an open one) bumps nothing and appends nothing.
- **History is kept.** The change-log pruning MUST NOT prune records of type `matter`. Matters
  are few and their history is the only record of who changed what.

### Kept out of the pipeline

Only the matter verbs write a matter row. Every path that walks all entity types MUST skip
`matter`. Four do today:

1. **The change-flow observation.** A never-hydrated active row counts as due, so an open matter
   would sit in the due backlog of `status` and in the due-backlog metric forever.
2. **The attention evaluator.** It builds a view and a trace for every active non-PR entity.
3. **Link-change propagation.** A change to an entity appends `link_changed` to every linked
   entity. A member's change MUST NOT append a record to the matter, and a matter write MUST NOT
   append a record to a member: joining a matter is not a change to the PR, issue or thread, and
   its consumers MUST NOT be woken by it.
4. **Refresh of linked entities.** `pg-desk <type> show --refresh` refreshes every stored linked
   entity; it MUST skip a linked matter (nothing can hydrate one).

### Members

- A matter **includes** an entity: an `xref` row from the matter to the entity, relation
  `includes`, origin `external:<actor>`. A **suggestion** is the same with relation `suggested`:
  a candidate somebody should confirm, never membership.
- Both relations are reserved to the matter verbs:
  - `pg-desk matter add <n> <type>:<id> ...` and `pg-desk matter remove <n> <type>:<id> ...`
  - `pg-desk matter suggest <n> <type>:<id> ...`
  - `pg-desk matter accept <n> <type>:<id> ...` (adds `includes` under the accepting actor and
    removes the suggestion) and `pg-desk matter reject <n> <type>:<id> ...`
- `remove`, `accept` and `reject` act on the link whoever recorded it. A matter has one owner,
  so the "remove only your own claims" rule of `link remove` does not apply here; the change
  record names who did it.
- The generic `pg-desk <type> link add|remove` verbs MUST refuse a `matter:` end and MUST refuse
  the relations `includes` and `suggested`, and `link remove` MUST NOT touch rows of those
  relations. The `matter` group gets no `link` verb. So a membership row always runs from the
  matter to the entity and is never removed by accident from the other end.
- Each membership change appends one record on the matter with a kind of `member_added`,
  `member_removed`, `suggestion_added` or `suggestion_removed`, and none on the member.
- An entity MAY be in more than one matter. A matter cannot be a member of a matter in this
  design.
- A member id `pg-desk` has never stored is accepted. A ticket-shaped key is upper-cased when
  linked, so it meets the stored entity when that arrives.
- **A PR member is limited to the configured repository**, as every PR ref in `pg-desk` is. A PR
  elsewhere is recorded as an `external_refs` entry
  (`pg-desk matter update <n> --add-ref <url>[=<label>]`, `--remove-ref <url>`).
- **An agent-tracker issue filed for a matter joins it by itself.** The store already derives a
  `source` link from an issue whose metadata carries `source_type` and `source_id`; `matter` is
  accepted as a `source_type`. An issue with a `source` link to a matter is a member of it
  (`via` `source`) with no agent step.
- All verbs refuse a matter id that has no row, and write nothing.

### Reading a matter

`pg-desk matter show <n> [--json] [--depth 0|1]` returns the matter and its members. It is the
only `show` of the `matter` group and replaces the generic typed show there (it has no
`--refresh`).

1. **Direct members:** every entity the matter includes, plus every issue whose `source` is the
   matter.
2. **Reached members** (depth 1, the default): every entity one link away from a direct member
   by a relation that means "the same work": `work`, `jira`, `source`, `mentions` and an
   external `references`. Expansion starts only from direct members and never continues from a
   reached one, so the read cannot walk across the graph. A direct member that reaches more than
   a configured number of entities by one relation (`matter.reach_cap`, default 20) contributes
   none by that relation and is flagged `truncated`: it is a hub, such as an epic or a digest
   thread.
3. **Related, not members:** entities a direct member depends on or is blocked by (stored and
   derived dependencies) and a direct member's `parent`.

Each member carries its type, id, title, state, whether that state is finished, URL, snapshot
time, `stale`, `known` (false when the store has no row for it) and `via`: empty for a direct
member, else the one link that reached it as `{from, relation, direction}`. An entity reached by
several links lists the first by a fixed order (relation order above, then id). Members are
ordered direct first, then by type and id.

The view also carries the matter's facts, `suggestions[]` (each with who suggested it and when;
a suggestion whose target is already a member is not shown), `external_refs[]`, counts, the
oldest member snapshot time as `as_of`, and `all_members_done`: true when the matter has at
least one direct member and every direct member of type `pr` or `issue` is known and finished.
Threads have no finished state and do not count. The finished states per type are listed in the
behavior doc.

The JSON form is a new contract, `pg-desk.matter/v1`, additive-only, carrying `contract` and
`verb` like the focus verbs do. Every writing matter verb answers with the same document, so an
agent never needs a second call to see the result. The read is local and offline: it MUST NOT
call the network or write the store.

Human output, as a sketch:

```text
matter:17  "Retry flaky client calls"  open  (2026-11-18, example-actor)
Client retries on 503 are missing; see the incident thread.
members: 3 direct, 2 reached
  pr     acme/api#123  Add retry to client   open    2h  direct
  issue  ABC-9         Client retry policy   open    1d  direct
  thread C1/1.5        503s from api         -       3d  direct
  issue  bd-x1y        Review acme/api#123   open    1h  via pr acme/api#123 (source)
  pr     acme/api#130  Retry config flag     merged  5h  via issue ABC-9 (jira)
related (not members):
  pr     acme/api#101  Base client refactor  open        acme/api#123 depends on it
suggested (pg-desk matter accept|reject 17 <ref>):
  issue  ABC-14        Timeout tuning        by example-agent, 2d ago
not stored: issue ABC-77 (run pg-desk issue refresh ABC-77)
```

`pg-desk matter list [--status open|closed|all] [--member <type>:<id>] [--json]` lists matters
with member and pending-suggestion counts and the `all_members_done` hint
(`pg-desk.matter-list/v1`). `--member` answers "which matters is this item in", counting direct
and reached membership. The typed `show` of a `pr`, `issue` or `thread` lists the matters that
include it among its links.

### Lifecycle

- `pg-desk matter create --title T [--description D] [--add <type>:<id> ...]`
- `pg-desk matter update <n> [--title T] [--description D] [--add-ref ...] [--remove-ref ...]`
- `pg-desk matter close <n> [--reason R]` and `pg-desk matter reopen <n>`
- Only these verbs change a matter. `pg-desk` MUST NOT close, reopen or rename a matter because
  of anything a member does; `all_members_done` is a hint and nothing more.
- A closed matter is read-only: `update`, `add`, `remove`, `suggest`, `accept` and `reject` are
  refused until it is reopened. Closing keeps the members and the suggestions.
- There is no delete. A matter created in error is closed with a reason.
- A verb that takes several refs, or `create` with `--add`, is all or nothing: one refused ref
  fails the whole call, names every bad ref, and writes nothing.

### Shared flags, exit codes and errors

- Every matter and search verb takes `--json` and honors `PG_DESK_OUTPUT=json`. Every writing
  verb takes `--actor`, with the rule `link add` has: the configured actor unless `--actor` is
  given, and a failure with neither.
- Exit codes follow the shared scheme the focus verbs use: `0` success; usage error for a bad
  flag, a malformed ref, `--depth` outside 0 and 1, or an empty search text; not-found for a
  matter id with no row and for `accept` or `reject` of a suggestion that does not exist;
  conflict for a write to a closed matter and for an `ensure` that needs a choice; `1` when the
  store cannot be read.
- Each error is one line with a remedy, for example
  `matter 99 does not exist; list them: pg-desk matter list`, or, for a PR in another
  repository, the existing refusal plus `record it with: pg-desk matter update 17 --add-ref <url>`.

### The search index

- One full-text table in the store, storing its own copy of the text and keyed by entity type
  and id. It is added through the store's existing additive mechanism (no schema-version change,
  so an older binary still opens the store).
- Triggers on `entity` keep it current: after insert, after update of the facts, and after
  delete. Every writer keeps it current, including an older binary after a rollback. The triggers
  are guarded for facts that are empty or not JSON, as the store's existing triggers are, so a
  bad facts document never fails an entity write.
- Indexed text per type, read from fixed paths in the facts that become part of the store's
  documented contract: a PR's title and body; an issue's title and description; a thread's text;
  a matter's title and description. Comments and review threads are not indexed in this design
  (size; revisit on evidence).
- Rows that predate the triggers are backfilled when the store is opened, the way the store's
  existing derived data is. There is no manual rebuild step. `pg-desk doctor` reports, as a
  warning line, an entity count that differs from the index count.
- `pg-desk search <text> [--type T ...] [--limit N] [--json]` (`pg-desk.search/v1`) returns
  ranked hits: type, id, title, a snippet, whether the entity is active, and the matters that
  include it with their status. Matching is by word, case-insensitive, with stemming, and a hit
  needs **any** word of the text, best matches first: the operator's sentence is the query, and
  requiring every word would find nothing and cause a duplicate matter. The text is always
  treated as words, never as query syntax. The default limit is 20. An unknown `--type` is a
  usage error. The verb is local, offline and read-only.

### Ensure: find or create

Finding a matter for a description takes two kinds of step. `pg-desk` does the deterministic
ones; the agent does the judgement.

```mermaid
sequenceDiagram
    participant O as operator
    participant A as agent
    participant D as pg-desk
    O->>A: describes an idea or problem
    A->>D: search (the description)
    D-->>A: matters and entities, ranked
    A->>A: judge: same thing, related, or new
    A->>D: matter ensure (title, description, members, suggestions)
    alt nothing overlaps, or the agent chose
        D-->>A: the matter (created or found), with its view
    else something overlaps and no choice was given
        D-->>A: candidates, nothing written
        A->>O: shows the candidates, or decides from explicit references
        A->>D: matter ensure --matter n, or --new
    end
    A->>O: reports the matter and anything to confirm
```

`pg-desk matter ensure --title T [--description D] [--add <type>:<id> ...]
[--suggest <type>:<id> ...] [--matter <n> | --new]`:

- **With `--matter <n>`:** the agent has judged that matter `n` is the one. The members and
  suggestions are added to it; its title and description are left alone. A closed or missing
  `n` is refused.
- **With `--new`:** a matter is created, whatever overlaps.
- **With neither**, `pg-desk` collects candidates: every matter, open or closed, that has one
  of the `--add` entities as a direct or reached member, and every matter whose title equals
  `T` after trimming and case-folding.
  - No candidate: a matter is created.
  - Exactly one candidate, open, matched by title: that matter is the result (`found`), and
    the members and suggestions are added. This makes a repeated `ensure` safe.
  - Anything else: nothing is written, the exit code is conflict, and the answer lists the
    candidates with why each matched. `pg-desk` does not pick: one shared link is not proof of
    the same work, and an entity may be in several matters.
- The answer carries `outcome` (`created`, `found` or `candidates`), what matched, each member
  added or already present, and the matter's view.
- The whole verb runs under the store's lock in one transaction, so two agents running it at
  once cannot both create, and a failure part-way leaves nothing behind.

The rule for the agent, carried by the skill:

- A member backed by an explicit reference (the operator's words name the key or the PR number,
  or an indexed entity's own text names it) MAY be added without asking.
- A match by similarity alone MUST NOT be added silently. In a conversation the agent shows the
  candidates and waits. Unattended, it records them with `--suggest` and says so in its report.
- A candidate that is closed is offered to the operator as "reopen this one?" before a new
  matter is created.
- An agent that suspects related items outside the index MAY look with its own tools and add
  what it finds by id.

### The skill and its trigger

A skill loads only when invoked; its name and description are all an agent sees beforehand. The
operator will say "the retry thing" or a ticket key far more often than the word "matter". So:

- **An always-on rule** (in the agent rules this repo delivers) says: when the operator refers
  to a piece of work (an idea, a problem, a PR, a ticket, an agent-tracker issue, a thread) and
  `pg-desk` is available, invoke the matter skill before acting on it.
- **The skill** has these rules:
  1. Resolve what the operator named to a matter: by id; by item, with
     `matter list --member`; or by words, with `search --type matter`. If several fit, ask.
  2. Read it with `matter show --json` and treat its members as the scope of the conversation.
     Mention pending suggestions, members that are not stored (offer `<type> refresh`), and
     offer to close it when `all_members_done` is true.
  3. If nothing fits, run the ensure flow above.
  4. When work in the session produces a new PR, issue or thread for the matter, add it. An
     agent-tracker issue filed for the matter carries `source_type` `matter` and the id.
- The skill names no entity kinds beyond what `matter show` returns. Adding a kind in phase 4
  changes `pg-desk` and not the skill.

### Surviving a store move-aside

A matter exists only in the `pg-desk` store, and moving the store aside is a documented
recovery. Gathered entities come back from their systems; matters would not. So every matter
write also appends one line to a **matter journal**, a JSONL file beside the store, in the same
transaction's success path: the matter's facts, its members and its suggestions after the write.
`pg-desk matter restore` rebuilds the matters of an empty store from the journal, keeping ids.
`doctor` warns when the journal names matters the store lacks.

### What the `matter` group gets

`show` (its own), `list`, `create`, `update`, `close`, `reopen`, `add`, `remove`, `suggest`,
`accept`, `reject`, `ensure`, `restore`, `history` and `annotate`. It does not get `link`,
`refresh`, `open`, `suppress`, `unsuppress`, `changes`, `changes-ack`, `consumer`,
`annotation-items`, `hide`, `unhide` or `wip`: nothing gathers a matter and nothing routes on it
yet.

### Telemetry and logs

The matter and search verbs emit nothing over OpenTelemetry or Prometheus, add no metric name,
and log ordinary CLI report and error text only. `status` counts matters in its entity total.

### Behavior docs and other files the change must touch

Per this repo's rule, the behavior docs land first and the code follows them.

- New: `docs/behavior/pg-desk/matter.md` and `search.md`, with invariants `INV-MATTER-*` and
  `INV-SEARCH-*`.
- Edited: the set's `README.md` (scope sentence, docs table), `store-schema.md` (the type, the
  index table and triggers, the fact paths, the pruning exemption, the reserved relations),
  `links.md` (the refusals, the type lists, the closed relation set), `show.md` (matters among an
  entity's links, the refresh skip), `history.md` and `annotate.md` (the type lists),
  `attention.md` and `changes.md` (the exclusions), `operator-commands.md` (`doctor`, `status`,
  the safe-verb list).
- A new ADR: a matter is a `pg-desk`-owned entity type, why it is not a connector backend, and
  the journal. `docs/adr/index.md` gains its row.
- A tldr page for the matter verbs, registered as the focus page is.
- Every new leaf verb is classified and the safe-verbs list regenerated.
- The tool approver's command registry models the new verbs, and its pinned help hash for
  `pg-desk` is updated; otherwise unattended sessions cannot run them.
- The skill lives in a new `pg-desk` marketplace plugin whose manifest requires the `pg-desk`
  program; `pg-desk` joins the plugin check's list of owned commands.
- The always-on rule is added to the agent rules file.

## Tests the implementation MUST have

All are unit tests in the package's existing style: the real command tree in-process against a
real SQLite store in a temporary directory, with golden files for the JSON contracts. None needs
a build tag. Each `INV-MATTER-*` and `INV-SEARCH-*` id MUST be cited by a test, checked the way
the focus set's doc-conformance test checks its own.

| Behavior                 | The test proves                                                                                                                                                                                                              |
| ------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Id allocation            | ids run 1, 2, 3; a failed create reuses no id; two store handles creating at once get different ids; bad ids are refused; no configured key pattern matches an id                                                            |
| The record               | the gather columns hold their defaults; the facts sit under `matter`                                                                                                                                                         |
| Versions and kinds       | each lifecycle verb adds one record of its kind; a no-change write adds none                                                                                                                                                 |
| Membership records       | add, remove, suggest, accept and reject each add one record on the matter and none on the member, with the member a PR, a thread and a watched issue                                                                         |
| Reserved relations       | generic `link add` and `link remove` refuse a `matter:` end and the two relations, and leave existing rows untouched                                                                                                         |
| Any-actor removal        | `remove`, `accept` and `reject` work on another actor's row; a missing suggestion fails and the store dump is unchanged                                                                                                      |
| All or nothing           | one bad ref in `create --add`, `add` or `ensure` writes nothing, the counter included                                                                                                                                        |
| PR in another repository | refused everywhere a member is given; the remedy line is printed                                                                                                                                                             |
| `source_type` `matter`   | the issue appears as a direct member via `source`, and leaves when the metadata goes                                                                                                                                         |
| The read                 | a table over each followed relation and direction; depth 0 and 1; no expansion from a reached member; the hub cap and its flag; dependencies and parents only under related; cycles end; `via`; order; a not-stored member   |
| `all_members_done`       | false with no members, with an unfinished or not-stored member; true when all are finished; threads ignored                                                                                                                  |
| Closed matters           | every write but `reopen` is refused with the conflict code                                                                                                                                                                   |
| Index triggers           | insert indexes; a facts update replaces the words; delete removes; non-JSON facts still write; a store opened without the new setup step still gets indexed; the schema version is unchanged; backfill at open is idempotent |
| `search`                 | any-word match, stemming, case, `--type`, `--limit`, inactive flag, including matters with status, stable order, query text never parsed as syntax                                                                           |
| `ensure`                 | each branch; a repeated identical call leaves the store dump identical; two concurrent calls create one matter; `--matter` closed or missing is refused                                                                      |
| Journal                  | each write appends; `restore` into an empty store reproduces the matters and ids; `doctor` warns on a gap                                                                                                                    |
| History                  | matter records survive a prune that removes another type's old records                                                                                                                                                       |
| Offline and read-only    | `show`, `list` and `search` run with a connector fake that fails the test if called and leave the store file byte-identical                                                                                                  |
| JSON contracts           | goldens for `pg-desk.matter/v1`, `pg-desk.matter-list/v1` and `pg-desk.search/v1`, using allowlisted placeholder actors                                                                                                      |

Negative controls, each a test that fails if the exclusion is dropped:

- An open, never-hydrated matter yields no entry in the change-flow observation, `status`'s due
  backlog or any metric series labelled with the type.
- The attention projection over a matter row yields no view and no trace.
- `pr show --refresh` with an including matter makes no connector call for it and records no
  hydration.
- A member's pipeline change leaves the matter's version unchanged, and a matter write appends
  nothing on any member.
- Every verb the `matter` group does not get is not registered under it.

Existing tests that enumerate the three types or the store's tables need a `matter` case or an
update; the builder finds them by the type list and by the schema-shape golden, which gains the
index table.

## Review of the implementation

When the implementation exists, and before it lands, four independent reviews MUST be run on it,
each by a fresh reviewer that sees the code and this design and not the implementer's own
summary: completeness (every behavior in this design and its behavior docs is built),
correctness (the code does what the behavior docs say, including the failure cases), user
experience (verb names, help, output and errors as an operator and an agent meet them) and test
coverage (each behavior and each invariant has a test that fails without it). Operator
instruction, 2026-11-18, quoted above.

## Later phases (outline only)

3. **Plans select matters.** The day, week and sprint plans select matters under the 2026-10-20
   rulings. The selection row shape already fits a matter; the focus key parser gains
   `matter:<n>`, and a bare number there stays a PR. This phase retires the per-entity selection,
   the `focus_selected` annotation and the agent-tracker issue minted per selection; it carries
   the ADR that supersedes the affected parts of ADR 0087 and the rewrite of the touch-point
   table in the planning-horizons design. It gets its own design.
4. **More linkable kinds.** Design docs, branches and worktrees, agent sessions, and PRs outside
   the configured repository. Each needs an entity type or a link-target form, and `external_refs`
   is where they wait until then. It gets its own design.

## Calls I made (author, not operator rulings)

Each is open to correction before approval. The first five are the ones most worth the
operator's attention.

1. **A matter journal** beside the store, so matters survive a store move-aside. The
   alternative is to accept the loss, or approach C.
2. **`pg-desk` never picks a matter from a shared link.** `ensure` finds only by exact title or
   an explicit `--matter`, and otherwise returns candidates.
3. **The read goes one step past the direct members and no further**, with a hub cap. Sibling
   PRs on the same ticket are members only if the ticket is a direct member.
4. **A PR outside the configured repository is an external ref, not a member**, until phase 4.
5. **An always-on rule sends the agent to the matter skill** whenever the operator refers to a
   piece of work.
6. The id is a plain integer, written `matter:<n>`.
7. A matter holds a title, a description, a status and external refs, and nothing else.
8. Status is `open` or `closed`, set by hand only; `all_members_done` is a hint over direct PR
   and issue members.
9. A closed matter is read-only until reopened.
10. Membership has its own verbs; anyone may remove a member; the generic link verbs refuse
    matters.
11. An agent-tracker issue whose `source_type` is `matter` is a member with no agent step.
12. Search matches any word, with stemming; titles and bodies are indexed, comments are not;
    triggers keep the index current and it is backfilled when the store opens.
13. Similarity matches are shown (attended) or recorded as suggestions (unattended), never added
    silently.
14. Matter history is exempt from change-log pruning.
15. The ADR that supersedes parts of ADR 0087 and the planning-horizons rewrite move to phase 3,
    because this design changes nothing in the focus flow.
16. No delete verb, and no matter inside a matter.

## Left to the builder

- How the typed-verb loops give the `matter` group its own verb set.
- The index table's definition, tokenizer settings and snippet length.
- The JSON member names of the three contracts, following the conventions of `pg-desk.view/v1`:
  one flat `members[]` list, explicit counts, and every field named in "Reading a matter".
- The journal's line format and file name.
- The application-specific exit-code numbers, taken from the shared scheme's ranges.
- Test file layout.
