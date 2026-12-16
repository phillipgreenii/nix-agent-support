# pg-desk — attention

`pg-desk` decides which of the entities it holds need the operator now. It does so with one pure
evaluator that both consumers call: the `pg-desk-attention` plugin, which feeds the menu bar
through `pg-connector attention list`, and the `serve` dashboard payload. Two operator verbs,
`pg-desk attention list` and `pg-desk attention explain`, expose the same evaluator for debugging.

This is the entity half of the attention contract. A connector's own attention is limited to
what only that connector can see in its data (a calendar event inside its window, an agent session
waiting on a person, a firing alert); whether a PR, an issue or a thread needs the operator is
`pg-desk`'s call (see ADR 0081).

```mermaid
flowchart TB
    subgraph consumers["Consumers"]
        direction LR
        P["pg-desk-attention plugin<br/>list_attention"]
        D["pg-desk serve<br/>dashboard payload"]
        V["pg-desk attention<br/>list and explain"]
    end
    E["Evaluate (pure)"]
    ST[("local store<br/>read only")]
    CFG["pg-desk config<br/>attention block"]
    CLK["injected clock"]
    P --> E
    D --> E
    V --> E
    ST --> E
    CFG --> E
    CLK --> E
    E --> R["items and groups"]
```

## The evaluator

`Evaluate` is the only entry point. It takes a read-only view of the store (entity rows,
interpretation rows, cross-reference edges, annotations, `meta`), the parsed configuration and a
clock, and returns the surviving items and their groups. It runs four stages in order:

1. **Project.** One view per entity, built from the stored interpretation row (panel, approvals,
   urgency, match reasons, ready-to-promote, degraded) plus the narrow facts a rule needs that the
   interpretation does not carry. The projector reads the stored interpretation row and the
   entity's narrow stored projection, never the full facts, except that an own, open, non-draft PR
   whose interpretation row carries no CI state computed for that row's as-of time reads that one
   PR's full facts until it is re-interpreted. The failing-check set is the stored CI rollup state
   the dashboard panels read, so the attention feed and the panels cannot disagree about what is
   failing. `pg-desk links` derives the same rollup from the current facts and the current CI check
   configuration, so it agrees with them once the interpretation is current: after a change to the
   CI check configuration it reflects the new configuration at once, while the feed and the panels
   follow when the interpretation is re-derived. The same window exists while an interpretation
   write is skipped because newer facts arrived. The projector MUST NOT re-implement the
   interpretation rules.
2. **Raise.** Every enabled rule kind sees each view and returns zero or more candidates, each
   with a rule kind, severity, reason and the time it began. Rule kinds are independent of one
   another.
3. **Suppress.** A candidate is dropped, with its reason recorded, by the first applicable of:
   1. the entity is hidden, and a
      `wip` own PR SHOULD also suppress the `pr.own-*` rules;
   2. the entity carries `suppress.attention`, or `suppress.<rule kind>` for the candidate's own
      kind (steps 1 and 2 of every PR rule's precedence order in [`annotate.md`](annotate.md));
   3. a registered context suppressor claims it. The chain is open to further suppressors that
      look at the entity's neighbours; the first is `blocked-by-open-dependency` (see "Dependency
      suppression").
4. **Group and rank.** See "Grouping and order".

Which parts are fresh at read time, so that no reader assumes more than is true:

- **Computed at every read:** the suppression chain, grouping and ordering, and any rule that
  depends on the clock.
- **Computed when the entity was last hydrated:** the stored interpretation row the first rules
  project. Those rules are exactly as fresh as the last hydration of the entity, and an input
  inside interpretation that depends on a sibling stays stale until the entity itself is
  re-hydrated. The own-PR CI rule reads the CI rollup state stored with the interpretation, so a
  change to the CI check configuration reaches the attention feed when the interpretation is
  re-derived, the same moment it reaches the panels.

**Matters are not evaluated.** A matter (see [`matter.md`](matter.md)) is a record `pg-desk` owns,
not an entity anything gathers: the projection builds no view and no trace for a matter row, so no
rule sees one and no item or group is ever a matter. Grouping reads the repository's link rows and
never keys or joins a group through a link with a `matter` end (a matter's `includes`, `parent` and
`related` rows, and a bead's `source` link to a matter).

An entity with surviving candidates yields exactly one item. The most severe candidate is the
item's primary reason, and the summary says how many others the entity raised. The item's `type`
is the entity type (`pr`, `issue`, `thread`; never `matter`) and its `id` is the entity id, so the item's
`{type, id}` is directly a valid ref for [`links.md`](links.md).

## The initial rule set

The first rules add no new notion of "needs me". They start from the dashboard's existing
definition, the two "awaiting me" panels (see [`interpret.md`](interpret.md)), and break it out by
reason so that severity and summary say why.

| Rule kind             | Raises when                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | Default severity                        |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------- |
| `pr.review-requested` | A team PR the operator owes the next step on (stored waiting-on is `me`): a live review request (`review-requested`), a submitted comment-only review of the operator's own (`acting-reviewer`; an unsent pending review does not count), or a review of the operator's own that a push made stale (`stale-review`; not while the operator has an unanswered review thread of their own, which keeps the PR with the author). The summary is a variant chosen by the stored reason code. | `medium`                                |
| `pr.own-ci-failing`   | An own, open, non-draft PR whose CI rollup state is `failure` after the `check_interpreters` exclusions. It does not use the panel as its trigger, does not fire for a `none`, `unknown` or `pending` rollup, and does not apply the `review_exempt_checks` softening.                                                                                                                                                                                                                   | `high`                                  |
| `pr.own-needs-action` | An own, open PR the operator owes the next step on (stored waiting-on is `me`) for a reason other than CI or an unfinished draft: `changes-requested`, `bot-disapproved`, `conflict`, `open-thread` or `approved-ready`. The summary names the stored reason code. It MUST NOT raise when CI is the reason.                                                                                                                                                                              | `medium` (`low` for approved and ready) |

- **Read the stored decision, never recompute it.** `pr.review-requested` and
  `pr.own-needs-action` read the `(waiting_on, reason)` pair interpret stored on the
  interpretation row (see [`interpret.md`](interpret.md), "Waiting-on: the single decision") and
  decide nothing themselves, so the panel and the attention feed cannot disagree about who owes the
  next step. A row stored before the pair existed raises no PR item until the entity is
  interpreted again.
- **Re-review after a push.** The former kind `pr.review-stale-after-push` is folded into
  `pr.review-requested` as the `stale-review` summary variant ("new commits since my review") and
  no longer exists. A review of the operator's own that a push made stale means the operator owes a
  re-review, unless the operator has an unanswered review thread of their own (ruling, Phillip,
  2026-11-06: that PR is still waiting on the owner), and otherwise whatever else stands: a standing teammate approval of the current head no longer
  silences it (ruling, Phillip, 2026-11-03). Unknown is not stale (INV-ATTNEVAL-6): a review whose
  commit the connector did not report, or a PR whose head is unknown, never raises it.
- **Why the CI rule reads the rollup state.** `review_exempt_checks` softens only the review
  state that decides the panels; it never changes what is reported as failing (the same statement
  [`links.md`](links.md) makes for build links). A `none` rollup puts an own PR in the panel but
  raises no CI item, and `pr.own-needs-action` excludes CI-only causes so that the two rules never
  report one cause twice.
- **One exclusion list.** The CI rule uses the same `check_interpreters` patterns as the CI
  rollup and the build links. There is no separate attention-only exclusion setting.
- **The only source of the own-PR CI item.** `pr.own-ci-failing` is the sole producer of the
  "CI failing on my PR" attention item. The PR connector does not emit one: it answers
  `list_attention` with `unknown_op`, so a stale registration of it in `attention.sources` reads as
  "not applicable" instead of failing. The item's `type` is `pr` and its `id` is the PR id, so it
  is keyed exactly like the PR's other items; no separate `pr-ci` type exists. The own-PR CI
  contract is therefore this rule and nothing else: one item per own, open, non-draft, unmerged
  PR whose rollup is `failure`, severity `high`, and never one for a passing, pending or absent
  rollup. The links to the PR and its failing builds come from `pg-desk links`.

### Issue rules

An `issue` entity needs no interpretation row: it is projected from its stored facts, and its
rules read those facts and the injected clock. Which statuses mean "In Progress" comes from
the tracker's status category when the stored facts carry one (`indeterminate` is In Progress), and otherwise
from configuration (`jira.in_progress_statuses`, matched case-insensitively).

| Rule kind                 | Raises when                                                                                                                                                                                                                    | Default severity |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------- |
| `issue.due-soon`          | An issue that is not done has a due date that has not yet passed and is no more than the window away (default 2 calendar days). The summary says how long is left ("Due in 1 day", "Due in under a day").                      | `medium`         |
| `issue.overdue`           | An issue that is not done has a due date that has passed. The summary says how late it is ("Overdue by 3 days", "Overdue by under a day").                                                                                     | `high`           |
| `issue.stale-in-progress` | An issue assigned to the operator is In Progress and the operator has not updated it for at least the threshold (default 7 calendar days). The summary says how many whole days it has been, and the item is the issue itself. | `medium`         |

- **Due-date rules cover Jira issues and beads alike.** Both reach the desk as `issue` entities
  through the generic entity pipeline, and the rules read only the issue's due date and status, so
  whose issues are watched is decided by `watch.issue.queries`, not by the rule. That list holds
  exactly the queries declared `watched = true`, so an issue held but not watched (for example one
  stored only because pull-request text named its ticket key) is silent and gets no due-date
  attention, and neither does an issue selected only by an unwatched query unless the deployment
  declares that query watched. Jira supplies a
  bare date and beads an instant. A bare date falls due at the END of that calendar day in the
  evaluating clock's zone, so an issue due today is `issue.due-soon` until the day ends. The
  `issue.due-soon` window is measured to that due moment. At the due moment itself the issue is
  `issue.overdue`: the two rules never raise for one issue at once.
- **Done issues never raise a due-date rule.** An issue whose tracker status category is `done`
  is skipped whatever the status is called; with no category in the stored facts (beads, a legacy
  "No Category" status, an older `pjira`), one whose status is one of `jira.done_statuses`
  (matched case-insensitively; default `Done`, `Closed`, `Resolved`, `Cancelled`, `Canceled`,
  which also covers beads' `closed`) is skipped. So is one with no due date, one whose due date cannot be read, or one with no
  known status (INV-ATTNEVAL-6).
- **What counts as an update by the operator.** The operator's own comment or status transition.
  An update by anyone else, or by a bot, never resets the clock.
- **Where the age is measured from.** The later of the operator's last update and the moment the
  issue entered In Progress. An issue the operator never updated is therefore measured from its
  In Progress entry, and an issue someone else only recently moved into In Progress is not
  reported as long neglected.
- **Unknown is not zero.** An issue not assigned to the operator, or one whose operator facts the
  connector could not supply, never raises (INV-ATTNEVAL-6). Reassigning the issue, moving it out
  of In Progress, or the operator updating it clears the item on the next evaluation, because the
  rule is computed at every read against the stored facts and the clock.
- **One item.** The item's `{type, id}` is `{issue, <key>}`, a valid ref for
  [`links.md`](links.md), which gives the menu bar and the dashboard the issue's page.
- **Known gap.** The connector's changelog carries status transitions only, so an operator edit of
  some other field does not count as an update.

## Configuration

The `attention` block of the `pg-desk` configuration (the same file `serve` and the plugin read,
so they share one source of truth):

| Key                                       | Default                                                         |
| ----------------------------------------- | --------------------------------------------------------------- |
| `attention.rules.<kind>.enabled`          | `true` for every kind                                           |
| `attention.rules.<kind>.severity`         | as in the rule table                                            |
| `attention.rules.<kind>.stale_after_days` | `7` for `issue.stale-in-progress`, the only kind that has it    |
| `attention.rules.<kind>.due_soon_days`    | `2` for `issue.due-soon`, the only kind that has it             |
| `attention.ordering.ties`                 | severity descending, then group size descending, then entity id |

`attention.ordering.ties` admits only its default (leaving it unset is the same): any other value is
a configuration error at load, so a deployment cannot believe it re-ordered the feed when it did
not. An unknown rule kind in the block is a configuration error at load, and so is
`stale_after_days` or `due_soon_days` that is not a positive whole number, or that names a kind
without that parameter. A missing kind takes its
built-in default, so a deployment with no `attention` block works. The home-manager module renders
this block from `phillipgreenii.programs.pg-desk.attention`.

## Grouping and order

Each item belongs to the work context of its entity. The group key is the first that applies:

1. The issue the entity cross-references with relation `jira`. With several, the
   lexicographically smallest key, so the result is deterministic.
2. Otherwise the PR stack: the connected component of the dependency graph, named by its root PR
   (defined below).
3. Otherwise the work item that tracks it (relation `work`).
4. Otherwise a singleton group keyed by the entity.

A group anchored on an entity carries a key that is itself a `<type>:<id>` ref (`issue:<key>`,
`pr:<owner>/<repo>#<n>`), so a consumer can ask [`links.md`](links.md) for the group's related
links in the one call it already makes for the items. The group's label is for display.

Within a group, items are ordered most urgent first (severity descending, then entity id). Groups
are ordered by their most urgent item's severity descending, then by size descending, then by that
item's entity id; the group key makes the order total. When several issues (or several work items)
qualify, the lexicographically smallest id is the key. The cross-reference and stack levels are
read for pull requests; an entity of another type is its own singleton group. A group holds only
items that survived suppression: a suppressed entity neither joins a group nor counts toward its
size. A cross-reference that cannot be read is an error, never an ungrouped result. `Evaluate` computes this once and emits items
in that canonical order. A consumer MUST NOT apply a second ordering: it groups by `group.key` in
order of first appearance in the feed and keeps feed order inside each group, which reproduces the
evaluator's order for this source's items. Items from other sources have no group and are
singletons in feed order.

A consumer MUST NOT infer a group's size or completeness from a capped feed: a cap truncates the
item list, not groups. The full groups are available from the dashboard payload and from
`pg-desk attention list`.

**The PR stack.** The stack of a PR is the connected component, over the dependency graph of
"PR dependencies" in [`links.md`](links.md), that holds it. Edges are followed in both directions
from every source registered there (the `stack` source on both schema versions, an external
`depends_on` link on the migrated store), and only through open PRs: a merged or closed PR, or one
with no stored row, is not part of any stack and does not join the PRs on either side of it. A PR
with no open dependency and no open dependent is in no stack, so it falls through to the next level
rather than forming a stack of one. The stack is named by its root PR: the member that depends on no
other member (the base of the stack, the one that targets the default branch); when several members
qualify, the one with the lexicographically smallest id, and when none does (a dependency cycle) the
smallest id of all members. Every member of one stack therefore gets the same group key,
`pr:<owner>/<repo>#<n>` of the root, and the group's label is that root's id. Because the graph is
read at evaluation time, a stack regroups on the very next read after one of its PRs merges or its
base changes. A stack level that cannot be read is an error, never an ungrouped result. The
dashboard, `attention list` and the plugin all use this same source, so they cannot disagree.

## Verbs

### `pg-desk attention list`

`pg-desk attention list [--json]` prints the evaluator's full result and is read-only and offline.

- **Output.** With `--json` (or `PG_DESK_OUTPUT=json`), one JSON document, `schemaVersion` 1,
  evolving additively only: `now`, `items`, and `groups`. Each item has
  `type`, `id`, `summary`, `severity`, the primary rule kind, and its group key. Each group has
  `key`, `label` and its items in canonical order. Without `--json` it prints one line per item in
  canonical order, with the group label.
- **Exit codes.** `0` whenever the store is readable, including when nothing needs the operator.
  `1` when the store cannot be read at all, or the configuration cannot be loaded or names an
  unknown rule kind.

### `pg-desk attention explain`

`pg-desk attention explain <type>:<id> [--json]` says why an entity is or is not listed.

- It prints every candidate any rule raised for the entity, and for each the first suppressor that
  dropped it (the hidden state, the `suppress.*` annotation, or the context suppressor), or that it
  survived. For an entity no rule raised a candidate for, it says which rules did not apply. It
  also prints the entity's group.
- An unknown ref is not an error, as for `links`: it says the entity is not held and exits `0`.
  Exit `1` when the store cannot be read, the configuration cannot be loaded, or the argument is
  not shaped `<type>:<id>`.

## The plugin

`pg-desk-attention` is a standalone `list_attention` backend, registered by bare name in the
connector umbrella's `attention.sources` like every other source. It speaks the script-out wire
protocol (one request on stdin, one response on stdout) and answers `list_attention` and
`capabilities`.

- **One feed.** The menu bar keeps reading only `pg-connector attention list`; the plugin's items
  join that feed and are deduplicated and ranked by the umbrella under the connector's own
  attention invariants. Because the umbrella's sort is stable and the plugin emits items in
  canonical order, the evaluator's tie-breaks survive among items of equal severity. A test MUST
  assert that the merged feed order round-trips to the evaluator's order.
- **Items.** One item per entity, with `type` the entity type, `id` the entity id, `summary`
  stating the reason, `severity`, and the optional `group` object `{key, label}` (attention schema
  version 3, defined with the connector's own attention contract). Items carry no cross-entity
  links; those come from `pg-desk links`.
- **No exec, no network.** The plugin reads the local store only. It MUST NOT exec any binary or
  open a network connection, so `pg-desk`'s composition rule (README) is unchanged by it.
- **Failure.** An unreadable store, or a configuration that cannot be loaded, is an error response,
  so the umbrella reports the source degraded. It is never an empty list.
- **Schema versions.** The plugin refuses a store left on the retired schema 1 (INV-ATTNEVAL-5).

## The dashboard payload

`GET /api/v1/dashboard` gains an additive `attention` field carrying the same groups the plugin
emits, computed by the same `Evaluate` call on the same store read as the panel arrays. Existing
fields are unchanged. [`serve.md`](serve.md) describes the field, including how a failed
evaluation is reported (`attention` is `null` with an `attention_error`, never `[]`).

## Invariants

- **INV-ATTNEVAL-1.** <!-- uuid: 33945d76-5ac6-4249-a051-e8892ee028b3 --> The evaluator MUST be pure: no store write, no exec, no network, and time
  only through the injected clock. A fixed store and a fixed clock MUST give byte-identical output.
- **INV-ATTNEVAL-2.** <!-- uuid: 1e177ada-142d-469e-a0af-ffa6ed792725 --> The menu bar plugin and the dashboard MUST obtain attention from the same
  `Evaluate` function, and MUST NOT carry a second copy of any rule.
- **INV-ATTNEVAL-3.** <!-- uuid: 8822ff89-eaa1-4fd2-8bff-924533882714 --> An entity MUST yield at most one item per evaluation.
- **INV-ATTNEVAL-4.** <!-- uuid: ffadf115-633d-4cb8-86f6-a1e3c265251f --> A suppressed candidate MUST be explainable: the result MUST retain the
  suppressing rule or annotation so that `pg-desk attention explain` can print it.
- **INV-ATTNEVAL-5.** <!-- uuid: 2a9a8daf-d263-4fd0-bc89-8ac57458ee13 --> On a store that is not on schema 2 the evaluator MUST refuse with the store's retired-schema error (see [`store-schema.md`](store-schema.md), "The schema version") and MUST NOT
  evaluate: there is no degraded mode (`attention list` and `attention explain` carry no `degraded`
  field), because the `hidden`, `wip` and `suppress.*` annotations it reads exist only on schema 2.
- **INV-ATTNEVAL-6.** <!-- uuid: c4697087-ef2a-4d07-8d80-dcc24cc58ce8 --> A rule that cannot be evaluated because its facts are missing or degraded
  MUST NOT raise a candidate. An unreadable store MUST be an error, never an empty list that reads
  as "all clear".
- **INV-ATTNEVAL-7.** <!-- uuid: 7fb7f1c6-fb9a-4c95-9de6-f67f17ebe99f --> The evaluator MUST NOT read an entity's full facts, except for the CI state of an own,
  open, non-draft PR whose interpretation row carries no CI state computed for that row's as-of
  time, and except while the stored projection shape is older than the reader's, when the narrow
  read returns full facts (see [`store-schema.md`](store-schema.md), "The narrow entity projection").

## Dependency suppression

The context suppressor `blocked-by-open-dependency` drops a candidate that is raised because the
entity ITSELF is broken while any pull request the entity depends on is still open. A broken PR
stacked on an open PR is not actionable yet, and its breakage usually clears when the base merges.
The suppressor is the PR-to-PR dependency data's consumer (see "PR dependencies" in
[`links.md`](links.md)): the stack, derived at read time from the stored base and head branches, and
the external `depends_on` link an operator records, which is read from the cross-reference rows. A
shared issue is a group, never a dependency: three PRs on one issue are siblings.

- A candidate is "broken itself" when its cause is the entity's own state rather than someone
  else's action: `pr.own-ci-failing`, and `pr.own-needs-action` when a merge conflict is its ONLY
  cause. A review request, changes requested, bot disapproval, an unresolved thread, and approved
  and ready to land are never claimed, so a stacked PR with review feedback still surfaces.
- Only a dependency whose stored state is `open` holds a candidate back. A merged or closed
  dependency, and one with no stored row, does not. A PR that depends on several PRs, for example
  one stacked on an open PR and linked to an open sibling, stays suppressed until the LAST of them
  has merged or closed, and then the candidate fires on the very next read: the dependency is
  re-derived at every read from the dependency's own stored row.
- The suppressor runs after `hidden` and the `suppress.*` annotations, so an explicit annotation is
  the recorded reason when both apply. The dropped candidate is recorded as suppressed by
  `blocked-by-open-dependency` (`attention explain` prints it, INV-ATTNEVAL-4).
- The stack source reads entity rows; the external source reads the `depends_on` cross-reference
  rows. Both are read at evaluation time.
- A dependency read that fails is an error, never an empty result that reads as "all clear"
  (INV-ATTNEVAL-6).

## Deferred

None of the following is part of the first release. Each is named so that no reader mistakes its
absence for a defect.

- **Re-review after my approval.** Needs the commit each review was submitted against, which the
  connector's review record does not carry. Restoring it is an operator decision tracked outside
  this doc.
- **Further time-based rules** (a snooze that expires, escalation by waiting time). The evaluator
  takes the clock as an input, and `issue.stale-in-progress` is the first rule to use it.
- **Freshness of the underlying data.** How old the data behind an item is, per source, is a
  separate contract and is not an attention item (see [`freshness.md`](freshness.md)).

## Telemetry and logs

`pg-desk attention list` and `explain`, and the plugin, emit nothing over OpenTelemetry or
Prometheus and have no structured-log contract. On failure they print ordinary CLI error text on
stderr (the plugin returns it in its error response).
