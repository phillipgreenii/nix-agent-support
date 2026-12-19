# pg-desk — serve

`pg-desk serve` is a long-lived HTTP server, run as a launchd user agent by a generic
`services.pg-desk-serve` darwin module in this repo (with package, port, and log-path options).

**Soak-port only, this phase (D18, D27).** In Phase 9, `serve` MUST listen only on the soak port
(default `9819`) behind the ZR `soak.enable` option — never on the primary port `9818`, which
the retired PR tool's `sync` still owns for both its dashboard and its own `/metrics` until the Phase 11 flip. The
port move to `9818` as the primary is out of scope for this doc set (see "Out of scope" below).

`serve` reads the store only and reloads its config on `SIGHUP`. It MUST NOT block a request on
the pipeline; it only ever reads committed rows.

## Stories

The actors are the operator, who looks at the menu bar and the dashboard; an agent, which reads one
item or its links to act on it; and the metrics and alerting stack that scrapes `serve` and tells the
operator when the pipeline is unhealthy.

- **`STORY-SERVE-ATTENTION`** <!-- uuid: abd6b971-cd2a-4cdc-9662-5bd63cb79754 --> — As the operator, I want the menu bar and the dashboard to show the same
  list of what needs me, computed by one pure evaluator, and never to show an empty list when the
  evaluation could not run, so I can trust that no row is missing and no two views disagree. _(→
  `JOURNEY-SERVE-LOOK`; `INV-ATTNEVAL-1`, `INV-ATTNEVAL-2`, `INV-ATTNEVAL-3`, `INV-ATTNEVAL-4`,
  `INV-ATTNEVAL-5`, `INV-ATTNEVAL-6`, `INV-ATTNEVAL-7`.)_
- **`STORY-SERVE-ITEM`** <!-- uuid: f16347d0-af20-41f5-b5f8-fcfa85d3de2f --> — As the operator or an agent, I want to open one item and see its facts, its
  links in both directions and its CI, and to look up the links of any item without side effects, so
  that looking never changes anything and a failed lookup never reads as "nothing pending". _(→
  `JOURNEY-SERVE-LOOK`; `INV-SHOW-1`, `INV-SHOW-2`, `INV-SHOW-3`, `INV-SHOW-4`, `INV-SHOW-5`,
  `INV-SHOW-6`, `INV-SHOW-7`, `INV-SHOW-8`, `INV-LINKS-1`, `INV-LINKS-2`, `INV-LINKS-3`,
  `INV-LINKS-4`.)_
- **`STORY-SERVE-FRESH`** <!-- uuid: 086f4446-957e-4904-8c9b-984d467def0b --> — As the operator, I want to know how old the data behind each source is, as
  the time of the last successful fetch from the origin, and to have a source with no success read as
  stale, so a quiet dashboard cannot be a dead one. _(→ `JOURNEY-SERVE-LOOK`; `INV-FRESH-1`,
  `INV-FRESH-2`, `INV-FRESH-3`, `INV-FRESH-4`, `INV-FRESH-5`, `INV-FRESH-6`, `INV-FRESH-7`.)_
- **`STORY-SERVE-DECLUTTER`** <!-- uuid: c1c6896f-e962-4a72-b0ac-631aa861b73d --> — As the operator, I want to hide or park an item, force a review or mark
  work in progress, with the change recorded exactly once and with only the output that helps, so the
  list shows what needs me and nothing is silently lost. _(→ `JOURNEY-SERVE-DECLUTTER`;
  `INV-ANNOTATE-1`, `INV-ANNOTATE-2`, `INV-ANNOTATE-3`, `INV-HIDE-1`.)_
- **`STORY-SERVE-ALERTS`** <!-- uuid: 026dfe67-1552-4e78-a07e-a1ed8ce61a46 --> — As the operator, I want the pull request lane, the ingest and the watched
  sources to be measured on every scrape and to alert only when something is really wrong, never
  from a missing or failed read, so the alerts mean what they say. _(→ `JOURNEY-SERVE-ALERTS`;
  `INV-SERVE-1`, `INV-SERVE-2`, `INV-SERVE-3`, `INV-SERVE-4`, `INV-SERVE-5`, `INV-SERVE-6`,
  `INV-SERVE-7`, `INV-SERVE-8`, `INV-SERVE-9`, `INV-CONFIG-10`, `INV-STORE-10`, `INV-STORE-11`,
  `INV-STORE-12`, `INV-OPERATOR-9`, `INV-OPERATOR-10`, `INV-OPERATOR-11`.)_

## Journeys

### `JOURNEY-SERVE-LOOK` — see what needs me, open it, know how old it is <!-- uuid: db4b2d51-7418-410f-ac8b-ad020d6268a9 -->

**Primary actor:** the operator. **Other actors:** an agent. _Requires:_ `INV-ATTNEVAL-1`,
`INV-ATTNEVAL-2`, `INV-ATTNEVAL-3`, `INV-ATTNEVAL-4`, `INV-ATTNEVAL-5`, `INV-ATTNEVAL-6`,
`INV-ATTNEVAL-7`, `INV-FRESH-1`, `INV-FRESH-4`, `INV-FRESH-5`, `INV-FRESH-6`, `INV-LINKS-1`,
`INV-LINKS-2`, `INV-LINKS-3`, `INV-LINKS-4`, `INV-SHOW-1`, `INV-SHOW-2`, `INV-SHOW-4`,
`INV-SHOW-5`, `INV-SHOW-6`, `INV-SHOW-8`. _Includes:_ none.

1. The operator glances at the menu bar: the plugin asks the evaluator for the entities that need
   them. Each entity yields at most one item, and nothing is written or fetched; the same store and
   clock always give the same list (`INV-ATTNEVAL-1`, `INV-ATTNEVAL-3`, `INV-ATTNEVAL-7`).
2. The operator opens the dashboard: the `attention` groups are the same call, so they match the
   menu bar. A rule whose facts are missing raises nothing; an unreadable store is an error, never an
   empty list (`INV-ATTNEVAL-2`, `INV-ATTNEVAL-6`).
3. A pull request they expected is missing. `pg-desk attention explain` names the rule or the
   annotation that suppressed it (`INV-ATTNEVAL-4`).
4. The dashboard shows each source's age. A source with no recorded success is `stale` with a null
   age, and an abandoned ledger row does not make a healthy backend stale. A dead scheduler shows as
   a stale dashboard, a separate signal from the data age (`INV-FRESH-1`, `INV-FRESH-4`,
   `INV-FRESH-6`, `INV-FRESH-5`).
5. The operator opens a pull request: `pg-desk pr show 7` prints its facts, its links (each link
   also appears in the other entity's view), its CI as stored data and its review as `unknown` if
   the lookup failed. Nothing is written and no network call is made (`INV-SHOW-1`, `INV-SHOW-2`,
   `INV-SHOW-5`, `INV-SHOW-6`).
6. An agent that needs the clickable links for a row asks `pg-desk links pr:7`: only plain web links
   are returned, a failing build links exactly the runs the dashboard counts as failed, and an
   unknown ref answers `known: false` with exit `0` (`INV-LINKS-1`, `INV-LINKS-2`, `INV-LINKS-3`,
   `INV-LINKS-4`).

Extensions:

- 2a. The store is not on schema 2: the evaluator refuses with the retired-schema error and
  `attention` is `null` with the reason (`INV-ATTNEVAL-5`).
- 5a. The operator asks for `--refresh` and the refresh fails: the stored view is still printed,
  marked stale, before a non-zero exit (`INV-SHOW-4`).
- 5b. The row was never hydrated: the human output ends with the one line telling the operator to
  refresh it (`INV-SHOW-8`).

### `JOURNEY-SERVE-DECLUTTER` — hide it, park it, force a review <!-- uuid: 7436138c-483c-4c14-91c2-ee8208ceeaa8 -->

**Primary actor:** the operator. **Other actors:** the decider. _Requires:_ `INV-ANNOTATE-1`,
`INV-ANNOTATE-2`, `INV-ANNOTATE-3`, `INV-HIDE-1`, `INV-ATTNEVAL-4`. _Includes:_ none.

1. The operator hides a pull request they will not review: `pg-desk pr hide 7`. One
   `annotation_changed` record is written in the same transaction as the annotation. Hiding it again
   writes nothing. The output says that beads already open for the pull request stay open and
   claimable, and prints no instruction to run the decider by hand (`INV-ANNOTATE-1`, `INV-HIDE-1`).
2. The item disappears from the menu bar; `attention explain` still names the annotation that
   suppresses it (`INV-ATTNEVAL-4`).
3. The operator marks another as work in progress; the command prints nothing (`INV-HIDE-1`).
4. The operator forces a review with `pr force-review`: setting the flag consumes nothing; only
   `--clear` consumes it (`INV-ANNOTATE-3`).
5. A script writes the focus annotation with a bad date: the write is rejected and nothing is
   written; the word `none` and a calendar date are the only accepted values (`INV-ANNOTATE-2`).

### `JOURNEY-SERVE-ALERTS` — the pipeline is unhealthy <!-- uuid: 3b1f0cd9-d822-4805-aae9-7eb23a3e653e -->

**Primary actor:** the operator. **Other actors:** the metrics and alerting stack, the pull request
lane. _Requires:_ `INV-CONFIG-10`, `INV-OPERATOR-9`, `INV-OPERATOR-10`, `INV-OPERATOR-11`,
`INV-SERVE-1`, `INV-SERVE-2`, `INV-SERVE-3`, `INV-SERVE-4`, `INV-SERVE-5`, `INV-SERVE-6`,
`INV-SERVE-7`, `INV-SERVE-8`, `INV-SERVE-9`, `INV-STORE-10`, `INV-STORE-11`, `INV-STORE-12`.
_Includes:_ none.

1. The lane is configured with a mode the system does not know: it reads as `off` and the load does
   not fail (`INV-CONFIG-10`). Each scrape emits the lane mode (`1` on the configured one) and, at
   schema 2, every lane family with a value, `0` before any run; a failed read has no series at
   all, never `0` (`INV-SERVE-1`, `INV-SERVE-2`).
2. A lane run is recorded: its counters are incremented inside SQLite so concurrent writers lose no
   increment, and the lane-level mode and flip time are written only by a run whose mode equals the
   configured one (`INV-STORE-10`, `INV-STORE-11`, `INV-STORE-12`).
3. `status` and `doctor` print the live lane line from the stored state; an unreadable store is never
   reported as zeros. An unminted selection that is red until the lane flips carries a tag saying so
   and is still a gate (`INV-OPERATOR-9`, `INV-OPERATOR-11`). A lane document with an unknown member
   is rejected without a write (`INV-OPERATOR-10`).
4. A decider run fails to authenticate: the hard-failure rule fires at the first increase, with no
   hold. While the router is paused, or the lane is not in `apply` mode, the pending and stale-anchor
   rules stay quiet (`INV-SERVE-6`, `INV-SERVE-5`, `INV-SERVE-3`).
5. The open-anchor figures count a hidden pull request only as hidden (`INV-SERVE-4`).
6. A row sits in the failed-ingest table for over half an hour: the ingest alert fires, clears when
   the table empties, and stays quiet while pg-desk itself is down (`INV-SERVE-8`). An issue of a
   watched query that is still unmarked after two polls, or a source not observed for a day, alerts
   the same way (`INV-SERVE-9`).
7. A pull request series never makes the sweep-bound or the listing-degraded alert fire; those read
   issue and thread series only (`INV-SERVE-7`).

## Behavior

`serve` MUST return `503` until the store has at least one interpretation. Once it has one, it
serves `GET /api/v1/dashboard` with today's payload contract — the eight named selectors
(`team_awaiting_owner`, `team_awaiting_team`, `team_awaiting_me`, `other_awaiting_owner`,
`other_awaiting_team`, `other_awaiting_me`, `mine_awaiting_me`, `mine_awaiting_team`) and the root fields `generated_at`, `age_seconds`, `stale`, `stale_after_seconds`,
`sync_interval_seconds`, `dropped_count` — plus the fields this phase adds: a `hidden` array,
`last_run_at`, `last_sweep_at`, and per-row `degraded` and `ready_to_promote`. No row carries `sync_error` and the payload has no `errors[]` or
`runs_failed_24h`: nothing writes a sync error any more. It also carries an additive `sources[]` — the per-source data age (see [`freshness.md`](freshness.md)): one row per
connector source with `source`, `label`, `last_success_at`, `age_seconds` (both `null` for a source
with no recorded success) and `stale`. The payload's own `generated_at`, `age_seconds` and `stale`
are PIPELINE LIVENESS, not data age: they derive from `meta.last_heartbeat` with the same
two-heartbeat-period staleness bound the retired PR tool uses today, so a dead scheduler shows as stale within
two heartbeat periods, whatever the sources say. A stale source never flips them, and a stale
heartbeat says nothing about how old the data behind it is (`INV-FRESH-5`).

### The `attention` field

The payload also carries an additive `attention` field: the attention evaluator's groups
([`attention.md`](attention.md), "The dashboard payload"). It is exactly the groups the
`pg-desk-attention` plugin emits for the same store, computed by the same `Evaluate` call (the
first configured repository, the same rules and configuration), so the dashboard and the menu bar
cannot disagree (`INV-ATTNEVAL-2`). Each group is `{key, label, items[]}`, groups and the items
inside them in the evaluator's canonical order; each item is `{type, id, summary, severity, rule,
group}`, `type` and `id` being a valid ref for `pg-desk links`.

- `attention` is `[]` when nothing needs the operator.
- If the evaluation cannot run (no repository configured, an unknown rule kind in the `attention`
  config block, an unreadable store), `attention` is `null` and the root field `attention_error`
  carries the reason. `serve` MUST NOT send `[]` for a failed evaluation (`INV-ATTNEVAL-6`), and
  MUST NOT fail the whole payload for it: the five panels, `hidden` and the freshness fields are
  served as usual. `attention_error` is absent when the evaluation succeeded.
- The five panel arrays and every existing root field are unchanged.

## Exit codes

`serve` is a long-running process: it exits non-zero when it cannot open its config or its store
at startup, and `0` on a clean shutdown. No other exit code is assigned to it in Phase 9.

## Telemetry and logs

`serve` exposes a real Prometheus metrics catalog on `/metrics` (same route, same
503-until-ready gate as `/api/v1/dashboard`): `pg_desk_liveness` (1 while `serve` answers a
scrape), `pg_desk_dashboard_age_seconds` and `pg_desk_dashboard_stale` (promoted from the
dashboard payload's own `age_seconds`/`stale` fields — pipeline LIVENESS, the age of
`meta.last_heartbeat`, not the age of the data; `stale` is `0 = fresh`, `1 = stale`, the
opposite polarity from a presence-style gauge, and a stale source does not flip it), `pg_desk_dropped` (promoted from
`dropped_count`, a point-in-time gauge, matching this payload's own field), and
`pg_desk_source_age_seconds{source}`, which is the
DATA age: the seconds since each source's last successful origin fetch, one series per source with
a recorded success and none for a source without one (never exported as `0`; see
[`freshness.md`](freshness.md)). The sync-era gauges are gone (P9a-1): `pg_desk_sync_errors`,
`pg_desk_sync_error_rows`, `pg_desk_oldest_sync_error_age_seconds`, `pg_desk_sync_error_retrying_rows`,
`pg_desk_sync_error_exhausted_rows`, `pg_desk_oldest_anchor_check_age_seconds` and the
`pg_desk_reconcile_*` gauges are no longer emitted, and the metrics callback makes no sync read, so one
failing sync read can no longer fail the kept liveness, dashboard-age, stale and source-age gauges, and
`pg_desk_dashboard_stale` still serves on a schema-2 store that has no ledger. No Grafana alert reads
the retired gauges: the four rules that did
(`pg-desk-sync-errors`, `pg-desk-sync-error-rows`, `pg-desk-sync-error-retrying` and
`pg-desk-unreconciled-anchor-age`) were retired with the schema-2 cutover, which dropped the
`sync_error` column they read. Their uids are listed in the delete-only file
`packages/pg-desk/grafana/alerting/alerts-delete.yaml` (Grafana keeps a file-provisioned rule live
after its file drops it, so each is removed by a `deleteRules` entry), and `pg-desk-sync-stale`, the
dashboard-snapshot staleness rule, stays as a native Prometheus rule (`packages/pg-desk/alerting/rules.yaml`;
its Grafana rule uid is in the delete file too, like every ported rule). The
`internal/alertrules` tests pin that the delete file names exactly the five retired uids (these four and `pg-desk-pr-lookup-ceiling`) plus the uid of every native rule. `serve`'s WARN/ERROR-level operational
log lines additionally export over OTLP as `{service_name="pg-desk-serve"}`
(`internal/telemetry`'s `Init`, wired at `serve` startup only — `run`/`run issue` are untouched);
`serve` still logs to the path its launchd module configures, defaulting to
`~/Library/Logs/pg-desk-serve.log`. This resolves the observability review's (`pg2-7kizi`) `serve`
half.

### Change-flow metrics

`/metrics` also exposes the change-flow families, per entity `type` (and, where noted, `kind`,
`origin` and `consumer`), computed fresh from the store at every scrape:

- `pg_desk_change_log_records{type,kind,origin}` — change-log records currently retained, by kind
  and origin (a gauge: the log is pruned, so it can fall).
- `pg_desk_hydrations_total{type}`, `pg_desk_hydration_failures_total{type}` and
  `pg_desk_occ_retries_total{type}` — hydrations, hydrations that errored or came back degraded, and
  optimistic-concurrency retries. These happen in the `changes` and `refresh` processes, not in
  `serve`, so they are read from the totals those processes persist.
- `pg_desk_repeated_degraded_entities{type}` — entities with repeated degraded hydrations (the one
  definition `status` and `doctor` share).
- `pg_desk_due_backlog{type}` — the hydrations still owed, by type. For `thread`, the active entities whose
  `hydrated_at` is older than the sweep max age (or that were never hydrated); always 0 for `pr` (no
  sweep re-hydrates a PR on a clock, and the never-hydrated PRs are `pg_desk_pr_unhydrated`). For `issue`,
  which has no age sweep, only PENDING hydrations: the active entities that are watched and have never been
  hydrated, plus the entries of the failed-ingest table. An issue is never due for its age, so a fully
  hydrated set reads `0` however old its `hydrated_at` is. An entity whose listed fingerprint changed but
  that is not yet re-hydrated is NOT counted: the stored fingerprint is compared only against a listing the
  poll holds, which the scrape does not have. The focus coverage header counts the same way.
- `pg_desk_consumer_lag{type,consumer}` — the type's highest change sequence minus the consumer's
  cursor.
- `pg_desk_sweep_bound_violated{type,tier}` — `1` for a (type, tier) whose sweep sizing bound
  `active_count / sweep.max_per_poll x poll_interval <= age` is violated, `0` when it holds. The
  bound is checked per capped age tier: `tier="remote"` (re-hydration, age `sweep.max_age`) and
  `tier="local"` (reconcile, age `sweep.reconcile_age`). It is emitted for `pr` and `thread` only: `issue` has
  no age sweep, so it has no tier, no bound and NO series, whatever the poll interval. It is the same evaluation `doctor` prints
  (`changes.EvaluateSweepBound`), so the metric and the doctor line always agree. `pg-desk` does not
  own the poll interval: `serve` reads it from the router config named by `serve --router-config
<path>` (or the `PG_DESK_ROUTER_CONFIG` environment variable), re-reading the file on every scrape
  and using the same lookup as `doctor --router-config` (the smallest period among the router queries
  naming the type). When the interval is not supplied, the file is unreadable, or no router query
  names the type, that type has NO series: the metric reports no verdict and MUST NOT report a
  violation. The deployment MUST pass `serve` the router config: the generic launchd module derives
  the path from the pg-router daemon's own declarative config (the very file the router runs on)
  and lets an operator override it; where no router daemon is configured, the metric stays absent.

The alert rule `pg-desk-sweep-bound-violated` (`packages/pg-desk/alerting/rules.yaml`,
expression `max by (type, tier) (pg_desk_sweep_bound_violated{type=~"issue|thread"})`, threshold `>= 1`, `for: 15m`,
warning) fires per (type, tier) while a bound is violated. Its selector still names issue and thread (PR lane
refactor: the PR inputs of the bound vanish with the PR sweep, so a `pr` series is not read), but the issue
series no longer exists, so in practice only `thread` can fire it. A cap on the sweep is allowed only while
its bound is checked and alerting. An absent series (no verdict) is Normal, not an alert.

- `pg_desk_ingest_failed{backend}` and `pg_desk_ingest_failed_oldest_age_seconds{backend}` — the
  failed-ingest entries (change-feed rows of a backend that owns its changes that could not be
  hydrated; see [`store-schema.md`](store-schema.md), "The failed-ingest table") and the age in seconds
  of the oldest one, derived from the table at every scrape. `backend` is the backend instance of the
  table's rows and of every configured owning instance: an owning instance with an empty table reads
  `0` and `0` (never absent), so an empty table is a value and an absent series means the read failed.
  A deployment with no owning instance and an empty table emits one series with an empty `backend`
  (no label in Prometheus), valued `0`.
- `pg_desk_ingest_flagged{backend}` — how many of those entries are flagged (permanent failure class,
  no longer retried), emitted for the same backends with the same read-failure rule. A flagged entry is
  still counted in `pg_desk_ingest_failed` and its age in the oldest-age series, so the rule below keeps
  firing until the entry is cleared.

The alert rule `pg-desk-ingest-failed-old` (`packages/pg-desk/alerting/rules.yaml`)
fires per `backend` while the oldest failed-ingest entry is older than `1800` seconds, held for
`for: 10m`, severity `warning`. It reads the outcome of ingest, not that the poll ran: the poll retries the
table at every run (level-triggered, no counter), so an entry this old is one that cannot be hydrated.
This is INGEST recovery (a row that could not be hydrated), not decider recovery.

- The threshold is FIXED in the rule at `1800` seconds, the documented default of
  `hydration.ingest_failed_max_age`. That key governs `pg-desk doctor` only (see [`config.md`](config.md)),
  so a deployment that changes the key changes `doctor` and not this alert.
- The rule has `noDataState: Alerting`, guarded by pg-desk liveness: the series is derived from the
  store at scrape time, so while `pg-desk serve` is up its absence means the store cannot answer, and an
  alert is right. The expression `max by (backend) (pg_desk_ingest_failed_oldest_age_seconds) or
(vector(0) and on() absent(pg_desk_liveness == 1))` answers `0` while `pg_desk_liveness` itself has
  no series (pg-desk down), so the rule stays quiet and `pg-desk-liveness-down` speaks alone. It never
  fires on an empty table, which reads `0`. It carries no router-pause guard: an empty result would
  alert under `noDataState: Alerting`.
- Its uid is registered with the router probe (`registeredRuleUIDs` in `pg-router-probe`), so a
  firing instance reaches the escalation flow. The rule is modelled in `internal/alertrules` (a model
  test pinning the expression, the firing and clearing, and the NoData behaviour), has a promtool case
  file (`alerting/tests/pg-desk-ingest-failed-old.test.yaml`) run against the real rule file by the
  contract check `alert-contract-c8`, and keeps its liveness guard in the expression (its Grafana
  `noDataState` was OK, so an empty result is quiet).

- `pg_desk_watched_source_observed_age_seconds{backend}` — for an owning backend instance (Jira), the age
  in seconds of the OLDEST `change_flow.feed_observed.<instance>.<query>` value across the instance's
  watched queries (the `last_success_at` the feed read took from `sources_freshness`). For a beads
  instance (one named by a non-owning `watch.issue.backends` entry) it is the age of the OLDEST of the
  `change_flow.listing_ok.<query>` times of the instance's watched queries (the last successful COMPLETE
  listing; a failed, degraded or truncated listing leaves the key alone) and the last successful read
  (`read_ok_at`) of each of the instance's orphans. An instance with no value recorded yet reads `0`, so a
  fresh deployment never pages; the daemon-side alerts cover a daemon that never succeeds.
- `pg_desk_issue_unflagged_members{backend}` — the count the last poll stored under
  `change_flow.unflagged.<instance>` (JSON `{"count":n,"at":"<RFC3339>"}`, the count and the read time
  only, never a member set): the distinct members of the instance's watched queries (read with
  `issue list --query Q --backend B`) for which pg-desk holds an entity whose watched flag is not true.
  A member pg-desk does not hold is never counted, and a query whose baseline has been open under one
  day (`baseline_open_age_seconds` of `issue health --backend B`) is skipped. A failed list or baseline
  read, or a truncated list, keeps the previous count; a failed read also makes the poll partial and
  logs `unflagged read degraded: <query>`. No stored count reads `0`.
  For a beads instance the same record is written by the poll from the persisted watch sets
  (`change_flow.watchset.issue.<query>`, the members of the last complete listing) of the instance's
  queries: the distinct members that pg-desk holds as an active entity whose watched flag is not true,
  matched to the instance by membership of the query's set, so an entity whose backend column is NULL
  still counts. A query whose baseline is open (no marker) for less than one day
  (`change_flow.baseline_open.<query>`) is excluded, and the instance is read only by a call that
  consulted all of its queries.

  A deployment with no owning instance emits one series of each with an empty `backend`, valued `0`
  (no label in Prometheus), so their absence always means the store read failed.

The Grafana rules `pg-desk-watched-source-not-observed` (age over `86400` seconds) and
`pg-desk-issue-unflagged-members` (any non-zero count) fire per `backend`, held for `for: 10m` (two
consecutive 5-minute polls for the second), severity `warning`. Both carry `noDataState: Alerting`
guarded by pg-desk liveness with the same expression tail as `pg-desk-ingest-failed-old`
(`... or (vector(0) and on() absent(pg_desk_liveness == 1))`), so they are quiet while pg-desk is down and
alert while pg-desk is up and the series is missing; neither has a router-pause guard. Each uid is
registered with the router probe, is modelled in `internal/alertrules`, has a promtool case file under
`alerting/tests/`, and keeps its liveness guard in the expression. The `doctor` report "an entity nothing watches" stays a report, not
an alert.

- `pg_desk_watched_entities{type,backend}` — the count of active entities whose watched flag is true,
  by entity type and by the entity's backend (the empty `backend` while the entity's backend column is
  unset, as for a beads entity pg-desk has not attributed to an instance). Read from the entity table at
  every scrape; with nothing watched it is one `type="issue"` series with an empty `backend`, valued `0`.
- `pg_desk_oldest_orphan_read_age_seconds{backend}` — the age in seconds of the OLDEST orphan per
  `backend` (the empty label for an orphan whose backend column is unset). An orphan is a watched, active
  issue of the listed (non-owning) path that no watched query holds any longer (`changes.md`, "Active
  entities, membership and orphan reads"). The age counts from the orphan's last SUCCESSFUL read
  (`read_ok_at`), else its `hydrated_at`, else the time it was first seen, so an orphan whose reads
  keep failing keeps ageing. With no orphan it is one series with an empty `backend`, valued `0`.

The alert rule `pg-desk-issue-orphan-read-lag` fires per `backend` while
`pg_desk_oldest_orphan_read_age_seconds` is over `1800` seconds (30 minutes: 6 polls of 5 minutes, the
longest an orphan waits under the recommended `hydration.orphan_max_per_poll` cap), held for
`for: 10m`, severity `warning`. It carries `noDataState: Alerting` guarded by pg-desk liveness with the
same expression tail as `pg-desk-ingest-failed-old`. It is also exempt while the pg-router role
`issue-decider` accrued requirement-blocked seconds at any point in the last 30 minutes
(`pg_router_requirement_blocked_seconds_total{role="issue-decider"}`): an orphan is read only
inside an issue poll, so while the held role stops the `desk-issue-changes` poll the age grows with no read having
failed. In that window the per-backend series is replaced by a label-less `0` (never an empty result, which
would alert under `noDataState`); the hold itself is reported by `pg-router-gate-held`,
and an absent accrual series exempts nothing. The expression is
(`(max by (backend) (pg_desk_oldest_orphan_read_age_seconds) unless on() (sum(increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0)) or (vector(0) and on() (sum(increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0)) or (vector(0) and on() absent(pg_desk_liveness == 1))`),
so it is quiet while pg-desk is down and alerts while pg-desk is up and the series is missing; it has no
router-pause guard. Its uid is registered with the router probe, it is modelled in
`internal/alertrules`, has a promtool case file under `alerting/tests/`, and keeps its
liveness guard in the expression.

On a store that has not been cut over to the new schema these families MUST be absent from the
scrape; `serve` keeps answering with the dashboard families and MUST NOT refuse or fail the scrape.

### PR lane metrics

`/metrics` also exposes the PR lane's first signals (PR lane refactor, P0b), each emitted with a value
when it is healthy, so that "no series" never reads as "healthy":

- `pg_desk_pr_lane_mode{mode}` — the configured lane mode (`pr_lane.mode`, see [`config.md`](config.md)):
  one series per mode (`off`, `plan`, `apply`), `1` on the configured mode and `0` on the other two. A
  missing or invalid key reads as `off`.
- `pg_desk_pr_unhydrated` — the number of PRs the store lists as open that no hydration has ever
  written: `pr` entities that are active (not marked inactive), at version `0`, not hidden, and not
  known from their stored facts to be closed or merged. It is the signal that would have fired when
  every row of a migrated store was unhydrated and nothing said so.
- `pg_desk_pr_unhydrated_oldest_age_seconds` — the age in seconds of the oldest member of that set
  (from when `pg-desk` first saw it), `0` when the set is empty.

Both unhydrated gauges are computed from the store at scrape time. A scrape whose store read fails
exports NO series for them, never `0`, and a store that has not been cut over has none either; the
mode gauge and every other family are unaffected.

The alert rule `pg-desk-pr-never-hydrated` (`packages/pg-desk/alerting/rules.yaml`; warning,
`for: 30m`, `noDataState: OK`) fires when `pg_desk_pr_unhydrated` is above `0`, OR when that gauge has
no series while `pg_desk_liveness` is `1` (the store cannot answer). The absence test is in the
expression, not in `noDataState`. It is suppressed while the pg-router `router` resource is at `PAUSED`,
with the same guard as `pg-desk-sync-stale`. Its uid is NOT registered with the alert probe yet: it is
red for a known reason until the backfill has hydrated the migrated PRs, and registering it earlier
would file a bead for that. The threshold is final (above `0` for `30m`). `internal/alertrules` models
the expression and pins it to the YAML, a `promtool` rule test exercises its four states (the gauge live
and absent, live and `0`, `pg-desk` liveness down, and the router paused) and replays 2026-10-19, and a
structure check over the rule file carries plain negative cases (a rule file whose router-pause guard
was removed, one whose `noDataState` differs, and one whose absence branch was removed each fail).

#### Persisted lane state

The composed command is short-lived and handles one PR, so it cannot hold a cumulative counter or
compute a fleet-wide gauge. It records each run through `pg-desk pr lane-record` (see
[`operator-commands.md`](operator-commands.md), "pr lane-record and pr mark-inactive"), which keeps the
state in the store's `meta` table (see [`store-schema.md`](store-schema.md), "PR lane state in
`meta`"), and `serve` aggregates it at scrape time. Every series below is emitted with a value, `0`
before any run, so the first event is not lost to `increase()`:

- `pg_desk_pr_lane_runs_total{stage,class}` — the lane's non-clean run events: `stage` is `hydrate` or
  `decide`, `class` one of `not_found`, `transient`, `degraded`, `unhydrated`, `unauthenticated`,
  `hydrate_error`, `decide_partial` and `decide_failed` (there is no `retry_exhausted`: pg-router owns
  every retry). Every stage and class pair is emitted.
- `pg_desk_pr_lane_skips_total{reason}` — the deliveries `pg-pr-change` ended before the lock because
  the decider itself wrote the annotation that caused them (`reason` `own-origin`; see
  `pr-change.md` of `phillipgreenii-nix-agent-support · docs/behavior/pg-decider`, "Own-origin deliveries are skipped"). A skip
  is not a run and is in no other lane family. A skip rate far above the run rate signals a loop or an
  impersonated origin.
- `pg_decider_decisions_total{rule,action,outcome,reason}` — the decider's per-rule results. `action`
  is `create`, `update`, `reopen`, `close`, `annotate`, `escalate` or `skip`; `outcome` is `planned`,
  `applied`, `deduped`, `skipped` or `failed`; `reason` is the decider's closed skip reason (carried only
  by a `skip`, empty otherwise); `rule` is one of the decider's rule ids. For every rule, each skip
  reason and each other action with each outcome other than `skipped` is emitted; a recorded series
  outside that set is emitted too. It has a dashboard panel and no alert.
- `pg_desk_pr_lane_residual_prs{mode}` and `pg_desk_pr_lane_residual_oldest_age_seconds{mode}` — the number
  of PRs whose plan after the last recorded run still lists an action, and the age of the oldest such
  residual. `mode` is the persisted LANE-LEVEL mode, which follows the configured `pr_lane.mode`: the value
  sits on that mode's series and the other two read `0`. A residual recorded in another mode (a plan-era
  residual after the flip) is not counted.
- `pg_desk_pr_marked_inactive_total` — PRs the lane marked inactive.
- `pg_desk_pr_lane_lookup_items` — the decider's last reported work-item lookup item count (the decider
  emits no telemetry of its own); `0` until a run reports it. The former `pg_desk_pr_lane_lookup_ceiling`
  gauge is retired with the decider's ceiling (pg2-eclw3j.9).
- `pg_desk_pr_lane_stage_duration_seconds{stage}`, `pg_desk_pr_lane_stage_seconds_total{stage}` and
  `pg_desk_pr_lane_stage_observations_total{stage}` — where a recorded `pg-pr-change` run spends its time.
  `stage` is `lock_wait` (the wait for the per-PR lock), `hydrate` (the refresh), `view_read` (the stored
  view read after a successful refresh), `decide` (the whole decide stage), `lookup` (the work-item lookup),
  `pre_plan` (the read-only plan a plan-mode record is built from), `apply` (the decider's own call) and
  `residual` (the read-only plan after an apply): eight series each, always emitted. `decide` contains
  `lookup`, `pre_plan`, `apply` and `residual`, so the stages are not additive. The first is the stage's
  wall time in seconds in the last run that reported it (`0` before one does); the second is the cumulative
  seconds and the third the number of runs that reported the stage, so the mean over a window is
  `rate(pg_desk_pr_lane_stage_seconds_total[w]) / rate(pg_desk_pr_lane_stage_observations_total[w])`. A run
  that did not reach or measure a stage adds nothing to it (a plan run has no `lookup`; an apply has no
  `pre_plan`). A run that ended at the lock is not recorded in the lane state, so a lock wait that ran out
  is in the run record only. It has no panel or alert in this change.

On a store that is not at schema 2, or when the read of the lane state fails, these families have NO
series, never `0`; every other family is unaffected.

#### Open-anchor metrics

An anchor is the parent work item of a PR's feedback, review, fix-ci and resolve-conflict items: an
active issue entity of type `merge-request` whose stored state is not `closed` and that has a `work`
link to a PR. These families are derived from the store's links and PR rows at scrape time, not from
the tracker, not from the daemon and not from the sync ledger (the older anchor gauges read the ledger,
which the legacy deletion removes). Each is emitted with a value when healthy (`0` for an empty view):

- `pg_desk_pr_open_anchors` — the number of PRs, hidden ones excluded, with at least one open anchor.
- `pg_desk_pr_open_anchors_hidden` — the hidden PRs with at least one open anchor, counted apart; a
  hidden PR takes part in none of the other gauges.
- `pg_desk_pr_open_anchors_hidden_finished` — how many of those hidden PRs the store shows as merged or
  closed. The decider still runs the closure rule for a hidden PR in that state, so a value above `0`
  means a finished PR's anchor was not closed.
- `pg_desk_pr_sweep_last_failed` — how many PRs the last recorded heartbeat PR age sweep failed to refresh
  or announce (see [`changes.md`](changes.md), "PR age sweep for open anchors"); no series until a sweep
  has recorded an outcome, never `0`.
- `pg_desk_pr_stale_anchors` — how many of the open-anchor PRs the store shows as merged or closed.
- `pg_desk_pr_stale_anchor_oldest_age_seconds` — the age of the oldest of those, from the PR row's last
  hydration (when the store learned it was closed), `0` when there is none.
- `pg_desk_pr_open_anchor_oldest_hydration_age_seconds` — the longest time since the last hydration
  among the open-anchor PRs the store still shows as open (a PR with no hydration counts from when
  `pg-desk` first saw it; a PR absent from the store has no age). A lost or failed `merged` hydration
  leaves the store saying "open", which the stale count cannot see; this gauge can.

On a store that is not at schema 2, or when the read fails, these families have NO series, never `0`.

### Focus metrics

`/metrics` also exposes the daily-focus families, computed from the store by the one function
(`focus.ComputeHealth`) that the focus alert rules and the `doctor`/`status` focus block read, so the
three cannot disagree. The computation reads only stored rows: it MUST NOT call a tracker, and the
rank behind the candidate and rank-input series is computed at most once per computation. It loads
and ranks the whole store, so a scrape MUST NOT run it synchronously once a result exists: the scrape
serves the last result, and a result older than a short TTL (15 seconds) is refreshed by ONE
background computation shared by every scrape that arrives meanwhile, so the cost of a scrape does
not grow with the store and the focus gauges lag by at most one scrape interval plus one
computation. Only the first scrape after `serve` starts waits for a computation. Every
family is a gauge with a CLOSED, bounded label set, and NO series carries an entity key or a bead
id. "The current plan" and "selected rows" mean the rows of the NEWEST period that holds rows,
never the local day. A focus bead is an issue entity whose own metadata carries `source_id`; an
escalation bead (labelled `human`) is not a focus bead. A bead's age is now minus its tracker
creation time, else the time the store first saw it.

| Family                                          | Labels                                                                                                            | Meaning                                                                                                                                                                                                                                                                                             |
| ----------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pg_desk_focus_selected`                        | none                                                                                                              | rows of the current plan                                                                                                                                                                                                                                                                            |
| `pg_desk_focus_beads`                           | `state`: `open`, `claimed`, `held`, `deferred_other`, `blocked`, `closed`                                         | every focus bead in the store, by state (`blocked` also carries a pinned or hooked bead)                                                                                                                                                                                                            |
| `pg_desk_focus_oldest_bead_age_seconds`         | `state`: `open`, `held`                                                                                           | age of the oldest unclaimed open bead (minted and never claimed) and of the oldest held bead; no series for a state with no bead                                                                                                                                                                    |
| `pg_desk_focus_pending_beads`                   | `reason`: `unminted`, `hidden`, `suppressed`, `no_bead_by_design`, `unwatched`, `source_terminal`                 | rows of the current plan with no bead to wait for, by reason (below)                                                                                                                                                                                                                                |
| `pg_desk_focus_oldest_pending_bead_age_seconds` | `reason`                                                                                                          | seconds since the oldest row of that reason was selected; no series for a reason with no row                                                                                                                                                                                                        |
| `pg_desk_focus_divergence`                      | `kind`: the seven kinds below                                                                                     | disagreements between the plan rows, the `focus_selected` annotation and the beads                                                                                                                                                                                                                  |
| `pg_desk_focus_unwatched_selected`              | none                                                                                                              | selected rows whose entity is not watched: for a backend that owns its changes (no per-query set) the source is the entity's watched column, unwatched when it is NULL or 0; for beads the source is the persisted `change_flow.watchset.<type>.<query>` sets, unwatched when the entity is in none |
| `pg_desk_focus_runs`                            | `verb`, `outcome`: `ok`, `partial`, `total`, `period_closed`, `usage`, `empty`                                    | `focus_run` rows by verb and outcome, so partial (exit 5) and total (exit 3) are distinguishable; a run with a NULL exit code (a crash left it unfinalised) or an unexpected error (exit 1) counts as `total`; only observed (verb, outcome) pairs have a series                                    |
| `pg_desk_focus_run_age_seconds`                 | none                                                                                                              | seconds since the last non-dry-run `select`; informational; absent when none ran                                                                                                                                                                                                                    |
| `pg_desk_focus_rank_degraded_inputs`            | `input`: `unparseable_due`, `unmapped_priority`, `age_fallback`, `unblocks_unavailable`, `status_category_absent` | the silent rank degradations of this scrape's rank                                                                                                                                                                                                                                                  |
| `pg_desk_watch_listing_status`                  | `type`, `status`: `ok`, `degraded`, `failed`                                                                      | configured watch queries by entity type and persisted listing status; a query whose status was never persisted has no series (it is counted incomplete by `show`, not here)                                                                                                                         |
| `pg_desk_focus_candidates`                      | `source`: `pr`, `jira`, `bead`                                                                                    | the candidate set by source, as `show` prints it                                                                                                                                                                                                                                                    |
| `pg_desk_focus_linked_candidates`               | none                                                                                                              | candidates in the set only through a link                                                                                                                                                                                                                                                           |
| `pg_desk_focus_draft_age_seconds`               | none                                                                                                              | seconds since the stored draft's `made_at`; ABSENT when no draft is stored (never `0`)                                                                                                                                                                                                              |
| `pg_desk_focus_plan_rows`                       | `state`: `in_plan`, `finished`, `open_slots`                                                                      | the current plan against its cap (the period's persisted cap, else the default cap); finished rows do not count against the cap                                                                                                                                                                     |
| `pg_desk_focus_last_lock_draft_age_seconds`     | none                                                                                                              | the stored draft's age at the last `select` run (its `counts_json.draft_age_seconds`); absent when not recorded                                                                                                                                                                                     |
| `pg_desk_focus_last_lock_drift_rows`            | none                                                                                                              | rows a fresh rank would have placed differently at that lock (`counts_json.drift_rows`); absent when not recorded                                                                                                                                                                                   |
| `pg_desk_focus_jira_status_category_absent`     | none                                                                                                              | active Jira issues whose stored facts carry no status category                                                                                                                                                                                                                                      |

Pending reasons are disjoint and are decided in this order for each row of the current plan: the
source is an epic or a bead (its id matches `bead_id_pattern`) is `no_bead_by_design`; the source is
terminal (a merged or closed PR, a done issue) is `source_terminal` whether or not a bead exists,
because a finished item stays in the plan and its bead is held by the decider's terminal-source
hold; a bead exists means the row is not pending at all; then `hidden`, `suppressed`, `unwatched`
(the source is outside every watch query), and finally `unminted` (the `focus_selected` annotation
is set, the source is live, and no bead was minted). Only `unminted` can page: the other reasons are
legitimate permanent states, and counting them would train the operator to mute the alert.

The seven divergence kinds. The row-based kinds are defined over each item's NEWEST `focus_selection`
row only (so an item with rows in two periods, which the verbs never create but a restored backup can,
is not forever mismatched); the two `removed_bead_*` kinds are defined over the annotation and the
link, not over a row (a removed item has no stored row):

- `row_without_annotation` — an item's newest row exists and its `focus_selected` annotation is
  missing, `none` or names a different period than that row.
- `annotation_without_row` — the annotation names a period (it is not `none`) and the item has no
  row in any period.
- `stale_period` — a period that STILL HOLDS rows, has no `closed_at`, and is older than the newest
  period that holds rows or older than yesterday (in `focus.time_zone`). Counted per period.
- `selected_bead_held` — an item's newest row exists and its bead is held (deferred, marker struck,
  unassigned), and the source is not terminal: a finished item's bead is held by design.
- `removed_bead_open_unclaimed` and `removed_bead_claimed` — the item's annotation is `none` (or
  absent) and its focus bead is open and unclaimed, or claimed.
- `terminal_source_bead_open` — an item's newest row exists, its source is terminal, and its bead is
  NOT held (open and unclaimed): the signal that the issue-closed listener is missing or its role is
  still in plan mode. A terminal source whose bead is held counts under none of
  `selected_bead_held`, `terminal_source_bead_open` and `unminted`.

The bounded series are zero-filled: every state, reason, kind, input and source of a closed set has
a series, so a recovery reads as a fall to `0`. The one gap against the design's audit report line
is that the doctor cannot report "the audit comments written today": the stored issue snapshot
carries no comments, so that figure is not available and is never exported.

On a configuration with no repository, the
focus families MUST be absent from the scrape and the scrape MUST still succeed. A read failure of
the store, by contrast, fails the collection (from the scrape after the computation that hit it)
rather than reading as an all-clear.

Telemetry declaration: the focus verbs emit no OpenTelemetry. This section's families are the
Prometheus view of the store; the verbs' own record is the `focus_run` row and the structured
stderr line ([`focus.md`](focus.md)). The scrape computation logs nothing.

### Focus alert rules

The focus and watch-listing families have eight Grafana alert rules in
`packages/pg-desk/alerting/rules.yaml`, in the same folder and group as the other `pg-desk`
rules. Each is a warning with `noDataState: OK` and `execErrState: Error`: query A is the instant
expression below, B reduces it with `last`, and C is a `gt` threshold. An empty state (no draft, no
plan, no series) is no data and is Normal, never an alert. Each rule fires only after its condition
has held for the whole `for` duration. Each expression, selector and `for` is pinned by
`internal/alertrules/focus_rules_test.go`.

| uid                                       | expression                                                                                                                                                                                                                                                                                                                                                                                                    | threshold | for   | meaning                                                                                                                                                                                                        |
| ----------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------- | ----- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pg-desk-focus-pending-beads-age`         | `(max(pg_desk_focus_oldest_pending_bead_age_seconds{reason="unminted"}) and on() (pg_desk_pr_lane_mode{mode="apply"} == 1) unless on() (sum(increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0) unless on() (max_over_time(pg_router_producer_load_backoff[10m]) > 0)) and on() (min_over_time((sum(sum_over_time(up{job="prometheus"}[5m])) or vector(0))[30m:1m]) >= 8)` | `> 1800`  | `10m` | while the PR lane is in apply mode, a selected, live row has waited over 30 minutes for a bead: the decider role is unbound or failing                                                                         |
| `pg-desk-focus-divergence-selected-held`  | `max(pg_desk_focus_divergence{kind="selected_bead_held"})`                                                                                                                                                                                                                                                                                                                                                    | `> 0`     | `30m` | a selected item's bead is held although its source is not terminal                                                                                                                                             |
| `pg-desk-focus-divergence-rm-claimable`   | `max(pg_desk_focus_divergence{kind="removed_bead_open_unclaimed"})`                                                                                                                                                                                                                                                                                                                                           | `> 0`     | `1h`  | a removed item's bead is still open and unclaimed, so a worker can claim work the operator dropped                                                                                                             |
| `pg-desk-focus-annotation-divergence`     | `sum(pg_desk_focus_divergence{kind=~"row_without_annotation\|annotation_without_row"})`                                                                                                                                                                                                                                                                                                                       | `> 0`     | `15m` | a plan row and its `focus_selected` annotation disagree, so a select was interrupted between the two writes                                                                                                    |
| `pg-desk-focus-terminal-source-bead-open` | `max(pg_desk_focus_divergence{kind="terminal_source_bead_open"})`                                                                                                                                                                                                                                                                                                                                             | `> 0`     | `1h`  | a finished item's bead is still open: the issue-closed listener is missing or its role is in plan mode                                                                                                         |
| `pg-desk-watch-listing-degraded`          | `sum(pg_desk_watch_listing_status{type=~"issue\|thread",status!="ok"})`                                                                                                                                                                                                                                                                                                                                       | `> 0`     | `30m` | an issue or thread watch query's persisted listing is degraded or failed, so the watch sets and the candidate set may be incomplete                                                                            |
| `pg-desk-focus-rank-degraded`             | `sum(pg_desk_focus_rank_degraded_inputs{input=~"unparseable_due\|status_category_absent"})`                                                                                                                                                                                                                                                                                                                   | `> 0`     | `30m` | a tracker format change is silently degrading the rank (`unparseable_due` or `status_category_absent`); `age_fallback`, `unblocks_unavailable` and `unmapped_priority` are standing conditions, dashboard-only |
| `pg-desk-focus-consumer-lag`              | `(max(pg_desk_consumer_lag{type="issue",consumer="pg-router"}) unless on() (sum(increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0) unless on() (max_over_time(pg_router_producer_load_backoff[10m]) > 0)) and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`                                                                                                       | `> 500`   | `30m` | the focus role's `issue.changed` consumer (`pg-router`; other registered issue consumers, such as a leftover scratch consumer, are ignored) is over 500 changes behind                                         |

Host-load backoff decisions (every rule that waits on a pg-router poll). pg-router skips every producer tick while host load is above its backoff threshold (`pg_router_producer_load_backoff`, see the pg-router interfaces), so no poll, no feed read, no heartbeat and no retry runs and age- or lag-based signals grow with nothing failed. The decision per rule, with `B` = `max_over_time(pg_router_producer_load_backoff[10m]) > 0` (an absent gauge exempts nothing):

- `pg-desk-focus-consumer-lag`: exempt (`unless on() (B)`): the issue consumer cursor advances only when the issue change feed is polled. Lag still over 500 after the window alerts after `for: 30m`.
- `pg-desk-pr-annotation-consumer-lag`: exempt (`unless on() (B)` before the router-pause guard): the cursor advances only when the `desk-pr-annotations` query is polled.
- `pg-desk-focus-pending-beads-age`: exempt (`unless on() (B)` after the lane-mode gate): the decider mints a bead only when a change event reaches it, and events come from polls. A decider that is unbound or failing still alerts once polls resume.
- `pg-desk-ingest-failed-old`: exempt, with the orphan-read-lag shape (the per-backend series is replaced by a label-less `0` during the window, so the exemption is never NoData under `noDataState: Alerting`): the age counts from the first failure and a retry runs only inside a poll. A really stuck entry is hidden for at most the backoff plus 10 minutes and then alerts after `for: 10m`, because it fails its retries once polls resume.
- `pg-desk-sync-stale`: exempt (`unless on() (B)` before the router-pause guard): the `desk-heartbeat` trigger is a polled query, so the snapshot stops refreshing.
- `pg-desk-sources-stale`: exempt (same as `pg-desk-sync-stale`): every source is refreshed by a producer poll.
- Not changed, as their signals do not depend on a poll: `pg-desk-watched-source-not-observed` (24 hour bound), the failure-count rules, `pg-desk-pr-hydrate-dead-man` and the sweep rules.

Current assignment. `pg-desk-focus-consumer-lag`, `pg-desk-focus-pending-beads-age`, `pg-desk-ingest-failed-old`, `pg-desk-issue-orphan-read-lag` and `pg-desk-sources-stale` wait on the `desk-issue-changes` poll (its issue-feed read, retry, orphan read and source ages) or on the `issue-decider` dispatch, so each carries the requirement-blocked accrual form (`A` in place of `B`, in the same shape) and not the gauge form. `pg-desk-sync-stale` (role `desk-heartbeat`, no level requirement) and `pg-desk-pr-annotation-consumer-lag` (consumed by `pr-change`, whose sources are always polled) keep the gauge form until the gate is removed. The Jira consumer alert `pg-conn-jira-consumer-stuck` takes the accrual form for the same reason (the `pg-desk` feed consumer is read and acknowledged inside the issue poll), and `pg-router-listener-oldest-pending` exempts the role `issue-decider` while its accrual is present, because a held listener keeps its already-enqueued event pending by design.

Two exemption forms exist, and which one a rule carries depends on whether the gate is on:

- **Gauge form** (`unless on() (B)` above): while the backoff gate is on, a rule that waits on a router poll **MUST** carry it. The gate may be disabled by configuration (threshold 0 or less), and then the gauge is a constant 0 and the gauge form exempts nothing.
- **Requirement-blocked accrual form**: where a source can be held by a role's level requirement, the rule **MUST** carry an exemption keyed to that role, so a held (paused, not failed) source is not read as a stall. For every rule that waits on `desk-issue-changes` the role is `issue-decider`, whose `cpu >= OK` requirement holds that source. With `A` = `sum(increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0`, the form is `unless on() (A)`, and in the orphan-read-lag shape both branches that carry `B` take `A` instead, so the exemption never turns into NoData. Once the gate is gone only this accrual form exists.

Each exempted rule has promtool cases under `alerting/tests/` for a backoff-grown signal that stays quiet and a signal that fires once the window has passed. The backoff itself is reported once by `pg-router-producer-load-backoff`.

`pg-desk-focus-pending-beads-age` is suppressed while the lane mode is not `apply`: its expression ends\nin `and on() (pg_desk_pr_lane_mode{mode="apply"} == 1)`, so with the lane in `off` or `plan` mode, or with\nno lane-mode series at all, the whole result is empty and the rule stays Normal. In those modes nothing\nmints a focus bead by design, and `pg-desk doctor` keeps reporting the unminted selections.\n\nThe lag threshold of `pg-desk-focus-consumer-lag` is provisional: the design does not fix it, and
the operator checkpoint sets the final budget from the decider cost it measures. Decider failures
are not covered by a rule here: they reach `pg_router_failures_total{role="<focus role>"}`, which the
existing `pg-router-failure-rate` rule already watches.

### PR lane outcome alerts

Eight Grafana rules in `packages/pg-desk/alerting/rules.yaml` read OUTCOMES, never "the
process ran" (the outage of 2026-10-19 read `sync_errors: 0` throughout). Each is a `warning` with
`noDataState: OK` and `execErrState: Error`; query A is the instant expression below, B reduces it
with `last`, C is a `gt` threshold. Every rule ends with the router-pause guard of `pg-desk-sync-stale`,
so none fires while the pg-router `router` resource is at `PAUSED`. None of these uids is registered with the
alert probe yet; registration starts at the start of the first apply period (P6), and until then a
deferred-registration allowlist names them.

| uid                               | signal                                                                                                                                       | threshold  | for   | meaning                                                                                                                                                                                                                      |
| --------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------- | ---------- | ----- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pg-desk-pr-never-hydrated`       | `pg_desk_pr_unhydrated`, or its absence while `pg_desk_liveness` is `1`                                                                      | `> 0`      | `30m` | the lane is not hydrating the PRs it lists, or the store cannot answer                                                                                                                                                       |
| `pg-desk-pr-residual-after-apply` | `pg_desk_pr_lane_residual_oldest_age_seconds{mode="apply"}`                                                                                  | `> 3600`   | `15m` | a PR still has an action in its plan after apply (read in `apply` mode only: in `plan` mode a residual is non-zero by design)                                                                                                |
| `pg-desk-pr-stale-anchor`         | `pg_desk_pr_stale_anchor_oldest_age_seconds`, only while the lane mode is `apply`                                                            | `> 3600`   | `10m` | an anchor stays open on a PR the store shows merged or closed, longer than the apply pass                                                                                                                                    |
| `pg-desk-pr-anchor-hydration-old` | `pg_desk_pr_open_anchor_oldest_hydration_age_seconds`, only while the lane mode is `apply`                                                   | `> 604800` | `30m` | a PR with an open anchor was last hydrated over 7 days ago (provisional, set from the measured cadence at the plan checkpoint)                                                                                               |
| `pg-desk-pr-lane-hard-failure`    | `increase(pg_desk_pr_lane_runs_total{class=~"unauthenticated\|decide_failed"}[10m])`, or a series that first appears above `0`               | `> 0`      | `0s`  | credentials are gone, or the decider itself failed: any increase fires at once                                                                                                                                               |
| `pg-desk-pr-lane-failure-rate`    | `increase(pg_desk_pr_lane_runs_total{class!~"unauthenticated\|decide_failed"}[1h])` by stage and class                                       | `> 5`      | `15m` | the other failure classes, including `transient` (the only sign that a delivery failed every router attempt), keep recurring                                                                                                 |
| `pg-desk-pr-hydration-failing`    | `increase(pg_desk_hydration_failures_total{type="pr"}[30m])` over 5, or `pg_desk_repeated_degraded_entities{type="pr"}` above `0`            | `> 0`      | `15m` | PR hydrations fail or degrade repeatedly                                                                                                                                                                                     |
| `pg-desk-issue-hydration-failing` | `increase(pg_desk_hydration_failures_total{type="issue"}[30m])` over 5, or `pg_desk_repeated_degraded_entities{type="issue"}` above `0`      | `> 0`      | `15m` | issue hydrations fail or degrade repeatedly                                                                                                                                                                                  |
| `pg-desk-pr-hydrate-dead-man`     | `pr-change` dispatches (`pg_router_throughput_total{role="pr-change"}`) in an hour with no increase of `pg_desk_hydrations_total{type="pr"}` | `> 0`      | `15m` | the role is dispatched but its hydrate stage never ran (silent while the hydration counter has fewer than 50 samples in the hour, i.e. pg-desk was sampled too sparsely, as after host sleep; an absent counter still fires) |

`pg-desk-pr-hydrate-dead-man` counts `pr-change` dispatches as throughput, and an own-origin skip (see
`pr-change.md` of `phillipgreenii-nix-agent-support · docs/behavior/pg-decider`, "Own-origin deliveries are skipped") is a
dispatch without a hydration. That is safe today because each skip follows a run that hydrated the PR
(the decider's own write is made by such a run); it stops being true if a deployment ever skips
deliveries no run preceded. The 50-sample coverage floor assumes the 60 s pg-desk scrape interval of the deployment
(50 of 60 scrapes in the hour); change it together with that interval.

`pg-desk-pr-annotation-consumer-lag` (`max(pg_desk_consumer_lag{type="pr",consumer="annotations:pr-lane"})`,
`> 50` for `30m`, a `warning` with `noDataState: OK`) is the health rule of the PR annotation feed (see
[`annotation-items.md`](annotation-items.md)). The pg-router source alerts catch a failing
`desk-pr-annotations` query but read an empty `[]` poll as success, so a stuck feed shows only as lag.
The feed advances its cursor past the rows it scanned, so the lag stays near `0` however many pr rows are
hydrations. Unlike the outcome rules it is suppressed while a pg-router host-load backoff was set in the last 10 minutes (the feed is not polled) and while the pg-router `router` resource is at `PAUSED`, because the
query does not run then and lag grows on purpose. The threshold is provisional.

The two stale-anchor rules read the store's links, not the tracker and not the daemon, and are gated on
`pg_desk_pr_lane_mode{mode="apply"} == 1` (`and on() (...)`): in `plan` mode no anchor is closed, and an
absent mode gauge drops the result. The decisions metric `pg_decider_decisions_total` has a dashboard
panel and NO alert: it exists so an operator can see what the decider is doing over time.

Tests. The contract check `alert-contract-c8` runs the cases under `alerting/tests/` against the real
native rule file with `promtool test rules`: each rule has a firing and a healthy case, the primary rule its
four states and the replay of 2026-10-19, and the residual rule a case showing it ignores `mode="plan"`
series. The Go models in `internal/alertrules` pin the expression text, `for` and the router-pause guard
of every outcome rule. A catalog test
(`internal/httpapi`) asserts that every `pg_desk_` and `pg_decider_` metric a rule names is emitted by a
real scrape of a schema-2 store and, for the lane-run, decisions and residual series, after a run is
recorded the way the composed command records it.

### PR lane remaining alerts

One more Grafana rule of the same file follows the outcome rules' shape (`noDataState: OK`, query A the
instant expression below, B reducing with `last`, C a `gt` threshold, the router-pause guard of
`pg-desk-sync-stale` at the end of every expression) and has a firing, a healthy and an empty-input case
under `alerting/tests/` (plus a hidden-but-still-open quiet case). Its uid is registered with the alert probe as an exempt rule.

| uid                             | severity | signal                                                                                                                                                   | threshold | for   | meaning                                                                                                                                                                                                      |
| ------------------------------- | -------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- | --------- | ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `pg-desk-pr-hidden-open-anchor` | `info`   | `pg_desk_pr_open_anchors_hidden_finished`, the hidden PRs that are merged or closed and still have an open anchor, counted from the store at scrape time | `> 0`     | `30m` | the decider runs the closure rule for a hidden PR once it is merged or closed, so its anchor should have closed; a hidden PR that is still open keeps its anchor by design and is not counted (low severity) |

The former `pg-desk-pr-lookup-ceiling` warning was retired with the decider's `work_items_ceiling`
(pg2-eclw3j.9): with no ceiling there is nothing to approach, and `pg_desk_pr_lane_lookup_items` stays as a
figure to look at. Its uid is in the delete-only file, so a Grafana that still holds the rule drops it.

The tracked-set rule and the
no-watched-PRs rule read the connector daemon's metrics and live in the connector's alert file
(`packages/pg-connector/alerting/github/rules.yaml`); the no-watched-PRs rule reads
`pg_desk_pr_open_anchors` from this service.

## Invariants

- **INV-SERVE-1.** <!-- uuid: 49037238-ded6-4367-a15a-d4e2308dffda --> `pg_desk_pr_lane_mode` MUST be emitted with a value on every scrape (`1` on the configured mode, `0` on
  the other two), and `pg_desk_pr_unhydrated` with its oldest-age companion MUST be emitted with a value
  whenever the store read succeeds on a store at schema 2 (`0` for an empty set), and MUST have no series,
  never `0`, when the store read fails or the store is not at schema 2.
- **INV-SERVE-2.** <!-- uuid: c6c54f9d-a0fb-4544-b613-5c3fffdbd7db --> The persisted lane families (`pg_desk_pr_lane_runs_total`, `pg_desk_pr_lane_skips_total`, `pg_decider_decisions_total`, the two
  residual gauges, `pg_desk_pr_marked_inactive_total` and the two lookup gauges) MUST be emitted with a value,
  `0` before any run, on every scrape of a store at schema 2, and MUST have no series when the store is not at
  schema 2 or the read fails. The residual gauges' `mode` label MUST be the lane-level mode, which follows the
  configured `pr_lane.mode`.

- **INV-SERVE-3.** <!-- uuid: 7c3e5a91-2f4b-4d8e-9b06-1a5d7e2c4f38 --> The rule `pg-desk-focus-pending-beads-age` MUST NOT fire while `pg_desk_pr_lane_mode` does not read `1` on
  `apply` (the lane in `off` or `plan` mode, or the gauge absent), and MUST fire as before once it does.
- **INV-SERVE-4.** <!-- uuid: 8ab8ae5c-3ef1-41ef-be6d-fed60758d532 --> `pg_desk_pr_open_anchors`, `pg_desk_pr_open_anchors_hidden`, `pg_desk_pr_open_anchors_hidden_finished`, `pg_desk_pr_stale_anchors`, `pg_desk_pr_stale_anchor_oldest_age_seconds` and `pg_desk_pr_open_anchor_oldest_hydration_age_seconds` MUST be derived from the store's links and PR rows, MUST be emitted with a value (`0` when none) whenever the store read succeeds on a store at schema 2, and MUST have no series, never `0`, when the read fails or the store is not at schema 2. A hidden PR MUST be counted only in `pg_desk_pr_open_anchors_hidden` and, when the store shows it merged or closed, `pg_desk_pr_open_anchors_hidden_finished`.
- **INV-SERVE-5.** <!-- uuid: 22ef8d46-9ab4-41fe-add0-fc0a25772a75 --> Every outcome rule of "PR lane outcome alerts" MUST read a metric a rule test can exercise, MUST NOT fire while the pg-router `router` resource is at `PAUSED`, and MUST have `noDataState: OK`. The residual rule MUST read `mode="apply"` series only, and the two stale-anchor rules MUST NOT fire while `pg_desk_pr_lane_mode` does not read `1` on `apply`.
- **INV-SERVE-6.** <!-- uuid: 09f2a732-be1b-4cc1-aa2d-cda84cf764ba --> `pg-desk-pr-lane-hard-failure` MUST fire on any increase of `pg_desk_pr_lane_runs_total` for class `unauthenticated` or `decide_failed`, with no `for` hold, including the first event of a series that appears already above `0`.
- **INV-SERVE-7.** <!-- uuid: 66d3ee48-e0c9-4da4-a2dc-f515dc67258a --> `pg-desk-sweep-bound-violated` and `pg-desk-watch-listing-degraded` MUST read the issue and thread series only; a `pr` series MUST NOT make either fire.

- **INV-SERVE-8.** <!-- uuid: e631222d-73f7-46fb-a5ca-c4e9283812ee --> `pg_desk_ingest_failed` and `pg_desk_ingest_failed_oldest_age_seconds` MUST be derived from the failed-ingest table at every scrape, MUST be emitted with a value (`0` for an empty table) for every configured owning backend instance and every instance holding entries, and MUST have no series, never `0`, when the read fails or the store is not at schema 2. `pg-desk-ingest-failed-old` MUST fire while the oldest entry of a backend is older than `1800` seconds, MUST clear when the table empties, MUST NOT fire on an empty table, MUST have `noDataState: Alerting` guarded by `pg_desk_liveness` so that it is quiet while pg-desk is down, and its uid MUST be registered with the router probe.

- **INV-SERVE-9.** <!-- uuid: dbe9eda8-edc6-479a-8c83-1e327fe54450 --> `pg_desk_watched_source_observed_age_seconds` and `pg_desk_issue_unflagged_members` MUST be derived from the store at every scrape, MUST be emitted with a value for every configured owning backend instance and every beads instance named by `watch.issue.backends` (`0` when nothing is recorded), and MUST have no series when the read fails or the store is not at schema 2. `pg-desk-watched-source-not-observed` MUST fire while the oldest observation of a backend is older than one day and `pg-desk-issue-unflagged-members` while its count is non-zero across two consecutive polls; each MUST clear afterwards, MUST have `noDataState: Alerting` guarded by `pg_desk_liveness`, and its uid MUST be registered with the router probe. A member pg-desk does not hold MUST NOT be counted, and a query whose baseline has been open under one day MUST be excluded from the count.

## Out of scope (Phase 9, narrowed by Phase 10)

The primary port (`9818`) and the removal of the temporary soak board are the Phase 11 flip.
`sync_error` is no longer stored or served (the sync stage was deleted, packet P9a-2, and the store no longer reads the column). Any payload field this dashboard
could eventually carry from cross-referencing is Phase 13.
