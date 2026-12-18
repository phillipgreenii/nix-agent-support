# pg-desk — typed show

`pg-desk <type> show <id> [--json] [--refresh]` (`type` is `pr`, `issue` or `thread`; a matter has its
own `pg-desk matter show`, see [`matter.md`](matter.md)) prints the
composite view of one stored entity: its snapshot, decorations, annotations and the entities it is
linked to (entity-change-flow design 6.7, 6.9, 9.5). It sits beside the top-level `pg-desk show
<pr>`.

## Behavior

- `<id>` is resolved exactly as `refresh` resolves it: for `pr` `OWNER/REPO#N`, a PR URL or a bare
  number; for `issue` and `thread` verbatim.
- The view is read from the local store only, except under `--refresh`.
- An id with no stored entity fails with exit `1` and an error saying it does not resolve.
- On a store left on the retired schema 1 the verb refuses with the store's retired-schema error (see [`store-schema.md`](store-schema.md), "The schema version"), and exits `1`.

## JSON contract `pg-desk.view/v1`

`--json` (or `PG_DESK_OUTPUT=json`) prints one JSON object with these top-level fields, in this
order:

| Field         | Meaning                                                                                                                                                                                |
| ------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `contract`    | Always `pg-desk.view/v1`.                                                                                                                                                              |
| `type`, `id`  | The entity's type and canonical id.                                                                                                                                                    |
| `version`     | The entity's snapshot version.                                                                                                                                                         |
| `as_of`       | When the snapshot was taken.                                                                                                                                                           |
| `stale`       | True when the stored snapshot is flagged stale, or when `--refresh` of this entity failed or degraded.                                                                                 |
| `snapshot`    | The type's pg-connector schema value (`schema.PR`, `schema.Issue`, `schema.Thread`), as stored; `null` if none is stored.                                                              |
| `decorations` | `relationship`, `dispositions[]` of `{comment_id, computed, override}`, `urgency` (the level), `category`, and `waiting_on_since` / `waiting_on_me_since` (stored, omitted when none). |
| `annotations` | `hidden` as `{value, reason}`, `wip`, `suppress[]`, `force_review`, `force_review_sha`, `ready_to_land`, `focus_selected` and the `decider` map of maps.                               |
| `review`      | A PR's pending agent review, see below. Present for `pr` only, absent for `issue` and `thread`.                                                                                        |
| `links[]`     | Every link of the entity, see below.                                                                                                                                                   |
| `links_as_of` | The newest time any of the entity's links was last confirmed; `null` when it has none.                                                                                                 |
| `ci`          | A PR's CI runs for its head commit, see below. Present for `pr` only, last member; absent for `issue` and `thread`.                                                                    |

`decorations` come from the stored interpretation and are empty (`""`, `[]`) for an entity that has
none. A disposition's `override` is the `disposition.<comment_id>` annotation, or `null`.
`force_review` is true when the annotation is set. `annotations.force_review_sha` is the head SHA the
flag was requested at, a string, or `null` when no flag is set; it sits beside `force_review`, which
is unchanged. Clearing the flag (`pr force-review --clear`) makes it `null` again, and setting it
again at a new head shows the new SHA.

`annotations.ready_to_land` is the value of the reserved `ready_to_land` annotation: the JSON boolean
`true` or `false` once it has been written (`annotate --key ready_to_land --value true|false`), and
`null` when it is unset. It sits beside `force_review`, and no existing member changes. It exists so
a decider can see whether it has already written the annotation and stay idempotent.

`annotations.focus_selected` is the value of the reserved `focus_selected` annotation: a string, the
period key (an ISO date such as `2026-09-23`) or the word `none`, once it has been written (by the
focus verbs, or `annotate --key focus_selected --value ...`), and JSON `null` when it is unset. The
member is ALWAYS emitted, for `pr`, `issue` and `thread`, because a view that omitted it would make
every selection read as absent to a decider. It sits beside `ready_to_land`; no existing member
changes, and the `decider` namespace is not reused for it.

### Links

`links[]` lists every link of the entity, derived or external, whichever of its two entities it was
recorded from, so a link added on one entity appears in both entities' views. Each entry has:

- `type`, `id` and `relation` (how the two relate; `work` for a PR's own work items);
- `title`: the linked entity's title as stored in its snapshot (an issue's or a PR's), or `""` when
  the snapshot has none, the entity is a thread, or the linked entity has no stored row. It is
  always present. It is additive to `pg-desk.view/v1`;
- `url`, optional: the linked entity's own web page from its stored snapshot, or for an
  issue-tracker key the configured `links.issue_url_template`. It is omitted, never empty, when none
  can be determined;
- `state`, `labels`, `metadata` and `assignee`, read from the linked entity's own stored snapshot.
  They are present only when the linked entity has a stored row (`state` also only when the snapshot
  has one), and `assignee` is `""` when it is unclaimed;
- `priority`, optional: the linked work item's priority as its stored snapshot carries it,
  backend-native (`P0` to `P4` for the beads backend). It is omitted, never empty, when the linked
  entity has no stored row, is not a work item (a PR or thread has no priority), or its snapshot
  carries none. A rule that needs the anchor's current priority (the `anchor.priority` conflict
  nudge) reads it here and treats an absent member as "unknown". It is additive to
  `pg-desk.view/v1`;
- `origins[]`: one `derived:<extractor>` entry per extractor that finds the link and one
  `external:<actor>` entry, with `at` and an optional `reason`, per actor that added it;
- `known`: `true` when the linked entity has a stored row, `false` when it has none (an issue key
  never hydrated, a bead's `source` naming a matter that does not exist). It is always present and is
  additive to `pg-desk.view/v1`.

**Matters among the links.** The view lists each matter the entity is a direct member of (see
[`matter.md`](matter.md)): through the matter's `includes` link (relation `includes`, origin
`derived:matter`) or through the entity's own `source` link (relation `source`). The entry's `type`
is `matter`, its `id` the matter's number and its `title` the matter's title. The entry also
carries `note` and `note_source` (`matter`) when the matter's own `includes` link to the entity has
a note, so an agent going from the entity to the matter sees when that matter's author thought the
entity worth opening; both are omitted, never empty, when there is none, and no fallback line is
given here (additive to `pg-desk.view/v1`). A matter that only
reaches the entity one link further is not listed here; `pg-desk matter list --member` answers that.

No link carries who closed a work item and no rule may depend on it: `closed_by` does not exist in
the contract.

For a `pr`, `links[]` also lists each PR it depends on (relation `depends_on`; see "PR
dependencies" in [`links.md`](links.md)). A stack dependency is derived at read time, so its
`origins[]` is `derived:stack`; an operator-recorded one carries its `external:<actor>` origin, and
the two merge into one entry when they name the same PR. `state`, `title` and `url` come from the
stored snapshot as for any other link, so an open dependency is told from a merged one. The
stack and external dependencies are both read at call time.

`show` and the read-only `pg-desk links` verb share the one linked-entity read; `pg-desk links`
adds the `depends_on` links to its own output and otherwise keeps it unchanged.

### CI runs (`pr` only)

`ci` is an additive member of `pg-desk.view/v1`: it is the last top-level member and no existing
member changes. It lists the CI runs stored for the PR, so a decider that reads only the view can
tell which builds failed on the head commit. A build id is a run's `id` plus its `attempt`.

```json
"ci": {"runs": [{"id": "900", "attempt": 2, "name": "build", "status": "completed",
                 "conclusion": "failure", "url": "https://ci.example/runs/900",
                 "required": true}]}
```

| Field        | Meaning                                                                                                                |
| ------------ | ---------------------------------------------------------------------------------------------------------------------- |
| `id`         | The run id, a string.                                                                                                  |
| `attempt`    | The run's attempt number, an integer; `0` when the backend reported none. A re-run keeps `id`.                         |
| `name`       | The check name.                                                                                                        |
| `status`     | The run's lifecycle state (for example `completed`, `in_progress`), so a finished run is told from a pending one.      |
| `conclusion` | The run's outcome, `""` until it completes.                                                                            |
| `url`        | The run's web URL.                                                                                                     |
| `required`   | Optional boolean: `true` when the merge gate requires the run's check, `false` when it does not. Omitted when unknown. |

`required` is passed through from pg-connector's `schema.CIRun`, which fills it from the base
branch's required status check contexts (the repository's branch rules): a run is required when its
name or one of its job names is such a context, and not required when the contexts are known, the
run's jobs were fetched and none matches. It is omitted when the connector could not tell (the rules
were unreadable or hold no required status check, or the run's jobs were not fetched and its own name
matches no context). A reader MUST treat an omitted `required` as required, so a view that lacks it
behaves as before. pg-desk copies the value and decides nothing from it; no check or workflow name is
configured or hardcoded anywhere on this path.

The names are those of pg-connector's `schema.CIRun`; pg-desk reads them from the PR's stored
`ci` facts without importing pg-connector. Runs are those of the PR's head commit: a run whose
recorded `head_sha` differs from the entity's current head is left out, and a run with no recorded
`head_sha` is kept (the stored listing is already the head commit's). Two attempts of one run
appear as two entries. When the PR has no stored CI data, `ci` is still present with `runs` as an
empty array, never `null` and never absent, so "no CI data" is told from a binary that predates the
section. The section carries the raw ingredients only; it computes no verdict (no "failing" list).

### Pending review (`pr` only)

`review` reports, for the PR, whether the acting identity has a pending (unsubmitted) review, how
much of it is anchored to the current head, whether it is stale, and the last append to it. It is
read from the facts the PR's hydration stored; `show` looks nothing up itself (INV-SHOW-1), and the
facts come from the `pg-connector pr review pending` record (see [`gather.md`](gather.md),
"Pending-review state").

A pending review is REUSED across heads: new comments are appended to it, and comments made at an
older head stay on that head. So the review-level commit is only where the review was created, and
the state below is decided by what is anchored to the CURRENT head, never by that commit alone.

| Field                   | Meaning                                                                                                                                                                                                                                          |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `state`                 | `none` (no pending review), `current` (something is anchored to the head), `stale` (nothing is anchored to the head) or `unknown`.                                                                                                               |
| `pending`               | `true` or `false`; `null` when `state` is `unknown`.                                                                                                                                                                                             |
| `review_id`, `url`      | The pending review's id and web URL; only when there is a pending review.                                                                                                                                                                        |
| `anchored_commit`       | The review-level commit, where the review was created; only when there is a pending review.                                                                                                                                                      |
| `head_sha`              | The PR head the lookup compared it with.                                                                                                                                                                                                         |
| `comments_total`        | How many comments the pending review holds; only when there is a pending review.                                                                                                                                                                 |
| `comments_at_head`      | How many of them were made at the current head (their original commit is the head); only when there is a pending review.                                                                                                                         |
| `stale`                 | True only when a pending review exists, `comments_at_head` is 0, and nothing else is anchored to the head (no body section for it, no review of the viewer at it); `null` without a pending review or when `unknown`. The connector computes it. |
| `last_append`           | When the tool last appended, and how many comments that append added; absent when nothing was ever appended.                                                                                                                                     |
| `extra_pending_reviews` | How many further pending reviews the identity has on the PR beyond the one reported (normally 0; more than 0 is the wedge that blocks body updates).                                                                                             |
| `error`                 | Why `state` is `unknown`; absent otherwise.                                                                                                                                                                                                      |

Older-head content is expected and fine: a review whose comments are all on earlier heads is
`stale` only because nothing is anchored to the current head, and one extended to the current head
is `current` however old its review-level commit. A review created at the current head with only a
body is `current`.

A pending review that cannot be told apart from "none" is the failure this contract exists to
prevent: a failed lookup is `state: unknown` with its reason in `error`, never `none`. So is a PR
whose stored facts predate the lookup, or predate the per-head counts (the reason says to run
`show --refresh`): a record without `comments_at_head` is never read as `stale` or `current`.

Displaying the view changes nothing (INV-SHOW-5).

## Human-readable output

```text
$ pg-desk pr show acme/api#123
pr acme/api#123  Add retry to client
mine  open  ready  head=9f3c1e2  ci=failure  as_of=2026-09-29T14:03:10Z (fresh)
annotations: hidden=no  wip=no  suppress=[fix-ci]
review: pending=yes  commit=4b1d7aa  head=9f3c1e2  comments=5 at_head=0  stale=yes  last_append=2h (+3)
links: bd-1 (work, open)  C1/1.5 (references)
```

The second line is `relationship  state` followed, for a PR, by `ready|draft`, `head=` and `ci=`,
then `as_of=` with `(fresh)` or `(stale)`. Each link reads `id (relation[, state])`.

A row at version 0 (a migrated entity no hydration has written yet) shows an empty snapshot and zero
links, which would read as a PR with nothing to say, so its human output ends with one more line:

```text
unhydrated: run pg-desk pr refresh acme/api#123
```

The line names the entity's own type (`pg-desk <type> refresh <id>`), appears once, and only in the
human output: `--json` carries the `version` itself and no hint.

The `review:` line appears for a PR only. It reads as follows for each state of the PR:

```text
review: pending=no
review: pending=yes  commit=9f3c1e2  head=9f3c1e2  comments=2 at_head=2  stale=no
review: pending=yes  commit=4b1d7aa  head=9f3c1e2  comments=5 at_head=2  stale=no  last_append=5m (+2)
review: pending=yes  commit=4b1d7aa  head=9f3c1e2  comments=5 at_head=0  stale=yes  last_append=2h (+3)
review: pending=yes  commit=4b1d7aa  head=9f3c1e2  comments=5 at_head=2  stale=no  extra=1
review: pending=unknown (<reason>)
```

Commits are abbreviated to seven characters; `last_append` reads age then `(+N)` comments added;
`extra=N` appears only when N is above 0.

## `--refresh`

`--refresh` hydrates the entity first, then each directly linked entity (one hop) that has a stored
row, each through the same hydration path as `refresh`. A linked entity that fails to hydrate is
reported on stderr and does not fail the command. A linked matter is skipped: nothing can hydrate a
matter, so it gets no connector call and no hydration is recorded for it.

If the entity's own hydration fails or degrades, the stored view is still printed, marked
`stale: true`, and the command then exits with `refresh`'s codes:

| Exit | Meaning                                                                                             |
| ---- | --------------------------------------------------------------------------------------------------- |
| `0`  | Printed (and, with `--refresh`, hydrated).                                                          |
| `1`  | Any other error: bad arguments, an unresolvable id, a store on the retired schema 1, a store error. |
| `5`  | The entity's hydration degraded; the stale detail is printed.                                       |
| `3`  | The entity's hydration failed entirely; the stored view, if any, is printed.                        |

## Invariants

- **INV-SHOW-1.** <!-- uuid: 269f3062-9fec-4142-85d0-26ee2e17b058 --> Without `--refresh` the verb MUST NOT write to the store or call the network.
- **INV-SHOW-2.** <!-- uuid: 1aaa925d-1c1f-4626-93da-93605ad545b8 --> A link MUST appear in the view of both of its entities, with every origin that
  claims it.
- **INV-SHOW-3.** <!-- uuid: bc7cfd61-257a-4609-97de-e7448fcdecb3 --> The contract MUST NOT carry `closed_by`.
- **INV-SHOW-4.** <!-- uuid: 605d26e3-d883-422a-9f1f-c48476a4f381 --> A failed or degraded `--refresh` of the entity MUST still print the stored view,
  marked stale, before exiting non-zero.
- **INV-SHOW-5.** <!-- uuid: bb696c0d-8e71-46ab-af9d-7e6c1022b1e2 --> The `review` object MUST NOT report a failed or missing lookup as "no pending
  review": it MUST be `unknown`. Displaying it MUST NOT post, delete or submit a review, create,
  update, comment on or close a bead, or send a notification; it is read from stored facts, and
  `--refresh` hydrates through the same read-only lookups.

- **INV-SHOW-6.** <!-- uuid: b18f58bc-e569-4847-aef3-a19910a952ba --> The `ci` section MUST be read-only stored data: it MUST NOT carry a computed
  verdict (such as a list of failing builds), and building it MUST NOT call the network or write to
  the store. For a PR it is always present (`runs` empty when there is no CI data); for `issue` and
  `thread` it is absent.

- **INV-SHOW-7.** <!-- uuid: aa1213f6-10f1-4b59-a9cc-d8facc20ac7a --> `links[].title`, `links[].priority`, `annotations.ready_to_land` and `annotations.focus_selected` MUST be read-only stored data:
  they are copied from the linked entity's stored snapshot and the stored annotation, building them
  MUST NOT call the network or write to the store, and they MUST NOT carry a computed value.

- **INV-SHOW-8.** <!-- uuid: ed0c56d6-0fc9-4aab-a915-4d7a970fcc1a --> The human output of `show` for a row at version 0 MUST end with the line `unhydrated: run pg-desk <type> refresh <id>`,
  and the `--json` output MUST NOT carry it.

## Telemetry and logs

`show` emits nothing over OpenTelemetry or Prometheus and has no structured-log contract. Under
`--refresh` its hydration is counted in the store's `meta` totals exactly like a `refresh`.
