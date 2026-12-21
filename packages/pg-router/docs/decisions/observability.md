# Observability — pg-router decision docs

Realization decisions about **how** the core's observability output leaves the process. The behavior
side — that the core declares a **metric catalog**, that a monitoring sink pulls or pushes a declared
subset of it, that the concrete backend is the sink's own deployment binding, and that an observer
reads the sink and never the core — is `INV-OBS-1` and `INTF-MON` in pg-router's
[behavior docs](../behavior/interfaces.md).

### `DEC-OBS-1` — OTel is the default emission transport for metrics only, and logs stay JSONL <!-- uuid: 339efa84-34df-46e2-8554-48aea2ed1320 -->

**Decided.** Metrics are emitted over **OTel** by default; **logs are written as JSONL**. Traces are a
later concern and no transport is chosen for them yet.

**Why these two and why they are separate.** OTel is picked as a **neutral standard rather than a
backend**: it commits the core to an emission format that every mainstream metrics store already
consumes, so choosing a store stays a deployment decision and `GOAL-MIN-1` holds — the core gains no
knowledge of any concrete monitoring tool. Logs are deliberately **not** carried over the same
transport: a log line's value is that it survives when the metrics pipeline is the thing that broke,
and JSONL on a stream needs nothing to be running to be readable afterwards. Coupling the two would
make an outage in the metrics path also an outage in the record of it.

**Why this is not behavior.** Substituting either name preserves every stated behavior: the catalog
still has a declared shape, a sink still declares its mode and subset, the observer still reads the
sink. Only the encoding changes, which is the substitution test's answer. What survives the
substitution — the catalog's shape, who reads what, and that the backend is a deployment binding —
stays in the behavior set.

**Not decided here.** The concrete metrics backend and log store are the sink's own binding
(`INTF-MON`), not this entry's, and the catalog's membership is stated in `INTF-MON` because an
enumerated catalog belongs to the interface that carries it.

### `DEC-OBS-2` — per-participant history widens the existing activity ring; in-flight status is read, not newly tracked <!-- uuid: 84a80f2d-4b3f-4c12-8d58-f1760d137039 -->

**Decided.** `INV-OBS-2`'s per-participant recent-history and in-flight signal (pg-router's TUI
drill-down) is realized by **widening the existing single, pool-wide activity ring** (a `Participant`
field added to `internal/activity.Entry`) rather than standing up a second, per-participant ring
alongside it; and by **exposing state the dispatch/produce path already tracks internally** rather
than adding new bookkeeping to derive "in flight."

**Why one ring, widened, and not a second ring.** The call sites that already append a ring entry for
a handler outcome (`eventqueue.Observer.OnAccept`/`OnDeclined`) already receive the listener id as a
parameter — the identity was being discarded, not missing. Threading it into the appended `Entry`
needed no new plumbing. A second, per-participant ring would duplicate the first ring's own
retention/eviction/thread-safety machinery (already covered by its own test suite) for every
participant, and would need its own, separately-argued bound — a decision this approach avoids
entirely by reusing the one already-bounded, already-tested ring and filtering on read. The accepted
trade-off, stated plainly: a single shared ring bounds every participant's combined history together,
so a very active participant can in principle push a quiet one's entries out of the retained window
before a reader asks — acceptable here because this is inspection, not a correctness- or
delivery-relevant record (`INV-OBS-2`'s own "inspection only" clause), so `INV-PREC-1` does not apply.

**Why the in-flight signal is read, not re-derived.** A listener's outstanding-offer window is already
tracked, per listener id, by `eventqueue.Queue`'s own `inFlight` index — set the moment an offer is
minted and cleared the moment it settles, spanning the real duration of the listener's `Offer` call
however long that call actually runs (`INV-CONC-1`'s "one outstanding offer per handler"). Making this
visible needed only a new read-only accessor over already-mutated state, not a new tracked fact. A
pull source's fetch has no equivalent existing index (a source's `Query.Run` call was not observed by
anything before or after it ran), so that side **does** add a small new observer, bracketing the call
the same way `discover.SourceFailureObserver` already brackets a failed attempt — the smallest
addition that makes the already-happening event visible, not a parallel tracking mechanism.

**Across a restart (amended 2026-10-14, bead `pg2-x3zkb`).** Reading the offer window means a daemon
that has just started reads 0 until it has made an offer, even for a role whose session an earlier
daemon left running (ADR 0085). The signal is **not** pre-set from restored queue state: a restored head
may be merely queued, and the gauge would then hide an idle role. The daemon instead makes its first
dispatch pass before its first producer tick (`DEC-EVENT-5`), so a surviving role reads 1 from that
pass and 0 only for the boot and the `postStartup` hooks (a scrape that lands before the daemon has
built its queue reads no series at all, `DEC-EVENT-5`); before it, the first producer tick, which
polls every source, stood in front of the re-offer (268.6 s on 2026-10-12, of which boot was 6.25 s).

**Not decided here.** The exact history-window size (how many entries a drill-down shows) and the
exact new `Entry.Outcome` vocabulary a source-side pass may report (`"produced"`, `"source_failed"`)
are implementation detail with no behavioral consequence — substituting either preserves everything
`INV-OBS-2` states — and are documented at the call site, not restated here.

### `DEC-OBS-3` — a budget-stop handler error is counted with `reason` and `role` labels; pool/limit detail stays in the event text <!-- uuid: 852019c2-9f9f-41f6-92ff-f71838a8df0b -->

**Decided** (operator ruling, Phillip, 2026-09-30; bead `pg2-irowq`). `INV-FAIL-1` said post-accept
outcomes are the handler's own and the core does not classify or count them. That is amended by one
narrow exception: a handler error whose text begins with the **budget-stop sentinel**
(`session budget exceeded`, `interfaces.md`) is counted by the core under the existing
`handler-error` failure class with `reason="budget-exceeded"`, and every `handler-error` series now
carries a `role` label.

**Why.** 72 budget stops (worker and review roles) were indistinguishable from unrelated failures
in one recurring alert; the operator asked for errors to carry enough context to respond. The core
already receives the handler's error text through the synchronous dispatch reply, so this adds no
status callback and no new stream: `INV-FAIL-1`'s "no per-run status stream" and "never re-offers"
clauses still hold.

**Bounds.** `role` is config-bounded (one value per configured role). `pool`, `limit`, `used`,
`cap`, `bead`, `session`, `elapsed` are NOT labels (unbounded or high-cardinality); they live in the
error text and the handler's eventlog `hard_stop` record only. Matching is on the leading
substring because the core cannot test error identity across the process boundary; the substring is
therefore a documented contract (`interfaces.md`, "Budget-stop sentinel"). The alert rules split by
this `reason` (`alerting/rules.yaml`).

**Amended** (bead `pg2-u2yub`, extracted from the `pg2-68005` triager follow-ups). A `handler-error`
from an **escalation-triage role** (role name contains `triage`, the handler's own convention) is
counted with `reason="triager-failure"` instead, and that reason wins over `budget-exceeded`. Why:
a triager's dispatch failures (including a triager that cannot observe an item's completion) are
unrelated to worker/review health, yet shared the residual `pg-router-failure-rate` series and
fired it. The residual rule now excludes `triager-failure`; a separate rule
(`pg-router-triager-failures`) keeps those failures visible under their own series and `role` label.
Same bounds as above: the reason is a fixed constant and `role` stays config-bounded. This is a
classification of an error the core already receives, not a status stream, so `INV-FAIL-1`'s
other clauses are unchanged.

**Amended** (operator ruling, Phillip, 2026-10-05, option C; bead `pg2-fy2pm`). A `handler-error`
whose text carries the **upstream-killed sentinel** (`scriptout:` with `signal: killed`, or with
`deadline exceeded after` as amended by `pg2-gp50o` below; `interfaces.md`) is counted with
`reason="upstream-killed"`. Precedence is
`triager-failure`, then `budget-exceeded`, then `upstream-killed`. Why: the connector's 30s exec
timeout SIGKILLs a slow `gh` call; those kills are transient GitHub slowness that the 30-minute PR
sweep heals (21 of 22 failed dispatches were followed by an ok dispatch of the same PR), yet each one
paged `pg-router-failure-rate`. Both substrings are required because bare `signal: killed` also
matches an out-of-memory kill of any worker or agent session, which MUST keep paging individually.
The residual rule now excludes `upstream-killed`; a separate rule (`pg-router-upstream-killed`,
registered in `pg-router-probe`) pages when a role records **10 or more** such errors in a 30-minute
window (`sum by (role) (increase(...[30m])) >= 10`, `for: 0m` because the window already encodes
"sustained"). Of the three bursts observed 2026-10-03/04, only the 14-in-20-minute one pages (7 in 22
minutes and 3 in about 33 do not). Isolated kills stay visible in the metric
(`pg_router_failures_total{reason="upstream-killed"}`), not as a page. **Accepted limitation:** a
brand-new series does not count its first increment, so the first kill after a pg-router restart is
not counted and 10 kills on a fresh series read as 9 (the 11th pages); the series is not
pre-initialized because the core does not know the role set. **Not covered:** a slow-GitHub failure
that lacks the sentinel (for example `error connecting to api.github.com`) and whose text does not
read as class unavailable (see the `upstream-unavailable` amendment below) keeps paging the residual
rule individually. Same bounds as above: the reason is a fixed constant and `role` stays
config-bounded.

**Amended** (PR lane refactor, packet P3b2). The 30-minute PR sweep named above no longer exists.
A killed upstream call is now healed by the router's bounded re-run (a role's
`max_dispatch_retries`, only inside the event's retry window) or by the next change event for the
same entity. The rule's expression, threshold and exclusion are unchanged (design call V6-6: no
scoped exclusion for the PR role); only the text that named the sweep, the rule description and the
comments, was rewritten.

**Clarified** (bead `pg2-gp50o`, the second triage of the desk-pr failure series; scope-preserving,
not a new ruling). The same connector exec-timeout event can read `deadline exceeded after <elapsed>
(limit <limit>) in op=...` ending in `context deadline exceeded` instead of `signal: killed`,
depending on what the killed child reported (2 of 28 desk-pr deadline failures logged from
2026-10-07 to 2026-10-14, both a `gh pr view` call). Those slipped past the sentinel and paged the residual
rule although they are the very kill option C excludes. The sentinel is therefore `scriptout:` with
`signal: killed` OR `deadline exceeded after`; `scriptout:` stays mandatory, so the out-of-memory
reasoning above is unchanged and the `error connecting to api.github.com` exclusion above still
stands.

**Amended** (operator ruling, Phillip, 2026-10-14; bead `pg2-e0imq`, from the `pg2-291qr` triage).
A `handler-error` whose text carries the **usage-limit sentinel** (`session ended on a usage limit
or API outage`, `interfaces.md`) is counted with `reason="usage-limit"`. Precedence is
`triager-failure`, then `budget-exceeded`, then `upstream-killed`, then `usage-limit`. Why: the
account hit its individual spend limit in three consecutive 5-hour windows (2026-10-13 22:00Z to
2026-10-14 08:30Z), and each window ended eleven drain sessions without claiming their bead; the
handler returned an error for each, which the core counted as a plain `handler-error` and so fired
`pg-router-failure-rate` once per window (`pg2-28t19`, `pg2-291qr`, and a third episode). An
external limit or an API outage is not a defect of this system. The operator ruled that such a
session MUST NOT count as a strike (the handler's own rule) and MUST be reported under its own reason
so that class stops paging. The residual rule now excludes `usage-limit`. **No sustained-burst rule
is added**, unlike `upstream-killed` and like `at-capacity`: the operator also ruled to live with
the spend-limit windows, so a burst rule would only recreate the pages this removes. The count stays
visible as `pg_router_failures_total{class="handler-error",reason="usage-limit"}`. The substring is
matched by the core and emitted by the handler from two separate Go modules, so each side pins the
literal in its own test. Same bounds as above: the reason is a fixed constant and `role` stays
config-bounded.

**Amended** (agent decision, reversible, the operator may overturn it; bead `pg2-8o8x9d`, from the
`pg2-hk1sn` triage, option c). A `handler-error` that `internal/transient` classifies as class
`unavailable` (the test `orchestrator.classifyTransient` delegates to, which decides a router re-run: the
error text carries `unavailable`, and does not read as killed or deadline, which that classifier
checks first) is counted with `reason="upstream-unavailable"`. Precedence is `triager-failure`, then
`budget-exceeded`, then `upstream-killed`, then `usage-limit`, then `upstream-unavailable`. Why:
`DEC-RETRY-2` counts every failed attempt as a `handler-error`, so a failure the router re-runs and
that then succeeds still paged `pg-router-failure-rate` (2026-10-26/27: 32 failed `pr-change`
attempts on 19 PRs in about 25 hours, of which 25 were tracker lookups unavailable, 4 hydration
degraded and 3 connector daemon not reachable; 15 of the 19 PRs later succeeded). The residual rule now excludes
`upstream-unavailable`. **No burst rule of its own**, like `usage-limit`: a sustained PR-lane failure
still pages through `pg-desk-pr-lane-failure-rate` (above 5 failing runs per stage and class per
hour, held 15 minutes), which is not registered with `pg-router-probe` until P6, so until then it
reaches the operator as a Grafana desktop alert only. The count stays visible as
`pg_router_failures_total{class="handler-error",reason="upstream-unavailable"}`. **Now covered:**
tracker-lookup unavailability, hydration degraded and connector daemon not reachable. **Still
pages the residual rule:** a handler error whose text does not read as class unavailable (a bare
`signal: killed` or `exit -1`, a deadline, a deterministic non-zero exit, no reason at all) and a
busy `connector-unavailable` decline. **Accepted limitation:** the core sets the reason per
attempt and cannot tell a re-run attempt from the last one, so a final failed attempt (an event
whose retry window has passed) is excluded as well; those lost deliveries are visible only through
the lane rule and the outcome alerts. Same bounds as above: the reason is a fixed constant and `role`
stays config-bounded.

**Amended** (agent decision, reversible, the operator may overturn it; bead `pg2-f1d4mk`, from the
`pg2-21lxtd` triage; completes the `pg2-8o8x9d` decision, `pg2-hk1sn` option c). The residual rule
also excludes `reason="dispatch-retry"`. Why: the router counts each retry of a transient failure
twice. The failed attempt is counted as `class="handler-error"` with `reason="upstream-unavailable"`
(excluded above), and the re-run hand-back to the queue is counted as `class="declined"` with
`reason="dispatch-retry"` (`DEC-RETRY-2`), which was NOT excluded, so a retried-and-recovered failure
still paged (2026-10-28: five `pr-change` failures between 12:16Z and 12:29Z, each recovered on its
first re-run, five series of each kind, and the second one fired the alert). The reason is attached
only by that hand-back, so no other declined reason is clipped: a `command-busy` or
`capacity-unknown` decline keeps paging. **No burst rule of its own**, like `upstream-unavailable`: a
sustained PR-lane failure still pages through `pg-desk-pr-lane-failure-rate`. The count stays visible
as `pg_router_failures_total{class="declined",reason="dispatch-retry"}`. **Accepted limitation:** the
reason is set per hand-back, so a hand-back for a failure that is not class `unavailable` (a `killed`
or `deadline` failure the router also re-runs) is excluded as well; the failed attempt of such a
failure keeps its own disposition (`upstream-killed` when it carries the sentinel, otherwise it pages the
residual rule). Same bounds as
above: the reason is a fixed constant and `role` stays config-bounded.

**Amended** (operator ruling A, Phillip, 2026-10-05; bead `pg2-vn4jb`). The budget-stop rule
(`pg-router-budget-stops`) is **repeat-only**: it pages when a role records **2 or more**
`reason="budget-exceeded"` handler errors in a 1-hour window
(`sum by (role) (increase(...[1h])) >= 2`, `for: 0m` because the window already encodes
"repeated"). One stop in an hour is benign contention and **MUST NOT** page; the `pg2-68005`
shape (the same beads re-failing 2-3 times per hour per role) pages. Repeats page through
`pg-router-budget-stops`, **not** through `pg-router-failure-rate` (the residual still excludes
`budget-exceeded`). Why `for: 0m`: a `for: 10m` hold on a 1-hour window would suppress pairs 51 to
59 minutes apart and delay the rest for no benefit. The old rule (`rate(...[10m]) > 0`, `for: 10m`)
never paged an isolated stop in the replayed model (the rate stays above 0 for just under 10 minutes, shorter than the
hold) but also missed a repeat 25 minutes apart, because each stop's hold ended before the next
began; the replayed model is `internal/alertrules/budget_stops_test.go`. Cardinality is unchanged
(`role` only; per-bead+role detection and a launch-timeout reason were **not** chosen, and the
orphaned-session-budget gap stays with `pg2-3j76b`). **Accepted limitation:** a brand-new series
does not count its first increment, so the first budget stop for a role after a pg-router restart
is not counted and two stops on a fresh series read as 1 (the 3rd pages); the series is not
pre-initialized because the core does not know the role set. Singles stay visible in the metric
(`pg_router_failures_total{reason="budget-exceeded"}`).

**Amended** (docket `pg2-2qyyh.5`, `INV-ICD-21` item 4: a failed decider run with no later change).
The router now exposes the per-event series that item needs: `pg_router_dispatch_failed_total{type,role}`
(the instrument is registered as `pg_router_dispatch_failed`; the Prometheus exporter appends `_total`).
It counts a dispatch **once, when it ends failed**: a handler error that is not re-run (the role's
`max_dispatch_retries` spent, a deterministic failure, or the event's window closed) and a panic
recovered from a listener's offer; a transient attempt that is re-run is counted only by
`pg_router_dispatch_retries_total`. A failure for which the router enqueued a redrive (ADR 0121,
`max_redrives`) is not counted either: it counts under `pg_router_dispatch_redrives_total{role,class}`,
and only the last generation's terminal failure counts here. `pg_router_failures_total` is **unchanged** (same labels, still
one count per failed attempt), and `type` is added to no existing series. The rule
`pg-router-event-dispatch-failed` pages on `sum by (type, role) (increase(pg_router_dispatch_failed_total{type="issue.changed"}[1h])) >= 1`
held 5 minutes. **Accepted limitation:** the counter has no per-entity label, so the rule cannot tell
whether the issue changed since the failure; its description names that approximation. A brand-new
series does not count its first increment (`increase()` takes it as the baseline), so the first
failure of a role after a restart is not counted. The rule is registered with `pg-router-probe`; its
model test is `internal/alertrules/event_dispatch_failed_test.go` and its promtool cases are
`alerting/tests/pg-router-event-dispatch-failed.test.yaml`.

**Added** (bead `pg2-87pjb1`): `pg-router-pr-dispatch-failed` pages (warning, `for: 10m`) on
`sum by (type, role) (increase(pg_router_dispatch_failed_total{type="pr.changed"}[1h])) >= 3`, a
terminal `pr.changed` dispatch failure after retries. It is deliberately NOT registered with
`pg-router-probe` at first (as `pg-router-triager-failures` is not; the note is in the probe's
`registeredRuleUIDs` comment), so a firing instance files no bead until it is added there. Tests:
`internal/alertrules/pr_dispatch_failed_test.go` and
`alerting/tests/pg-router-pr-dispatch-failed.test.yaml`. Action: check the pg-decider
work-item lookup backend (beads dolt health) and host load.

A dispatch that ended on a refused work-item lookup (the connector refused the PR number as not matching the lookup's pattern; nothing was written and no retry can clear it) is its own outcome:
the router counts it in `pg_router_dispatch_refused_total{type,role}` and not in
`pg_router_dispatch_failed_total`, so it never feeds this alert nor the issue.changed one
(operator ruling, Phillip, 2026-12-14: "D1: yes", stop counting a refused lookup as a failed pr-change dispatch).

### `DEC-OBS-4` — a source is persistently failing when it has not succeeded for max(3 x its period, 30m); a pause is not a failure <!-- uuid: 91571075-a2d2-4e39-8e31-4ce6e7f020c9 -->

**Decided** (operator approval, Phillip, 2026-10-05; bead `pg2-tv11a`). The core exports two gauges per
pull source, `source_last_success_timestamp` and `source_expected_interval` (`interfaces.md`,
`INTF-MON`'s catalog), and the `pg-router-source-persistent-failure` alert
(`alerting/rules.yaml`) fires when `time() - last_success` exceeds
`clamp_min(3 x expected_interval, 1800s)` for 5 minutes. **Amended 2026-10-12** (see "Host sleep"
below): the core exports a third gauge, `source_last_success_age`, measured on its own monotonic clock,
and the alert compares that with the threshold instead of `time() - last_success`.

**Why.** `source_failures` is a counter, so the only rule it supports
(`pg-router-source-failure-rate`: any failure for 10m) cannot tell a source that is down from one that
hit a transient upstream 502/504 storm with a success always intervening: it had 19 Alerting
transitions on 2026-10-05 alone, every one a transient `pr-team` storm (worst 30m window about 11
failures in about 30 ticks), too noisy to escalate. Real outages (the 2026-09-28 bd outage; the
2026-10-01/02 GraphQL rate-limit-reserve episode; `thread-me`'s 2026-10-01 run of six consecutive
failed 30m ticks) leave a source silent far longer than 3 periods. That earlier rule stays as the
early signal and is not escalated.

**Amendment, 2026-10-08 (operator ruling, Phillip: "non-zero failure rate is too tight").**
`pg-router-source-failure-rate` no longer fires on any failure. It now alerts on the failure ratio
over 1h: `increase(source_failures[1h]) / increase(source_duration_seconds_count[1h]) > 0.5`, with at
least 3 failures in that hour, sustained for 15m (title: `pg-router event source failure ratio is
high (by source)`). The denominator counts every attempt that ran to its own end, success or failure
(DEC-OBS-8), so the quotient is a true ratio. A 7-day backtest on live data: the old rule was
active in 7 sources (576 five-minute steps for `pr-team` alone); the new one in 2 (`pr-team` 183
steps, `review-source` 1). The rule's uid, `noDataState: OK`, and severity are unchanged.

**Amendment, 2026-10-29 (operator ruling, Phillip, bead `pg2-bbz1v`: "(b), except a warning level alert
should happen").** A backend's deliberate reserve-guard back-off (error text "below the configured
reserve") is not a producer failure. `OnSourceFailure` counts it on `source_backoff`
(`pg_router_source_backoff_total{source}`) and NOT on `source_failures`, so it feeds neither
`pg-router-source-failure-rate` nor `pg-router-source-persistent-failure`. It has its own
warning-severity rule, `pg-router-source-backoff`: `sum by (source) (increase(...[1h])) >= 3`, sustained
for 30m, `noDataState: OK`. Other rate-limited failures (quota exhausted, claude spend limit) are still
failures.

**Threshold.** `max(3 x period, 30m)`: three missed periods, with a 30-minute floor so a fast source
(10s to 1m) needs a genuine half-hour outage. The comparison is strict, and `for: 5m` is added on top.
Known boundary: for a 30-minute source (threshold 90m) whose observed tick spacing is about 35m, two
consecutive failed ticks followed by a success put the last success about 99m old, so that case does
reach Alerting briefly; the approved factor is kept and this is recorded rather than tuned away.

**A pause is not a failure.** While an unmet level requirement blocks a source or the log-size limit halts the polled
emitters, the pass is skipped and **advances** the last-success time like a success. Without this, a
60-minute pg-router pause or log-limit halt would fire the rule for every pull source at once. A
**failed** pass never advances it. Which sources are exported: enabled, non-excluded **pull**
sources that have a period (a threshold or manual source with no explicit `expected_interval` has no
cadence to alert against); none for disabled, excluded or push sources.

**Restart semantics (amended, bead `pg2-yagdb2`).** The last-success time is persisted in the state dir
(`source-last-success.json`) and restored on start, so a restart continues the age instead of re-seeding
it: it neither hides a source that was already failing nor delays its alert by a further threshold. A
source with no persisted success starts at **process start**, not zero. The alert rule is unchanged.

**No-data.** The series exist from daemon start, so the rule keeps `noDataState: OK`: absence means
the daemon (or its metrics endpoint) is down, which `pg-router-liveness-down` covers.

**Host sleep (amendment, 2026-10-12; bead `pg2-ez292`; implements that bead's recommended option (d),
no separate operator ruling is recorded for it).** The silence the alert measures is **awake time**, not
wall-clock time. The paragraphs above cover a pause (a paused pass advances last-success), a restart
(the clock resets) and no data (the daemon is down); none covered a host that sleeps. The original
rule computed the silence in Prometheus as `time() - last_success`, a wall-clock difference, while the
router counts awake time: it paces a pull source on Go's monotonic clock (`cadenceDue`), and on macOS
that clock does not advance while the host sleeps, so after a wake a slow source is next due only once
the rest of its period has passed in awake time (up to 30 minutes for a 30-minute source, up to an hour
for a 60-minute one). Prometheus and Grafana run on the same laptop and resume at the same wake, so
their first evaluations after a sleep longer than a source's threshold saw a last-success older than
`max(3 x period, 30m)` for every slow source, and the rule fired five minutes later for each source
that had not yet ticked. On 2026-10-12 that was six sources within 16 seconds and six escalated beads,
each costing a triager session, every one of which cleared on its own.

The core now exports a third gauge per pull source, `source_last_success_age` (`interfaces.md`,
`INTF-MON`'s catalog): the seconds since that source's last success or deliberate pause, computed by the
core when the gauge is read, as the elapsed time since a stored last-success time that keeps Go's
monotonic reading. The alert compares it with the same `clamp_min(3 x expected_interval, 1800s)` for the
same 5 minutes, so "persistently failing" now means three periods (and at least 30 minutes) of **awake**
time without a success. `source_last_success_timestamp` is kept unchanged, as the wall-clock record of
when a success happened and for dashboards; the alert no longer reads it. Polling does not change.

- A host sleep adds nothing to the age, so it neither fires the rule nor hides a real outage: a source
  that is genuinely failing alerts after the same awake time as before, later on the wall clock by exactly
  the length of the sleep (`TestHostSleepDelaysButDoesNotHideARealOutage`).
- A dark wake (a few seconds of CPU about every 15 minutes with the lid closed) counts as awake time, as
  it does for the router's own cadence.
- A pause still resets the age and a failure still does not. A restart continues it from the persisted success
  (see Restart semantics above); a restored time is measured on the wall clock until the next success.
- No-data is unchanged, with one transition effect: a router build that predates the gauge exports no age
  series, so the rule reads as no data (OK) until the new build runs. It is not firing then, and it is
  not protecting either.

Alternatives considered (the bead's own list). (a) A wall-clock due check in the router would fix the
cause, but a dark wake would then also start passes that the next sleep freezes or fails, adding to
`source_failures` and to `pg-router-source-failure-rate`. (b) Marking sources due on a full-wake signal
needs a push path from the power watcher. (c) Requiring a share of the expected scrapes in a trailing
window masks a real outage that starts during or just after a sleep, for up to 90 minutes. (e) Accepting
the false positives costs up to six triager sessions per long sleep. (d) leaves polling and the router's
behaviour at a wake untouched.

**Evidence.** The rule is modelled and replayed in `internal/alertrules/source_persistent_failure_test.go`
against per-tick outcomes extracted from the daemon's stderr log (`testdata/source_ticks.txt`; the
log records only failed ticks, so successes are inferred, and the header there states the rule). The
2026-10-12 sleep is replayed there too, from the daemon's queue log and the host's wake/sleep log
(`pg-router-probe-tick`: 28,505 s of wall clock but 1,767 s of awake time between two ticks of a 1,800 s
period): the retired wall-clock expression fires on it at 16:35:01Z (the observed alert started at
16:36:00Z), the age does not. Registration of this rule with `pg-router-probe` is a separate,
deployment-side change.

### `DEC-OBS-5` — `role` labels every delivery-side failure class, throughput and dispatch latency; latency buckets span seconds to hours <!-- uuid: c26b6639-0970-4ce9-b42c-a40579df041f -->

**Decided** (operator request, Phillip, 2026-10-05; bead `pg2-nimab`). `role` (the listener id, which
is the configured role name) is now recorded on `failures` for **all three** delivery-side classes
(`declined` and `dispatch-failure` join `handler-error`, `DEC-OBS-3`), on `throughput` (per `type`
and `role`), and on `dispatch-latency` (per `outcome` and `role`). `INTF-MON`'s catalog states the
shapes. `INV-OBS-1`'s "exactly two delivery-side classes" is unchanged: this adds a label
dimension, never a class (the precedent is the `reason` label added to `declined` under the
metrics-catalog growth of bead `pg2-j4uwg`).

**Why.** One starved or slow role was invisible: the per-lane problems the operator was chasing
(a role bound to a type that stops draining, a slow handler) averaged away across roles. The call
sites already knew the role (`OnDeclined` and `OnAccept` received the listener id and discarded it
"for interface symmetry"); the dispatch-failure signal gained it by carrying the failing listener
through the queue's signal fan-out.

**Bounds.** Same reasoning as `DEC-OBS-3`: `role` is config-bounded, one value per configured role
(14 roles x 17 latency series), so the cardinality cost is fixed by configuration, not by event
traffic. No other identifier (event id, session, bead) becomes a label. Existing labels are
unchanged, including the inconsistent names other metrics use for the same concept (`listener` on
requirement-drops, `participant` on requirement-blocked, `pgrouter_role` on the session runner's metrics); unifying them is a
possible follow-up, not part of this decision (settled in `DEC-OBS-7`).

**Latency buckets.** Latency is measured from the event's enqueue instant through the handler's
synchronous run, so the old 1 ms to 5 s boundaries left every real sample in the overflow bucket.
The boundaries are now 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000, 120000, 300000, 600000,
1200000, 1800000 and 3600000 ms; the overflow bucket covers a re-offered event older than an hour.
While old and new `le` sets coexist in one rate window, quantiles are skewed for that window.

### `DEC-OBS-6` — dispatch latency carries a bounded entity `type` label <!-- uuid: 8ba393ee-8e17-4a2d-b623-6e92336ac6c7 -->

**Decided** (operator ruling D10, Phillip, 2026-10-05, design `2026-10-05-fast-per-type-change-check-design.md`
Q9; bead `pg2-sve9v`, follow-up to `pg2-nimab`). The `dispatch-latency` histogram gains a `type`
label, so the wait of one entity's change events (`pr.changed` and its siblings) can be read as a
standing metric. Its labels are now `outcome`, `role` and `type`. `INTF-MON`'s catalog states the
shape; `INV-OBS-1` is unchanged (a label dimension, never a class).

**Value.** The entity type: the event type's segment before the first `.` (`pr.changed` -> `pr`,
`pr.reconcile` -> `pr`, `issue.changed` -> `issue`); an event type with no `.` is its own value. The
per-verb type stays available, unreduced, on `throughput`'s own `type` label, so the two metrics'
`type` labels are deliberately different grains.

**Bounds.** Cardinality is fixed by configuration, never by traffic or ids. Event types are
config-bounded (the core rejects a type no binding declares), reducing to the entity prefix
collapses the per-verb types into one value per entity, and a value that is not a short
(at most 32 bytes) lowercase identifier (`[a-z][a-z0-9_-]*`), such as an empty type, a leading `.` or a
type restored from an older config, maps to the single fallback value `other` instead of minting a
new series. No event id, session or bead becomes a label.

**Dashboards and alerts.** Adding a label to a histogram does not break a selector or aggregation
that does not match on it: the observed consumers (the pg-router dashboard's p50/p95 panels)
aggregate with `sum by (le)`. A query that groups by `outcome` or `role` alone is likewise
unaffected; only a rule that expects exactly one series per (`outcome`, `role`) would change.

### `DEC-OBS-7` — a listener's id is labelled `role` on every pg-router metric that carries one; `participant` and `pgrouter_role` keep their names <!-- uuid: 38fa463e-63b0-44d3-b3a7-26e8c4519934 -->

**Decided** (bead `pg2-q1dcc`, follow-up to `pg2-nimab` and `DEC-OBS-5`, which left the naming
inconsistency open). Four label names overlapped: `role`, `listener`, `participant`, `pgrouter_role`.
They are not four spellings of one concept, so only one is unified:

- `pg_router_requirement_drops` (the successor of the retired gate-drop counter) carries `role`. Its value is the listener id, the same value
  `role` carries on `failures`, `throughput` and `dispatch-latency` (`DEC-OBS-3`, `DEC-OBS-5`), so
  a listener-scoped metric now uses one label name. The observed consumers are none: no dashboard,
  alert rule or query in any workspace repo references the retired gate-drop counter, so the rename breaks
  nothing known. Series recorded before the change keep `listener`; a query that wants both
  spellings during the overlap can match either.
- `pg_router_requirement_blocked` keeps `participant`. Its value is any registry participant a requirement
  stopped, including a polled event **source** as well as a listener, so it is the wider concept
  and `role` would mislabel the source rows.
- The session runner's `pgrouter_role` keeps its name. It is not emitted by pg-router: it is a
  session label (`pgrouter.role`, allowlisted onto the session runner's metrics and exported with an
  underscore) that identifies the pg-router role a session was launched for, and the session
  runner's dashboards select on it.
  Renaming it would break those dashboards and join expressions for no gain in clarity.

**Bounds.** Unchanged: `role` is config-bounded (`DEC-OBS-5`). The rename swaps a label key; it adds
no series.

### `DEC-OBS-8` — a router-shutdown cancellation is not a source failure; a timeout kill is its own reason; each attempt is timed and counted in flight <!-- uuid: 4bcd8655-b8ba-4c1c-9610-590c71bd6e24 -->

**Decided** (bead `pg2-zdowv`, from the 2026-10-07 router health review). Four changes to how a pull
source's attempt is observed:

- **A failed attempt while the router's own context is cancelled is not a source failure.**
  `discover.runAndEnqueue` checks `ctx.Err()` after a failed `Query.Run`. If the context is
  cancelled, the cancellation (a restart or shutdown killing the producer tick's child) is
  propagated as the pass's own error, exactly as a cancelled backoff wait already was. It is **not**
  passed to `OnSourceFailure`, not recorded in `ProduceReport.SourceErrors` or `Failure`, and does
  not log a source WARN (`runOneTick` logs the interrupted tick at INFO). On 2026-10-06, 21
  `context canceled` and 4 bare `signal: killed` failures were the router's own ticks cancelled at
  restart, and counted as source failures beside 67 genuine timeout kills. Because the check is on the
  router's context and not on the error text, it is exact: no error string can make a real failure
  disappear.
- **`reason="timeout"` is added to `source_failures`**, taken out of `interrupted`. It matches
  `signal: killed`, `context deadline exceeded` and `errors.Is(DeadlineExceeded)`, and is checked
  before the generic `scriptout: unavailable` wrapper (a backend that reports its own timeout as
  unavailable is still a timeout). `interrupted` remains for a `context canceled` reported from
  inside the backend's own process tree when the router's context is live. Rate-limit and
  unauthenticated are still checked first. A bare SIGKILL from some other cause (an OOM kill) also
  lands in `timeout`; the timeout kill is the only source of SIGKILLs known here, and the
  `elapsed` on the WARN (below) disambiguates.
- **`pg_router_source_duration_seconds{source}`** (histogram) is fed by a new
  `SourceFailureObserver.OnSourceAttemptStart/OnSourceAttemptEnd(source, elapsed, shutdown)` pair
  bracketing each attempt; **`pg_router_source_inflight_children{source}`** (gauge) is the same
  pair's balance, seeded to 0 for every period-bearing pull source. The duration is recorded per
  attempt (a retry is its own sample), for success and failure alike, and skipped for a
  shutdown-cut attempt. The pair rides the existing failure-observer seam, not
  `SourceActivityObserver`, because that interface's single orchestrator slot belongs to the activity
  ring and the metrics emitter already holds this one.
- **The producer-tick `source failed` WARN carries `elapsed` (the give-up attempt's run time),
  `attempts`, `argv` (the source's command line, `query.ArgvOf`) and `load1` (host 1-minute load
  average, `/proc/loadavg` or `sysctl vm.loadavg`)**. Elapsed and argv ride on `discover.FailureInfo`.
  The load lookup runs only on this failure path.
- **A host-load backoff is observed as one cause, not as per-source failure** (2026-11-12: about 50
  minutes of load1 50 to 130 against a threshold of 50 skipped every producer tick and the
  per-source persistent-failure rule filed about 24 escalated beads). `runOneTick` reports each tick's
  decision to the metrics emitter (`OnProducerTick`), which exports `pg_router_producer_load_backoff`
  (gauge, 1 while the last tick was skipped) and `pg_router_producer_ticks_skipped_total`. Choice
  between resetting the per-source age on a skipped tick and excluding sources in the rule: the rule
  excludes. The age is left growing, so the per-source view still shows the real starvation;
  `pg-router-source-persistent-failure` carries `unless on() (max_over_time(pg_router_producer_load_backoff[10m]) > 0)`;
  and `pg-router-producer-load-backoff` (gauge average above 0.7 over 30 minutes, `for: 5m`) is the one
  alert for a sustained backoff, registered with pg-router-probe in the deployment repo. The 0.7 average
  (not a plain `== 1`) is deliberate: the real episode skipped 47 to 60 of every 60 ticks, so the gauge
  flaps.
- **The host-load backoff gate is replaced by per-role level requirements** (2026-12-08, addendum to
  the 2026-11-12 entry above, which stands as written). Measured that day: the gate skipped 2,686
  producer ticks (the longest run 253 ticks, about 42 minutes), left `pr-changes` and
  `desk-pr-annotations` unpolled for 20 to 37 minutes, and put the PR lane queue wait at a median of
  1,016 s and a p90 of 1,673 s, because the gate skips every pull source and every timer and exempts
  none. The operator ruled (Phillip, 2026-12-08): "round up for the gates. ie use load 88 instead of
  44." and "triagers should not have a cpu limit on them." The deployment therefore turns the gate
  off (a threshold of 0 or less disables it, and `pg_router_producer_load_backoff` then reads a
  constant 0) and gates the one slow source, `desk-issue-changes` (13 s average, p95 35.5 s), through
  a level requirement: its only consuming role, `issue-decider`, requires `cpu >= OK`. A source whose
  consuming role has an unmet level requirement is not polled and counts as paused, not failed, and
  the role accrues `pg_router_requirement_blocked_seconds_total`. While the gate is on, a rule that
  waits on a router poll **MUST** carry the gauge exemption; where a source can be held by a role's
  level requirement, the rule **MUST** carry the requirement-blocked accrual exemption keyed to that
  role (`issue-decider` for rules that wait on `desk-issue-changes`). Once the gate is gone only the
  accrual form exists.
- **The host-load backoff gate was removed** (2026-12-08, follow-up to the two entries above, which
  stand as written). Stage A had turned the gate off and replaced it with the per-role level
  requirement, and the operator ruled (Phillip, 2026-12-08): "stage B is not a week later. at most a
  couple hours." The gate, its environment variable and module option, both gauges
  (`pg_router_producer_load_backoff`, `pg_router_producer_ticks_skipped_total`), the tick observer,
  the `pg-router-producer-load-backoff` alert and every gauge exemption clause in other rules are gone;
  the alert's uid sits in the `deleteRules` block so a deployed copy is deleted. Only the
  requirement-blocked accrual exemption remains. `Load1` stays: the `source failed` WARN still carries
  `load1`.

**Bounds.** `source` is config-bounded; the new `reason` value is a fixed constant. The gauge and
histogram add one series per source (the histogram 14 buckets). No argv, load or elapsed becomes a
label; they live in the log line only.

**Dashboards and alerts.** The observed consumers are `pg-router-source-failure-rate` and
`pg-router-source-persistent-failure` (both `sum by (source)`, reason aggregated away, so the new
reason and the removal of shutdown cancellations need no rule change) and the pg-router dashboard's
source-failures panel in `phillipgreenii-nix-support-apps` (`sum by (source) (rate(...))`, likewise
unaffected). No query anywhere in the workspace repos matches `reason="interrupted"`. A shutdown
cancellation stops counting as a failure, which is the intent, and the persistent-failure alert is
unaffected (a cancelled attempt never advanced the last-success gauge either).

**Not decided here.** An alert on a source child stuck in flight, or on the duration histogram's
tail, is a possible follow-up; no rule is added by this entry.

### `DEC-OBS-9` — queue wait and run time are separate metrics, the event log and queue log carry the timeline, and compaction keeps a bounded history <!-- uuid: 5b0f0d5c-7a63-4d3e-9c37-2f6a1e8b9d41 -->

**Decided** (router health review, 2026-10-07; bead `pg2-n7da9`, follow-up to `pg2-nimab` and
`DEC-OBS-5`). The dispatch-latency histogram measures from the event's enqueue to the handler's
return, so a one-at-a-time lane (`INV-CONC-1`) with a deep queue reads as a slow handler. An analysis of
the desk-pr lane found about 98.7 percent of its latency was queue wait, and nothing could show it per
event. Four changes make the split computable from live data:

- **Start instant at in-flight.** The queue stamps the instant an offer becomes in-flight (the
  moment `INV-CONC-1`'s one-outstanding-offer slot is taken). Wait is that instant minus the event's
  enqueue instant (`Event.At`, the origin dispatch latency always used); run is the settle instant
  minus it. A pass settles with a fresh clock reading, so a batched `Dispatch` does not report a zero
  run. The pair is delivered to an optional observer extension fired right after `OnAccept`, so existing
  observers are untouched. `INV-CONC-1` is unchanged: this only reads the slot.
- **Metrics.** `queue_wait` and `run` (histograms), `queue_oldest_age` and `listener_in_flight`
  (gauges); shapes in `INTF-MON`'s catalog. The histograms carry the **full** event type, not the
  entity prefix `DEC-OBS-6` reduces it to, because `pr.changed` and `pr.reconcile` are different
  workloads (83 percent of the desk-pr lane was reconcile). The label is bounded the same way
  (lowercase identifier, at most 64 bytes, at most 64 distinct values, the rest `other`). The old
  histogram is **kept and marked deprecated**: the pg-router dashboard's p50 and p95 panels (in
  `phillipgreenii-nix-support-apps`) still query it by `sum by (le)`, so replacing it would blank them.
  Remove it once those panels move to the new pair.
- **`events.jsonl` dispatch rows** gain `event_type`, `change` (the event id, which for a change-driven
  event is `<entity id>@<seq>`, so two changes to one entity differ; `bead` is the entity alone),
  `enqueued_at`, `started_at` (RFC 3339, UTC) and `duration_ms` (whole milliseconds of handler run).
  They are additive: every key a row already carried is unchanged, and a zero instant is omitted
  rather than written as year one. The same fields appear on the `run-role` row and on a transiently
  failed attempt that is handed back for retry.
- **Retried attempts are not warnings** (bead `pg2-974a9m`). A queue-driven dispatch row also carries
  `attempt` (1-based) and `will_retry`. A failed attempt that is handed back for a re-run
  (`will_retry=true`) is logged at INFO, both on the event log and on the process log; WARN is kept
  for a failure with no retry left (`will_retry=false`). The `error` field is present on both. The
  failure and retry metrics are unchanged. The shutdown line "in-flight dispatch(es) did not finish
  before the drain timeout" is INFO: the cut offers are re-offered by the next daemon.
- **`queue.jsonl`** accept records carry `at` (settle) and `startedAt`, evict records carry `at` and a
  `reason` (`retired`, `all-accepted`, `reemit`). Compaction used to drop an evicted event's whole record
  set, and it runs at every start, so about three hours of history survived. It now folds each departed
  event into one `archive` record (type, enqueue instant, each accept's role and instants, eviction
  instant and reason) and keeps the newest 2048, additionally capped to one tenth of the soft log limit
  so history is the first thing a limit-driven compaction gives up and can never hold the log above
  its limits. A replay ignores `archive` records, so queue state and delivery are unchanged, and a
  binary that predates them ignores the unknown kind.

**An adopted dispatch (decided 2026-10-14, bead `pg2-x3zkb`, `DEC-EVENT-5`; the core side is built, bead
`pg2-dm6de`, and the session-backed handler's report, bead `pg2-m2x35`).** The start
instant above is the instant the offer became in-flight, which for a dispatch a restart re-offered is the
re-offer, not the dispatch's own start: on 2026-10-12 the accept record said 2,696,857 ms, 44.95 min,
for a dispatch that ran 4,459.52 s, 74.3 min, so 29.4 min of run time was recorded as queue wait. The
handler that adopts a session an earlier daemon left running reports the dispatch's original start
in an optional reply field (`startedAt`), and the core uses it, when it lies between the event's enqueue
instant and the offer's own start, as the start in the accept record's `startedAt`, in the queue-wait and
run histograms and in the `events.jsonl` row (`started_at`, `duration_ms`). The session-backed handler reports
an adopted session's launch time; a dispatch timed before that reached an installed handler was timed
from the re-offer, and the lane fixtures of 2026-10-12 and 2026-10-13 list the starts it moved. No
metric changes name, labels or buckets.

**Before the queue exists (decided 2026-10-14, bead `pg2-nzkjl`, `DEC-EVENT-5`).** Every gauge that
reads the queue (the depth gauge and its backlog sum, `queue_oldest_age`, `listener_in_flight`, `listener_pending`, `listener_oldest_pending_age`, and the
log-size, log-limit and resource-level gauges) reads it on each collect, and the daemon serves `/metrics`
before it has built the queue (the startup compaction alone took 6.03 s on 2026-10-12). A scrape in that
gap reads **no series** for them, not a zero: there is no queue to read a zero from, and a zero would say
"nothing queued, no offer outstanding" of a daemon that has not replayed its log. From the first scrape
that sees the built queue they are present as stated above, `listener_in_flight` being 0 or 1 for every
registered role. A panic in a callback would have failed that scrape (HTTP 500) and nothing else, not
crashed the daemon (`DEC-EVENT-5` has the evidence).

**Bounds.** `role` is config-bounded (`DEC-OBS-5`); `type` is bounded as above; neither adds an event
id, bead or session as a label. The oldest-age gauge is a scan of the retained events at scrape time.
`DEC-OBS-12`'s two per-listener gauges are bounded the same way (one series per registered role).

**Reading the 24h wait-versus-run table.** Group `events.jsonl` dispatch rows by `role` and
`event_type`; wait is `started_at - enqueued_at`, run is `duration_ms`. The histograms give the same
split as a rate: `sum(rate(pg_router_queue_wait_seconds_sum[1h])) by (role, type)` over the matching
`run` sum.

### `DEC-OBS-10` — a queue alert reads the lane's own state: a backlog with nothing processing it, and arrivals against completions <!-- uuid: e1c7a3f4-92b6-4d58-8a1e-6f0d3b7c2a95 -->

**Decided** (operator ruling, 2026-10-12; bead `pg2-53n39`, split out of the alert record `pg2-nz9ph`).
The `pg-router-queue-stalled` alert judged a lane by completions: depth of 10 or more for 30 minutes
with no accepted dispatch for 30 minutes, held for 30 more. A dispatch settles (and
`pg_router_throughput_total` advances) only when it ends, so any healthy dispatch of an hour or more paged
it: on 2026-10-12 the 63.7 minute `drain.pg2` dispatch did, and 4 of the last 12 drain dispatches ran that
long. The operator replaced the premise: alert when the queue is above 0 and nothing is being processed,
or when consumption stays far below generation.

- **Idle with a backlog (`pg-router-queue-stalled`).** A type pages when its depth held above 0 on every
  scrape of a 10 minute window, the role bound to it was not running a dispatch (it did not read in flight,
  `listener_in_flight`, `DEC-OBS-9`, on 6 consecutive scrapes anywhere in the window: see "Declined
  attempts" below) **and** completed none (the throughput counter did not advance in it), and that held
  for 5 minutes. The second clause exists because a role whose dispatches last seconds is in flight on
  about 3 percent of 30 second scrapes even while it drains a backlog; a dispatch that settled inside the
  window is processing. A dispatch that is running is processing however long it runs.
  The `router` resource at `PAUSED` holds every listener, and any other unmet requirement holds the listeners that name it, so the rule is suppressed from the
  first scrape of a pause until 10 minutes after it ends; a long hold is the page of the alert for a resource below best with a registration blocked. The
  depth gauge carries `type` and the in-flight gauge `role`, and the binding is configuration, so the join
  is an explicit table in the rule, one clause per role of the daemon config. The rule needs 18 of 20
  scrapes, which is also its wake grace: a laptop sleep leaves no samples and the condition cannot hold
  again until 10 minutes after the wake (`pg2-9uvm5` owns the dedicated host-awake signal; it will add one
  `unless` clause and change nothing else). The helper `role` label is dropped, so the alert keeps its
  labels and an open bead for its fingerprint keeps matching.
  A role whose dispatches the ccpool handler declined under `reason="usage-limit"` in the window is
  suppressed as well (per role, an `unless` on `increase(pg_router_failures_total{class="declined",
reason="usage-limit"}[10m])`): the account's Claude usage window is exhausted, an external limit
  (operator ruling, Phillip, 2026-10-14: "live with the spend-limit windows; do NOT request a higher
  limit"), and the roles without a `claude_5h` pace clause (review, feedback, the triagers) are declined
  rather than paused for its hours. The handler reports that decline under its own reason instead of
  `at-capacity` (a merely full pool keeps `at-capacity` and still pages), `pg-router-failure-rate` and
  `pg-router-pool-full-idle` are unaffected, and a stall that outlasts the reset pages once the declines
  have been absent for the window. This does not redefine the rule to ADD pages (operator ruling
  2026-10-27: sustained at-capacity or usage-limit declines are not backlog).
- **Declined attempts are not processing (amended 2026-10-14, bead `pg2-9nfla`).** A declined offer is in
  flight too: the queue marks the role outstanding before the offer and clears it after the offer returns,
  whatever the outcome, and a decline is decided inside the offer (the listener, then the handler's
  admission check, which reads the pool's sessions and capacity first), about two seconds. The gauge cannot
  tell it from a running dispatch. On 2026-10-13 the account's five-hour usage limit made the handler
  decline every `drain-pg2` offer from 20:54:26Z to 21:59:59Z, one every 13 seconds: nothing was accepted
  from 20:53:50Z to 22:02:39Z, 19 to 24 events waited, and about one scrape in eight landed inside a
  decline, so the 10 minute window restarted every few minutes and the condition held for about 7 of the
  69 minutes (Pending 21:44Z, Alerting 21:49Z, Normal 22:01Z). The ruling ("queue > 0 and nothing is being
  processed") makes a declined attempt idleness, so the rule asks for a dispatch that is RUNNING: the role
  in flight on 6 consecutive scrapes (`min_over_time(listener_in_flight[3m])`) at some point of the window
  (`max_over_time(...[10m:30s])`). A decline reads on a few consecutive scrapes at worst: Prometheus's own
  record of the storm has 17 runs of `listener_in_flight == 1` inside it, none longer than 2 consecutive
  scrapes (one pair), and the replay model, built from the declines in the daemon log and wider than the
  scrapes that really read 1, reads at most 4 at any of the 30 scrape phases, so 6 leaves a margin of 4
  against the record. A running dispatch reads on every scrape until it ends, and the role must still be
  quiet for the window after its last in-flight scrape, as before. A dispatch that settles inside 3 minutes is processing
  through the throughput clause. **Chosen over** keeping a declined attempt out of the gauge in the daemon
  (a new admission signal from the handler, or a second accepted-dispatch gauge: a change to the queue, the
  wire protocol and the session-backed handler), because the rule-side test passes the replay of the recorded storm
  at every scrape phase, needs no deployment of a new router, and keeps `listener_in_flight` meaning what
  `DEC-OBS-9` says. **Consequence, by the ruling:** a lane with a backlog now pages for roughly the length of
  each usage-limit or at-capacity window that declines its offers; the verification found the rule not
  noisy (one Alerting episode, none for `escalated.pg2`). If that proves unwanted, the lever is to count
  at-capacity declines as activity, which needs a new operator ruling.
- **A lane whose queue empties between a decline and the re-emit is not covered (documented limit, found
  2026-10-15, bead `pg2-u90ax`).** The "above 0 on every scrape" test is a presence test: the depth gauge
  observes only the types in the queue at scrape time, so a drained type has no series and "every scrape"
  means 18 of the window's 20. A born-expired type (`drain.pg2`) under a decline storm does not hold that:
  the first decline retires the event unaccepted and the source re-emits it on its next tick, so the
  queue holds 0 events of the type between the two. The usage-limit storm of 2026-10-14 (22:11Z to
  23:29:50Z, no `drain-pg2` dispatch running from 22:24Z) left `drain.pg2` at 1 or 2 events whenever it
  was present, and absent on 88 of the 201 scrapes from 22:00Z to 23:40Z (113 samples present, 201 - 113
  = 88). Prometheus read `count_over_time(pg_router_queue_depth{type="drain.pg2"}[10m])` as 9 at 22:30Z,
  5 at 23:00Z and 7 at 23:30Z, never the 18 the rule needs, so the lane held a standing backlog of
  beads from 22:16Z to 23:30Z (74 minutes) and `pg-router-queue-stalled` never went Pending for it, while
  `review.ready`, whose queue stayed non-empty, paged (Pending 22:31Z, Alerting 22:36Z). **The gaps are
  not lost samples.** `up` and `pg_router_listener_in_flight{role="drain-pg2"}` have 20 of 20 scrapes in
  each of those windows, `scrape_samples_scraped` is present on all 201 steps, and the 5 minute hole of
  22:52:22Z to 22:57:22Z sits between `up == 1` samples every 30 seconds: the series is absent because
  the scrape succeeded and the queue held none. The same storm re-emitted about 17 events per 10 minutes
  (`increase(enqueued_total[10m])` 16.8 to 18.9 and `increase(unconsumed_expired_total[10m])` 15.8 to 17.9 at
  22:30Z to 23:30Z). The `exporter export timeout` lines in the daemon log belong to the OTLP push path of
  traces and logs; the metrics are pulled (`cmd/pg-router/metrics_http.go`), so they do not touch this
  series. The same empty queue explains why `review.ready` paged 22 minutes 52 seconds after its last
  dispatch and not after about 10: its queue held no event from 22:09:30Z to 22:21:30Z (12 minutes), and
  the 18 scrapes were not complete until 22:30:30Z. **Chosen over** lowering the 18, because replaying
  the rule over the 7 days from 2026-10-08 (Prometheus `query_range`, 60 second steps, episodes of 5
  minutes or more) finds no setting that catches the storm without adding pages that are not this case.
  At 12 of 20 the storm's `drain.pg2` condition never holds for 5 minutes, at 10 it does so twice and
  only just (5 minutes each), at 9 it holds 5, 12 and 13 minutes and at 8 it holds 31 and 19 minutes;
  but at 9 or 8 the week gains 44 to 47 episodes of `issue.changed` (46 and 49 against 2 today) and
  several of `pr.changed` and `pr.reconcile`, and at 6 the whole set of types pages together at
  2026-10-13 23:37Z to 23:44Z, which is the sleep and restart grace the 18 provides (the grace of
  `pg2-9uvm5`). Requiring the in-flight series on 18 of 20 separately, which keeps that grace, does not
  remove the `issue.changed` additions (the 9 and 8 figures include it). An exporter that emits an
  explicit 0 would not help: 0 is the true depth between the retire and the re-emit. **Not changed:**
  the expression. The signal that does read this shape is the decline itself
  (`pg_router_failures_total{class="declined"}`, carried per `role` and `reason`, 51 to 61 per 10 minutes
  from 22:40Z to 23:30Z with nothing processed), which would count a lane that keeps offering and declining its
  events as a backlog. That redefines "queue > 0" for born-expired types, has to separate the benign
  `skipped-*` reasons from `at-capacity`, and needs its own operator ruling and replay: a separate
  bead, not a tweak to the continuity term. Until then a standing drain backlog whose queue keeps
  emptying between declines is not seen by this rule.
- **Slow growth (`pg-router-queue-slow-growth`).** A type pages when its arrivals,
  `increase(enqueued_total[6h]) - increase(unconsumed_expired_total[6h])` (see "Re-emitted events" below),
  are above 1.5 times `increase(throughput_total[6h])` (or there are arrivals and no completions series), at
  least 6 arrived, and a backlog of 5 or more did not drain once in the last hour (108 of the hour's 120
  scrapes present, which is also its wake grace), held for 30 minutes. A counter pair was chosen over
  `predict_linear` on the depth gauge, which has no series while a type is drained and has multi-hour holes
  across every laptop sleep; the counters compare the two rates directly and `increase()` is exact across a
  sleep because nothing arrives or completes while the host is asleep.
- **`enqueued`** — a new counter per `type`: events admitted to the queue. A duplicate id, a restored
  event, a refused admission and a level record are not arrivals; a fresh event that
  reuses a retired id is. The queue retires events unaccepted and the source re-emits them (2026-10-13
  00:18Z to 00:24Z: about 17 such pairs), which this counts as arrivals; the slow-growth rule nets that
  out (the next bullet).
- **Re-emitted events are not arrivals (amended 2026-10-14, bead `pg2-9nfla`).** A drain event is born
  expired, so a decline is its only attempt: the queue retires it unaccepted (`unconsumed_expired`) and the
  source re-emits it on its next tick, which `enqueued` counts as one more arrival. During the decline storm
  of 2026-10-13 (302 declines, 20:54:26Z to 21:59:59Z) the 6 hours to 22:42Z held 312 enqueues of 27
  distinct beads, at most 8 of them new, against 13 completions, a ratio of 24; the alert, which had paged
  correctly for the 14:52Z-20:52Z onset (22 distinct beads against about 6 completions, depth 22 to 35),
  would have stayed Alerting until the burst left the window (about 04:00Z the next day, plus the hour of
  `keepFiringFor`) on a lane whose distinct arrivals kept up. The depth floor does not help a lane that
  holds a standing backlog. Arrivals are now the enqueues less the events retired unconsumed over the same
  window, so a retire-and-re-emit pair nets to zero whichever path retired it (262 of the storm's 302
  retirements were the sweep, 40 a re-emit over the stale entry, so a hook on the stale-retire path alone
  would not have been enough). The counters carry no event id: a retirement that is not re-emitted nets to
  zero as well, so enqueues less retirements is the change in the backlog plus the completions and the rule
  reads "the backlog grew by more than half of what was completed", with the same ratio and floors as
  before and no change to a lane that never retires anything unaccepted (an absent retirements series reads
  as 0). An event that was retired and is not yet re-emitted reads as missing from the backlog: while a
  decline storm lasts the re-emissions trail the retirements by 13 to 16 events (enqueues less retirements
  over the recorded storm: -16 at 21:30Z, -13 at 22:00Z, the depth falling from 35 to 22) and catch up after
  it (+3 at 22:40Z). On the recorded storm that ends the condition at about 21:10Z, once the retirements run
  ahead, and the alert resolves an hour later; the verification's estimate, which counts each distinct bead
  once, would hold the condition to about 23:22Z. Net arrivals in the 6 hours to 22:42Z read 7, where the
  verification counted at most 8 new beads. **Chosen over** a depth-trend guard (the same
  quantity from the gauge, which has no series while a type is drained, holes across every sleep, and
  noise of a few events either way) and over counting an event id once in the daemon, which is the exact
  count but needs the queue to remember a retired id past its sweep (an id memory in `eventqueue`, a new
  observer hook, a router deploy, and a different meaning of `enqueued` for its other readers). **Not
  covered:** a lane that only loses events (every enqueue retired unconsumed) reads no growth here; its
  `unconsumed_expired` counter and its depth are the alarm for that.
- **Boundary between `pg-router-queue-depth-growing` and `pg-router-queue-slow-growth` (decided 2026-10-28,
  bead `pg2-24s66z`, option A: the overlap is accepted and the two rules are complementary).** The depth
  rule requires `delta(30m) > 0.25 * avg_over_time(30m)`, a ratio against the backlog, so a steady 113
  events an hour (56.5 over 30m) fires it only while the 30m average depth is under about 226 (56.5 / 0.25);
  a lane that already holds about 200 or more events does not fire it at that rate. The depth rule is the
  rule for a rise that is large against the backlog (growth from a small or empty queue, the `pg2-5sirm`
  shape; slowest growth caught is about 25 an hour). The slow-growth rule has no ratio against the backlog
  (arrivals against completions over 6h, with a floor of 5 on the depth) and is the rule that catches growth
  on a large standing backlog. Both may fire for one lane, and that is intended: they read different
  quantities (the depth gauge over 30 minutes to an hour, the counters over 6 hours). **Chosen over**
  changing the depth expression so the ratio cannot mask absolute growth, which would loosen a rule whose
  ratio term is the `pg2-7xvn8` guard against plateau noise (`pr.changed` and `pr.reconcile` hold about 52
  to 58 events with a delta near +3) and needs operator approval; no existing ruling says the depth rule is
  meant to catch a large standing backlog on its own, and `alerts.yaml` already records the gap as one to
  be addressed by a separate rule rather than by loosening this one (`pg2-nw41e`). **Pinned** by the
  promtool cases `pg-router-queue-depth-growing.test.yaml` (a standing backlog of 400 growing 113 an hour
  does not fire) and `pg-router-queue-slow-growth.test.yaml` (the same shape fires), and by
  `TestQueueRulesNameTheirBoundary` in `internal/alertrules/queue_boundary_test.go`, which requires each
  rule's description to name the other.

**Evidence.** The recorded `drain.pg2` lane of 2026-10-12, reconstructed from the queue log
(`internal/alertrules/testdata/drain_pg2_2026-10-12.txt`), replays through both rules in
`queue_stalled_test.go` and `queue_slow_growth_test.go`: the old expression pages at 18:48Z, as the alert
record says, and the new one never evaluates true during the dispatch, nor anywhere else on the recorded
day; the slow-growth rule pages for the 12:00Z to 19:40Z case (11 arrivals, 5 completions). All eleven
hand-offs of that day took 0 to 150 seconds (the last, 23:03:11Z to 23:03:43Z, 32), so the 10 minute window is
four times the worst of them. No stretch of the day is idle. A lane rebuilt from accept records alone shows 30
idle minutes with about 20 events queued (23:03:11Z to 23:33:06Z) that this rule would page, but they never
happened: an accept record carries the start of the offer it settles, and a daemon restart re-times it. The
dispatch went in flight at 23:03:43Z and ran 74 minutes; the daemon restarted at 23:28:05Z and left its session
working (ADR 0085), the new daemon re-offered the event at 23:33:06Z, and the accept written at 00:18:03Z says
the dispatch began then (corrected 2026-10-14, bead `pg2-g8gnv`, found by `pg2-b1srv`). The gauge Prometheus
recorded reads 1 until the restart, 0 on the 8 scrapes of 23:28:53Z to 23:32:57Z (the new process holds no offer
until its first dispatch pass; the host load average was above 100) and 1 again from 23:33:25Z, so the rule,
which needs the role quiet for 10 minutes and then 5 more, stays silent: the real series runs through the real
expression in a `promtool` case, and the replay holds at every scrape phase. After a restart this short only
the 10 minute in-flight window protects the rule: the `up` and depth series stayed continuous (one 68 second
gap), so the presence guard does not wait for fresh scrapes the way it does after a sleep. A hole would need to
run about 12 minutes to page (the condition holds from 10 minutes after the last in-flight scrape until a run
of 6 scrapes completes 3 minutes after the re-offer, and `for` is 5). `pg2-x3zkb` answered the two questions
this left (`DEC-EVENT-5`, 2026-10-14): the daemon now makes its first dispatch pass before its first producer
tick, which on 2026-10-12 had stood in front of the re-offer, so a hole shrinks to the boot and the
`postStartup` hooks (the 268.6 s of that restart held 6.25 s of boot); and the handler that adopts a surviving
session is to report the dispatch's original start (decided; the core side is built, the session-backed handler's
report is not yet). The rule's expression needs no
change for either. The recorded
`pr.changed` buildup of 2026-09-30 pages as two idle-with-backlog stretches the old rule could not see, and
the absorbed `issue.changed` surge of 2026-10-01 pages nothing. The usage-limit decline storm of 2026-10-13
(`testdata/drain_pg2_2026-10-13.txt`: the queue log and the daemon log, 302 recorded declines) holds the
stalled condition on every evaluation from 21:05Z to 22:00Z at every one of the 30 scrape phases and pages from
about 21:09Z until the dispatch that went in flight at 22:00:10Z is running, where the previous in-flight test
held it for 5 of those 56 minutes in the replay (about 7 in Grafana). The same storm as Prometheus recorded
it (the real `in_flight`, `queue_depth` and `throughput_total` series, 19:30Z to 22:29Z) runs through the
real expression in a `promtool` case: the alert fires at 21:30Z and 21:55Z and is quiet at 20:40Z (a
dispatch running), 22:05Z and 22:20Z (the dispatches settling). The slow-growth rule reads 7 net arrivals
in the 6 hours to 22:42Z (the verification: at most 8 new beads of the 27) and, replayed over the storm, holds
its condition for the onset and ends it at about 21:10Z; the live counters read after the storm agree
(enqueues less retirements over 6 hours 14 to 17 against 5 to 6 completions from 20:00Z to 20:45Z, 10 or
fewer from 21:15Z, inside the counters' first 6 hours, so a cross-check and not a replay).
`alerting/tests/` runs the same expressions under `promtool`.

**Not covered, by the ruling.** A wedged session that still counts as in flight (the session runner's own
session rules, `pool-full-idle` and `needs_input`, own it); a type missing from the rule's role table; a born-expired
lane whose queue empties between a decline and the re-emit (the "A lane whose queue empties" bullet above).

### `DEC-OBS-11` — busy is one gauge, one shared rule and one status field, read from the decline kind and in-flight state only <!-- uuid: a0d43aec-3a07-4fad-be92-fe611c419b58 -->

**Decided** (operator ruling 30 of docket `pg2-12gr4`, 2026-10-21: "we should be able to see in metrics
and the tui and the cli status which roles/queries/... are busy"; bead `pg2-8ij5o`). The progress gauges
(`INV-OBS-3`) already count busy declines per role, but an operator had to read
three gauges and the in-flight gauge and combine them. Now the core says it.

- **One definition.** A role is busy while an offer to it is in flight (`listener_in_flight`) or while
  `role_busy_since_progress` is at least one; a pull source is busy while a fetch of it is in flight.
  `metrics.RoleBusy` is the single place the role rule lives, used by the metric and by the `status`
  reply, so the two cannot drift. It takes the in-flight flag and the progress counts, never a string:
  the busy count is already counted from the decline kind (`INV-OBS-3`), so the reason cannot leak in
  (`GOAL-MIN-1`). `internal/orchestrator/role_busy_test.go` pins it through a real listener and a real
  emitter, with reasons that read as every kind.
- **A query is a source.** Each `[[query]]` is a pull source under the same name (`status`'s `sources`
  and the TUI's Sources pane are the same list), so "roles, queries and sources" is two kinds, `role`
  and `source`. No separate query series exists.
- **Metric.** `pg_router_busy{kind,name}` (a gauge, 1 or 0), registered with the role-progress gauges,
  with source series for every pull source that has a period. The source reading is the same in-flight
  reader the `status` reply uses, so metric and status agree. It is not read by any alert: the busy
  alert stays the progress gauges' (`role busy a long time`).
- **Status and TUI.** Each `listeners[]` and `sources[]` row carries a required boolean `busy`, the reply
  carries an optional top-level `busy: {roles, sources}` (sorted names, both always present), and the
  text form prints a `BUSY:` section naming each busy entity and why (offer in flight, N busy declines
  since last progress, fetch in flight). The TUI decodes the same `busy` and shows ` [busy]` after a
  role's or source's health when it is busy but not processing (a processing one already shows
  ` [processing]`), plus a `Busy:` line in the drill-down.
- **Not decided here.** Whether a busy role should also age out of the busy state without progress (as
  it stands it stays busy until its next progress or a restart, exactly as the busy count does).

### `DEC-OBS-12` — per-listener pending count and oldest pending age; the per-type depth counts retained events, not backlog <!-- uuid: 6c2f9b1e-4a7d-4e83-b5c0-9d1e3a7f8264 -->

**Decided** (operator requirement, 2026-11-02, epic `pg2-u1cxx0`: an operator wants, per listener,
how many events it still owes, 0 once it has handled them all, and says "the oldest event is a better
indicator"). The per-type `queue_depth` gauge counts events the queue still **retains**: a handled
event stays until its time to live ends (only an event type listed for early eviction leaves sooner),
so on a busy weekday it climbs while every listener is caught up. It cannot show a listener falling
behind, and **MUST NOT** be read as a backlog. The same holds for the `backlog` sum. It also counts
retained events that are already expired but still owed to a listener, not only non-expired ones.

- **Definition.** An event is **pending** for listener L when it is still retained, L's `Matches`
  accepts it, and it is **not settled for L**. **Expiry plays no part**: an event with no expiry is
  born expired (its expiry defaults to its own time), and filtering on "not expired" would hide exactly
  the head-of-line backlog. This is the predicate `OldestPendingAgeByType` already uses
  (`internal/eventqueue/queue.go`).
- **Settled, not accepted.** The queue marks an entry settled for a listener when it is accepted **or**
  when a declined or failed last attempt, made past expiry, ends the offering (`e.settled`, set at the
  accept and at the last-attempt decline). Settled is a superset of accepted, and the retention, release
  and head-of-line logic all read settled, so an accepted-based count would show a ghost for an event
  whose final attempt was declined. Settled is not persisted; accepted is (replay restores it).
- **Consequences** (readers **MUST** know these):
  - An in-flight offer is neither accepted nor settled until the offer returns, so pending is at least
    the in-flight count: a listener that is normally busy shows 1 or 2 and is not stuck.
  - A handler error after accept counts as accepted (`INV-FAIL-1`), so failed work is **not** pending.
  - A decline, or a hand-back for a dispatch retry, stays pending until the single post-expiry attempt,
    then drops to 0, so a listener that declines for the whole time to live shows a sawtooth. The count
    of events that reach their time to live without the listener accepting them (`DEC-OBS-13`) closes that gap.
  - A `router` pause, an unmet requirement, a `Matches` that is not yet met, or serialize occupancy (`INV-CONC-1`) keeps events
    pending, so a pause raises every listener's count and age. `Matches` is by type today; a payload
    narrowing would flow through automatically.
  - An event no listener matches counts for nobody: only `unconsumed_expired` shows it. A disabled role
    has no listener, so no series.
  - Age is measured from the event's own stamped time, not from when the listener was bound.
  - A listener registered after `N` retained matching events reads `N` at once and decreases as it
    settles them.
  - Both are derived from the queue log, so a restart does **not** reset them (unlike the role-progress
    gauges). Settling by post-expiry decline is not persisted, so such an event is pending again after
    a restart. Before the queue exists (startup compaction) the series are absent, not zero.
- **Metrics.** `pg_router_listener_pending{role}` (a count, unit `{event}`, of the events not yet settled whose notBefore has arrived: a redrive waiting out its delay is not counted) and
  `pg_router_listener_oldest_pending_age_seconds{role}` (seconds, 0 when nothing is pending), one series
  per **registered** listener, `0` when idle. `role` is the listener id, the label
  `listener_in_flight` carries (`DEC-OBS-7`), so cardinality is bounded by configured roles (`DEC-OBS-9`
  "Bounds"). Both come from one queue pass under one lock, so they cannot disagree.
- **No alert of its own.** No rule fires on these gauges alone. Operator ruling, 2026-11-02, verbatim: "hold on alert for now.
  i don't want noise due to incorrect tuning. we might need have different values per listener." The
  per-type `queue_depth`, `backlog` and `queue_oldest_age` gauges keep their behavior; only their descriptions
  say they count retained events. Amended 2026-12-02: the existing `pg-router-queue-depth-growing` alert
  now **requires** a real backlog read from `pg_router_listener_pending`: the bound role's minimum pending
  over 30 minutes must be at least 10 (`min_over_time(...[30m]) >= 10`). It replaced an exclusion of roles whose
  pending read 0 on every scrape of 10 minutes, which never applied to a busy lane (pending blips between 1
  and 88 while the retained depth ramps by about 150 an hour on a weekday, about 800 after 5.5 hours) and so
  fired on retained depth on weekday mornings. A dead consumer stays with `pg-router-queue-stalled`.

### `DEC-OBS-13` — a per-listener counter of events whose retention ended while a matching listener never accepted them <!-- uuid: 2c0e0f2d-0b7a-4487-9c1e-e44ca1ba4138 -->

**Decided** (follow-up to `DEC-OBS-12`, which left the sawtooth of a listener that declines for the
whole time to live open; operator, 2026-11-02, verbatim: "later, we should track those which fall off
due to TTL without being processed"). `unconsumed_expired` cannot answer it: it carries a `type` label
only, and it fires only when **no** listener accepted the event, so the partial case (one listener
accepted, another never did) is not counted and a listener cannot be named.

- **Metric.** `pg_router_listener_expired_pending` (a counter, unit `{event}`; Prometheus exposes it
  as `pg_router_listener_expired_pending_total`), labels `role` (the listener id, `DEC-OBS-7`) and
  `type` (the full event type, bounded as the timing histograms are, `DEC-OBS-9` "Bounds"). No event
  id, session or bead is a label, so cardinality is bounded by configured roles times event types.
- **Counted once per (event, listener).** When an event's retention ends, the queue counts every
  listener that matches it and never **accepted** it. Retention waits for each matching listener's
  final attempt (`INV-EVT-4`), so such a listener is already settled by then: it declined its
  post-expiry attempt, or a requirement drop removed the event for it. An event is retired once, so a pair counts
  once, whether the sweep (`Expire`) or a re-emit of the same id retires it.
- **Counts nothing** when every matching listener accepted, for an event no listener matches (only
  `unconsumed_expired` shows that), and for a level record.
- **Restart.** Only the retiring process counts, at retirement. A restart replays only retained events,
  so a pair already retired is not recounted; a counter is also a process-lifetime total, so it resets
  to 0 with the process and is read with `increase()` or `rate()`.
- **Hook.** An optional queue observer extension, `ExpiredPendingObserver`, fired after `q.mu` is
  released and opt-in like the other extensions; the metrics emitter implements it.
- **No alert.** Operator ruling in the epic (`DEC-OBS-12`), unchanged: no rule reads this counter.

### `DEC-OBS-14` — blocked time and dispatch outcome are measured against resource levels, so a looser threshold can be judged from data <!-- uuid: 9262fc14-f3b2-48b6-bc5f-2504e983bb7d -->

**Decided** (operator request to measure before any threshold is loosened). `requirement_blocked` counts
poll ticks, not time, and nothing compared work that ran at a tight level with work that ran at a good one.
Two additions, both pure observation: admission (`INV-ADM-1`, `levels.Decide`) is unchanged, takes no new
lock and reads nothing from these counters.

- **`pg_router_requirement_blocked_seconds_total{role,resource,sole,steps_below}`** (counter, seconds; the
  instrument is registered as `pg_router_requirement_blocked_seconds` with no unit). While a listener or an
  emitter is held back by an unmet requirement clause, wall-clock seconds accrue to one series per unmet
  resource. `role` is the listener or emitter id (`DEC-OBS-7`), `resource` the resource of an unmet clause
  (clauses on one resource are one resource). `sole` is `true` when that resource is the only unmet one for
  the role at that moment, else `false`. `steps_below` is the distance in scale steps from the resource's
  level to the nearest level that satisfies every clause the role has on it: `1` means relaxing the clause
  by one step would clear it, so `sole="true",steps_below="1"` is the exact "a one-step looser threshold would
  have admitted this" signal. It is `1` for a two-level resource, `unknown` when no level is held or the held
  level is stale (or off the scale), and `none` when the clauses on the resource allow no level at all
  (also on a two-level resource). It is an absolute distance, not "below": the nearest allowed level can be
  on the better side of the scale (at the best level under `!= <best>` the distance is 1).
- **Accrual.** There is no pre-existing periodic evaluation (`role_paused` flips on admission passes), so the
  long-running daemon runs one, started once the queue is built and every role is registered: every 5
  seconds (`metrics.RequirementAccrualInterval`) it reads
  `Queue.BlockedRequirements` (a read-only evaluation over the same unmet clauses `levels.Decide` reports,
  via `levels.Shortfalls`) and adds the time since the previous evaluation to each series. The clock is
  reset when the loop starts, so time before the queue and its roles exist is never booked, and the
  time since the last evaluation is capped at six intervals (30 s), so a suspended host books at most
  that. Nothing is persisted, so a restart never books the same time twice; the counter
  resets to 0 with the process (read it with `increase()`). It accrues whether or not events are waiting for
  the role. An emitter is blocked only when every enabled consumer is; its series use the consumer closest to
  admitting: fewest unmet resources, then smallest total steps (an `unknown` or `none` distance counts
  as larger than any measured one), then the first registered. `run-until-idle` does not accrue.
- **`pg_router_dispatch_at_level_total{role,resource,level,outcome}`** and
  **`pg_router_dispatch_at_level_seconds_total{role,resource,level}`** (counters; seconds is handler run
  time). At each dispatch start the level of every graded-scale resource (more than two levels, a level in
  force and not stale) is snapshotted; two-level, unknown-level and stale-level resources are skipped
  (admission reads a stale level as stale, not as its last value, and so does `steps_below`). When the dispatch ends, each
  snapshotted resource gets one count under `outcome="success"` or `"failure"` and the run seconds. A dispatch
  ends failed under the same rule as `dispatch_failed`: a handler error that is not handed back for a retry.
  A retried attempt, a busy decline, a shutdown hand-back and a skipped reply are not booked, so seconds of a
  retried attempt are absent. The level is the one at dispatch start, not at the end. For an adopted
  dispatch (a handler continuing a dispatch an earlier daemon started) the snapshot is taken at THIS
  daemon's offer, while the run seconds are extended back to the earlier daemon's start; the booked
  level can therefore differ from the level the work actually began at.
- **Cardinality.** `role` and `resource` take the 64-value fold (`OTHER` after that); `level` is a scale
  level (at most the scale size, about 4); `outcome` is 2; `sole` is 2; `steps_below` is at most the largest
  scale size plus `unknown` and `none`. The per-role bound is therefore resources times levels times 2 for
  the dispatch counters and resources times 2 times about 6 for blocked seconds.
- **No alert**, as for `DEC-OBS-12`: these exist to size a threshold change.

### `DEC-OBS-15` — the settlement report is measured by failed reports, abandoned events and frontier age <!-- uuid: 68609220-04ea-4322-b031-6d11e91cabe2 -->

**Decided** (the measurement side of `DEC-ACK-1` to `DEC-ACK-4`). Three metrics:

- **`pg_router_source_settle_failures_total{query}`** (counter): a `settle` invocation that exited
  non-zero or timed out. The report is retried at the next frontier evaluation.
- **`pg_router_source_ack_abandoned_total{query,type}`** (counter): an event the hold limit abandoned
  (`INV-EVT-10`'s one exception), also logged with its event id.
- **`pg_router_source_frontier_age_seconds{query,lane}`** (gauge): the age of the oldest unsettled
  event holding a lane's frontier, 0 when nothing holds it.
- **Cardinality.** The same bound as `DEC-OBS-13`: `query` and `lane` are config- or source-bounded
  names, `type` is an event type, and no event id, session or bead is ever a label.

### `DEC-OBS-16` — a command role's side-effect calls are counted from its calls trailer, with one alert for every site that reports <!-- uuid: 5b0e5f0e-8a3c-4d51-9c1e-6f2d7a4b9e13 -->

**Decided** (the measurement side of `INV-CMA-3` and `INTF-HANDLER`'s reply outcome).

- **Wire path.** A command role's payload MAY add `"calls":[{"site","callee","reason","n"}]` to the
  last-line JSON object that carries `actions`; either key may be absent. The command handler reads it
  only from a successful dispatch's output (a failed dispatch is already counted by the failure-rate
  metrics), validates it, and returns it as `Report.Calls` (and `Report.CallRejects`). `EncodeOutcome`
  writes it next to the actions, `FromOutcome` reads it (an outcome with `calls` and no `actions` is zero
  actions plus the calls, not a verbatim verb), and the core's listener notifies the metrics emitter.
- **Metrics.** `pg_router_role_side_effect_calls_total{role,site,callee,reason}` increments by each
  entry's `n`; `pg_router_role_side_effect_rejects_total{role}` counts the entries dropped as malformed.
- **Validation** (the handler validates, and the core re-applies the reason fold and the pair bound):
  - `site` matches `^[a-z0-9][a-z0-9.-]{0,47}$`; an entry whose site does not is dropped and rejected.
  - `callee` matches `^[a-z0-9][a-z0-9._-]{0,47}$`; an entry whose callee does not is dropped and rejected.
  - `reason` is one of `ok`, `not_found`, `start_failed`, `timeout`, `cancelled`, `signal`,
    `exit_nonzero`, `refused`; any other non-empty value becomes `other`; a missing or empty reason is
    dropped and rejected.
  - `n` must be a JSON integer of at least 1; a missing, fractional, non-numeric or smaller `n` is dropped
    and rejected. Entries with the same (site, callee, reason) in one trailer are summed.
  - An entry that is not an object, or a `calls` value that is not an array, is rejected (one reject for a
    non-array `calls`); the rest of the trailer, including its `actions`, is unaffected.
  - At most 16 distinct (site, callee) pairs per role keep their own label values: the handler applies the
    bound within one trailer and the core across the daemon's lifetime, in order of first sight. Every
    later new pair reports with `site="overflow"` and `callee="overflow"`; a pair seen before the bound
    keeps its own series.
- **Alert.** `pg-router-role-side-effect-failing` (severity warning, `for: 30m`, `noDataState: OK`) fires
  per (role, site, callee) with three or more calls of a reason other than `ok` in the last hour and none
  with `ok`, unless the router is paused. Because the site is a label, any site that reports needs no new
  rule. A site that does not print the trailer stays silent: the convention is opt-in, and enforcing it is
  out of scope.
- **Daemon convention.** Long-running daemons (not pg-router command roles) use the same metric shape,
  `<tool>_side_effect_calls_total{site,callee,reason}`, and the same rule template. This is recorded as
  the convention; enforcing it for daemons is a follow-up.
- **Cardinality.** `role` is config-bounded, and `site` and `callee` are bounded by the 16-pair rule per
  role, `reason` by the closed set plus `other`.
