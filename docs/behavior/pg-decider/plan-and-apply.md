# pg-decider — plan and apply

`pg-decider` has two commands. Both take an entity type and id and decide from the entity's
composite view; only `apply` writes.

```text
pg-decider plan  <type> <id> [--json]
pg-decider apply <type> <id> [--from-item <path|->] [--json]
```

`<type>` is `pr`, `issue` or `thread`; `pr` and `issue` have deciders (the focus rule registers for
both; `issue` has only that rule), and any other type has none until a rule registers for it (see
[`README.md`](README.md)). Both commands read the view with `pg-desk <type> show <id> --json` and
nothing else: the decider reads no tracker or forge data directly.

```mermaid
flowchart TD
    V["read view: pg-desk TYPE show ID --json"] -->|"unreadable"| X3["exit 3, nothing applied"]
    V -->|"pr only"| L["read the all-status work-item listing, once"]
    L -->|"truncated or unavailable"| X4["exit 20, nothing written"]
    L --> D
    V --> D["decide: rules over the view plus the listed items of the PR"]
    D --> PL["plan: print actions and skipped rules"]
    D --> AP["apply: execute actions in order"]
    AP --> H["after each action: audit comment"]
    AP --> F["after the run: failure counters and escalation, run counters"]
```

## Deciding

Deciding is a pure function of the view, plus, for a `pr`, the work-item listing of the run (see
"The work-item lookup"). It does not look at why pg-router routed the item, because delivery is
at-least-once and possibly reordered, so the routed kind is only a hint that something changed. Every
run re-derives the whole action set from current state, which is what makes a decider idempotent:
re-running on an unchanged view and listing writes nothing. The same holds for the annotations the
decider itself writes: the composed command skips a delivery caused by the decider's own annotation
write before it decides (see "Own-origin deliveries are skipped" in [`pr-change.md`](pr-change.md)),
which is safe only because no rule needs to be woken by such a write (INV-SKIP-1 there).

The result is an ordered list of actions plus the list of rules that produced no action.

### Actions

Each action names its operation, the work-item kind (empty for an annotation), its target, its
fields, the rule that produced it and the facts the rule keyed on.

| Operation  | Effect                                                                                         |
| ---------- | ---------------------------------------------------------------------------------------------- |
| `create`   | Create a work item; its parent may be the anchor created earlier in the same list              |
| `update`   | Change fields, metadata, labels, status or deferral of an existing work item                   |
| `reopen`   | Reopen a closed work item; the previous claimant and any deferral are cleared in the same call |
| `close`    | Close a work item, recording the rule id and a summary as the close reason                     |
| `annotate` | Set a decider annotation on the entity, or clear the one-shot force-review flag                |

An `update` MAY carry a `status` (`deferred` to hold a focus bead, `open` to release it) and a
deferral clearing (a release). `apply` renders them to the tracker as `--status <status>` and
`--clear-defer`, ahead of the metadata, label, priority, title and description flags, so a hold is
`issue update <id> --status deferred --metadata focus_hold=struck` and a release is
`issue update <id> --status open --clear-defer --metadata focus_hold=released`. A release never
clears the assignee (`reopen`, by contrast, clears the previous claimant and any deferral in the
same call). `status` and the deferral clearing are omitted from an action's JSON when unset, so no
other action changes.

Actions follow rule order and, within a rule, the order the rule returned them. An anchor create
always precedes every action that is parented to it.

### The work-item lookup

The decider can only avoid duplicates, and reopen items, that it can see, and the view links only
what the gather's work-beads query lists (open work, title-matched), so a closed `fix-ci` item would
be minted again on every run. A `pr` `plan` or `apply` therefore gets its own lookup, and that lookup
is a separate query: the gather's query is never widened, because the same query also feeds the
issue-change feed, and widening it would pull every closed work item into the issue store.

- **One listing, once per run.** The run reads the named query `work_items_query` (see
  [`config.md`](config.md)) through `pg-connector issue list --query <name>` once, before any rule
  runs. When `work_items_query_params` is set the query is the per-PR one: the run passes each named
  parameter as `--param name=value` from the viewed PR (`repo` is the snapshot's repository,
  `pr_number` its number without leading zeros; both are read from the view id when the snapshot
  carries neither), so the answer holds only that PR's work items, closed included, with no result
  cap. A PR whose identity cannot be read fails the run closed. When the key is unset the query
  takes no parameters and lists the work items of all six PR kinds in every status (the whole-listing
  form; the PR is then not part of the query).
- **Consistent with the view (per-PR form only).** Every work item the decider's own index of the
  view owns or adopts (keyed items, and keyless ones adopted by title, anchor prefix or `node_id`)
  MUST appear in the per-PR answer. A per-PR query is a narrower read, so an owned item it fails to
  return means the answer cannot be trusted: the run FAILS CLOSED (exit `20`, nothing written, reason
  `lookup-inconsistent`) rather than mint the missing item again. A PR identified only by `node_id`
  (no `repo`/`pr_number` metadata and no title match) therefore fails permanently, by design.
- **Trusted, not size-bounded.** The run FAILS CLOSED, exiting `20` with nothing written (and, for
  `plan`, nothing printed as a plan), when the connector reports the listing truncated, when the call
  fails or its answer is unreadable, when any queried source did not succeed (a degraded or cached
  answer is not trusted), and when `work_items_query` is unset. There is no limit on the number of
  items: the former `work_items_ceiling` was retired (pg2-eclw3j.9), and the size is reported instead
  (see "Reported").
- **Filtered to the PR.** From the listing the run keeps the items of the viewed PR: an item whose
  `dedup_key` names the PR in either key form, and an item with no `dedup_key` (a legacy anchor or
  child) whose `repo` and `pr_number` metadata name the PR, whose `node_id` is the PR's, or whose
  title is a kind prefix plus the PR reference, or the anchor prefix `<repo>#<n>: `. A metadata-only
  filter would hide the legacy keyless anchors and mint duplicates. An item the view already links
  is not added again.
- **Seen by the rules.** The kept items that the view does not link are added to the view the rules
  decide from, as work items linked to the PR (a focus bead with the `source` relation), so a closed
  `fix-ci` item is found, a closed review item for the current head is not recreated, and a keyless legacy anchor is
  adopted instead of duplicated, exactly as if the view had linked them.
- **The same for `plan` and `apply`.** Both run the same steps over the same listing: the rules decide
  from the view plus the kept items, and a `create` whose `dedup_key` the listing already holds (in
  either key form) is not an action of the plan. Such a `create` is listed in `skipped` with the
  reason `already handled`, its facts naming the operation, the kind, the `dedup_key` and the work
  item that holds it, and a child parented at a removed anchor `create` is parented at the work item
  that holds it. `apply` removes the same creates before it executes, so `plan` and `apply` agree
  per kind and operation on the same state, so what `plan` lists is what `apply` then writes.
- **Reported.** The listing's size is reported as `lookup_items`, once per `pr` run: in the plan
  `--json` (after `skipped`), in a `lookup:` line of the text plan, and in the run counters line (see
  "Run counters"), including the line of a run that failed closed after a listing was read, so an
  abnormal count is visible without any run being stopped for it. The decider emits no telemetry: the
  composed command persists the number in the run record, and the metric that exports it belongs to
  pg-desk.

### Plan-mode rules

A rule that ships in plan mode (today `thread-activity`, see [`work-items.md`](work-items.md)) is
evaluated by `plan` like any other, so its proposed actions are listed. `apply` removes its actions
from the list before it executes, writes nothing for it, and lists the rule in `skipped` as `not
matched` with the facts `mode: plan` and `held` (how many actions were held back), until the
operator sets the rule's mode key to `apply` (see [`config.md`](config.md)).

### Precedence

Two stops are evaluated before any rule runs:

1. **hidden**: a hidden entity skips every rule; no rule is evaluated and no action is produced.
   The one exception is a hidden PR the snapshot shows as merged or closed: the closure rule
   `all.closed` is still evaluated for it, so the anchor of a finished PR closes even though the PR
   is hidden. Hidden keeps suppressing every other rule, lane work included.
2. **suppressed**: a suppressed kind skips only the rules of that kind; every other rule is
   evaluated normally. A rule tied to no kind is never suppressed.

Otherwise each rule is evaluated against the current view.

### Terminal entities

A merged or closed PR is dead. Unlike hidden and suppressed, this is not a step the engine
evaluates before the rules: each rule applies the liveness test itself, so the rule set as a whole
MUST uphold it (`INV-DECIDER-25`). Only the rules that keep the anchor in step with the PR and
close its open work MAY act on a terminal PR, and so MAY the `focus.item` rule, which holds an
unclaimed focus bead of a terminal source (see "The `focus.item` rule" in
[`work-items.md`](work-items.md)); every other rule skips it as `not matched`. A terminal PR that
has no anchor and no work items therefore yields no action at all: nothing is created for it only
to be closed again on the next run (`focus.item` mints nothing for a terminal source).

### Skip reasons

A rule that produced no action is listed with exactly one of five reasons:

| Reason            | Meaning                                                                                        |
| ----------------- | ---------------------------------------------------------------------------------------------- |
| `hidden`          | The entity is hidden, so no rule ran                                                           |
| `suppressed`      | The rule's kind is suppressed on the entity                                                    |
| `already handled` | A work item of the rule's kind already exists for the current context, so nothing is recreated |
| `review-pending`  | `review.head-advanced` only: an open review item already has the current head                  |
| `not matched`     | The rule's own condition is false (also the reason when a rule reports no outcome)             |

The vocabulary is closed. A rule MUST NOT report any other reason.

## `pg-decider plan`

`plan` prints what the decider would do and writes nothing: no tracker write, no annotation, no
comment. It exits `0` for any plan that could be computed, whether or not it lists an action.

The default output is text: a header line with the entity, its relationship, state, readiness,
short head, CI status and conflict flag; a `linked work:` line grouping the linked work items by
kind with their state; an `actions:` block; and a `skipped:` block.

```text
pr acme/widgets#42  co-owned  open  ready  head=9f3c1e2  ci=failing  conflict=no
linked work: anchor (open), process-feedback (open, fbsum:ab12), review-pr (open, reviewed_head=4b7a0d1)

actions:
  update    review-pr         rule=review.head-advanced     head_sha=9f3c1e2 reviewed_head=4b7a0d1
  update    process-feedback  rule=feedback.digest-changed  unaddressed=[c-881, c-902]
  create    fix-ci            rule=fixci.failing-on-head    check=unit

skipped:
  fixci.failing-on-head  suppressed   kind=fix-ci
```

`--json` prints `{"actions": [...], "skipped": [{"rule", "reason", "facts"}]}`, both lists always
arrays (never null), so a program can parse the plan. A `pr` plan adds one member after `skipped`,
`lookup_items` (the size of the work-item listing the run read, which is zero for an empty listing); a
plan of another type prints exactly the two lists. The text form of a `pr` plan
adds one line after `linked work:`, `lookup: <n> work items listed`, and its `linked
work:` line includes the items the listing added.

## `pg-decider apply`

`apply` re-reads the view, decides, and executes the actions in order. Nothing is printed on
stdout unless `--json` is given; diagnostics go to stderr.

`--json` prints, once the run has finished, the plan the run applied: the same object `plan --json`
prints (`actions`, each with its `op`, `kind`, `rule` and `facts`, and `skipped`, the rules that
produced no action and why; for a `pr` also `lookup_items`). It is printed on
exit `0` and on exit `5` (a partial failure), so a caller learns what was attempted. A run that
fails before it applies anything (exit `1`, `2`, `3` or `20`) prints nothing. The run counters line on
stderr is unchanged. The composed command reads the plan from this result rather than from a
separate `plan --json` call before the apply, which cannot differ from what the apply saw.

### The routed item

`--from-item` names the routed pg-router item that triggered the run: a file path, or `-` for
stdin. It identifies the trigger only; it never decides what is applied, and a run without it
applies exactly what the view calls for. Its change-record sequence number (`seq`) is recorded in
the audit comment and used to count failures (below). An unreadable or unparseable item exits `1`
before anything else happens.

### Executing actions

- **Dedup before create.** A `create` that carries a `dedup_key` first looks the key up in the
  tracker's work items, in either key form (see [`work-items.md`](work-items.md)). For a `pr` the
  lookup is the run's own all-status listing (see "The work-item lookup"), read once and already
  applied to the plan, so a `create` the listing holds is not executed at all; for any other type
  the lookup is one `pg-connector issue list --query work-beads` per `create`. A hit applies
  nothing and is reported as `deduped`. A lookup that fails or returns an unreadable result fails
  the action rather than creating, because creating without a trustworthy lookup could duplicate.
- **The focus dedup lookup.** The lookup for the `focus-item` kind does not use the work-beads
  query, which lists only title-matched anchor and feedback beads. It lists focus beads in EVERY
  status, closed included, through the named query `focus_beads_query` (see
  [`config.md`](config.md)), so a closed focus bead is never re-minted. With no `focus_beads_query`
  configured, or with a truncated listing, the create fails closed: it is counted `failed` and
  nothing is written; it never falls back to the work-beads query. On a hit for a source whose view
  shows no linked bead (the store row is missing or stale, for example after a failed refresh), `apply`
  runs `pg-desk issue refresh <hit>` and writes nothing else.
- **A hold or release re-reads the bead live.** The decider decides a focus hold or release from
  the stored view, which can be minutes behind the tracker, so before the write `apply` reads the
  bead live with `pg-connector issue show <id> --fresh` (a plain `show` answers from the entity cache
  for up to `cache_read_ttl`, so a claim that landed minutes ago would be invisible) and re-checks
  the conditions the plan used: a hold needs the bead still `open` and unassigned; a release needs
  it still `deferred` with the `focus_hold` marker `struck` and no assignee (a marker-only
  rewrite needs it still `open`, unassigned and `struck`). The read is trusted only when it is
  served from the origin and not marked stale; any other answer, and any failure, FAILS CLOSED: no
  write. A write whose condition no longer holds, or whose live read cannot be trusted, is
  ABANDONED with the outcome `skipped-stale`, no audit comment, and a `pg-desk issue refresh <bead>`
  that repairs the stale store row (without it every later run would re-plan the same write and
  abandon it forever). The live read MAY only abandon a write; it MUST NOT choose a different one.
- **A review head refresh re-reads the item live.** The review rule moves an unclaimed review item to
  the PR's current head with one `update` (its `head_sha`, the head suffix of its `dedup_key` and
  its title; `facts.transition` is `refresh-head`), decided from the stored view. Before the write
  `apply` reads the item live exactly as for a focus hold (`issue show <id> --fresh`, trusted only
  when served from the origin and not stale) and re-checks the condition the plan used: the item is
  still `open` and has no assignee. An item that was claimed, deferred, blocked or closed in the
  meantime, and a live read that fails or cannot be trusted, ABANDON the write as `skipped-stale`
  (no update, no audit comment, the same `pg-desk issue refresh` repair), so a refresh never
  rewrites an item under its reviewer. A force-review consumption that follows an abandoned refresh
  is `skipped-dependency`, so the flag stays set and the next run decides again from the new state.
  Nothing guarantees a next run for a quiet PR, so `pg-pr-change apply` itself decides once more
  after a run that ended any action `skipped-stale` (see `pr-change.md`, "Hydrate, then decide").
- **A hold reads the bead's children live.** The "no open children" condition of a hold is read with
  `pg-connector issue children <id>`, a live read that bypasses the entity cache. Open children
  abandon the hold as `skipped-stale`. A children read that fails (including a backend without the
  operation) is unknown, never "none": the hold is not written and the action is counted `failed`.
- **A hold restores a claim that landed in the window.** After a successful hold `apply` reads the bead
  once more (`issue show <id> --fresh`). If a claim landed between the first read and the write (the
  bead is `deferred` AND has an assignee, the stranded shape), it issues ONE
  `issue update <id> --status in_progress`, leaves the marker alone and reports
  `claimed, left running` on stderr; the hold itself still counts as `applied`. If that restoring
  update fails the action is `failed`. A post-write read that fails is only reported on stderr.
- **Best effort, in order.** Each action's outcome is `applied`, `deduped`, `failed`,
  `skipped-dependency` or `skipped-stale`. A failure is captured and later actions continue, except
  those that depend on it: a child whose parent is an anchor create that did not apply, and an action
  marked as requiring every earlier action of its own rule (an action of a rule whose earlier action
  was `skipped-stale` is `skipped-dependency`).
- **No rollback.** The tracker is the source of truth. A write that was applied stands even when a
  later action or hook fails; the failed work is re-derived by the next item or sweep.
- **Refresh after an external write.** After a `create`, `update`, `reopen` or `close`, the decider
  refreshes the work item in pg-desk (`pg-desk issue refresh`). A failed refresh is staleness that
  a later run repairs, not an apply failure: it is reported on stderr and does not change the exit
  code. Annotations go through pg-desk and need no refresh.
- **Annotations.** An annotation is written through pg-desk's annotate verb with the origin
  `decider:<type>-decider` (for a PR, `decider:pr-decider`) and the configured actor, so the change
  log and `pg-desk <type> history` show who wrote it. The only annotation a decider may clear is
  `force_review` on a PR, through pg-desk's force-review clear path.

### Exit codes

The codes are the shared ones of the workspace's exit-code package (`0` ok, `1` error, `2` usage, `3`
unavailable, `5` degraded) and two app codes in its 20-63 band (`20`, `21`).

| Code | Meaning                                                                                                                                                                                                                                                                                                                           |
| ---- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`  | Every action was applied, deduped or `skipped-stale`, or none was needed                                                                                                                                                                                                                                                          |
| `1`  | Error: no decider for the type, unreadable item or config, a plan that cannot be printed                                                                                                                                                                                                                                          |
| `2`  | Usage: bad arguments, an unknown flag or command, an unknown entity type                                                                                                                                                                                                                                                          |
| `3`  | The view could not be read, or lacks `annotations.focus_selected`; nothing was applied                                                                                                                                                                                                                                            |
| `5`  | Degraded: some actions failed or were skipped for a failed dependency, or a hook failed; captured and retried next run                                                                                                                                                                                                            |
| `20` | A `pr` run's work-item lookup could not be trusted (truncated, unavailable, inconsistent with the view, or its query unset); nothing was written                                                                                                                                                                                  |
| `21` | Every failed action was a refusal a retry cannot clear: the connector answered `invalid_argument` (for example another actor holds the item's claim, so a close is refused); nothing is rolled back. A run that also has a retryable failure, a skipped action with no such failure behind it, or a failed hook exits `5` instead |

`plan` uses `0`, `1`, `2`, `3` and `20` the same way; it never exits `5` or `21` because it executes nothing. The
composed command maps exit `21` to the class `decide_partial` with a failure line the router does not retry (see `pr-change.md`), and exit `20` to the class `decide_failed`, except a run whose counters line names the reason
`lookup-unavailable`, which it maps to the retryable class `transient`, and `lookup-refused`, which it maps to the non-retried class `decide_partial` (see `pr-change.md`). A view of
an entity type the `focus.item` rule serves (`pr` or `issue`) whose `annotations` carries no
`focus_selected` member at all fails the run closed with exit `3` before any rule or hook runs (see
"A view without the annotation" in [`work-items.md`](work-items.md)). Before it exits, the failed-closed
run prints one counters line with `failures` (see "Run counters"), and still writes nothing.

### The audit comment

Every applied external action appends one comment to the work item it wrote. It is the history the
removed ledger used to hold; together with the change log's origin and `pg-desk <type> history`, it
answers "which rule wrote this, and why".

```text
pg-decider audit
rule: review.head-advanced
op: create
facts: {"head_sha":"abc123","pr":"acme/widgets#42","round":2,"unresolved":["c1","c2"]}
seq: 42
at: 2026-10-05T12:00:00Z
```

- `rule` is the rule id and `op` is the action's operation.
- `facts` is the compact JSON object of the facts the rule keyed on, keys sorted.
- `seq` is the routed item's sequence number, or `none` for a run without `--from-item`. For a PR the
  composed command builds that item itself, and the number it writes is the delivery key (the change
  sequence, else the value of the id suffix; see [`pr-change.md`](pr-change.md)), not a change sequence.
- `at` is the time of the run in UTC, RFC 3339.

The `focus.item` rule covers four transitions under one rule id, so its comment is told apart by
`facts.transition`, one of `mint`, `hold`, `release` or `hold_terminal`. The comment of an applied
focus bead write therefore carries `rule: focus.item` and, among the facts the rule keyed on,
`"transition":"hold"` (or the other three). A hold, release or terminal hold the live re-read
abandoned (`skipped-stale`) writes no comment.

A comment is written for an applied `create`, `update`, `reopen` or `close`. None is written for a
`deduped`, `failed`, `skipped-dependency` or `skipped-stale` action, nor for an `annotate` (pg-desk's change log
already records its origin and actor). If posting the comment fails, the tracker write stands, the
comment is not retried, and the run exits `5`, because the next idempotent run will not re-derive a
comment whose write has already happened.

### Force-review consumption

The one-shot force-review flag asks for a review at the current head regardless of whether the
head moved. The review rule consumes it in a fixed order, once per request:

1. the item actions: refresh the unclaimed review item to the current head, or, when none is
   unclaimed, create a NEW review item (even when an item for this head exists: its dedup key then
   carries a request-unique suffix, so the create is not reported as a dedup and the request is not
   consumed without a review); a closed review item is never reopened;
2. the consumption record: an annotation recording the head the request was made at, under the
   key `decider.pr-decider.force_review_consumed`;
3. the clear of the `force_review` flag.

Steps 2 and 3 run only if every earlier action of the rule succeeded. Otherwise each is reported as
`skipped-dependency` (exit `5`) and the flag stays set, so the next run repeats the whole sequence.
Clearing last means a failed run never loses the request.

### Failure escalation

A rule that keeps failing is escalated to a person rather than retried forever.

- **Counting.** A run counts as one failure for a rule when any of the rule's actions failed. A
  `skipped-dependency` or `skipped-stale` outcome is neutral: it neither adds to nor resets the
  count. A run in which
  all of the rule's actions applied or were deduped resets the count, as does a run in which a rule
  that has recorded state produced no action at all because its condition cleared.
- **Once per routed item.** The decider's own annotation writes re-route the entity, so an
  immediate re-run can carry the same routed `seq`. The count increases only when the run's `seq`
  differs from the one recorded for the last counted failure; a run without `--from-item` always
  counts.
- **Escalating.** When a rule's count reaches K consecutive failing runs (default `3`, set by
  `escalate_after` in [`config.md`](config.md)), the decider creates one `human`-labeled task
  naming the rule, the entity and the last error. The task is filed at the tracker root, never
  under the anchor, so the terminal sweep of a merged or closed PR cannot close it; it stays open
  until a person closes it. It then marks the streak escalated, and a persistently failing rule is not rewritten or
  re-escalated on every poll until a successful run resets it.
- **Retry of a failed escalation.** If the create fails, the error is reported, the run exits `5`
  and the streak stays unescalated, so the next failing run tries again. A known residual risk: if
  the escalation create succeeds but the annotation that marks it fails, the next failing run
  creates a second item.

The state is kept as decider annotations on the entity, so it is visible in the view, under
`decider.<type>-decider.`:

| Annotation key suffix   | Holds                                            |
| ----------------------- | ------------------------------------------------ |
| `failures.<rule id>`    | Consecutive failing runs of the rule             |
| `failure_seq.<rule id>` | The routed `seq` of the last counted failing run |
| `escalated.<rule id>`   | `1` once the streak was escalated, else `0`      |

### Run counters

Each `apply` run that reaches its action list ends by writing exactly one line of JSON to stderr, a
versioned contract that a log shipper can match on the string `pg-decider.run-counters/v1`. The line
is written even for a run that planned nothing.

```json
{
  "contract": "pg-decider.run-counters/v1",
  "type": "pr",
  "id": "acme/widgets#42",
  "rules": {
    "review.head-advanced": {
      "planned": 2,
      "applied": 1,
      "deduped": 0,
      "failed": 1,
      "skipped": 0
    }
  },
  "escalations": 0
}
```

- `rules` is an object keyed by rule id, never null, and holds a rule only if it planned an action or
  (for `focus.item`) had a counted skip.
- `planned` is every action of the rule, and `planned = applied + deduped + failed + skipped`.
  `skipped` counts `skipped-dependency` and `skipped-stale` outcomes, which are not failures.
  `skipped_stale` (additive, omitted when zero) is how many of those ended `skipped-stale`.
- `escalations` is the number of escalation items the run created.
- Members MAY be added to `v1`; none will be removed or change meaning.

The members below are additive. Each is omitted when it does not apply, so the line of a run without
focus activity keeps the shape above.

```json
{
  "contract": "pg-decider.run-counters/v1",
  "type": "issue",
  "id": "ACME-7",
  "rules": {
    "focus.item": {
      "planned": 2,
      "applied": 1,
      "deduped": 0,
      "failed": 0,
      "skipped": 1,
      "transitions": {
        "hold": { "applied": 1 },
        "release": { "skipped-stale": 1 }
      },
      "skips": { "claimed": 1 }
    }
  },
  "escalations": 0,
  "seq": 17,
  "from_item": "item-1"
}
```

- `transitions` (per rule) counts the rule's actions by the `facts.transition` they carry (`mint`,
  `hold`, `release`, `hold_terminal`) and then by the outcome word they ended in (`applied`,
  `deduped`, `failed`, `skipped-dependency`, `skipped-stale`). One rule id covers four transitions,
  hence the object: `{"hold":{"applied":1,"skipped-stale":1}}` is one hold that was written and one
  that was abandoned. Today only `focus.item` carries it.
- `skips` (per rule) counts every skip of a source that has a focus bead (the skip's facts name the
  bead), keyed by the skip's `facts.cause`, for example `claimed`, `held` or `in-play`. A source with
  a focus bead whose rule planned no action therefore still emits a counter, so a strike that never
  takes effect is visible. The rule then appears in `rules` with `planned` zero. A skip of a source
  with no focus bead, and any skip of another rule, is not counted.
- `seq` and `from_item` (line level) are the change-log sequence of the routed item that triggered
  the run and its id; both are omitted for a run without `--from-item`. A pg-desk `focus select`
  records its run id and per-entity `seq`, so a select, the decider's actions and a bead hold join
  through them without a transcript.
- `failures` (line level) is a map from reason to count, present only on the line of a run that
  failed closed. A view that lacks `annotations.focus_selected` prints one line with
  `"rules":{}` and `"failures":{"view-lacks-focus_selected":1}` and exits `3`, writing nothing; `plan`
  prints the same line on stderr before exiting `3`.
- `lookup_items` (line level) is the size of the work-item listing a `pr` run read (see "The
  work-item lookup"); it is omitted for a run that made no lookup, and a zero count is printed. A run
  that failed closed because of the lookup prints one line with `"rules":{}`, a `failures` reason
  (`lookup-truncated`, `lookup-unavailable`, `lookup-refused` (the connector refused a parameter
  as `invalid_argument`, a standing refusal rather than an outage), `lookup-query-absent`,
  `lookup-pr-identity-absent` or `lookup-inconsistent`) and the item count when a listing was read; the exit code is `20` and nothing
  was written. The former `lookup_ceiling` member and the reasons `lookup-above-ceiling` and
  `lookup-ceiling-absent` are retired (pg2-eclw3j.9). `plan` prints the same line on stderr.

Volume and telemetry. The line is the decider's only telemetry: it emits nothing over OpenTelemetry
or Prometheus, and logs the counters line and its error lines on stderr. Once the issue decider role
binds `issue.changed`, a run happens when an issue changes, so the volume is one line per change of
a watched issue: there is no age-driven pass, and an issue that has not changed is not decided
again, nor is a failed run re-emitted; a log pipeline MUST expect that rate, which tracks the
change rate of the watched issues and not their number.

## Invariants

- **INV-DECIDER-7.** <!-- uuid: 12284826-d903-4a8c-a30f-5324aaa7f474 --> `plan` MUST write nothing: no work-item write, no annotation and no comment.
- **INV-DECIDER-8.** <!-- uuid: 9ef3afe4-d71a-4e94-9134-1cd24ac0654b --> Deciding MUST be a pure function of the view (and, for a `pr`, the run's work-item
  listing, INV-DECIDER-27) and MUST NOT depend on why the item was routed; re-running on an
  unchanged view and listing MUST write nothing. The one other declared input is `apply`'s live
  read of a focus bead before a hold or release, and of an unclaimed review item before its head
  refresh: `apply` MAY read that work item live to ABANDON a write, and MUST NOT use the read to
  choose a different write.
- **INV-DECIDER-9.** <!-- uuid: 612fea48-b15b-4b09-8d37-40da82918dad --> `apply` MUST re-read the view on every run. `--from-item` MUST only identify
  the trigger and MUST NOT decide what is applied. The live read of a focus bead or of a review item (INV-DECIDER-8) MAY
  only abandon a planned write; it MUST NOT add, change or substitute one.
- **INV-DECIDER-10.** <!-- uuid: 2af98d94-8a46-49fe-bdca-88b377e58e9c --> A hidden entity MUST skip every rule except `all.closed` for a hidden PR that is
  merged or closed, and a suppressed kind MUST skip only the rules of that kind. Both stops MUST be
  evaluated before any rule runs.
- **INV-DECIDER-11.** <!-- uuid: 1357d784-c31f-438d-b275-7761bf12e4f9 --> A skipped rule MUST carry exactly one of the five reasons `hidden`,
  `suppressed`, `already handled`, `review-pending` and `not matched`.
- **INV-DECIDER-12.** <!-- uuid: 9c2466e3-de47-4a24-ad29-1ca0622776ca --> A `create` that carries a `dedup_key` MUST look the key up in the tracker
  before creating, and MUST NOT create when the lookup hits or cannot be trusted. The lookup for a
  focus bead MUST list every status, closed included, through `focus_beads_query`, and MUST fail
  closed when that key is unset. For a `pr` the lookup of every kind is the run's own all-status
  listing (INV-DECIDER-27).
- **INV-DECIDER-13.** <!-- uuid: 8b490340-7a6d-407d-a1f0-d5981fb0cec4 --> Actions MUST apply in order and best effort: a failure MUST NOT stop
  independent actions, and an action that depends on a failed one MUST be reported as
  `skipped-dependency` rather than attempted. A focus hold or release, or a review head refresh,
  whose live re-read shows the item changed, or cannot be trusted, MUST NOT be written and MUST be reported as `skipped-stale`.
- **INV-DECIDER-14.** <!-- uuid: e8eb50b9-b9ad-4c6a-b9c7-1fec00a3c62c --> `apply` MUST NOT roll back an applied tracker write.
- **INV-DECIDER-15.** <!-- uuid: a7b65bbd-f07c-4414-b92f-1922e7b3ec34 --> After an external work-item write, and after an abandoned focus hold, release
  or review head refresh (`skipped-stale`), `apply` MUST refresh the work item in pg-desk; a failed refresh MUST
  NOT make the run fail.
- **INV-DECIDER-16.** <!-- uuid: 06870b48-69c3-407b-8e7e-1836faa1adc7 --> Every applied external action MUST append exactly one audit comment on the
  work item it wrote, carrying the rule id, the facts, the routed `seq` and a timestamp. No other
  outcome MAY write one, `skipped-stale` included.
- **INV-DECIDER-17.** <!-- uuid: c19408e0-7f51-4dfb-865e-52a8bf6bcab2 --> The exit code MUST be `0` when all actions applied (or were deduped or
  `skipped-stale`) or none were needed, `5`
  when some failed, were skipped for a dependency or a hook failed, and `3` when the view was
  unreadable and nothing was applied.
- **INV-DECIDER-18.** <!-- uuid: eec3f550-fab4-4f41-89e0-d117cb504999 --> A rule that fails on K consecutive runs, counted once per routed `seq`, MUST be
  escalated as one `human`-labeled work item naming the rule and the error, and a streak MUST NOT be
  escalated twice.
- **INV-DECIDER-19.** <!-- uuid: 19bfb95e-3339-477b-a079-34893520b47c --> The force-review flag MUST be cleared only after the review item actions and
  the consumption record have succeeded; otherwise the flag MUST stay set.
- **INV-DECIDER-20.** <!-- uuid: 5ff29325-920f-41a4-8449-8853a1348856 --> Each `apply` run that reaches its action list MUST write exactly one run
  counters line to stderr whose counts satisfy `planned = applied + deduped + failed + skipped` for
  every rule. The outcome set is `applied`, `deduped`, `failed`, `skipped-dependency` and
  `skipped-stale`; the last two are counted under `skipped`. The additive members `transitions`,
  `skips`, `seq`, `from_item`, `failures` and `lookup_items` MUST NOT change what
  any existing member means.
- **INV-DECIDER-25.** <!-- uuid: 6f0cdfcc-c665-4a73-bf75-28f3c34042c3 --> For a merged or closed PR, the rules that keep the anchor in step with the PR
  and close its open work are the only ones that MAY act, with one deliberate exception: the
  `focus.item` rule MAY hold (one `update` of status and marker, never a `create`, `reopen` or
  `close`) an unclaimed focus bead whose source is the terminal PR. Every other rule MUST skip it,
  so a terminal PR with no anchor and no work items MUST yield no action, and no work item or
  annotation MUST be created, reopened or updated for it.
- **INV-DECIDER-27.** <!-- uuid: 864ba3c1-5491-47e7-ad55-50aca0b97e63 --> A `pr` `plan` or `apply` MUST read the all-status work-item listing named by
  `work_items_query` exactly once per run, before any rule runs, and MUST fail closed (exit `20`,
  nothing written, no plan printed) when the listing reports itself truncated, is unavailable or
  unreadable, has a source that did not succeed, or when `work_items_query` is unset; it MUST NOT
  fail for the size of the listing (the ceiling was retired, pg2-eclw3j.9). When `work_items_query_params` is set the run MUST send the viewed PR's identity as
  the query's parameters and MUST also fail closed (reason `lookup-pr-identity-absent` or
  `lookup-inconsistent`) when the view has no identity or the answer lacks a work item the view's own
  index owns or adopts. The failed run's counters line MUST still carry the item count when a listing was read. The
  gather's work-beads query MUST NOT be widened to serve this lookup.
- **INV-DECIDER-28.** <!-- uuid: 284030a9-f6aa-4d09-8741-92c89a07d5a6 --> `plan` MUST use the same read-only lookup, and the same steps over it, as `apply`:
  on the same view and listing (whole or per-PR) the `create` actions of the plan MUST be exactly the creates `apply`
  writes, per kind. A `create` the listing already holds MUST NOT be an action of either, and MUST
  be listed as skipped with the reason `already handled`. The listing MUST report `lookup_items` in
  the plan `--json` and in the run counters line.
