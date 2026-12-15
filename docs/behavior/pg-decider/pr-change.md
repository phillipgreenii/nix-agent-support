# pg-decider — the composed command (`pg-pr-change`)

`pg-pr-change` is the one command a `pr-change` role runs for one PR id. It hydrates the PR with
`pg-desk pr refresh <id>` and then decides it with `pg-decider plan pr <id>` or `pg-decider apply pr
<id>`, in sequence, for the same PR, holding a per-PR lock for the whole run. Ordering is
guaranteed by construction, so pg-desk stays independent of the decider, and there is no separate
pg-desk verb for it. An operator MAY run it by hand for one PR; `plan` is a read-only look at what
would happen, which also answers "why was no bead made for PR X". It is a packaged, tested binary
of this repo, not a shell snippet in a deployment's configuration, so its exit-code mapping is
testable.

```text
pg-pr-change [--lock-dir DIR] [--lock-wait DURATION] [--run-record FILE] [--origin TEXT] [--log-skips] <plan|apply> <id> [<seq>]
```

**What triggers it.** The `pr-change` role binds `pr.changed`. Three things produce that event: a change
of a watched PR (the connector daemon's feed), a change of one of the PR's pg-desk annotations (the
pg-desk annotation feed, `pg-desk pr annotation-items`, see
`annotation-items.md` of `phillipgreenii-nix-agent-support · docs/behavior/pg-desk`; its items carry `metadata.origin`, which the role
renders into `--origin`; the same feed also delivers a `work_changed` or `link_changed` record of a PR
whose lane row still holds a residual, so a residual cleared out of band re-runs the lane and returns to
zero), and the selection announcement of `pg-desk focus select`
and `focus pull`, which injects one `pr.changed` event per newly selected PR so a selected PR that never
changes again is still minted (bead `pg2-e5g9gx`; see `docs/behavior/pg-desk/focus.md`). The injected
event's item id is `<repo>#<n>@<12 hex>`, so the delivery key is the id suffix as for any item with no
sequence.

`<seq>` is the item's change sequence as the router renders it into the role's argv; the next
sections say what it is for. An operator running the command by hand leaves it out.

`--origin` is the origin of the annotation change that produced the delivery (the item's
`metadata.origin`); the GitHub daemon's items carry none. See "Own-origin deliveries are skipped".

```mermaid
flowchart TD
    A["pg-pr-change MODE ID"] --> L{"per-PR lock free within the wait?"}
    L -->|"no"| E40["exit 40: stage lock, class transient"]
    L -->|"yes"| H["pg-desk pr refresh ID"]
    H -->|"exit 1, 3 or 5"| F["no decide: class and exit code of the stage hydrate"]
    H -->|"exit 0, also no change"| V{"stored view at version 0 or stale?"}
    V -->|"yes"| U["exit 25: class unhydrated, no decide"]
    V -->|"no"| D["pg-decider MODE pr ID"]
    D -->|"exit 0"| OK["exit 0"]
    D -->|"exit 5"| P["exit 30: class decide_partial"]
    D -->|"exit 21"| PP["exit 30: class decide_partial, line not retried"]
    D -->|"exit 1 or 3"| DF["exit 31: class decide_failed"]
    D -->|"exit 20, lookup unavailable"| DU["exit 32: class transient"]
    D -->|"exit 20, any other reason"| DF
```

## The id

`<id>` is `<owner>/<repo>#<number>`, or the router's retry-window form `<entity>@<12 hex digits>`
(the id a source adapter gives every item under a retry window; the suffix is a digest of the change
and is dropped). Both forms of one PR are the same PR, hence the same lock. Any other reference form
(a URL, a bare number) is a usage error, because the lock key must be one string per PR.

## The per-PR lock

The command holds an exclusive lock keyed by the normalized PR id for the whole run, so a manual
run, the paced backfill and a live dispatch for one PR cannot both see "no anchor" and each mint
one. The key is the lower-cased normalized id, so the bare form and the retry-window form take the
same lock. The kernel releases the lock when its holder ends, so a killed holder releases it.

A caller that cannot get the lock within a bounded wait (`--lock-wait`, default `30s`) exits with
the transient class (stage `lock`, exit `40`), so the router re-runs it. The lock
directory is `--lock-dir`, else the environment variable `PG_PR_CHANGE_LOCK_DIR`, else
`$XDG_STATE_HOME/pg-pr-change/locks`.

## Own-origin deliveries are skipped

`decide(view)` never branches on why it was woken; this guard is a delivery filter in the composed
command, the same layer as the per-PR lock, and it keys on WHO wrote the triggering change, not on its
kind. It is the loop prevention of the annotation feed: a decider's own annotation writes (failure
counters, `ready_to_land`, a consumed `force_review`) append `annotation_changed` records like any
other, and those records come back through the feed as `pr.changed` items.

- The command RUNS when the delivery has no origin (every GitHub daemon event) or an absent-meaning
  text (empty, whitespace, `<no value>`, `<nil>`, `null`).
- It RUNS when the origin is anything other than the decider's own: `pg-desk` (operator verbs and the
  focus verbs), any other text, or another type's decider (`decider:issue-decider`).
- It SKIPS only when the origin equals the PR decider's own origin, `decider:pr-decider`, exactly.

A skip happens after the arguments are checked and the run record is started, and BEFORE the lock. It
takes no lock, hydrates nothing, decides nothing and applies nothing, and it writes no per-PR lane
state (no residual, last outcome, last-run time or run counter). It appends one run record line with
`skipped` true, `skip_reason` `own-origin`, `origin`, `exit_code` `0`, a `lane_record` result of `not_run`
(not `skipped`, which means the run ended at the lock) and `skip_counter` `recorded` or `failed`, and it
adds one to the lane skip counter through the lane write path (a document carrying `skip_reason`; see
`operator-commands.md` of the pg-desk set), which the serve endpoint exports as
`pg_desk_pr_lane_skips_total{reason}`. A failure to bump the counter is noted in the run record and
never fails the command; an older pg-desk that refuses the unknown member costs only the counter. The
command exits `0`, so the router sees a delivered item and the dispatch-failed alert is unaffected.

Why skipping is safe: an own-origin record is the output of a run that already read the complete view,
so a re-run computes the same actions (idempotence) apart from failure-counter writes, which change on
every failing run and would otherwise re-trigger it until `escalate_after`. The feed emits one item per
record, so a skip cannot hide an operator change bundled into the same item. The decider does READ its
own earlier writes on later runs (failure state, `ready_to_land`), but no rule needs to be WOKEN by
them: each is read on the next run, whatever triggers it. A free-text `annotate --origin` could
impersonate the decider's origin; no caller does today, and the skip counter makes it visible.

```mermaid
flowchart LR
    I["pr.changed item with origin"] --> G{"origin is decider:pr-decider?"}
    G -->|"yes"| S["run record skipped, skip counter, exit 0: no lock, no lane state"]
    G -->|"no, or none"| R["lock, hydrate, decide, apply, lane-record"]
    R -->|"annotate with origin decider:pr-decider"| W["annotation_changed record"]
    W -->|"annotation feed"| I
```

## Hydrate, then decide

1. **Refresh.** `pg-desk pr refresh <id>`. The decider is NOT run after a refresh that exits `1`,
   `3` or `5`. A refresh that exits `0` always leads to the decider, including when it reports "no
   change": a retry after a decider failure sees no change because the first attempt already
   hydrated, an operator annotation changes the decider's input without any change on the forge,
   and a work item closed by an agent changes what should exist. The decider is idempotent, so a
   run with nothing to do writes nothing.
2. **Fail closed.** After a successful refresh the command reads the stored view
   (`pg-desk pr show <id> --json`) and refuses it, with its own exit code and without running the
   decider, when the view's version is `0` or the view is marked stale, so an unhydrated view can
   never mint an anchor. A legacy row has version `0`, so the version is a sufficient test.
3. **Decide.** `pg-decider plan pr <id>` for mode `plan`, `pg-decider apply pr <id>` for mode
   `apply --json` (with `--from-item -` when the run has a delivery key, see below). The plan the
   decider prints for mode `plan` is passed through on standard output; an `apply`'s `--json` plan is
   read by the command (the run record's plan) and not printed. An `apply` that exits `0` having planned actions then
   ends its standard output with one more line, the action report pg-router's command role reads
   (`INV-CMA-3` of the set `pg-router-handler-command`): `{"actions":[{"verb":"review-pr"},...]}`,
   one entry per planned action in plan order, the verb being the action's kind (`anchor`,
   `review-pr`, `resolve-conflict`, ..., or `annotation`), the same list as the run record's
   `decide.actions`. It carries no refs, so the router's log row records each action against the
   dispatched item. A `plan` run, a run that fails, and an `apply` with nothing to do print no such
   line, so the router logs an empty `actions` for them.
   **Re-decide once after an abandoned write.** When an `apply` that exited `0` ended any action
   `skipped-stale` (the decider's run counters line carries a per-rule `skipped_stale` above zero: for
   example a review head refresh whose item the live re-read found claimed or closed, which also
   refreshed the stale store row), the command reads the stored view again
   (`pg-desk pr show <id> --json`, with the same fail-closed checks; no second `pg-desk pr refresh`)
   and runs the decider once more, in the same run and under the same lock. Nothing else starts a
   run for a quiet PR, so without this pass a new head would stay unreviewed until the forge next
   changed the PR. The extra pass happens at most once per run: if the second pass also abandons a
   write, the run records that residual and ends. An `apply` with no `skipped-stale` action, a `plan`,
   and an `apply` that failed or exited `2` make no second pass. The run record then says
   `redecided` true, its `decide` member is the second pass's (with the planned actions of both passes), the lane state's decisions
   count both passes, and the residual and the exit code are the second pass's.
4. **Record.** The run is recorded in the lane state and in the run record (see "The run record" and
   "Lane state"). A failure to record never changes the exit code: the decider has already acted.

The command never sleeps and retries inside one run: pg-router owns every clock.

Besides the decider's own run, the command makes read-only `pg-decider plan pr <id> --json` reads: one
after a `plan` run, and one after an `apply` run that exited 0 or 2 (the residual plan, a plan made
after the writes). An `apply` makes no read before it: the plan it printed with `--json` is the plan
the run record's planned actions, per-rule outcomes and skip reasons, and the lane state's
decisions come from. The residual read is skipped when the apply's own plan was read cleanly, listed
no actions and the apply exited 0: then the residual is 0 by definition (recorded as residual 0, no
residual error); an apply that exited 2, or whose result was not readable JSON, still reads the
residual. A no-action `apply` therefore makes one decider invocation and an `apply` with actions
two (a re-decide after a `skipped-stale` action adds the same again). The reads write nothing. An `apply` that exited 0 or 2 whose `--json` result is not readable
sets `plan_error` as an unreadable plan did, and one that failed outright (any other exit) sets it
to that exit.

## The delivery key

The decider's `escalate_after` counter counts a failing change once per DELIVERY, not once per run,
but only when the run says which delivery it is: a run without `--from-item` always counts, so a
router retry of one delivery would raise a premature human task. The router's command executor gives
the command no standard input and no item file, only the three environment entries
`PG_ROUTER_ROLE`, `PG_ROUTER_ITEM_ID` and `PG_ROUTER_ITEM_TYPE`, so the deployment templates the
item's id and its change sequence into the command's arguments (`<id>` and `<seq>`), and in `apply`
mode the command builds the minimal routed item itself (`id`, `type`, `title` and `metadata` with
`entity_type`, `entity_id`, `kind` and `seq`) and hands it to the decider's `--from-item -` on
standard input. `plan` has no such flag and is never given one.

The delivery key the command writes into `metadata.seq` is, in order:

1. the change sequence `<seq>`, when the item carries one (the daemon feed does);
2. otherwise the integer value of the 12 hexadecimal digits after the `@` in the item id (the
   retry-window id the old source adapter gives every item: a stable digest of the change kind,
   source, entity id, head and version, so a router retry of one delivery carries the same suffix;
   the digest omits content, so two changes of one kind on one head share one key and one id, which
   the core deduplicates on purpose, and count once);
3. otherwise none: no `--from-item` is passed (no retry window means no router retry, so counting
   every run is correct).

A key of `0` is never passed, because the decider treats an item as carrying a sequence whatever its
value, and a pair of equal keys makes it skip the count. A sequence of `0` is therefore no sequence,
and so is a suffix of twelve zeros. `<seq>` that is empty or reads `<no value>`, `<nil>` or `null`
(what a template renders for a missing key) is absent. The router renders a JSON number it decoded
into an untyped value, so a sequence of 1,000,000 or more arrives in exponent form (for example
`1.234567e+06`); the command parses it. Text that is no whole, non-negative number is a usage error
(exit `2`), never read as "no sequence".

The decider's audit comment names the delivery key, NOT a change sequence: its `seq:` line holds the
sequence when the item carried one and otherwise the value of the id suffix, and `none` for a run with
no key.

## Why each rule did or did not act

Every run that reaches the decider prints one line per rule to stderr: `pg-pr-change: rule=<rule>
outcome=<outcome> reason="<reason>" facts=<json> event=<item id> run=<run id>`, the same members as the
rule's entry in the run record. A rule that planned or applied actions logs at info and is always
printed. A rule that skipped logs at debug and is printed only with `--log-skips` or the environment
variable `PG_PR_CHANGE_LOG_SKIPS` set (to any value), which an operator raises while debugging and
leaves off to cut noise. No step is assumed to have happened: a rule absent from the lines was not
evaluated.

## The run record

Every run that gets past argument checking appends one JSON line to the run record file, in one write
under a lock on the file, so concurrent runs (a manual run, the paced backfill, live dispatches)
cannot interleave lines. The file is `--run-record FILE`, else the environment variable
`PG_PR_CHANGE_RUN_RECORD`, else `$XDG_STATE_HOME/pg-pr-change/pr-change-runs.jsonl`. Its name differs on
purpose from pg-desk's `run-record.log` (the legacy per-run record of `pg-desk run`, which rotates at 8 MiB and
goes away with the legacy path). The record is for people and for the plan summary; no alert reads it,
so a dead log pipeline cannot silence an alert (the outcome alerts read the store). The file is not
rotated away before the plan summary has been consumed: it is kept until the operator declares the
lane stable.

The default file is registered as a log source (`pg-pr-change-runs`) by the generic pg-desk serve
launchd module, as `${env:XDG_STATE_HOME}/pg-pr-change/pr-change-runs.jsonl`, with no error alert. A
registered path that does not match the written one leaves the stream empty without any error, so a
check runs the real command under a scratch `XDG_STATE_HOME` and requires the file it wrote to be
exactly the registered path. The log source has no retention or rotation setting and the file is on no
rotation list, so nothing removes it before the plan summary consumes it. A run given `--run-record`
or `PG_PR_CHANGE_RUN_RECORD` writes elsewhere and is not collected.

A skipped delivery (see "Own-origin deliveries are skipped") is one line too, carrying the additive
members `skipped`, `skip_reason`, `origin` and `skip_counter`, no `decide`, `adoption` or `residual`, and
a `lane_record` result of `not_run`. A reader of the run records that takes the latest record of a
mode per PR (the backfill's plan summary) MUST ignore skip lines, so a skip after a real run cannot hide
that run's residual.

A line carries `contract` (`pg-pr-change.run-record/v1`), `run_id`, `at` and `finished_at`, `entity`
(the normalized PR id), `event_id` (the item id as the router gave it), `seq` and `seq_source`
(`sequence`, `id-suffix` or `none`: the delivery key), `mode`, `hydrate` (`result` ok, failed or
not_run, the refresh `exit_code`, `class` and the refresh `line`), `exit_code`, `error_class` and
`failing_stage` (`lock`, `hydrate` or `decide`; both absent for a run that succeeded), `lane_record`
(whether the lane write path took the run), and, when the decider ran, `decide` (its `exit_code`, the
per-rule outcome, skip reason and `facts` in `rules` (the facts a skipped rule reported, such as the
relationship that did not match or a count of zero, or those of a planned rule's first action), the planned `actions` as kind and operation, `by_kind`,
the count per kind, and `plan_error` when the plan could not be read), `adoption` (the adoption
`outcome` and the `candidates`, the anchors the view links with their state and whether each is
already keyed) and, for `apply`, `residual` (the number of actions a read-only plan still lists after
the apply). A run that stops at the lock or at hydrate carries no `decide`, `adoption` or `residual`.
New members MAY be added to `v1`; none is removed or changes meaning. The backfill driver
(see [`backfill.md`](backfill.md)) appends rows of its own kind to the same file (the flip marker and
the start of a new pass, each with its own `contract` string); every reader of the run records takes
the latest record of one mode per PR and ignores those rows.

## Lane state

After each run the command calls pg-desk's lane write path (`pg-desk pr lane-record`, see
`operator-commands.md` of the set `phillipgreenii-nix-agent-support · docs/behavior/pg-desk`) once, with
the mode the run ran in, so the PR's mode, residual, first-seen time of a non-empty residual and last
outcome, the lane-run counter (one event for a failed run: its stage and class), the decisions counter
(per rule, action, outcome and skip reason) and the last-run time are stored. The write path alone applies
the lane-level rule: the lane-level mode and the flip time follow the configured `pr_lane.mode` and
change only for a recorded run whose mode equals it, so a by-hand `plan` run after the flip changes
neither, and leaves the PR's persisted apply-mode residual alone. The residual plan the command makes
after an `apply` is passed as the residual OF that run, never as a run of its own; in `plan` mode the
residual is the number of actions the plan lists, which is non-zero by definition when there is work.
A run that ends at the lock is in the run record only: it holds no lock to write the PR's own state
under. A skipped own-origin delivery calls the lane write path once too, but with a skip document
only: the lane-level counter of skips, and no run state. The decider's work-item lookup item count is forwarded too: the command reads
`lookup_items` from the decider's run counters line (an `apply`, and a run that
failed closed on the lookup, whose line carries the count when a listing was read), or, for a `plan` run, from the
read-only `plan --json` it makes after the plan. A run that failed closed on the lookup (the decider
exits `20`) is the class `decide_failed`, or the retryable class `transient` (exit `32`) when the
lookup was unavailable, and still forwards the count, so the gauge that
exports it keeps following the lane at the moment it stops; a decider that reports none leaves it
out and the store keeps what it has. The run record's per-stage timings (lock wait, hydrate, view read,
decide, and the decide stage's lookup, pre-plan, apply and residual parts) are forwarded as the lane
document's `timings` member, so `pg-desk` exports them as the stage-duration series; a run that measured
none sends no member, and a `pg-desk` that refuses the member by name (an older build) costs the run only the
timings: the command retries once without them.

The decisions counter's `action` comes from the plan read just before an `apply` (the operation of
each action) and its `outcome` from the decider's apply counters, assigned to a rule's actions in plan
order, so a rule that mixes operations in one run is attributed in that order. If pg-desk refuses the
document because of a decision (a rule or reason outside its closed lists), the command records the
run again without the decisions and says so in the run record (`dropped_decisions`).

## Exit codes and failure classes

The codes are `0`, the shared usage code `2` and app codes in the 20-63 band of the workspace's
exit-code package. The code names the failing stage and the class; `0` is success and `2` is a usage or configuration
error (a bad mode or id, an unknown flag, a decider configuration file that cannot be read).

| Code | Stage     | Class             | Retried by the router | Meaning                                                                                                                                                                                                    |
| ---- | --------- | ----------------- | --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `20` | `hydrate` | `transient`       | yes                   | Forge or connector failure a later attempt may clear: a 5xx, a rate limit, a timeout, a connector config hash mismatch while an apply restarts the daemon                                                  |
| `21` | `hydrate` | `degraded`        | yes                   | Part of the read failed; the previous detail is kept and nothing was written                                                                                                                               |
| `22` | `hydrate` | `not_found`       | no                    | The PR no longer exists at its source; see "A PR that no longer exists"                                                                                                                                    |
| `23` | `hydrate` | `unauthenticated` | no                    | A missing or invalid credential; needs a person                                                                                                                                                            |
| `24` | `hydrate` | `hydrate_error`   | no                    | Refresh exit `1`, or any other failure that is not one of the classes above                                                                                                                                |
| `25` | `hydrate` | `unhydrated`      | no                    | The stored view is at version `0` or marked stale, so the decider was not run                                                                                                                              |
| `30` | `decide`  | `decide_partial`  | yes                   | The decider exited `5` (degraded): some actions failed or were skipped; captured and retried (an exit `21`, and an exit `20` with reason `lookup-refused`, also map here, but their lines are not retried) |
| `31` | `decide`  | `decide_failed`   | no                    | The decider exited `1` or `3`, or could not be started                                                                                                                                                     |
| `32` | `decide`  | `transient`       | yes                   | The decider exited `20` because its work-item lookup was unavailable; nothing was written                                                                                                                  |
| `40` | `lock`    | `transient`       | yes                   | The per-PR lock was not free within the wait                                                                                                                                                               |
| `41` | `lock`    | `hydrate_error`   | no                    | The lock file could not be created or opened                                                                                                                                                               |

There is no `retry_exhausted` class: the router keeps its attempt count in memory and passes none
to the command, so the command cannot know that a run is the last attempt.

Refresh exit `3` covers both a missing PR and a transient failure; the machine-readable class that
refresh prints (see `refresh.md` of the set `phillipgreenii-nix-agent-support · docs/behavior/pg-desk`) tells them apart, so a
transient failure is never escalated as not found. A refresh that prints no class is never read as
`not_found`: exit `5` is `degraded` and any other exit is `hydrate_error`.

### The failure line

Every failure writes exactly one line to standard error, and the line ends with the next command to
run:

```text
pg-pr-change: refresh failed (stage=hydrate, class=not_found): <detail>: run pg-desk pr show acme/widgets#42 --json
```

The decider's own diagnostics, which end with no next command, are re-wrapped the same way: on a
failure they become the detail of the command's line (stage `decide`, next command
`pg-decider plan pr <id>`), and on a success each is passed through prefixed `pg-pr-change:
decider:`. The decider's run counters line (contract `pg-decider.run-counters/v1`) is passed
through unchanged either way, so a log pipeline that matches it keeps working.

### Retry is the router's

The router re-runs a failed dispatch only when the failure text carries one of its retry words
(`unavailable`, `deadline exceeded`, `signal: killed`; a case-insensitive substring match), only
while the event carries a future `expiresAt`, and only if the role opts in with
`max_dispatch_retries`. Therefore:

- a decider exit `21` (every failed action was a refusal a retry cannot clear, such as a close that
  another actor's claim blocks) exits `30` with class `decide_partial`, but its line carries none of
  the retry words, so the router does not re-run the delivery;
- every other run of a retryable class (`transient`, `degraded`, `decide_partial`) writes a failure line that
  carries the word `unavailable`;
- the failure line of every other class carries none of the three words, including when it re-wraps
  upstream text: the command rewrites each of them in the upstream text before it is quoted;
- a failure that the router does not retry is never re-run, so every transient condition is marked
  retryable: a transient or degraded hydrate, a lock wait that ran out, a decider exit `5`, a decider
  exit `20` whose lookup was unavailable (a truncated one, an inconsistent one or an unset
  query stays `decide_failed`: a retry cannot clear it), and
  every step of the not-found handling below that cannot be trusted.

## A PR that no longer exists

A PR that was deleted, or whose repository was deleted or transferred, exits refresh `3` with class
`not_found`, so the decider never runs and its anchor would never close. The condition is never
silent, and the outcome depends on whether the PR has an open anchor and on the mode. Whether the
anchor is open is read from the stored links (`pg-desk pr show <id> --json`) and a live read of the
linked anchor (`pg-connector issue show <anchor> --fresh`); a PR the store does not hold has no
anchor.

| Open anchor | Mode    | Outcome (exit `22`)                                                                                                    |
| ----------- | ------- | ---------------------------------------------------------------------------------------------------------------------- |
| no          | `apply` | The PR is marked inactive (`pg-desk pr mark-inactive <id>`), counted separately from the never-hydrated PRs            |
| no          | `plan`  | The same: marking inactive is a pg-desk store write, not a tracker write, so a plan period does not keep the alert red |
| yes         | `apply` | One `human` escalation is raised under the anchor, unless an earlier one exists in any status                          |
| yes         | `plan`  | The condition is reported on standard error; no tracker write is made and no escalation is raised                      |

The escalation's title is `pr not found: <repo>#<n>`, its body states the class and the next
command, and the title is its dedup key. Before raising it the command looks for an existing
escalation in EVERY status, closed included, with `pg-connector search <title>`, so a redelivered
change raises no second one even after the first was closed. The judgment is made from the per-source
rows of the search answer, never from the merged hits:

- only the beads tracker's row (source `pg-connector-issue-beads`) counts, and a hit counts only
  when its source is that backend and its title equals the escalation's title exactly;
- a degraded or disabled beads row, a beads row whose hit count reached the backend's cap of `100`,
  an answer that cannot be read, and an answer with no beads row at all are NOT "no match": the
  command exits as `transient` (retryable) and raises nothing;
- a row of any other source is ignored, so an unrelated degraded source neither retries forever nor
  counts as a match.

A failure to read the open-anchor probe, to mark the PR inactive or to create the escalation is
likewise `transient`.

A run that stops here is recorded like any other: one run record line with `error_class` `not_found`
and no `decide` members, and one `hydrate` / `not_found` event in the lane-run counter, in `plan` and
in `apply` mode.

## Invariants

- **INV-PRCHANGE-1.** <!-- uuid: 32cdf748-c087-4a1a-af34-5a282c6d9e23 --> The command MUST run `pg-desk pr refresh <id>` and then `pg-decider` (`plan` or `apply`,
  as the mode argument says) for the same PR, in that order, and MUST run the decider after every
  refresh that exits `0`, including one that reports "no change".
- **INV-PRCHANGE-2.** <!-- uuid: e4c1e1de-89ea-4bce-9fce-7da70f810300 --> The command MUST NOT run the decider after a refresh that exits `1`, `3` or `5`, and MUST
  NOT run it on a stored view whose version is `0` or that is marked stale.
- **INV-PRCHANGE-3.** <!-- uuid: 577d7c69-d98d-4eb4-94fb-4cfe457f94ba --> The command MUST hold an exclusive per-PR lock, keyed by the normalized PR id so that
  `<repo>#<n>` and `<entity>@<12 hex>` take the same lock, for the whole run (a skipped own-origin
  delivery, INV-SKIP-2, is not a run and takes none). A holder that is
  killed MUST release it, and a caller that cannot get it within the bounded wait MUST exit with the
  transient class.
- **INV-PRCHANGE-4.** <!-- uuid: 2e3c14ef-a56c-4f0a-9460-496bc9c8b00d --> The command's exit code MUST name the failing stage and class, MUST be `0`, the shared usage code `2` or an app code in the 20-63 band, and
  the table above MUST list every code the command can exit with.
- **INV-PRCHANGE-5.** <!-- uuid: 2c56647c-cb0a-4fca-9c00-6aba13553119 --> Every failure MUST write one line ending with the next command to run. The line of a
  retryable class MUST carry the router's `unavailable` word, and the line of every other class MUST
  carry none of `unavailable`, `deadline exceeded` and `signal: killed`.
- **INV-PRCHANGE-6.** <!-- uuid: 97eeec1d-1acc-4bae-97d0-5cd3ac1964da --> The command MUST NOT sleep and retry inside one run, and MUST NOT read a transient
  failure of refresh as `not_found`.
- **INV-PRCHANGE-7.** <!-- uuid: a8c67cfa-06e5-42a1-aeac-4bc20ffa5a6a --> A PR that no longer exists MUST NOT pass silently. With an open anchor, `apply` MUST raise at
  most one `human` escalation (deduplicated across every status, closed included, by exact title)
  and `plan` MUST make no tracker write and raise none; with no open anchor, the PR MUST be marked
  inactive in both modes, and never through a tracker write.
- **INV-PRCHANGE-8.** <!-- uuid: 4cd36cf0-c939-478f-a29f-fedcfd096665 --> An escalation lookup that cannot be trusted (a degraded or disabled beads row, a row at the
  cap, an unreadable answer, no beads row, or a failed open-anchor probe) MUST exit as the transient
  class and MUST NOT be read as "no match".
- **INV-PRCHANGE-8A.** <!-- uuid: 5b7f1f9e-3c1d-4a53-9a0e-0c5d8a41b7d2 --> An `apply` that exited `0` having ended any action `skipped-stale` MUST read the view and
  decide once more in the same run and lock, and MUST NOT do so more than once per run; an `apply` with no
  `skipped-stale` action MUST make no second pass.
- **INV-PRCHANGE-9.** <!-- uuid: 8e14b894-f308-4e78-b568-59dc4153a6a8 --> In `apply` mode a run with a delivery key MUST pass the decider `--from-item -` with a minimal
  routed item on its standard input whose `metadata.seq` is the key, so a router retry of one delivery
  counts once in the decider's failure counter; a run with no key MUST pass no `--from-item`, and the
  key MUST NEVER be `0`.
- **INV-PRCHANGE-10.** <!-- uuid: fbeeaf6e-e2c7-4377-9448-a93da13d8b77 --> The delivery key MUST be the change sequence when the item carries one, else the integer
  value of the 12 hexadecimal digits after the `@` of the item id, else none; a sequence in exponent
  form MUST be parsed, `<no value>` MUST read as no sequence, and text that is no whole, non-negative
  number MUST be a usage error.
- **INV-PRCHANGE-11.** <!-- uuid: e1d04ad0-353b-41e7-892f-0adcf4f3c7e9 --> Every run that passes argument checking MUST append exactly one JSON line to the run record, in one
  write, whose file name differs from pg-desk's `run-record.log`; a run that stops before the decider
  MUST still be recorded, with its `error_class` and no `decide` members.
- **INV-PRCHANGE-11a.** <!-- uuid: 674b692b-8fb6-4ec6-9c0c-93d0980283fa --> A rule's entry in the run record MUST carry the facts the rule reported, and a run that reaches the decider
  MUST print one line per rule naming the rule, outcome, reason, facts, event id and run id, the lines of
  skipped rules only when `--log-skips` or `PG_PR_CHANGE_LOG_SKIPS` asks for them.
- **INV-PRCHANGE-12.** <!-- uuid: 5feaffc9-ac3e-462a-ba54-74f174871ee0 --> A run that holds the per-PR lock MUST record itself once through the lane write path with the
  mode it ran in, MUST pass the residual plan an `apply` makes afterwards as that run's residual and
  not as a run, and MUST NOT change its exit code because the lane write path failed.
- **INV-PRCHANGE-13.** <!-- uuid: fb5e3dd5-6ec3-4f8b-8504-654d9061d887 --> The audit comment of an applied action names the delivery key, not a change sequence; a
  failure note MUST NOT carry any of the router's retry words after a failure that is not retryable.
- **INV-PRCHANGE-14.** <!-- uuid: 5b0f0c7e-3d0e-4f6a-9a53-7c2d1e8b4a16 --> A decider exit `20` whose run counters line names the failed-closed reason
  `lookup-unavailable` MUST end the delivery in the retryable class `transient` (exit `32`), with a
  failure line that carries the router's `unavailable` word; every other exit `20` MUST stay
  `decide_failed`, except a run whose counters line names `lookup-refused` (the connector refused a
  lookup parameter as `invalid_argument`, for example a PR number outside the tracker's accepted
  pattern): that run MUST end in the class `decide_partial` (exit `30`) with a failure line that
  carries none of the router's retry words, so the router neither retries nor redrives it. Such a
  refusal feeds the Grafana rule `pg-desk-pr-lane-failure-rate` (class not `unauthenticated` or
  `decide_failed`), at one count per delivery, and not the immediate `pg-desk-pr-lane-hard-failure`.
- **INV-SKIP-1.** <!-- uuid: 3cf2a556-a8b3-45d8-ac5d-b3ecba34d466 --> No decider rule may require being re-woken by an annotation the decider itself
  wrote. A rule that needs that MUST compute the result in the same run, or the own-origin guard MUST
  be revisited.
- **INV-SKIP-2.** <!-- uuid: 06086d17-9f10-4c1a-898e-9673ba84a627 --> A delivery whose origin equals the PR decider's own origin (`decider:pr-decider`) MUST
  end before the per-PR lock: no lock, no hydrate, no decide, no apply and no per-PR lane state is
  taken or written, one run record line says `skipped` and `own-origin`, the lane skip counter goes up
  by one, and the exit code is `0`. A delivery with no origin, an absent-meaning text, or any other
  origin MUST run as before. A failure to bump the counter MUST NOT fail the command.
- **INV-SKIP-3.** <!-- uuid: 3483af2a-1cc3-49bd-92cc-c965b28a4736 --> The decider's own origin MUST be defined once: every annotation write the decider makes and
  the own-origin guard MUST use the same value.
