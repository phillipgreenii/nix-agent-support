// Package metrics emits these members of the core's declared metric catalog
// (INV-OBS-1), each named by INTF-MON, the interface that carries the catalog:
// queue depth (gauge, per type), failure rate (counter, per DELIVERY-SIDE
// failure class — see RecordFailure; the "declined" class ALSO carries a
// second, additive "reason" label — see OnDeclined's own doc, bead
// pg2-j4uwg), unconsumed-expired (counter, per
// type — the "no event misses" signal, INV-DISP-3's
// declared-but-inactive-this-run case), unknown-type-rejected (counter,
// per type — INV-DISP-3's unknown-to-the-configuration case, which that
// invariant requires be recorded to logs AND metrics), throughput (counter,
// per type — events dispatched and accepted), backlog (gauge — a scalar
// sum across all types, distinct from the per-type queue-depth gauge),
// liveness (gauge, daemon-mode only — see WithLiveness), dispatch-latency
// (the catalog's one histogram), source-failures (counter, per source —
// INV-FAIL-3's pull-source failure backoff, the metrics half of a log-only
// path), and deduped (counter, per type — INV-EVT-3's duplicate-id
// visibility). Ten members total (Task 3.3, register gaps R6/pg2-zqpxj,
// R21/pg2-00jpn, and pg2-cz31d). OTel is the default emission transport for
// metrics only (a neutral standard, not a mandated backend — GOAL-MIN-1);
// the concrete sink is a deployment binding via INTF-MON.
//
// The Emitter implements eventqueue.Observer, so the queue drives the metrics
// end to end: unconsumed-expired fires from the queue's expiry-sweep path, the
// depth and backlog gauges read the queue's live per-type depth on collect, and
// failure rate fires from the queue's Dispatch path — OnDeclined for a
// pre-accept decline, OnDispatchFailure for the queue's OTHER delivery-side
// failure class (a recovered panic from a listener's Offer, bead pg2-icm3u) —
// see RecordFailure/FailureClassDeclined/FailureClassDispatchFail. It also
// implements orchestrator.HandlerFailureObserver (structurally, without an
// import — see OnHandlerFailure's own doc), a THIRD delivery-side failure
// class fed from roleListener.Offer's own non-panic handler error return
// (bead pg2-97539 — FailureClassHandlerError), a case the queue itself never
// sees because that bridge "always reports acceptance" (ADR 0056). It also
// implements core.IngestObserver, so the core's ingest path drives
// unknown-type-rejected and deduped, and discover.SourceFailureObserver, so
// discover's pull-source retry path drives source-failures.
//
// Throughput and dispatch-latency are fed from OnAccept, via the eventID
// correlation map OnEnqueue populates — see RecordThroughput's doc for why
// (OnAccept's signature carries no event type or timing) and
// RecordDispatchLatency's doc for the outcome label's current scope
// (accepted only; other outcomes are a deferred follow-up). Liveness is fed
// from the isLive callback passed to WithLiveness, evaluated live on each
// collect.
//
// Operator scope-cut (2026-07-28): pg-router measures delivery-side failures
// ONLY. Everything post-accept (retryable / resource-limit / critical, and
// anything that would have been fed from a session-status callback) is
// permanently out of scope — that callback was itself dropped (see
// internal/core's package doc) and pg-router builds no replacement for it.
//
// This is bead pg2-hvlyj.18 (plan item 5.6), extended by pg2-f3mcb.4 (the
// delivery-side failure wiring above) and by Task 3.3 (the six new catalog
// members and the second failure class above). Its statement coverage is
// gated at >=80% by the `pg-router-go-tests` flake check (bead pg2-hvlyj.19).
//
// Reader (Task 3.6-prereq) adds the value-READ-BACK half INTF-MON's pull
// direction (`mon.read`, Task 3.6) needs: NewReadableProvider builds an OTel
// MeterProvider with a ManualReader already wired in, and Reader.Snapshot
// collects the catalog's current values from it. Emitter itself stays
// write-only — see Reader's own doc for why the read side is a sibling type
// rather than a method on Emitter.
package metrics

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/transient"
)

// Metric names (the declared catalog, INV-OBS-1; ten members, Task 3.3).
//
// Registered with underscore/legacy-safe names directly (pg2-y3u22, operator
// decision 2026-09-18), NOT OTel's usual dotted convention: Prometheus 3.x's
// UTF-8 metric-name-escaping negotiation is honored by the OTel Prometheus
// bridge (cmd/pg-router/metrics_http.go), so a dotted name like
// "pg_router.backlog" was exposed to Prometheus verbatim with the dot
// preserved instead of being translated to "pg_router_backlog" — the
// pg-router.json Grafana dashboard queries the underscore names (matching
// the established convention the retired PR tool's ops dashboard already used), so those
// panels rendered empty. Naming the instrument with underscores up front
// means Prometheus never needs to escape-negotiate a dotted name in the
// first place, regardless of which scheme the scraper offers.
const (
	MetricQueueDepth        = "pg_router_queue_depth"
	MetricFailures          = "pg_router_failures"
	MetricUnconsumedExpired = "pg_router_unconsumed_expired"
	// MetricListenerExpiredPending counts, per (role, type), events whose retention
	// ended while a listener that matches them never accepted them (DEC-OBS-13).
	MetricListenerExpiredPending = "pg_router_listener_expired_pending"
	// MetricUnknownTypeRejected counts the ingest-time condition INV-DISP-3
	// requires the core to record to logs AND metrics: an event rejected because no
	// configured binding declares its type. It is the catalog member INTF-MON names
	// for that case — INV-DISP-3's "unknown to the configuration" — so this counter
	// is what makes its "recorded to ... metrics" true. It stays distinct from
	// MetricUnconsumedExpired, which carries the OTHER case (a binding declared but
	// merely inactive this run) plus the ordinary miss.
	MetricUnknownTypeRejected = "pg_router_unknown_type_rejected"
	// MetricThroughput counts events dispatched and accepted, per type
	// (STORY-OBS-1's "tell a busy system from a stalled one"). See
	// RecordThroughput's doc for why this task builds and exposes it without
	// also wiring a live production call site.
	MetricThroughput = "pg_router_throughput"
	// MetricSkipped counts events the handler accepted and COMPLETED AS SKIPPED
	// (bead pg2-6t91v7): moot ones (bead closed, PR merged, ...) it settled on their
	// first offer without doing any work, per type, role and reason (exposed as
	// pg_router_skipped_total). It is deliberately a counter of its own and NOT part
	// of MetricThroughput: the pg-router-queue-stalled rule reads a throughput
	// increase as "something was processed", and a stream of no-op completions must
	// not make a stuck queue look like it is progressing.
	MetricSkipped = "pg_router_skipped"
	// MetricReofferedAfterShutdown counts, per role, offers handed back because the
	// run context was cancelled (the shutdown decline; exposed as
	// pg_router_events_reoffered_after_shutdown_total). Such an event is re-offered
	// by the next router by construction and the queue records no attempt history
	// to detect it later, so the hand-back is counted where it happens.
	MetricReofferedAfterShutdown = "pg_router_events_reoffered_after_shutdown"
	// MetricRoleSideEffectCalls counts the side-effect calls a command role's payload
	// reports in its last-line "calls" trailer, per role, site, callee and reason,
	// incremented by each entry's n (DEC-OBS-16; exposed as
	// pg_router_role_side_effect_calls_total). MetricRoleSideEffectRejects counts the
	// reported entries dropped as malformed, per role.
	MetricRoleSideEffectCalls   = "pg_router_role_side_effect_calls"
	MetricRoleSideEffectRejects = "pg_router_role_side_effect_rejects"
	// MetricRoleDispatchActions counts, per role and verb, the actions the
	// dispatch outcomes of finished dispatches reported (exposed as
	// pg_router_role_dispatch_actions_total{role,verb}). For a session-backed
	// role it is the per-role result count (closed, handed-back, escalated,
	// handed-to-human, no-op).
	MetricRoleDispatchActions = "pg_router_role_dispatch_actions"
	// MetricSupervisorsPerSession is, per (role, session), the supervisor count the
	// latest ended dispatch reported for the ccpool session (last write wins, never
	// removed while the router runs). Above 1 means a session was taken over while
	// an earlier supervisor may still be alive.
	MetricSupervisorsPerSession = "pg_router_supervisors_per_session"
	// MetricEnqueued counts events admitted to the queue, per type: the ARRIVAL
	// half of the arrivals-versus-completions comparison the
	// pg-router-queue-slow-growth alert makes against MetricThroughput (the
	// completion half; both are exposed as <name>_total). It is fed from OnEnqueue
	// only: a re-emit dropped as a duplicate (OnDeduped), a refused admission
	// (MetricEnqueueRejected), an event restored by a daemon restart (OnRestore)
	// and the Gate Registry's own routable records (control-plane notifications,
	// not work) are NOT arrivals. A fresh event that reuses the id of a retired one
	// IS an arrival, exactly as the queue treats it.
	MetricEnqueued = "pg_router_enqueued"
	// MetricBacklog is a scalar sum(DepthByType()) across every type — distinct
	// from the existing per-type MetricQueueDepth gauge (Task 3.3 binding
	// decision).
	MetricBacklog = "pg_router_backlog"
	// MetricQueueLogBytes is the current byte size of the durable event-queue
	// write-ahead log (<LogDir>/queue.jsonl) — events AND gates (bead pg2-8e0m6).
	// Registered only when New is given WithQueueLogSize. It rises with every
	// write and drops when the log is compacted, so a flat-lining saw-tooth is
	// healthy and a line that only climbs means compaction is not keeping up.
	MetricQueueLogBytes = "pg_router_queue_log_bytes"
	// The log-size limit's metrics (bead pg2-5d3ui; internal/eventqueue/limits.go).
	// Registered only when New is given WithLogLimitStatus.
	//
	// MetricQueueLogLimitBytes is the hard limit (max_log_bytes); MetricQueueLogPercent
	// is MetricQueueLogBytes as a percentage (0-100, may exceed 100) of it.
	MetricQueueLogLimitBytes = "pg_router_queue_log_limit_bytes"
	MetricQueueLogPercent    = "pg_router_queue_log_percent"
	// MetricEmittersHalted is 1 while polled command-source emitters are not being
	// polled (past the soft threshold after a compaction attempt, or the log is
	// unwritable), else 0. It is the soft step's whole metric surface: the soft
	// step is not a gate, so no requirement metric moves.
	MetricEmittersHalted = "pg_router_emitters_halted"
	// MetricProducerLoadBackoff is 1 while the router's LAST producer tick was
	// skipped because host load1 was above the load-backoff threshold, else 0
	// (it starts at 0). MetricProducerTicksSkipped counts those skipped ticks.
	// During a skipped tick no pull source is polled, so every source's last-success
	// age grows together; these two series let one rule name that single cause
	// (pg-router-producer-load-backoff) and let the per-source persistent-failure
	// rule stand aside while it holds.
	MetricProducerLoadBackoff  = "pg_router_producer_load_backoff"
	MetricProducerTicksSkipped = "pg_router_producer_ticks_skipped"
	// MetricLogRejecting is 1 per reason ("log_full", "log_unwritable") while the
	// log is in that state and refusing new events, else 0.
	MetricLogRejecting = "pg_router_log_rejecting"
	// MetricEnqueueRejected counts event admissions refused at Enqueue, per event
	// type and reason ("log_full" / "log_unwritable"); push and pull together
	// (eventqueue.RejectObserver).
	MetricEnqueueRejected = "pg_router_enqueue_rejected"
	// MetricDispatchRetries counts each re-run the core schedules for a
	// dispatch whose handler failed with a transient error (bead pg2-yu5y2), per
	// role and class (killed / deadline / unavailable). It is the only
	// post-accept-adjacent signal besides the handler-error class and exists so
	// a retry storm is visible; the cap on retries per event is
	// roles.MaxDispatchRetriesCap.
	MetricDispatchRetries = "pg_router_dispatch_retries"
	// MetricDispatchRedrives counts each redrive the core enqueues for an event
	// whose dispatch ended failed on a transient class (ADR 0121), per role and
	// class; bounded per original event by the role's max_redrives (hard cap 2).
	MetricDispatchRedrives = "pg_router_dispatch_redrives"
	// MetricDispatchFailed counts each dispatch that ENDED failed, per event
	// type and role: a handler error that is not re-run (orchestrator.
	// DispatchFailedObserver, so a transient attempt that is retried is NOT
	// counted) and a panic recovered from a listener's Offer (OnDispatchFailure).
	// It is the per-event series behind pg-router-event-dispatch-failed;
	// pg_router_failures_total keeps its own labels and still counts every failed
	// attempt. Both labels are bounded: type by the configured bindings, role by
	// the configured roles (DEC-OBS-5).
	MetricDispatchFailed = "pg_router_dispatch_failed"
	// MetricDispatchRefused counts each dispatch that ended on a refused
	// work-item lookup (the connector refused the entity's own parameter), per
	// event type and role. It is its own outcome: such a dispatch is NOT counted in
	// MetricDispatchFailed, so it cannot fire pg-router-pr-dispatch-failed.
	MetricDispatchRefused = "pg_router_dispatch_refused"
	// MetricLiveness reports 1 while the daemon's last tick is within its
	// liveness window, else 0. Registered ONLY when New is given WithLiveness
	// (daemon-mode only — Task 3.3 binding decision: drain-and-exit never
	// registers this observable at all, not merely never observes it true).
	MetricLiveness = "pg_router_liveness"
	// MetricBuildInfo is the running daemon's version as a constant gauge of 1
	// labelled version. It has NO unit (a unit would make the Prometheus
	// exporter append a suffix). Registered ONLY when New is given WithBuildInfo
	// (daemon-mode only), so it is an optional member outside the ten-member core
	// catalog.
	MetricBuildInfo = "pg_router_build_info"
	// MetricBindingInfo is an info metric: one constant series of value 1 per
	// configured (role, event type) binding, labelled role and
	// type. It is the only series that carries both labels, so an alert rule joins a
	// type-labelled series (pg_router_queue_depth) to the role that consumes it with
	// `* on(type) group_left(role) pg_router_binding_info`, instead of listing
	// deployment role names in rule text. The values come from the router config at
	// startup, so the series set changes only on a restart. Registered ONLY when New
	// is given WithBindings.
	MetricBindingInfo = "pg_router_binding_info"
	// MetricRolePoolInfo is an info metric: one constant series of value 1 per
	// configured ccpool-backed role, labelled role and pool (pool = the basename of
	// the role's ccpool pool directory, the value ccpool_pool_capacity carries as
	// its pool label). An alert rule joins a role-labelled series to the pool the
	// role dispatches into with `* on(role) group_left(pool) pg_router_role_pool_info`,
	// instead of listing role names or a role-to-pool naming scheme in rule text. A
	// role with no ccpool pool has no series. Registered ONLY when New is given
	// WithRolePools.
	MetricRolePoolInfo = "pg_router_role_pool_info"
	// MetricDispatchLatency is the catalog's original Histogram: the time from an
	// event's enqueue to a settling dispatch outcome, in milliseconds. See
	// RecordDispatchLatency's doc for why this task builds and exposes it
	// without also wiring a live production call site.
	//
	// DEPRECATED (bead pg2-n7da9): it is wait + run with no way to tell them
	// apart, so it cannot answer "is this listener slow, or is its queue long".
	// MetricQueueWait and MetricRun split it. It is KEPT, unchanged, because the
	// pg-router dashboard's p50/p95 panels still query it; remove it once those
	// panels move to the new pair.
	MetricDispatchLatency = "pg_router_dispatch_latency"
	// MetricQueueWait and MetricRun are the split of MetricDispatchLatency (bead
	// pg2-n7da9), in seconds, per role and FULL event type (pr.changed and
	// pr.reconcile are distinct series): MetricQueueWait is the time from the
	// event's enqueue (Event.At) to the instant the accepting listener's offer went
	// in-flight; MetricRun is that offer's own synchronous handler run. Both are fed
	// from eventqueue.TimingObserver, once per accepted dispatch (a handler that
	// returned an error still counts: the queue sees it as accepted, see
	// FailureClassHandlerError). Exposed to Prometheus as pg_router_queue_wait_seconds
	// and pg_router_run_seconds.
	MetricQueueWait = "pg_router_queue_wait"
	MetricRun       = "pg_router_run"
	// MetricQueueOldestAge is a gauge, per event type: the age in seconds of the
	// oldest retained event of that type that a bound listener has not yet settled
	// (eventqueue.Queue.OldestPendingAgeByType). The histograms learn of a wait only
	// when it ends; this shows a stuck head while it is still growing. A type with
	// nothing owed reads 0. Exposed as pg_router_queue_oldest_age_seconds.
	MetricQueueOldestAge = "pg_router_queue_oldest_age"
	// MetricListenerInFlight is a gauge, per role: 1 while the listener has an offer
	// outstanding, else 0 (eventqueue.Queue.InFlightByListener). INV-CONC-1 caps it
	// at 1; the time-average of it is the lane's utilisation. Exposed as
	// pg_router_listener_in_flight.
	MetricListenerInFlight = "pg_router_listener_in_flight"
	// MetricListenerPending is a gauge, per role: the retained events the listener
	// matches, has not settled and can be offered now
	// (eventqueue.Queue.PendingByListener; DEC-OBS-12). An event waiting out its
	// notBefore (a redrive delay) is not counted.
	// A caught-up listener reads 0 while pg_router_queue_depth still shows the
	// events it handled. Unit {event} adds no exporter suffix. No alert reads it.
	MetricListenerPending = "pg_router_listener_pending"
	// MetricListenerOldestPendingAge is a gauge, per role: the age in seconds of
	// the oldest of those pending events, 0 when none (same source and pass as
	// MetricListenerPending). Exposed as pg_router_listener_oldest_pending_age_seconds.
	MetricListenerOldestPendingAge = "pg_router_listener_oldest_pending_age"
	// MetricRoleLastProgressAge, MetricRoleUnsuccessfulSinceProgress and
	// MetricRoleBusySinceProgress are the per-role progress gauges (docket
	// pg2-12gr4.8, design section 5, rulings 30 and 31). Core counts them in
	// roleListener.Offer, where the handler error and the decline kind are in
	// hand; the "role stalled" and "role busy a long time" alerts read them.
	// The age is in seconds since the role last made progress (an accepted
	// offer with no handler error or only a routine-sentinel one), 0 while an
	// offer is in flight; the two counts are the offers since that moment that
	// ended unsuccessfully (a handler error, an exit-9 decline of kind fault) or
	// busy (an exit-9 decline of kind busy, absent or unknown). All three start
	// at daemon start, like MetricSourceLastSuccessAge.
	MetricRoleLastProgressAge = "pg_router_role_last_progress_age"
	// MetricRoleUnsuccessfulSinceProgress: see MetricRoleLastProgressAge.
	MetricRoleUnsuccessfulSinceProgress = "pg_router_role_unsuccessful_since_progress"
	// MetricRoleBusySinceProgress: see MetricRoleLastProgressAge.
	MetricRoleBusySinceProgress = "pg_router_role_busy_since_progress"
	// MetricRoleAvailable is a gauge, per enabled role: 1 while the role is
	// available (registered, started and not marked unavailable) and 0 while a
	// startup validate marked it unavailable (docket pg2-12gr4.8, design section
	// 5, ruling 31). There is no alert for it in this plan; the reason is in the
	// logs, status and the TUI. Exposed as pg_router_role_available.
	MetricRoleAvailable = "pg_router_role_available"
	// MetricSourceFailures counts a pull-source query failure, per source and
	// reason (see ClassifySourceFailure; the alert sums the reason away) —
	// the metrics half of INV-FAIL-3's "reported to logs and metrics, never a
	// silently idle pass" (register gap R21, bead pg2-00jpn). Fed by
	// OnSourceFailure, which discover.go's runAndEnqueue calls (via the
	// SourceFailureObserver seam) on every failed pull-source query attempt:
	// each one that will be retried after backoff, and the final give-up one
	// (so a fail-fast source with no retries is counted too, bead pg2-jgbnp).
	MetricSourceFailures = "pg_router_source_failures"
	// MetricSourceBackoff counts a pull-source attempt that a backend's own
	// deliberate reserve guard refused (IsSourceBackoff: the GraphQL rate-limit
	// remainder is below the configured reserve), per source (bead pg2-bbz1v,
	// operator ruling Phillip, 2026-10-29: "(b), except a warning level alert
	// should happen"). It is NOT a producer failure: OnSourceFailure routes such an
	// attempt HERE and not to MetricSourceFailures, so it never feeds
	// pg-router-source-failure-rate; the warning rule pg-router-source-backoff
	// reads this counter instead. Exposed as pg_router_source_backoff_total.
	MetricSourceBackoff = "pg_router_source_backoff"
	// MetricSourceSettleFailures counts a settle invocation of a cursor-feed
	// source that exited non-zero or timed out, per query. The report is retried
	// at the next frontier evaluation (exported as pg_router_source_settle_failures_total).
	MetricSourceSettleFailures = "pg_router_source_settle_failures"
	// MetricSourceAckAbandoned counts an event of a cursor-feed source's lane
	// abandoned by the hold limit (labelled query, type): a bounded, visible loss
	// (exported as pg_router_source_ack_abandoned_total).
	MetricSourceAckAbandoned = "pg_router_source_ack_abandoned"
	// MetricSourceFrontierAge is, per query and lane, the age in seconds of the
	// oldest unsettled event of the lane; 0 for a lane with none
	// (pg_router_source_frontier_age_seconds).
	MetricSourceFrontierAge = "pg_router_source_frontier_age"
	// MetricDeduped counts a duplicate event id the core absorbed because
	// de-duplication already covers it (INV-EVT-3, bead pg2-cz31d), per type.
	// It is a BRAND-NEW counter (not a promotion of any pre-existing field —
	// no such field exists in this repo). Fed by OnDeduped, which
	// internal/core/ingest.go's handleIngestEvent calls (via the extended
	// core.IngestObserver contract) on its existing res == eventqueue.Deduped
	// branch, alongside the Debug log that already existed there.
	MetricDeduped = "pg_router_deduped"
)

// The per-source liveness gauges (bead pg2-tv11a, DEC-OBS-4; the age gauge is
// bead pg2-ez292). They are NOT part of the ten-member INV-OBS-1 catalog's
// count; they are the three gauges INTF-MON lists after it, registered only
// when New is given WithPullSources. All are Float64 gauges in unit "s", so the
// Prometheus exposition appends "_seconds":
// pg_router_source_last_success_timestamp_seconds{source},
// pg_router_source_last_success_age_seconds{source} and
// pg_router_source_expected_interval_seconds{source}.
const (
	// MetricSourceLastSuccess is the Unix time (seconds) of the source's last
	// successful pass — or of the last deliberate pause (gate / halted
	// emitters), which is not a failure — initialised to process start. A
	// failed pass never advances it. It is a WALL-clock reading, kept for
	// dashboards and for a human reading "when"; the persistent-failure alert
	// does NOT subtract it from time() any more, because a host sleep makes that
	// difference grow while nothing is failing (see MetricSourceLastSuccessAge).
	MetricSourceLastSuccess = "pg_router_source_last_success_timestamp"
	// MetricSourceLastSuccessAge is the time, in seconds, since the same moment
	// MetricSourceLastSuccess marks, measured when the gauge is collected on the
	// router's MONOTONIC clock (see WithAwakeSince). That is the clock the
	// router's own cadence runs on (discover.cadenceDue), and it does not advance
	// while the host sleeps, so the persistent-failure alert reads "N periods of
	// awake time without a success", never wall-clock time a sleeping laptop
	// spent not running anything. A restart continues it from the persisted success time (pg2-yagdb2) rather than resetting to 0 (bead pg2-ez292,
	// DEC-OBS-4's host-sleep amendment).
	MetricSourceLastSuccessAge = "pg_router_source_last_success_age"
	// MetricSourceExpectedInterval is the source's configured period in
	// seconds, the unit the persistent-failure alert scales its threshold by.
	MetricSourceExpectedInterval = "pg_router_source_expected_interval"
)

// The per-source attempt-timing metrics (bead pg2-zdowv, DEC-OBS-8). Like the
// liveness gauges above they sit outside the INV-OBS-1 catalog's count.
const (
	// MetricSourceDuration is a histogram, in seconds (Prometheus
	// pg_router_source_duration_seconds), of how long one pull-source query
	// ATTEMPT ran, per source. It is recorded for every attempt that ran to its
	// own end, success or failure — a source killed by the 30s scriptout timeout
	// lands in the 30s bucket — and NOT for an attempt cut short by the router's
	// own shutdown.
	MetricSourceDuration = "pg_router_source_duration"
	// MetricSourceInflightChildren is a gauge, per source, of query attempts
	// (the source's child process) currently running. A source whose value
	// stays at 1 for longer than its timeout is a hung child.
	MetricSourceInflightChildren = "pg_router_source_inflight_children"
)

// FailureClassDeclined is fed from eventqueue.Observer.OnDeclined
// (eventqueue.Queue.Dispatch's Offer()==false branch): a pre-accept decline —
// a graceful "busy" decline or an unavailable self-report — the one
// delivery-side class the Observer boundary can currently tell apart from an
// outright dispatch failure (INV-FAIL-1).
const FailureClassDeclined = "declined"

// ReasonShutdown is the decline reason of a dispatch whose handler was cut short
// because the daemon is shutting down (bead pg2-bn5io). The queue keeps the event
// un-accepted and the next daemon re-offers it, so it is a hand-back and not a
// delivery failure: OnDeclined does not count it. It mirrors
// orchestrator.DeclineDetailShutdown (this package does not import orchestrator;
// cmd/pg-router's test pins the two equal).
const ReasonShutdown = "shutdown"

// FailureClassDispatchFail is the catalog's second delivery-side failure
// class (INV-OBS-1): an outright dispatch failure where pg-router could not
// hand the event over at all, distinct from a graceful pre-accept decline
// (FailureClassDeclined). Its production call site is
// eventqueue.Observer.OnDispatchFailure, fed from eventqueue.Queue.Dispatch's
// offerSafely: a panic recovered from a Listener's own Offer implementation
// is the concrete "the core could not hand the event over at all" condition
// (bead pg2-icm3u — the original Task 3.3 binding decision named "Dispatch's
// error return", a shape that never existed; this is the resolved design).
const FailureClassDispatchFail = "dispatch-failure"

// FailureClassHandlerError is the catalog's THIRD delivery-side failure
// class (bead pg2-97539): a genuine, non-panic error the registered handler
// participant itself reported through wireclient's synchronous Offer call
// (internal/orchestrator/listener.go's roleListener.Offer) — e.g. `wireclient:
// role "review" exited 1: <bead>: session exited before completing`. This is
// a DIFFERENT failure shape from FailureClassDispatchFail: that class is the
// core crashing while offering (a recovered panic, offerSafely never even
// reaching the handler's own reported outcome); this class is the handler
// running to completion and reporting failure as an ordinary error return.
// Per ADR 0056's "always reports acceptance," roleListener.Offer still
// returns an ACCEPTED OfferResult for this case (eventqueue.Observer never
// sees a decline or a panic for it), so before this class existed the error
// was logged (emitResult) and otherwise dropped — pg_router_failures_total
// never incremented. Its production call site is
// orchestrator.HandlerFailureObserver.OnHandlerFailure, fed from Offer
// whenever workOne's error is non-nil and NOT wireclient.ErrBusy (that case
// stays on FailureClassDeclined, via the pre-accept eventqueue.Observer
// path, to avoid double-counting).
const FailureClassHandlerError = "handler-error"

// BudgetExceededSentinel is the documented, stable substring a handler's error
// text carries when its session hit its budget (docs/behavior/interfaces.md,
// "Budget-stop sentinel"). The core cannot errors.Is across the process
// boundary, so it matches on this text. (pg2-irowq)
const BudgetExceededSentinel = "session budget exceeded"

// ReasonBudgetExceeded is the "reason" label a FailureClassHandlerError series
// carries when the handler error contains BudgetExceededSentinel. (pg2-irowq)
const ReasonBudgetExceeded = "budget-exceeded"

// ReasonTriagerFailure is the "reason" label a FailureClassHandlerError series
// carries when the failing role is an escalation-triage role (IsTriagerRole).
// It bulkheads triager-dispatch failures (including a triager that cannot
// observe an item's completion) out of the worker/review failure-rate series
// so they cannot fire pg-router-failure-rate; they are alerted on separately
// (pg-router-triager-failures). It takes precedence over ReasonBudgetExceeded:
// a triager hitting its budget is still a triager failure. (pg2-u2yub)
const ReasonTriagerFailure = "triager-failure"

// UpstreamKilledScriptoutSentinel and UpstreamKilledSignalSentinel are the two
// documented, stable substrings whose CONJUNCTION marks a handler error as an
// upstream call killed by the pg-connector scriptout exec timeout (30s), e.g.
// "exit 1: unavailable: scriptout: pg-connector-pr-github: signal: killed".
// Both MUST be present: bare "signal: killed" is also what an OOM/SIGKILL of
// any worker or ccpool session looks like, and that MUST keep paging
// pg-router-failure-rate individually. The core cannot see pg-desk's
// error_class=killed across the process boundary, so it matches on text, which
// makes the pair a contract (docs/behavior/interfaces.md, "Upstream-killed
// sentinel"). (pg2-fy2pm)
//
// UpstreamKilledDeadlineSentinel is the connector's own stable text for the
// SAME event when the backend's deadline fires first: its structured error
// "deadline exceeded after <elapsed> (limit <limit>) in op=..." wraps whatever
// the killed child reported, which is "signal: killed" for most calls but
// plain "context deadline exceeded" for some (a `gh pr view` call, observed
// 2026-10-07 and 2026-10-11). It substitutes for the signal sentinel ONLY
// together with the scriptout sentinel, so a bare "deadline exceeded" from any
// other source is not tagged. (pg2-gp50o)
const (
	UpstreamKilledScriptoutSentinel = "scriptout:"
	UpstreamKilledSignalSentinel    = "signal: killed"
	UpstreamKilledDeadlineSentinel  = "deadline exceeded after"
)

// ReasonUpstreamKilled is the "reason" label a FailureClassHandlerError series
// carries when the handler error contains BOTH upstream-killed sentinels.
// Killed gh calls are transient GitHub slowness healed by the router's bounded re-run
// or the next change event, so they are excluded from pg-router-failure-rate and page only on a
// sustained burst via pg-router-upstream-killed (>= 10 in 30m). Precedence is
// triager-failure, then budget-exceeded, then upstream-killed. (pg2-fy2pm)
const ReasonUpstreamKilled = "upstream-killed"

// UsageLimitSentinel is the documented, stable substring a handler's error text
// carries when its session ended without claiming its bead because it died on a
// usage or spend limit or an API outage (docs/behavior/interfaces.md,
// "Usage-limit sentinel"; the handler's own copy is
// pg-router-ccpool-handler's executor.UsageLimitEndSentinel). The core cannot
// errors.Is across the process boundary, so it matches on this text, which makes
// the wording a contract. (pg2-e0imq)
const UsageLimitSentinel = "session ended on a usage limit or API outage"

// ReasonUsageLimit is the "reason" label a FailureClassHandlerError series
// carries when the handler error contains UsageLimitSentinel. An external usage
// or spend limit (operator ruling, Phillip, 2026-10-14) is not a defect of this
// system, so it is excluded from pg-router-failure-rate and stays visible only
// as pg_router_failures_total{reason="usage-limit"}; there is no burst alert.
// Precedence is triager-failure, then budget-exceeded, then upstream-killed,
// then usage-limit. (pg2-e0imq)
const ReasonUsageLimit = "usage-limit"

// ReasonUpstreamUnavailable is the "reason" label a FailureClassHandlerError
// series carries when the handler error is classified transient of class
// unavailable by internal/transient (the test that decides a router re-run, the
// same one orchestrator.classifyTransient delegates to): the handler or a
// backend it drives reported itself unavailable. The router re-runs such a
// failure (a role's max_dispatch_retries, inside the event's window) and most
// recover, so it is excluded from pg-router-failure-rate; a sustained failure
// still pages through the PR lane rule pg-desk-pr-lane-failure-rate, and there
// is no burst rule of its own. Precedence is triager-failure, then
// budget-exceeded, then upstream-killed, then usage-limit, then
// upstream-unavailable; an error classified killed or deadline (which that
// classifier checks first) keeps no reason. (pg2-8o8x9d, decision of pg2-hk1sn
// option c)
const ReasonUpstreamUnavailable = "upstream-unavailable"

// FloxUnavailableMarker is the documented, stable substring a handler's error
// text carries when the pg-wrap flox layer failed (`pg-wrap[flox]:` followed by
// the activation's own error; the wrap entry exits with a dedicated non-9 code,
// so a prefix failure never reads as a busy decline). The core cannot errors.Is
// across the process boundary, so it matches on this text, which makes the
// wording a contract (the handler's invariants INV-CCH-34 and INV-CMA-9 state it;
// the ccpool handler's own copy is executor.FloxMarker).
const FloxUnavailableMarker = "pg-wrap[flox]"

// ReasonFloxUnavailable is the "reason" label a FailureClassHandlerError series
// carries when the handler error contains FloxUnavailableMarker, and the reason
// of the ccpool handler's pre-ready decline for the same cause. Not having flox
// is not an acceptable resting state (operator ruling, Phillip, 2026-12-15:
// "if flox fails, then that should be a large and loud failure."), so it is
// counted, never routine: pg-router-flox-unavailable pages it (critical), the
// role progress rules still count it as unsuccessful, and pg-router-failure-rate
// excludes it so it does not page twice. It takes precedence over every other
// handler-error reason, a triager role's bulkhead included.
const ReasonFloxUnavailable = "flox-unavailable"

// TriagerRoleMarker is the substring that marks a role name as an
// escalation-triage role. It deliberately mirrors the handler's own
// convention (the ccpool adapter's humanOnlyReason treats a role as
// "triage" when its name contains "triage"), so one naming rule serves both
// sides without a new [role.config] field. (pg2-u2yub)
const TriagerRoleMarker = "triage"

// IsTriagerRole reports whether role names an escalation-triage role.
func IsTriagerRole(role string) bool {
	return strings.Contains(role, TriagerRoleMarker)
}

// Emitter emits the core's declared metric catalog over an OTel meter. It
// implements eventqueue.Observer (the queue's own hooks), core.IngestObserver
// (the ingest-time conditions), and discover.SourceFailureObserver (the
// pull-source retry hook), so every path that produces metrics drives one
// emitter.
type Emitter struct {
	failures         metric.Int64Counter
	unconsumed       metric.Int64Counter
	expiredPending   metric.Int64Counter
	unknownType      metric.Int64Counter
	throughput       metric.Int64Counter
	skipped          metric.Int64Counter
	enqueued         metric.Int64Counter
	reoffered        metric.Int64Counter
	sideEffectCalls  metric.Int64Counter
	sideEffectReject metric.Int64Counter
	dispatchActions  metric.Int64Counter
	supervisors      metric.Int64Gauge
	sourceFailures   metric.Int64Counter
	sourceBackoff    metric.Int64Counter
	settleFailures   metric.Int64Counter
	ackAbandoned     metric.Int64Counter
	frontierAges     atomic.Pointer[func() []FrontierAge]
	ticksSkipped     metric.Int64Counter
	loadBackoff      atomic.Int64
	deduped          metric.Int64Counter
	enqueueRejected  metric.Int64Counter
	dispatchRetries  metric.Int64Counter
	dispatchRedrives metric.Int64Counter
	dispatchFailed   metric.Int64Counter
	dispatchRefused  metric.Int64Counter
	dispatchLatency  metric.Float64Histogram
	queueWait        metric.Float64Histogram
	run              metric.Float64Histogram

	// typeMu guards typeSeen, the bounded set of full event-type label values the
	// wait/run histograms have minted (see eventTypeLabel).
	typeMu   sync.Mutex
	typeSeen map[string]struct{}

	now func() time.Time

	// srcMu guards srcLastSuccess. The key set is fixed at construction
	// (WithPullSources); OnSourceSucceeded / OnSourcePaused for any other
	// name are ignored, which bounds the gauge's cardinality. The values come
	// from now(), which in production is time.Now, so each carries Go's
	// monotonic reading: that reading is what the age gauge subtracts (via
	// awakeSince), and stripping it (Round(0), a JSON round trip) would turn the
	// age back into wall-clock time, which a host sleep inflates.
	srcMu          sync.Mutex
	srcLastSuccess map[string]time.Time
	// srcStatePath, when set, is where srcLastSuccess is persisted (WithSourceStateFile).
	srcStatePath string
	// srcPersisted holds only REAL success or pause times (restored or recorded), never a
	// process-start seed, so a source that never succeeded is not given a fake success on restart.
	srcPersisted map[string]time.Time
	// progMu guards progress, the per-role progress state behind the three
	// role-progress gauges (nil unless WithRoleProgress was given). Keys are role
	// names, bounded by the config.
	progMu   sync.Mutex
	progress map[string]*roleProgress
	// progInFlight and progReady are the in-flight read and queue-ready check the
	// age gauge applies (set by registerRoleProgress, read-only afterwards), kept
	// so RoleProgress applies the same rule.
	progInFlight func() map[string]int
	progReady    func() bool
	// awakeSince measures how much awake (monotonic) time has passed since a
	// stored last-success time; see WithAwakeSince. Set once in New, before any
	// gauge callback can run.
	awakeSince func(time.Time) time.Duration
	// srcInflight is the per-source count of running query attempts (also
	// guarded by srcMu). Keys are config-bounded source names; every
	// WithPullSources source is seeded at 0 so its series exists from start.
	srcInflight map[string]int
	srcDuration metric.Float64Histogram

	// lvl is the level metrics and log lines state (levels.go).
	lvl levelState
	// levelSource is the WithLevels reader (nil when none), read by DispatchLevels.
	levelSource func() []LevelSample

	// mu guards pending/order — the eventID->{type, enqueue-time} correlation
	// map OnAccept needs to feed RecordThroughput/RecordDispatchLatency (see
	// their own docs for why: OnAccept's signature carries no event type or
	// timing). Mirrors cmd/pg-router/run.go's activityObserver.pending/order
	// exactly, as its own doc predicted this package would.
	mu      sync.Mutex
	pending map[string]pendingDispatch
	order   []string // insertion order, for FIFO eviction
	// skippedMarks holds the (eventID, listenerID) pairs OnSkipped saw whose
	// OnAccept has not yet arrived (also guarded by mu): the offer reported itself
	// skipped just before it returned, and the queue's OnAccept for the same pair
	// follows at once, which consumes the mark. Bounded (skippedMarksCap) so a mark
	// that never meets its accept cannot grow without limit.
	skippedMarks map[string]string
	// skipReasonSeen is the bounded set of reason label values minted for the
	// skipped counter (also guarded by mu).
	skipReasonSeen map[string]struct{}
	// callPairs is, per role, the set of (site, callee) pairs the side-effect
	// counter has minted own label values for (also guarded by mu); a new pair past
	// participant.MaxCallPairs reports as overflow.
	callPairs map[string]map[[2]string]struct{}
}

// skippedMarksCap bounds skippedMarks.
const skippedMarksCap = 1024

// maxSkipReasonLabels bounds how many distinct reason label values the skipped
// counter mints per process; the rest fold into SkipReasonOther.
const maxSkipReasonLabels = 16

// SkipReasonOther is the reason label of a skipped completion whose reason tag is
// not a short identifier or exceeds maxSkipReasonLabels distinct values.
const SkipReasonOther = "other"

// dispatchPendingCap bounds Emitter's eventID->pendingDispatch correlation
// map — same shape and value as run.go's activityPendingTypesCap, which
// solves the identical OnAccept-carries-no-type gap for the activity ring.
const dispatchPendingCap = 4096

// pendingDispatch is what OnEnqueue records for one still-outstanding event,
// for OnAccept to consult: the type (RecordThroughput's label) and the
// resolved enqueue instant (evt.At) RecordDispatchLatency measures elapsed
// time from.
type pendingDispatch struct {
	typ        string
	enqueuedAt time.Time
}

// Ensure the queue can drive it.
var (
	_ eventqueue.Observer               = (*Emitter)(nil)
	_ eventqueue.RestoreObserver        = (*Emitter)(nil)
	_ eventqueue.RejectObserver         = (*Emitter)(nil)
	_ eventqueue.TimingObserver         = (*Emitter)(nil)
	_ eventqueue.ExpiredPendingObserver = (*Emitter)(nil)
)

// Option configures an optional catalog member at construction time
// (functional options, so New's existing two-argument call sites need no
// change).
type Option func(*options)

type options struct {
	queueLogBytes   func() int64
	logLimits       func() eventqueue.LimitStatus
	isLive          func() bool
	buildVersion    string
	buildInfo       bool
	bindings        []Binding
	rolePools       []RolePool
	now             func() time.Time
	pullSources     map[string]time.Duration
	sourceStatePath string
	awakeSince      func(time.Time) time.Duration
	queueAges       func() map[string]time.Duration
	listenerBusy    func() map[string]int
	listenerPending func() map[string]eventqueue.ListenerPending
	roleAvail       func() map[string]bool
	queueReady      func() bool
	progressRoles   []string
	progressOn      bool
	busySources     func() []string
	levels          func() []LevelSample
	pausedRoles     []string
	logger          *slog.Logger
}

// WithQueueReady registers ready, the answer to "does the queue the gauges below read
// exist yet?". While it returns false, every gauge that reads the queue — the per-type
// depth and its sum (backlog), the oldest-owed age, the per-role in-flight gauge, the
// event-log size and limit gauges and the active-gate gauge — observes nothing and calls
// none of the functions that read the queue, so a collect that lands before the queue is
// built reports no series for them: not a panic on a queue that is not there, and not a
// zero, because there is no queue to read a zero from. The caller turns it true once, after
// it has built the queue and wired its listeners, and never back (bead pg2-nzkjl:
// cmd/pg-router's bootCore, whose /metrics endpoint is already serving while the queue's
// startup compaction runs). Without the option the gauges always report, which is every
// caller whose queue exists before it registers anything.
func WithQueueReady(ready func() bool) Option {
	return func(o *options) { o.queueReady = ready }
}

// WithClock injects a clock seam (default time.Now) for deterministic tests
// of RecordDispatchLatency's production call site (OnAccept), which measures
// elapsed time since an event's OnEnqueue — mirrors eventqueue.WithClock.
func WithClock(now func() time.Time) Option {
	return func(o *options) { o.now = now }
}

// WithQueueAges registers MetricQueueOldestAge, an ObservableGauge reading fn
// (typically queue.OldestPendingAgeByType) on each collect. It exports one series
// per type in the queue's depth map, 0 for a type with nothing owed, plus any
// type fn itself reports. Without the option the gauge is not registered.
func WithQueueAges(fn func() map[string]time.Duration) Option {
	return func(o *options) { o.queueAges = fn }
}

// WithListenerInFlight registers MetricListenerInFlight, an ObservableGauge
// reading fn (typically queue.InFlightByListener) on each collect: one series per
// registered listener, 1 while it has an offer outstanding else 0. Without the
// option the gauge is not registered.
func WithListenerInFlight(fn func() map[string]int) Option {
	return func(o *options) { o.listenerBusy = fn }
}

// WithListenerPending registers MetricListenerPending and
// MetricListenerOldestPendingAge from ONE source, read once per collect by ONE
// callback (typically queue.PendingByListener), so the count and the age cannot
// disagree: one series of each per registered listener, 0 when idle (DEC-OBS-12).
// Without the option neither gauge is registered.
func WithListenerPending(fn func() map[string]eventqueue.ListenerPending) Option {
	return func(o *options) { o.listenerPending = fn }
}

// WithRoleAvailability registers MetricRoleAvailable, an ObservableGauge reading
// fn on each collect: one series per role in the returned map, 1 for true (the
// role is available) and 0 for false (marked unavailable by a failed startup
// validate). Without the option the gauge is not registered.
func WithRoleAvailability(fn func() map[string]bool) Option {
	return func(o *options) { o.roleAvail = fn }
}

// WithRoleProgress registers the three per-role progress gauges
// (MetricRoleLastProgressAge, MetricRoleUnsuccessfulSinceProgress and
// MetricRoleBusySinceProgress), seeded for roles: each starts at the Emitter's
// clock at construction (daemon start) with both counts 0, so the age reads 0 at
// start and a restart resets all three. A role not seeded here is seeded by its
// first reported outcome. The age reads 0 while the role has an offer in flight,
// which it learns from WithListenerInFlight's function when that option is set.
// Without this option the gauges are not registered and the outcome methods
// (OnRoleSucceeded, OnRoleFailed, OnRoleDeclined) record nothing.
func WithRoleProgress(roles ...string) Option {
	return func(o *options) { o.progressOn = true; o.progressRoles = roles }
}

// WithPullSources registers the per-source liveness gauges
// (MetricSourceLastSuccess, MetricSourceLastSuccessAge and
// MetricSourceExpectedInterval) for exactly the named sources, each mapped to
// its expected interval. The caller passes only enabled, non-excluded PULL
// sources that have a period (bead pg2-tv11a); an entry with a non-positive
// interval is skipped. Every registered source's last-success time starts at
// the Emitter's clock at construction (process start), NOT zero, unless WithSourceStateFile restores
// a persisted time (pg2-yagdb2). Without this option the
// gauges are not registered.
func WithPullSources(sources map[string]time.Duration) Option {
	return func(o *options) { o.pullSources = sources }
}

// WithAwakeSince injects how MetricSourceLastSuccessAge measures the time since
// a source's last success: how much time has elapsed since t on a clock that does
// NOT advance while the host sleeps (bead pg2-ez292).
//
// The default is now().Sub(t) with the Emitter's own clock. In production now is
// time.Now and every stored success time came from it, so both operands carry
// Go's monotonic reading and Sub uses it: the same sleep-excluding clock the
// router's cadence (discover.cadenceDue) runs on, which is why a source that
// "should have ticked by now" and a source the alert calls persistently failing
// agree about how much time has passed.
//
// Only a test needs to override it: a time.Time cannot be built with a wall
// reading that jumped ahead of its monotonic reading, so a test models a host
// sleep by supplying a function that excludes the sleep from the elapsed time
// while its injected wall clock (WithClock) moves on.
func WithAwakeSince(since func(t time.Time) time.Duration) Option {
	return func(o *options) { o.awakeSince = since }
}

// WithQueueLogSize registers MetricQueueLogBytes, an ObservableGauge reading fn
// (typically queue.LogSize) on each collect. Without it the gauge is simply not
// registered.
func WithQueueLogSize(fn func() int64) Option {
	return func(o *options) { o.queueLogBytes = fn }
}

// WithLogLimitStatus registers the log-size limit's gauges — MetricQueueLogLimitBytes,
// MetricQueueLogPercent, MetricEmittersHalted and MetricLogRejecting — reading fn
// (typically queue.LimitStatus) on each collect. Without it they are simply not
// registered. MetricEnqueueRejected (a counter, fed by OnEnqueueRejected) is
// always registered.
func WithLogLimitStatus(fn func() eventqueue.LimitStatus) Option {
	return func(o *options) { o.logLimits = fn }
}

// WithLiveness registers MetricLiveness, an ObservableGauge reporting 1 while
// isLive returns true, else 0. Per the Task 3.3 binding decision,
// MetricLiveness is DAEMON-MODE ONLY: a drain-and-exit caller MUST NOT pass
// this option, so New never registers the instrument there at all — skipping
// registration, not merely never observing true, is the letter of that
// decision.
func WithLiveness(isLive func() bool) Option {
	return func(o *options) { o.isLive = isLive }
}

// WithBuildInfo registers MetricBuildInfo, an ObservableGauge that always
// reports 1 with a version label. Daemon-mode only: a drain-and-exit caller
// does not pass it.
func WithBuildInfo(version string) Option {
	return func(o *options) { o.buildVersion, o.buildInfo = version, true }
}

// Binding is one (role, event type) pair of the router config, the label set of one
// MetricBindingInfo series.
type Binding struct{ Role, Type string }

// WithBindings registers MetricBindingInfo, an ObservableGauge that reports 1 for
// each binding in bs (duplicates collapse to one series). Without the option, or
// with no bindings, the metric is not registered.
func WithBindings(bs []Binding) Option {
	return func(o *options) { o.bindings = bs }
}

// RolePool is one (role, pool) pair of the router config, the label set of one
// MetricRolePoolInfo series.
type RolePool struct{ Role, Pool string }

// WithRolePools registers MetricRolePoolInfo, an ObservableGauge that reports 1
// for each pair in ps (duplicates collapse to one series). Without the option,
// or with no pairs, the metric is not registered.
func WithRolePools(ps []RolePool) Option {
	return func(o *options) { o.rolePools = ps }
}

// New registers the instruments above on a meter from mp and returns an Emitter.
// depthFn supplies the current per-type queue depth (typically queue.DepthByType)
// — the observable gauge reads it on each collect, so the gauge tracks
// enqueue/accept/expire without the queue pushing updates. A caller whose queue does
// not exist yet when it calls New (the queue takes the Emitter as its observer, so the
// Emitter comes first) passes WithQueueReady, which keeps every gauge that reads the
// queue silent until the queue is there.
func New(ctx context.Context, mp metric.MeterProvider, depthFn func() map[string]int, opts ...Option) (*Emitter, error) {
	cfg := options{now: time.Now}
	for _, opt := range opts {
		opt(&cfg)
	}
	// ready gates every callback below that reads the queue (WithQueueReady): false only
	// while the caller says the queue is not there yet, and always true without the option.
	ready := func() bool { return cfg.queueReady == nil || cfg.queueReady() }
	m := mp.Meter("github.com/phillipgreenii/pg-router")

	failures, err := m.Int64Counter(
		MetricFailures,
		metric.WithUnit("{failure}"),
		metric.WithDescription("handler-reported failures, per failure class (INV-OBS-1)"),
	)
	if err != nil {
		return nil, err
	}
	unconsumed, err := m.Int64Counter(
		MetricUnconsumedExpired,
		metric.WithUnit("{event}"),
		metric.WithDescription("events that expired with no handler accepting them, per type — under INV-EVT-4 a genuine miss (INV-DISP-3)"),
	)
	if err != nil {
		return nil, err
	}
	expiredPending, err := m.Int64Counter(
		MetricListenerExpiredPending,
		metric.WithUnit("{event}"),
		metric.WithDescription("events whose retention ended while a matching listener never accepted them, per role and type, counted once per event and listener (DEC-OBS-13)"),
	)
	if err != nil {
		return nil, err
	}
	unknownType, err := m.Int64Counter(
		MetricUnknownTypeRejected,
		metric.WithUnit("{event}"),
		metric.WithDescription("events rejected at ingest because no configured binding declares their type, per type (INV-DISP-3)"),
	)
	if err != nil {
		return nil, err
	}
	throughput, err := m.Int64Counter(
		MetricThroughput,
		metric.WithUnit("{event}"),
		metric.WithDescription("events dispatched and accepted, per type (STORY-OBS-1)"),
	)
	if err != nil {
		return nil, err
	}
	skipped, err := m.Int64Counter(
		MetricSkipped,
		metric.WithUnit("{event}"),
		metric.WithDescription("events the handler accepted and completed as skipped because they were moot, per type, role and reason; NOT counted in the throughput counter, so a no-op completion never reads as processing (bead pg2-6t91v7)"),
	)
	if err != nil {
		return nil, err
	}
	reoffered, err := m.Int64Counter(
		MetricReofferedAfterShutdown,
		metric.WithUnit("{event}"),
		metric.WithDescription("offers handed back because the run context was cancelled (the shutdown decline), per role; the next router re-offers each, so a burst is a restart loop"),
	)
	if err != nil {
		return nil, err
	}
	sideEffectCalls, err := m.Int64Counter(
		MetricRoleSideEffectCalls,
		metric.WithUnit("{call}"),
		metric.WithDescription("side-effect calls a command role's payload reported in its calls trailer, per role, site, callee and reason, incremented by each entry's n (DEC-OBS-16)"),
	)
	if err != nil {
		return nil, err
	}
	dispatchActions, err := m.Int64Counter(
		MetricRoleDispatchActions,
		metric.WithUnit("{action}"),
		metric.WithDescription("actions reported by finished dispatches, per role and verb; for a session-backed role the per-role result count"),
	)
	if err != nil {
		return nil, err
	}
	sideEffectReject, err := m.Int64Counter(
		MetricRoleSideEffectRejects,
		metric.WithUnit("{entry}"),
		metric.WithDescription("calls-trailer entries dropped as malformed, per role (DEC-OBS-16)"),
	)
	if err != nil {
		return nil, err
	}
	supervisors, err := m.Int64Gauge(
		MetricSupervisorsPerSession,
		metric.WithUnit("{supervisor}"),
		metric.WithDescription("the supervisor count the latest ended dispatch reported for a ccpool session, per role and session; above 1 means a takeover happened while an earlier supervisor may still be alive"),
	)
	if err != nil {
		return nil, err
	}
	enqueued, err := m.Int64Counter(
		MetricEnqueued,
		metric.WithUnit("{event}"),
		metric.WithDescription("events admitted to the queue (arrivals), per type; the counterpart of the throughput counter's completions"),
	)
	if err != nil {
		return nil, err
	}
	sourceFailures, err := m.Int64Counter(
		MetricSourceFailures,
		metric.WithUnit("{failure}"),
		metric.WithDescription("pull-source query failures reported to logs and metrics, per source and reason (INV-FAIL-3)"),
	)
	if err != nil {
		return nil, err
	}
	settleFailures, err := m.Int64Counter(
		MetricSourceSettleFailures,
		metric.WithUnit("{failure}"),
		metric.WithDescription("settle invocations of a cursor-feed source that exited non-zero or timed out, per query"),
	)
	if err != nil {
		return nil, err
	}
	ackAbandoned, err := m.Int64Counter(
		MetricSourceAckAbandoned,
		metric.WithUnit("{event}"),
		metric.WithDescription("events of a cursor-feed source abandoned by the hold limit, per query and event type"),
	)
	if err != nil {
		return nil, err
	}
	sourceBackoff, err := m.Int64Counter(
		MetricSourceBackoff,
		metric.WithUnit("{attempt}"),
		metric.WithDescription("pull-source attempts a backend's own reserve guard deliberately refused (not a failure), per source"),
	)
	if err != nil {
		return nil, err
	}
	ticksSkipped, err := m.Int64Counter(
		MetricProducerTicksSkipped,
		metric.WithUnit("{tick}"),
		metric.WithDescription("producer ticks skipped because host load1 was above the load-backoff threshold; no pull source is polled on such a tick"),
	)
	if err != nil {
		return nil, err
	}
	deduped, err := m.Int64Counter(
		MetricDeduped,
		metric.WithUnit("{event}"),
		metric.WithDescription("duplicate event ids the core absorbed because de-duplication already covers them, per type (INV-EVT-3)"),
	)
	if err != nil {
		return nil, err
	}
	enqueueRejected, err := m.Int64Counter(
		MetricEnqueueRejected,
		metric.WithUnit("{event}"),
		metric.WithDescription("event admissions refused because the event log is at its hard size limit (reason=log_full) or cannot be written (reason=log_unwritable), per event type; push and pull together"),
	)
	if err != nil {
		return nil, err
	}
	dispatchRetries, err := m.Int64Counter(
		MetricDispatchRetries,
		metric.WithUnit("{retry}"),
		metric.WithDescription("re-runs the core scheduled for a dispatch whose handler failed with a transient error, per role and class (killed/deadline/unavailable); bounded per event by the role's max_dispatch_retries"),
	)
	if err != nil {
		return nil, err
	}
	dispatchRedrives, err := m.Int64Counter(
		MetricDispatchRedrives,
		metric.WithUnit("{redrive}"),
		metric.WithDescription("redrives the core enqueued for an event whose dispatch ended failed on a transient class, per role and class (killed/deadline/unavailable); bounded per original event by the role's max_redrives"),
	)
	if err != nil {
		return nil, err
	}
	dispatchFailed, err := m.Int64Counter(
		MetricDispatchFailed,
		metric.WithUnit("{dispatch}"),
		metric.WithDescription("dispatches that ended failed (a handler error not re-run, or a recovered panic in Offer), per event type and role; a transient attempt that is re-run is not counted"),
	)
	if err != nil {
		return nil, err
	}
	dispatchRefused, err := m.Int64Counter(
		MetricDispatchRefused,
		metric.WithUnit("{dispatch}"),
		metric.WithDescription("dispatches that ended on a refused work-item lookup (a standing refusal no retry clears, not a failed dispatch), per event type and role"),
	)
	if err != nil {
		return nil, err
	}
	dispatchLatency, err := m.Float64Histogram(
		MetricDispatchLatency,
		metric.WithUnit("ms"),
		metric.WithDescription("DEPRECATED (use pg_router_queue_wait_seconds and pg_router_run_seconds): time from an event's enqueue to a settling dispatch outcome, in milliseconds, wait plus run with no split (STORY-OBS-1)"),
		// Seconds-to-hours scale: latency is measured from evt.At through the
		// synchronous handler run (bead pg2-nimab), and a re-offered event can be
		// older than an hour (+Inf covers it).
		metric.WithExplicitBucketBoundaries(100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000, 120000, 300000, 600000, 1200000, 1800000, 3600000),
	)
	if err != nil {
		return nil, err
	}
	queueWait, err := m.Float64Histogram(
		MetricQueueWait,
		metric.WithUnit("s"),
		metric.WithDescription("time an accepted event waited, in seconds, from its enqueue to the moment the accepting role's offer went in-flight, per role and full event type (pg2-n7da9)"),
		metric.WithExplicitBucketBoundaries(timingBuckets...),
	)
	if err != nil {
		return nil, err
	}
	run, err := m.Float64Histogram(
		MetricRun,
		metric.WithUnit("s"),
		metric.WithDescription("synchronous handler run time of an accepted dispatch, in seconds, from the role's offer going in-flight to its return, per role and full event type; a handler that returned an error is included (pg2-n7da9)"),
		metric.WithExplicitBucketBoundaries(timingBuckets...),
	)
	if err != nil {
		return nil, err
	}
	if _, err := m.Int64ObservableGauge(
		MetricQueueDepth,
		metric.WithUnit("{event}"),
		metric.WithDescription("retained events in the queue, per type, including events every listener has handled until their time to live ends (not a backlog; DEC-OBS-12) (INV-OBS-1)"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if !ready() {
				return nil
			}
			for typ, depth := range depthFn() {
				o.Observe(int64(depth), metric.WithAttributes(attribute.String("type", typ)))
			}
			return nil
		}),
	); err != nil {
		return nil, err
	}
	if _, err := m.Int64ObservableGauge(
		MetricBacklog,
		metric.WithUnit("{event}"),
		metric.WithDescription("retained events across every type, handled ones included until their time to live ends (not a backlog; DEC-OBS-12), a scalar distinct from the per-type MetricQueueDepth (STORY-OBS-1)"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if !ready() {
				return nil
			}
			total := 0
			for _, depth := range depthFn() {
				total += depth
			}
			o.Observe(int64(total))
			return nil
		}),
	); err != nil {
		return nil, err
	}
	if cfg.queueAges != nil {
		if _, err := m.Float64ObservableGauge(
			MetricQueueOldestAge,
			metric.WithUnit("s"),
			metric.WithDescription("age in seconds of the oldest retained event, per type, that a bound listener has not yet settled; 0 when nothing of that type is owed (pg2-n7da9)"),
			metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
				if !ready() {
					return nil
				}
				ages := cfg.queueAges()
				seen := map[string]bool{}
				for typ, age := range ages {
					seen[typ] = true
					o.Observe(age.Seconds(), metric.WithAttributes(attribute.String("type", typ)))
				}
				for typ := range depthFn() {
					if !seen[typ] {
						o.Observe(0, metric.WithAttributes(attribute.String("type", typ)))
					}
				}
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}
	if cfg.listenerBusy != nil {
		if _, err := m.Int64ObservableGauge(
			MetricListenerInFlight,
			metric.WithUnit("{dispatch}"),
			metric.WithDescription("1 while a role's listener has an offer outstanding, else 0, per role; INV-CONC-1 caps it at 1 (pg2-n7da9)"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				if !ready() {
					return nil
				}
				for role, n := range cfg.listenerBusy() {
					o.Observe(int64(n), metric.WithAttributes(attribute.String("role", role)))
				}
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}
	if cfg.listenerPending != nil {
		pendingCount, err := m.Int64ObservableGauge(
			MetricListenerPending,
			metric.WithUnit("{event}"),
			metric.WithDescription("retained events a role's listener matches and has not settled, per role; 0 when caught up although the per-type depth still shows handled events (DEC-OBS-12; no alert reads it)"),
		)
		if err != nil {
			return nil, err
		}
		pendingAge, err := m.Float64ObservableGauge(
			MetricListenerOldestPendingAge,
			metric.WithUnit("s"),
			metric.WithDescription("age in seconds of the oldest retained event a role's listener has not settled, per role, from the event's own stamped time; 0 when none (DEC-OBS-12; no alert reads it)"),
		)
		if err != nil {
			return nil, err
		}
		// ONE callback observes both from one queue pass (one lock, one clock reading).
		if _, err := m.RegisterCallback(func(_ context.Context, o metric.Observer) error {
			if !ready() {
				return nil
			}
			for role, p := range cfg.listenerPending() {
				attr := metric.WithAttributes(attribute.String("role", role))
				o.ObserveInt64(pendingCount, int64(p.Count), attr)
				o.ObserveFloat64(pendingAge, p.OldestAge.Seconds(), attr)
			}
			return nil
		}, pendingCount, pendingAge); err != nil {
			return nil, err
		}
	}
	if cfg.roleAvail != nil {
		if _, err := m.Int64ObservableGauge(
			MetricRoleAvailable,
			metric.WithUnit("{role}"),
			metric.WithDescription("1 while an enabled role is available, 0 while a startup validate marked it unavailable (docket pg2-12gr4.8, ruling 31), per role"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				if !ready() {
					return nil
				}
				for role, ok := range cfg.roleAvail() {
					v := int64(0)
					if ok {
						v = 1
					}
					o.Observe(v, metric.WithAttributes(attribute.String("role", role)))
				}
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}
	e := &Emitter{srcInflight: map[string]int{}, typeSeen: map[string]struct{}{}}
	e.awakeSince = cfg.awakeSince
	if e.awakeSince == nil {
		now := cfg.now
		e.awakeSince = func(t time.Time) time.Duration { return now().Sub(t) }
	}
	if err := e.registerSourceTiming(m, cfg.pullSources); err != nil {
		return nil, err
	}
	if len(cfg.pullSources) > 0 {
		if err := e.registerSourceGauges(m, cfg.pullSources, cfg.now(), cfg.sourceStatePath); err != nil {
			return nil, err
		}
	}
	if cfg.progressOn {
		if err := e.registerRoleProgress(m, cfg.progressRoles, cfg.now(), cfg.listenerBusy, ready); err != nil {
			return nil, err
		}
	}
	if cfg.progressOn || cfg.busySources != nil {
		var seeded []string
		for name, iv := range cfg.pullSources {
			if iv > 0 {
				seeded = append(seeded, name)
			}
		}
		if err := e.registerBusy(m, cfg.busySources, seeded); err != nil {
			return nil, err
		}
	}
	if cfg.queueLogBytes != nil {
		if _, err := m.Int64ObservableGauge(
			MetricQueueLogBytes,
			metric.WithUnit("By"),
			metric.WithDescription("size of the durable event-queue write-ahead log (queue.jsonl); drops when the log is compacted"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				if !ready() {
					return nil
				}
				o.Observe(cfg.queueLogBytes())
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}
	if cfg.logLimits != nil {
		if err := registerLogLimitGauges(m, cfg.logLimits, ready); err != nil {
			return nil, err
		}
	}
	if cfg.isLive != nil {
		if _, err := m.Int64ObservableGauge(
			MetricLiveness,
			metric.WithUnit("{liveness}"),
			metric.WithDescription("1 while the daemon's last tick is within its liveness window, else 0; daemon-mode only — drain-and-exit never registers this observable (STORY-OBS-1)"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				v := int64(0)
				if cfg.isLive() {
					v = 1
				}
				o.Observe(v)
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}

	if cfg.buildInfo {
		ver := cfg.buildVersion
		if _, err := m.Int64ObservableGauge(
			MetricBuildInfo,
			metric.WithDescription("constant 1 labelled with the running daemon's version; daemon-mode only"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				o.Observe(1, metric.WithAttributes(attribute.String("version", ver)))
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}

	if len(cfg.bindings) > 0 {
		seen := map[Binding]struct{}{}
		var attrs []attribute.Set
		for _, b := range cfg.bindings {
			if _, dup := seen[b]; dup {
				continue
			}
			seen[b] = struct{}{}
			attrs = append(attrs, attribute.NewSet(attribute.String("role", b.Role), attribute.String("type", b.Type)))
		}
		if _, err := m.Int64ObservableGauge(
			MetricBindingInfo,
			metric.WithDescription("constant 1 per configured (role, event type) binding of any configured role, labelled role and type; join key between type-labelled and role-labelled series"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				for _, a := range attrs {
					o.Observe(1, metric.WithAttributeSet(a))
				}
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}

	if len(cfg.rolePools) > 0 {
		seen := map[RolePool]struct{}{}
		var attrs []attribute.Set
		for _, p := range cfg.rolePools {
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
			attrs = append(attrs, attribute.NewSet(attribute.String("role", p.Role), attribute.String("pool", p.Pool)))
		}
		if _, err := m.Int64ObservableGauge(
			MetricRolePoolInfo,
			metric.WithDescription("constant 1 per configured ccpool-backed role, labelled role and pool (the ccpool pool directory basename); join key between role-labelled series and ccpool_pool_capacity"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				for _, a := range attrs {
					o.Observe(1, metric.WithAttributeSet(a))
				}
				return nil
			}),
		); err != nil {
			return nil, err
		}
	}

	e.failures = failures
	e.unconsumed = unconsumed
	e.expiredPending = expiredPending
	e.unknownType = unknownType
	e.throughput = throughput
	e.skipped = skipped
	e.enqueued = enqueued
	e.reoffered = reoffered
	e.sideEffectCalls = sideEffectCalls
	e.sideEffectReject = sideEffectReject
	e.dispatchActions = dispatchActions
	e.supervisors = supervisors
	e.sourceFailures = sourceFailures
	e.sourceBackoff = sourceBackoff
	e.settleFailures = settleFailures
	e.ackAbandoned = ackAbandoned
	if _, err := m.Float64ObservableGauge(
		MetricSourceFrontierAge,
		metric.WithUnit("s"),
		metric.WithDescription("age of the oldest unsettled event of a cursor-feed source's lane, 0 when none"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			if fn := e.frontierAges.Load(); fn != nil {
				for _, a := range (*fn)() {
					o.Observe(a.Age.Seconds(), metric.WithAttributes(attribute.String("query", a.Query), attribute.String("lane", a.Lane)))
				}
			}
			return nil
		}),
	); err != nil {
		return nil, err
	}
	e.ticksSkipped = ticksSkipped
	if _, err := m.Int64ObservableGauge(
		MetricProducerLoadBackoff,
		metric.WithUnit("{state}"),
		metric.WithDescription("1 while the last producer tick was skipped because host load1 was above the load-backoff threshold, else 0"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(e.loadBackoff.Load())
			return nil
		}),
	); err != nil {
		return nil, err
	}
	e.deduped = deduped
	e.enqueueRejected = enqueueRejected
	e.dispatchRetries = dispatchRetries
	e.dispatchRedrives = dispatchRedrives
	e.dispatchFailed = dispatchFailed
	e.dispatchRefused = dispatchRefused
	e.dispatchLatency = dispatchLatency
	e.queueWait = queueWait
	e.run = run
	e.now = cfg.now
	e.pending = map[string]pendingDispatch{}
	e.skippedMarks = map[string]string{}
	e.skipReasonSeen = map[string]struct{}{}
	e.callPairs = map[string]map[[2]string]struct{}{}
	if err := e.registerLevels(m, cfg); err != nil {
		return nil, err
	}
	e.preRecordZeroCounters(ctx)
	return e, nil
}

// preRecordZeroCounters adds 0 to the counters that are otherwise silent until
// their (rare) first event, so each exports a label-less zero series from
// startup. A zero-increment OTel counter that has never been Add()ed exports no
// series, leaving Prometheus without a `_total` to rate()/absent() against
// (pg2-9q3pq). The label-less series sits beside, and is never merged with, the
// labelled per-type series the real events create, so sum() is unaffected.
func (e *Emitter) preRecordZeroCounters(ctx context.Context) {
	e.deduped.Add(ctx, 0)
	e.unknownType.Add(ctx, 0)
	e.enqueueRejected.Add(ctx, 0)
}

// OnEnqueue records evt's type and resolved enqueue instant, keyed by evt.ID,
// for OnAccept to consult (RecordThroughput/RecordDispatchLatency's
// production call site — see their own docs). Queue depth itself is
// observed via the gauge callback (reading the live depth), not pushed per
// event; this bookkeeping exists purely to recover what OnAccept's signature
// does not carry.
//
// Mirrors cmd/pg-router/run.go's activityObserver.OnEnqueue, including the
// FIFO-at-cap eviction: an event that is only ever declined-then-expired
// (never accepted) is never removed from this map by anything OTHER than
// that eviction, so dispatchPendingCap bounds it the same way
// activityPendingTypesCap bounds its sibling.
//
// An already-present id is REFRESHED in place rather than skipped: a fresh
// event legitimately reusing an id after its predecessor's retention ended
// (eventqueue.Queue.Enqueue's documented stale-retire re-emit path,
// INV-EVT-3) must not be judged against the stale entry's type or enqueue
// time. `order` is left untouched on a refresh — the id's FIFO eviction
// position stays where it was first inserted, which only affects WHEN it
// might later be evicted, never correctness (a miss is the tolerated
// imperfection OnAccept's own doc describes).
//
// It also counts the arrival in MetricEnqueued (per type). OnRestore
// deliberately does NOT count: a restored event was already counted by the
// process that enqueued it.
func (e *Emitter) OnEnqueue(evt eventqueue.Event) {
	e.seedPending(evt)
	e.enqueued.Add(context.Background(), 1, metric.WithAttributes(attribute.String("type", evt.Type)))
}

// OnRestore implements eventqueue.RestoreObserver (bead pg2-0efop): it seeds
// the SAME eventID->{type, enqueue-time} correlation OnEnqueue does, for each
// event Queue.New's replay restored from the durable queue after a restart, so
// OnAccept counts RecordThroughput/RecordDispatchLatency for it instead of
// silently skipping it (the restart-blind defect behind the 2026-09-30
// pr.changed throughput-zero window). It records nothing else: no counter is
// emitted, because the event was already reported by the process that enqueued
// it. Dispatch latency for a restored event is measured from evt.At — the
// ORIGINAL resolved enqueue instant the durable record carries — so it
// includes the time spent queued across the restart, exactly what a live
// event's latency means.
func (e *Emitter) OnRestore(evt eventqueue.Event) {
	e.seedPending(evt)
}

// seedPending is the shared body of OnEnqueue and OnRestore.
func (e *Emitter) seedPending(evt eventqueue.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.pending[evt.ID]; exists {
		e.pending[evt.ID] = pendingDispatch{typ: evt.Type, enqueuedAt: evt.At}
		return
	}
	if len(e.order) >= dispatchPendingCap {
		oldest := e.order[0]
		e.order = e.order[1:]
		delete(e.pending, oldest)
	}
	e.pending[evt.ID] = pendingDispatch{typ: evt.Type, enqueuedAt: evt.At}
	e.order = append(e.order, evt.ID)
}

// OnAccept feeds RecordThroughput and RecordDispatchLatency from the entry
// OnEnqueue recorded for eventID. The entry is NOT deleted: Register's own
// doc says "fan-out delivers a matching event to each bound listener", so
// OnAccept can fire more than once for the SAME eventID in one Dispatch pass
// (once per accepting listener) — each such accept is a real, independent
// delivery (mirrored by queue.go's own per-listener q.delivered tally) and
// must be counted, so the entry must still be there for a second, third,
// etc. accept. It is removed only by dispatchPendingCap's FIFO eviction —
// the same lifecycle activityObserver's identical map already has. A miss
// there (evicted under load) is silently skipped: the same tolerated
// imperfection activityObserver's own doc accepts for its map.
// listenerID is the role name (orchestrator roleListener.ID()); it is recorded
// as the config-bounded "role" label on both series (bead pg2-nimab).
func (e *Emitter) OnAccept(eventID, listenerID string) {
	e.mu.Lock()
	p, ok := e.pending[eventID]
	markKey := skipMarkKey(eventID, listenerID)
	_, skipped := e.skippedMarks[markKey]
	delete(e.skippedMarks, markKey)
	e.mu.Unlock()
	if !ok {
		return
	}
	if skipped {
		// The handler completed this accept as skipped (OnSkipped counted it): it
		// is NOT throughput, so the stall rule's progress clause ignores it, and
		// its latency is labeled apart from a real "accepted" completion.
		elapsedMS := float64(e.now().Sub(p.enqueuedAt)) / float64(time.Millisecond)
		e.RecordDispatchLatency(elapsedMS, "skipped", listenerID, p.typ)
		return
	}
	e.RecordThroughput(p.typ, listenerID)
	// Divide as a float rather than truncate through time.Duration.Milliseconds
	// (int64): that would floor 0.6ms to 0 and 4.9ms to 4, biasing every
	// sample low against the histogram's own sub-10ms buckets.
	elapsedMS := float64(e.now().Sub(p.enqueuedAt)) / float64(time.Millisecond)
	e.RecordDispatchLatency(elapsedMS, "accepted", listenerID, p.typ)
}

func skipMarkKey(eventID, listenerID string) string { return eventID + "\x00" + listenerID }

// OnSkipped implements orchestrator.SkippedObserver (structurally, without an
// import, like OnHandlerFailure): roleListener.Offer calls it inline, just before
// it returns an accepted OfferResult, when the handler's reply completed the event
// as skipped because it was moot (bead pg2-6t91v7). It counts the completion on
// MetricSkipped (type, role, reason) and marks the (eventID, listenerID) pair so
// the queue's OnAccept, which follows for the same pair, records no throughput:
// MetricThroughput stays the count of REAL completions, so the
// pg-router-queue-stalled progress clause (`increase(pg_router_throughput_total[10m])
// > 0`) is not fed by no-ops. reason is the handler's own tag, folded to a short
// bounded label (skipReasonLabel).
func (e *Emitter) OnSkipped(eventID, evtType, listenerID, reason string) {
	label := e.skipReasonLabel(reason)
	e.mu.Lock()
	if len(e.skippedMarks) >= skippedMarksCap {
		// A mark whose accept never arrived (it should not happen: Offer's accepted
		// return always reaches OnAccept): drop the lot rather than grow. The only
		// effect of a lost mark is one skipped event counted as throughput.
		e.skippedMarks = map[string]string{}
	}
	e.skippedMarks[skipMarkKey(eventID, listenerID)] = label
	e.mu.Unlock()
	e.skipped.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("type", evtType),
		attribute.String("role", listenerID),
		attribute.String("reason", label),
	))
}

// OnReofferedAfterShutdown implements orchestrator.ReofferObserver (structurally,
// without an import): roleListener.Offer calls it inline when it hands an offer
// back because the run context was cancelled, before Offer returns.
func (e *Emitter) OnReofferedAfterShutdown(listenerID string) {
	e.reoffered.Add(context.Background(), 1, metric.WithAttributes(attribute.String("role", listenerID)))
}

// OnSupervision implements orchestrator.SupervisionObserver (structurally): it
// sets the supervisors-per-session gauge for (role, session) from the finished
// dispatch's reply; the latest write wins. An empty session or supervisors below 1
// leaves the series untouched.
func (e *Emitter) OnSupervision(listenerID, session string, supervisors int) {
	if session == "" || supervisors < 1 {
		return
	}
	e.supervisors.Record(context.Background(), int64(supervisors), metric.WithAttributes(
		attribute.String("role", listenerID),
		attribute.String("session", session),
	))
}

// OnSideEffectCalls implements orchestrator.SideEffectCallsObserver
// (structurally): it adds each reported call's n to
// pg_router_role_side_effect_calls_total{role,site,callee,reason} and the
// dropped-entry count to the rejects counter (DEC-OBS-16). The reason is folded
// to the closed set, and a (site, callee) pair beyond participant.MaxCallPairs
// distinct pairs for the role reports as overflow, so the label set stays
// bounded whatever a payload prints. An entry with n below 1 is skipped.
func (e *Emitter) OnSideEffectCalls(listenerID string, calls []participant.Call, rejects int) {
	ctx := context.Background()
	if rejects > 0 {
		e.sideEffectReject.Add(ctx, int64(rejects), metric.WithAttributes(attribute.String("role", listenerID)))
	}
	for _, c := range calls {
		if c.N < 1 {
			continue
		}
		site, callee := c.Site, c.Callee
		e.mu.Lock()
		seen := e.callPairs[listenerID]
		if seen == nil {
			seen = map[[2]string]struct{}{}
			e.callPairs[listenerID] = seen
		}
		pair := [2]string{site, callee}
		if _, ok := seen[pair]; !ok {
			if len(seen) >= participant.MaxCallPairs {
				site, callee = participant.CallOverflow, participant.CallOverflow
			} else {
				seen[pair] = struct{}{}
			}
		}
		e.mu.Unlock()
		e.sideEffectCalls.Add(ctx, c.N, metric.WithAttributes(
			attribute.String("role", listenerID),
			attribute.String("site", site),
			attribute.String("callee", callee),
			attribute.String("reason", participant.CallReasonLabel(c.Reason)),
		))
	}
}

// OnDispatchActions implements orchestrator.DispatchActionsObserver
// (structurally): it adds one to pg_router_role_dispatch_actions_total{role,verb}
// per reported action. A verb that is not a short [a-z][a-z0-9_.-]* tag (a
// command payload prints its own) reports as "other", so the label set stays
// bounded.
func (e *Emitter) OnDispatchActions(listenerID string, actions []participant.Action) {
	ctx := context.Background()
	for _, a := range actions {
		verb := string(a.Verb)
		if !validEventTypeLabel(verb) {
			verb = "other"
		}
		e.dispatchActions.Add(ctx, 1, metric.WithAttributes(
			attribute.String("role", listenerID),
			attribute.String("verb", verb),
		))
	}
}

// skipReasonLabel bounds the skipped counter's reason label like eventTypeLabel
// bounds the type label: anything that is not a short [a-z][a-z0-9_.-]* tag, and
// every distinct value past maxSkipReasonLabels, becomes SkipReasonOther.
func (e *Emitter) skipReasonLabel(reason string) string {
	if !validEventTypeLabel(reason) {
		return SkipReasonOther
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.skipReasonSeen[reason]; ok {
		return reason
	}
	if len(e.skipReasonSeen) >= maxSkipReasonLabels {
		return SkipReasonOther
	}
	e.skipReasonSeen[reason] = struct{}{}
	return reason
}

// OnAcceptTiming implements eventqueue.TimingObserver (bead pg2-n7da9): it feeds
// the queue-wait and run-time histograms for one accepted dispatch, per role (the
// listener id) and FULL event type. Unlike OnAccept it needs no eventID
// correlation entry: the timing carries the type and both instants itself, so an
// event evicted from (or never seeded into) the correlation map is still measured.
func (e *Emitter) OnAcceptTiming(t eventqueue.DispatchTiming) {
	e.RecordQueueWait(t.Wait(), t.ListenerID, t.EventType)
	e.RecordRun(t.Run(), t.ListenerID, t.EventType)
}

// timingBuckets are the explicit bucket upper bounds, in seconds, of both the
// queue-wait and the run-time histogram: sub-second to two hours. The same set
// serves both so one panel can overlay them; a wait longer than two hours falls in
// the overflow bucket.
var timingBuckets = []float64{0.1, 0.5, 1, 2.5, 5, 10, 20, 30, 45, 60, 120, 300, 600, 1200, 1800, 3600, 7200}

// RecordQueueWait records how long an accepted event waited before role's offer
// went in-flight. evtType is the RAW event type; this method bounds it with
// eventTypeLabel. Exported for direct/test use; the production call site is
// OnAcceptTiming.
func (e *Emitter) RecordQueueWait(wait time.Duration, role, evtType string) {
	e.queueWait.Record(context.Background(), wait.Seconds(), metric.WithAttributes(
		attribute.String("role", role),
		attribute.String("type", e.eventTypeLabel(evtType)),
	))
}

// RecordRun records one accepted dispatch's synchronous handler run time; see
// RecordQueueWait for the labels.
func (e *Emitter) RecordRun(run time.Duration, role, evtType string) {
	e.run.Record(context.Background(), run.Seconds(), metric.WithAttributes(
		attribute.String("role", role),
		attribute.String("type", e.eventTypeLabel(evtType)),
	))
}

// maxEventTypeLabels bounds how many distinct full event-type label values the
// wait/run histograms will mint; UnknownEntityType collects the rest.
const maxEventTypeLabels = 64

// maxEventTypeLen caps the length of a full event-type label value.
const maxEventTypeLen = 64

// eventTypeLabel returns the label value for a FULL event type ("pr.changed",
// not the entity prefix EntityType reduces it to — the two verbs are different
// workloads, and telling them apart is the point of the wait/run split).
//
// Cardinality bound (bead pg2-n7da9), the same shape as EntityType's: the value
// set is fixed by configuration, never by traffic. Event types are
// config-bounded (core.Ingest rejects any type no binding declares). As a
// defence against a type that is not a short identifier (a restored durable
// row from an older config, a malformed type) anything not matching
// [a-z][a-z0-9_.-]* of at most maxEventTypeLen bytes maps to the single fallback
// UnknownEntityType, and at most maxEventTypeLabels distinct values are minted
// per process, the rest folding into the same fallback.
func (e *Emitter) eventTypeLabel(evtType string) string {
	if !validEventTypeLabel(evtType) {
		return UnknownEntityType
	}
	e.typeMu.Lock()
	defer e.typeMu.Unlock()
	if _, ok := e.typeSeen[evtType]; ok {
		return evtType
	}
	if len(e.typeSeen) >= maxEventTypeLabels {
		return UnknownEntityType
	}
	e.typeSeen[evtType] = struct{}{}
	return evtType
}

func validEventTypeLabel(t string) bool {
	if t == "" || len(t) > maxEventTypeLen {
		return false
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

// OnUnconsumedExpired increments the unconsumed-expired counter for the event's
// type — the concrete "no event misses" signal (INV-DISP-3), fired from the
// queue's expiry-sweep path.
func (e *Emitter) OnUnconsumedExpired(evtType string) {
	e.unconsumed.Add(context.Background(), 1, metric.WithAttributes(attribute.String("type", evtType)))
}

// OnExpiredPending implements eventqueue.ExpiredPendingObserver (DEC-OBS-13): one
// count per (event, listener) whose retention ended with the listener never having
// accepted the event. role is the listener id; type is bounded like the timing
// histograms' (eventTypeLabel).
func (e *Emitter) OnExpiredPending(evtType, listenerID string) {
	e.expiredPending.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("role", listenerID),
		attribute.String("type", e.eventTypeLabel(evtType)),
	))
}

// OnDeclined feeds the failure-rate counter from the queue's Dispatch path
// (eventqueue.Observer): a graceful pre-accept decline, one of the two
// delivery-side cases INV-FAIL-1 covers (the other, OnDispatchFailure below,
// fires from the same Dispatch pass for the OTHER class). evtType (widened in
// Task 2.3) is accepted for interface symmetry with the queue's other per-type
// hooks but is not part of the failure-rate label set; listenerID is the role
// name and IS recorded as the config-bounded "role" label (bead pg2-nimab,
// DEC-OBS-5) — the counter's "class" dimension is FailureClassDeclined, the
// one class knowable at this call site.
//
// reason (also widened in Task 2.3) WAS likewise discarded — that task's own
// doc named this "metrics-catalog growth, out of this task's scope" rather
// than forbidding it. Bead pg2-j4uwg is that growth: reason is now recorded
// verbatim as a SECOND, additive "reason" label on the SAME counter/class
// (never a new class — INV-OBS-1's "exactly two" delivery-side failure
// classes is unaffected), opaque to this package exactly like
// eventqueue.OfferResult.DeclineDetail's own doc describes — it is
// DeclineReason's coarse text ("busy"/"unavailable"/"none") by default, or a
// Listener-supplied detail when one was given (e.g. pg-router-ccpool-
// handler's "at-capacity" / "capacity-unknown", forwarded through
// orchestrator.roleListener.Offer). This is what makes
// pg_router_failures_total{class="declined"} distinguishable by reason
// rather than a single undifferentiated bucket.
func (e *Emitter) OnDeclined(_, listenerID, reason string) {
	if reason == ReasonShutdown {
		return
	}
	e.failures.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("class", FailureClassDeclined),
		attribute.String("role", listenerID),
		attribute.String("reason", reason),
	))
}

// OnDispatchFailure feeds the SAME failure-rate counter as OnDeclined, from
// the SAME queue Dispatch path (eventqueue.Observer), but labeled with the
// OTHER delivery-side class (INV-OBS-1): an outright dispatch failure where
// the core could not hand the event over at all — currently, a panic
// recovered from a Listener's Offer implementation (see
// eventqueue.Queue's offerSafely). evtType is NOT part of the failures label
// set (the class dimension is FailureClassDispatchFail and listenerID, the role
// name, is the config-bounded "role" label, bead pg2-nimab); it labels the
// per-event pg_router_dispatch_failed_total series, which this also increments.
func (e *Emitter) OnDispatchFailure(evtType, listenerID string) {
	e.recordDispatchFailed(evtType, listenerID)
	e.failures.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("class", FailureClassDispatchFail),
		attribute.String("role", listenerID),
	))
}

// OnHandlerFailure implements orchestrator.HandlerFailureObserver
// (structurally — this package deliberately does not import
// internal/orchestrator, the same decoupling eventqueue.Observer/
// core.IngestObserver/discover.SourceFailureObserver already follow here).
// It feeds the SAME failure-rate counter as OnDeclined/OnDispatchFailure,
// labeled with the THIRD delivery-side class (bead pg2-97539): a genuine,
// non-panic error the handler itself reported through roleListener.Offer's
// synchronous wireclient.Dispatch call, a case neither OnDeclined nor
// OnDispatchFailure's own call sites can ever observe (see
// FailureClassHandlerError's own doc for why). eventID/evtType are accepted
// for the same interface-symmetry reason OnDeclined/OnDispatchFailure's docs
// give and are likewise not part of the label set; the class dimension is
// FailureClassHandlerError. listenerID (this task, widening the interface
// for a per-role handler-failure tally) is likewise not part of this
// pool-wide metric's label set, so it is accepted and ignored here too.
//
// Reason (pg2-irowq, pg2-u2yub): an error carrying FloxUnavailableMarker carries
// reason=ReasonFloxUnavailable before anything else; else a triage role's failures carry
// reason=ReasonTriagerFailure (bulkhead, wins over every other reason); else a
// budget-stop sentinel carries reason=ReasonBudgetExceeded; else an error with
// BOTH upstream-killed sentinels carries reason=ReasonUpstreamKilled (pg2-fy2pm);
// else a usage-limit sentinel carries reason=ReasonUsageLimit (pg2-e0imq);
// else an error transient.Classify puts in class unavailable carries
// reason=ReasonUpstreamUnavailable (pg2-8o8x9d); else no reason.
func (e *Emitter) OnHandlerFailure(_, _, listenerID string, err error) {
	attrs := []attribute.KeyValue{
		attribute.String("class", FailureClassHandlerError),
		attribute.String("role", listenerID),
	}
	switch {
	case hasFloxMarker(err):
		// A failed flox activation is never routine and never bulkheaded: it is
		// the cause pg-router-flox-unavailable pages.
		attrs = append(attrs, attribute.String("reason", ReasonFloxUnavailable))
	case IsTriagerRole(listenerID):
		// Bulkhead (pg2-u2yub): triager failures never share the worker/
		// review failure-rate series, whatever their cause.
		attrs = append(attrs, attribute.String("reason", ReasonTriagerFailure))
	case hasBudgetSentinel(err):
		attrs = append(attrs, attribute.String("reason", ReasonBudgetExceeded))
	case err != nil && isUpstreamKilled(err.Error()):
		attrs = append(attrs, attribute.String("reason", ReasonUpstreamKilled))
	case hasUsageLimitSentinel(err):
		attrs = append(attrs, attribute.String("reason", ReasonUsageLimit))
	case isUpstreamUnavailable(err):
		attrs = append(attrs, attribute.String("reason", ReasonUpstreamUnavailable))
	}
	e.failures.Add(context.Background(), 1, metric.WithAttributes(attrs...))
}

func hasFloxMarker(err error) bool {
	return err != nil && strings.Contains(err.Error(), FloxUnavailableMarker)
}

func hasBudgetSentinel(err error) bool {
	return err != nil && strings.Contains(err.Error(), BudgetExceededSentinel)
}

func isUpstreamUnavailable(err error) bool {
	class, ok := transient.Classify(err)
	return ok && class == transient.ClassUnavailable
}

func hasUsageLimitSentinel(err error) bool {
	return err != nil && strings.Contains(err.Error(), UsageLimitSentinel)
}

// IsRoutineHandlerError reports whether a handler error is a routine sentinel:
// the role ran, and the error says only that it stopped on its budget or on a
// usage limit, or the role is a triager (whose failures are bulkheaded, see
// ReasonTriagerFailure). OnHandlerFailure's own classification uses the same
// three tests, so the progress gauges (OnRoleFailed) and the failure counter agree
// on what is routine.
func IsRoutineHandlerError(role string, err error) bool {
	return IsTriagerRole(role) || hasBudgetSentinel(err) || hasUsageLimitSentinel(err)
}

// isUpstreamKilled reports whether a handler error text carries
// UpstreamKilledScriptoutSentinel together with either
// UpstreamKilledSignalSentinel or UpstreamKilledDeadlineSentinel.
func isUpstreamKilled(msg string) bool {
	return strings.Contains(msg, UpstreamKilledScriptoutSentinel) &&
		(strings.Contains(msg, UpstreamKilledSignalSentinel) ||
			strings.Contains(msg, UpstreamKilledDeadlineSentinel))
}

// OnDispatchFailed implements orchestrator.DispatchFailedObserver
// (structurally, like OnHandlerFailure): a handler error ended a dispatch with
// no re-run after it, so the per-event failed-dispatch series counts it once.
// A retried attempt never reaches here (it reaches OnDispatchRetry), and
// pg_router_failures_total is untouched: OnHandlerFailure already counted the
// attempt there. The panic path counts through OnDispatchFailure instead, so the
// two are mutually exclusive per dispatch.
func (e *Emitter) OnDispatchFailed(evtType, listenerID string) {
	e.recordDispatchFailed(evtType, listenerID)
}

func (e *Emitter) recordDispatchFailed(evtType, listenerID string) {
	e.dispatchFailed.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("type", evtType),
		attribute.String("role", listenerID),
	))
}

// OnDispatchRefused implements orchestrator.DispatchRefusedObserver: a dispatch
// ended on a refused work-item lookup, which is counted here and not in the
// failed-dispatch series.
func (e *Emitter) OnDispatchRefused(evtType, listenerID string) {
	e.dispatchRefused.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("type", evtType),
		attribute.String("role", listenerID),
	))
}

// OnDispatchRetry implements orchestrator.DispatchRetryObserver
// (structurally, like OnHandlerFailure): it counts one re-run scheduled for a
// transiently failed dispatch, labeled by the config-bounded role name and the
// transient class (bead pg2-yu5y2).
func (e *Emitter) OnDispatchRetry(role, class string) {
	e.dispatchRetries.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("role", role),
		attribute.String("class", class),
	))
}

// OnDispatchRedrive implements orchestrator.DispatchRedriveObserver: it counts
// one redrive enqueued for a transiently failed event (ADR 0121).
func (e *Emitter) OnDispatchRedrive(role, class string) {
	e.dispatchRedrives.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("role", role),
		attribute.String("class", class),
	))
}

// OnDeduped implements both the extended core.IngestObserver contract AND
// (Task 2.3, pg2-84o3m.22) eventqueue.Observer's identically-named
// `OnDeduped(evtType string)` — one method necessarily answers both, since
// Go resolves interface satisfaction structurally. It increments the deduped
// counter, per type, when a duplicate id still retained in the queue
// (INV-EVT-3, bead pg2-cz31d) is absorbed — the metrics half of the Debug
// log line internal/core/ingest.go's handleIngestEvent already writes at
// that same res == eventqueue.Deduped branch. eventqueue.Queue.Enqueue's OWN
// OnDeduped call (fired for every producer, not just core's ingest path) is
// deliberately NOT ALSO routed here for an ingest-driven dedup — see
// cmd/pg-router/run.go's fanOutObserver.OnDeduped — so this counter is not
// double-incremented for the one event both hooks can see.
func (e *Emitter) OnDeduped(evtType string) {
	e.deduped.Add(context.Background(), 1, metric.WithAttributes(attribute.String("type", evtType)))
}

// OnEnqueueRejected implements eventqueue.RejectObserver: it counts one event
// admission the queue refused because the event log is at its hard limit
// (reason "log_full") or unwritable ("log_unwritable"), per event type.
func (e *Emitter) OnEnqueueRejected(evtType, reason string) {
	e.enqueueRejected.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("type", evtType), attribute.String("reason", reason),
	))
}

// OnUnknownTypeRejected increments the unknown-type counter for the rejected
// event's type — the metric half of INV-DISP-3's "the condition is recorded to
// logs and metrics", fired from the core's ingest path (it satisfies
// core.IngestObserver).
//
// It counts ONLY the first case, an event type no configured binding declares. An
// event whose binding is merely inactive this run is accepted and expires
// unconsumed, so it lands on OnUnconsumedExpired instead — the two conditions stay
// on separate counters because one is an error and the other is expected.
func (e *Emitter) OnUnknownTypeRejected(evtType string) {
	e.unknownType.Add(context.Background(), 1, metric.WithAttributes(attribute.String("type", evtType)))
}

// RecordFailure increments the failure-rate counter for a DELIVERY-SIDE
// failure class (INV-FAIL-1) — a pre-accept decline, a dispatch failure
// where pg-router could not hand the event over at all, or (bead pg2-97539)
// a non-panic error the handler itself reported. It is KEPT as the
// production entry point (OnDeclined calls it with FailureClassDeclined,
// OnDispatchFailure with FailureClassDispatchFail, OnHandlerFailure with
// FailureClassHandlerError) so the instrument itself, and any future
// delivery-side class, has one place to land; it is exported for direct use
// in tests.
//
// It is scoped DOWN, not repurposed: retryable / critical — everything
// POST-accept — is out of pg-router's measurement scope (operator scope-cut
// 2026-07-28) and MUST NOT be recorded here. There is no session-status
// callback to feed those classes from; internal/core dropped it outright (see
// that package's doc) because nothing in pg-router consumed a post-accept
// outcome.
//
// Operator ruling (Phillip, 2026-09-30, pg2-irowq) SUPERSEDES the earlier
// blanket exclusion for ONE resource-limit case: a handler error carrying the
// documented BudgetExceededSentinel is recorded under FailureClassHandlerError
// with reason=ReasonBudgetExceeded and a config-bounded role label (see
// OnHandlerFailure), so an operator can tell which role tripped its budget.
// It rides the handler-error text the core already receives; it is NOT a new
// session-status callback. Pool/limit/used/cap detail stays in the event text
// and the handler's eventlog, never in labels (ADR 0057).
func (e *Emitter) RecordFailure(class string) {
	e.failures.Add(context.Background(), 1, metric.WithAttributes(attribute.String("class", class)))
}

// Source-failure reasons: the closed set of values the "reason" label of
// MetricSourceFailures takes (bead pg2-hsla6). The label exists so an operator
// can tell a throttled GitHub budget from a dead backend from a daemon
// shutdown without reading logs; the alert pg-router-source-failure-rate
// aggregates it away (`sum by (source)`), so EVERY reason counts toward it.
const (
	// SourceFailureRateLimited: the backend refused because an upstream API
	// budget is exhausted or below its configured reserve (e.g. pg-connector-pr-github's
	// "GraphQL rate limit remaining (N) is below the configured reserve (M)", or
	// claude -p's "You've hit your individual spend limit").
	SourceFailureRateLimited = "rate-limited"
	// SourceFailureUnauthenticated: the backend reported scriptout "unauthenticated".
	SourceFailureUnauthenticated = "unauthenticated"
	// SourceFailureUnavailable: the backend reported scriptout "unavailable"
	// for any reason other than a rate limit.
	SourceFailureUnavailable = "unavailable"
	// SourceFailureNetwork: the host could not reach the upstream at all (no
	// link, DNS "no such host", "network is unreachable", gh's "error connecting
	// to <host>"), as opposed to an upstream that answered badly. Split out of
	// "unavailable" by bead pg2-sot3t: the 2026-10-11 awake Wi-Fi outage was 48.9%
	// of 7 days of reason=unavailable, so a persistent-failure view could not
	// tell "this host had no network" from "the upstream is broken". Retries
	// cannot help with no link, so nothing about retry behaviour keys on it.
	SourceFailureNetwork = "network"
	// SourceFailureTimeout: the attempt ran out its time budget and the child
	// was killed (the backend's 30s scriptout timeout, a SIGKILL, or a deadline
	// exceeded). Split out of "interrupted" by bead pg2-zdowv (DEC-OBS-8): it is
	// a genuine source problem, where a router-shutdown cancellation is not.
	SourceFailureTimeout = "timeout"
	// SourceFailureInterrupted: the attempt was cut short by a cancellation
	// that is NOT the router's own shutdown (that case is not a failure at all,
	// DEC-OBS-8) — e.g. a "context canceled" a backend reported from inside its
	// own process tree.
	SourceFailureInterrupted = "interrupted"
	// SourceFailureError: any other failure (non-zero exit with no
	// recognized backend class, malformed output, ...).
	SourceFailureError = "error"
)

// ClassifySourceFailure maps a pull-source query error onto one of the closed
// SourceFailure* reasons. The command query surfaces the backend's stderr
// inside the error text (the process boundary hides any errors.Is sentinel),
// so the backend classes are recognized by the pg-connector scriptout wire
// vocabulary ("scriptout: unavailable", "scriptout: unauthenticated") and the
// rate-limit phrasing, case-insensitively. Rate limiting is checked FIRST
// because a rate-limit breach also carries the generic "scriptout: unavailable"
// wrapper. A kill or deadline (SourceFailureTimeout) is checked before the
// generic "unavailable" wrapper too, so a backend that reports its own timeout
// as unavailable is still named a timeout. A host-side reachability failure
// (isNetworkFailure) is checked after those and before the generic
// "unavailable" wrapper, so it is named SourceFailureNetwork. A nil error classifies as
// SourceFailureError.
//
// A router-shutdown cancellation never reaches here: discover.runAndEnqueue
// does not report it to OnSourceFailure at all (DEC-OBS-8).
func ClassifySourceFailure(err error) string {
	if err == nil {
		return SourceFailureError
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "below the configured reserve") || strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "spend limit") || strings.Contains(msg, "usage limit"):
		// "spend limit" / "usage limit" is claude -p's own account-quota text
		// (pg-connector-thread-slack surfaces its stdout envelope, pg2-ezwut);
		// it is a budget exhaustion like the GraphQL reserve, not a dead backend.
		return SourceFailureRateLimited
	case strings.Contains(msg, "scriptout: unauthenticated"):
		return SourceFailureUnauthenticated
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "signal: killed") || strings.Contains(msg, "deadline exceeded"):
		return SourceFailureTimeout
	case isNetworkFailure(msg):
		return SourceFailureNetwork
	case strings.Contains(msg, "scriptout: unavailable"):
		return SourceFailureUnavailable
	case errors.Is(err, context.Canceled) || strings.Contains(msg, "context canceled"):
		return SourceFailureInterrupted
	}
	return SourceFailureError
}

// IsSourceBackoff reports whether err is a backend's deliberate reserve-guard
// back-off (pg-connector's "GraphQL rate limit remaining (N) is below the
// configured reserve (M)"), as opposed to a real failure (bead pg2-bbz1v). Only
// that guard qualifies: an exhausted quota ("API rate limit exceeded", claude's
// spend or usage limit) is still a failure, though ClassifySourceFailure names
// all of them rate-limited.
func IsSourceBackoff(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "below the configured reserve")
}

// isNetworkFailure reports whether the lowercased error text says the host
// could not reach the upstream (pg2-sot3t). The markers are deliberately the
// narrow, unambiguous ones seen in the router's own stderr: a DNS miss ("no such
// host", "temporary failure in name resolution"), a routing failure ("network
// is unreachable", "no route to host") and gh's two-line "error connecting to
// <host>" + "check your internet connection". "connection refused" and
// "i/o timeout" are NOT markers: an upstream that is down or slow produces
// them too, and "error connecting to" alone is not enough because a local
// backend can say it about its own server.
func isNetworkFailure(msg string) bool {
	for _, marker := range []string{
		"no such host",
		"temporary failure in name resolution",
		"network is unreachable",
		"no route to host",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return strings.Contains(msg, "error connecting to") && strings.Contains(msg, "check your internet connection")
}

// registerSourceGauges seeds srcLastSuccess with start for every source whose
// interval is positive and registers the three observable gauges reading it
// (last-success timestamp, last-success age, expected interval).
func (e *Emitter) registerSourceGauges(m metric.Meter, sources map[string]time.Duration, start time.Time, statePath string) error {
	intervals := make(map[string]time.Duration, len(sources))
	e.srcLastSuccess = make(map[string]time.Time, len(sources))
	for name, iv := range sources {
		if iv <= 0 {
			continue
		}
		intervals[name] = iv
		e.srcLastSuccess[name] = start
	}
	if statePath != "" {
		e.srcStatePath = statePath
		e.srcPersisted = map[string]time.Time{}
		for name, at := range loadSourceState(statePath) {
			if _, ok := e.srcLastSuccess[name]; ok && !at.IsZero() && !at.After(start) {
				e.srcLastSuccess[name] = at
				e.srcPersisted[name] = at
			}
		}
	}
	if _, err := m.Float64ObservableGauge(
		MetricSourceLastSuccess,
		metric.WithUnit("s"),
		metric.WithDescription("Unix time of each pull source's last successful pass (a gate- or halt-paused pass also advances it; a failed pass does not); starts at process start; a wall-clock reading kept for dashboards, the persistent-failure alert reads the last_success_age gauge (DEC-OBS-4)"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			e.srcMu.Lock()
			defer e.srcMu.Unlock()
			for name, at := range e.srcLastSuccess {
				o.Observe(float64(at.UnixNano())/1e9, metric.WithAttributes(attribute.String("source", name)))
			}
			return nil
		}),
	); err != nil {
		return err
	}
	// The age is computed here, at collect time, not stored: it must keep
	// growing while a source goes unserved, and it must be measured on the
	// monotonic clock (WithAwakeSince) so a host sleep does not count. A reading
	// below zero (a clock stepped backwards in a test) is reported as 0.
	if _, err := m.Float64ObservableGauge(
		MetricSourceLastSuccessAge,
		metric.WithUnit("s"),
		metric.WithDescription("seconds since each pull source's last successful pass (a gate- or halt-paused pass also resets it; a failed pass does not), measured at collection on the router's monotonic clock, which does not advance while the host sleeps; 0 at process start (DEC-OBS-4)"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			e.srcMu.Lock()
			defer e.srcMu.Unlock()
			for name, at := range e.srcLastSuccess {
				o.Observe(max(e.awakeSince(at), 0).Seconds(), metric.WithAttributes(attribute.String("source", name)))
			}
			return nil
		}),
	); err != nil {
		return err
	}
	_, err := m.Float64ObservableGauge(
		MetricSourceExpectedInterval,
		metric.WithUnit("s"),
		metric.WithDescription("each pull source's configured period in seconds, the base of the persistent-failure alert threshold (DEC-OBS-4)"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			for name, iv := range intervals {
				o.Observe(iv.Seconds(), metric.WithAttributes(attribute.String("source", name)))
			}
			return nil
		}),
	)
	return err
}

// OnSourceSucceeded implements discover.SourceFailureObserver: it advances the
// source's last-success gauge to now, which also resets its age gauge to 0. A
// source not registered via WithPullSources is ignored.
func (e *Emitter) OnSourceSucceeded(source string) { e.advanceSource(source) }

// OnSourcePaused implements discover.SourceFailureObserver: a pass skipped
// because a gate blocks the source or the log-size limit halted the emitters is
// a deliberate pause, not a failure, so it advances the gauge exactly like a
// success (DEC-OBS-4). Without this, a 60-minute pause would make every pull
// source look as if it had stopped succeeding.
func (e *Emitter) OnSourcePaused(source string) { e.advanceSource(source) }

func (e *Emitter) advanceSource(source string) {
	e.srcMu.Lock()
	defer e.srcMu.Unlock()
	if _, ok := e.srcLastSuccess[source]; !ok {
		return
	}
	// e.now() keeps the monotonic reading the age gauge subtracts (see
	// srcLastSuccess): do not strip it here.
	now := e.now()
	e.srcLastSuccess[source] = now
	if e.srcPersisted != nil {
		e.srcPersisted[source] = now
	}
	e.saveSourceStateLocked()
}

// sourceDurationBuckets are the pg_router_source_duration_seconds boundaries:
// sub-second to the 30s scriptout timeout (30 and 45 straddle it) and beyond.
var sourceDurationBuckets = []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 45, 60, 120, 300}

// registerSourceTiming registers the attempt-duration histogram and the
// in-flight children gauge (bead pg2-zdowv, DEC-OBS-8). sources seeds the
// gauge so each pull source has a 0 series from start.
func (e *Emitter) registerSourceTiming(m metric.Meter, sources map[string]time.Duration) error {
	for name, iv := range sources {
		if iv > 0 {
			e.srcInflight[name] = 0
		}
	}
	h, err := m.Float64Histogram(
		MetricSourceDuration,
		metric.WithUnit("s"),
		metric.WithDescription("how long one pull-source query attempt ran, per source, success or failure; attempts cut short by router shutdown are not recorded (DEC-OBS-8)"),
		metric.WithExplicitBucketBoundaries(sourceDurationBuckets...),
	)
	if err != nil {
		return err
	}
	e.srcDuration = h
	_, err = m.Int64ObservableGauge(
		MetricSourceInflightChildren,
		metric.WithUnit("{process}"),
		metric.WithDescription("pull-source query attempts (child processes) currently running, per source (DEC-OBS-8)"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			e.srcMu.Lock()
			defer e.srcMu.Unlock()
			for name, n := range e.srcInflight {
				o.Observe(int64(n), metric.WithAttributes(attribute.String("source", name)))
			}
			return nil
		}),
	)
	return err
}

// OnSourceAttemptStart implements discover.SourceFailureObserver: one more
// child process is running for source.
func (e *Emitter) OnSourceAttemptStart(source string) {
	e.srcMu.Lock()
	defer e.srcMu.Unlock()
	e.srcInflight[source]++
}

// OnSourceAttemptEnd implements discover.SourceFailureObserver: the child for
// source has ended. elapsed is recorded in the duration histogram unless the
// attempt was cut short by the router's own shutdown (its truncated duration
// says nothing about the source).
func (e *Emitter) OnSourceAttemptEnd(source string, elapsed time.Duration, shutdown bool) {
	e.srcMu.Lock()
	if e.srcInflight[source] > 0 {
		e.srcInflight[source]--
	}
	e.srcMu.Unlock()
	if shutdown {
		return
	}
	e.srcDuration.Record(context.Background(), elapsed.Seconds(),
		metric.WithAttributes(attribute.String("source", source)))
}

// OnSourceFailure implements discover.SourceFailureObserver (the interface is
// defined in internal/discover to keep the dependency direction the queue's
// own Observer already uses: the producer side declares the hook, metrics
// implements it). It increments the source-failures counter for a pull
// source whose query attempt failed — whether it will be retried after
// backoff or is the final give-up attempt (INV-FAIL-3, register gap R21 /
// beads pg2-00jpn, pg2-jgbnp) — the metrics half of the log lines
// discover.go's runAndEnqueue writes at those points. The series carries the
// ClassifySourceFailure reason of err (bead pg2-hsla6). A backend's deliberate
// reserve-guard back-off (IsSourceBackoff) is counted on MetricSourceBackoff
// INSTEAD, never on this counter (bead pg2-bbz1v).
func (e *Emitter) OnSourceFailure(source string, err error) {
	if IsSourceBackoff(err) {
		e.sourceBackoff.Add(context.Background(), 1, metric.WithAttributes(
			attribute.String("source", source),
		))
		return
	}
	e.sourceFailures.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("source", source),
		attribute.String("reason", ClassifySourceFailure(err)),
	))
}

// FrontierAge is one lane's frontier-age reading.
type FrontierAge struct {
	Query string
	Lane  string
	Age   time.Duration
}

// SetFrontierAges installs the source of the frontier-age gauge, read at scrape
// time (nil clears it).
func (e *Emitter) SetFrontierAges(fn func() []FrontierAge) {
	if fn == nil {
		e.frontierAges.Store(nil)
		return
	}
	e.frontierAges.Store(&fn)
}

// OnAckAbandoned counts one event of query's lane abandoned by the hold limit.
func (e *Emitter) OnAckAbandoned(query, eventType string) {
	e.ackAbandoned.Add(context.Background(), 1, metric.WithAttributes(attribute.String("query", query), attribute.String("type", eventType)))
}

// OnSettleFailure counts one failed settle invocation for query.
func (e *Emitter) OnSettleFailure(query string) {
	e.settleFailures.Add(context.Background(), 1, metric.WithAttributes(attribute.String("query", query)))
}

// RecordThroughput increments the throughput counter, per type and role, for an event
// dispatched and accepted (STORY-OBS-1). Exported for direct/test use; its
// production call site is OnAccept, fed from the pending map OnEnqueue
// populates — eventqueue.Observer.OnAccept's signature carries (eventID,
// listenerID) only, not the event's type, so OnAccept recovers it the same
// way cmd/pg-router/run.go's activityObserver already does for the identical
// gap (see that type's own doc) rather than widening the Observer interface.
func (e *Emitter) RecordThroughput(evtType, role string) {
	e.throughput.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("type", evtType),
		attribute.String("role", role),
	))
}

// RecordDispatchLatency records the elapsed time, in milliseconds, from an
// event's enqueue to a settling dispatch outcome (STORY-OBS-1) — the
// catalog's one histogram, labeled by outcome, role (the accepting
// listener's role name, bead pg2-nimab) and type (the event's entity type,
// EntityType(evtType), bead pg2-sve9v). Exported for direct/test use;
// its production call site is OnAccept (see RecordThroughput's doc for the
// shared pending-map mechanics), which always passes "accepted" today — the
// one outcome OnAccept can observe. A future outcome (e.g. a final,
// terminal-settle decline or dispatch failure) needs
// eventqueue.Observer.OnDeclined/OnDispatchFailure to learn a terminal-settle
// flag first (they currently fire on every retry attempt, not only the one
// that settles the pair) — deliberately deferred (operator decision,
// 2026-09-18); labeling from the start means adding it later is a new call
// site, not another signature break.
//
// evtType is the RAW event type (e.g. "pr.changed"); this method reduces it
// with EntityType, so callers never pass a pre-reduced value and the label's
// bound is enforced in one place.
func (e *Emitter) RecordDispatchLatency(ms float64, outcome, role, evtType string) {
	e.dispatchLatency.Record(context.Background(), ms, metric.WithAttributes(
		attribute.String("outcome", outcome),
		attribute.String("role", role),
		attribute.String("type", EntityType(evtType)),
	))
}

// UnknownEntityType is the fixed fallback value of the dispatch-latency
// histogram's "type" label for an event type EntityType cannot reduce to an
// entity type (empty, a leading ".", or a prefix that is not a short
// lowercase identifier).
const UnknownEntityType = "other"

// maxEntityTypeLen caps the length of an entity-type label value. Real
// entity types are short words ("pr", "issue", "thread"); anything longer is
// not one.
const maxEntityTypeLen = 32

// EntityType reduces an event type to the entity type that is the
// dispatch-latency histogram's "type" label: the segment before the first
// ".", so "pr.changed" -> "pr", "pr.reconcile" -> "pr". An event type with
// no "." is its own entity type ("bead" -> "bead").
//
// Cardinality bound (bead pg2-sve9v): the label's value set is fixed by
// configuration, never by event traffic, for three reasons. (1) Event types
// are config-bounded: core.Ingest rejects any type no configured binding
// declares, so the set of types is declared in configuration. (2) Reducing to the
// first segment collapses the per-entity verbs (pr.new, pr.changed,
// pr.reconcile, ...) into one value per entity, so the set is at most the
// number of distinct entity prefixes in the config (pr, issue, thread, ...),
// no ids. (3) As a defence against a type that is not a short lowercase
// identifier (a restored durable-queue row from an older config, a malformed
// type), anything not matching [a-z][a-z0-9_-]* of at most maxEntityTypeLen
// bytes maps to the single fallback UnknownEntityType rather than becoming a
// new series. The raw, per-verb type stays available, unreduced, on the
// throughput counter's own "type" label.
func EntityType(evtType string) string {
	seg, _, _ := strings.Cut(evtType, ".")
	if seg == "" || len(seg) > maxEntityTypeLen {
		return UnknownEntityType
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-'):
		default:
			return UnknownEntityType
		}
	}
	return seg
}

// Reader is a value-read-back handle over the catalog's current counter
// values (INTF-MON pull; Task 3.6-prereq). It wraps an OTel
// sdkmetric.ManualReader — a sibling of Emitter, not a method on it, because
// the read side needs a handle bound at MeterProvider CONSTRUCTION time (an
// OTel reader is fixed into a MeterProvider's option list when the provider
// is built, and Emitter is constructed AFTER the MeterProvider already
// exists, from an mp it merely calls Meter() on). See NewReadableProvider,
// which builds both together.
type Reader struct {
	reader *sdkmetric.ManualReader
}

// NewReadableProvider returns a fresh OTel SDK MeterProvider with a
// ManualReader wired in, plus the Reader handle that collects from it. Any
// instrument created via Meter() on the returned MeterProvider (e.g. by
// passing it to New) can have its current value read back through the
// returned Reader's Snapshot — this is what lets core.Service answer
// mon.read (Task 3.6) without the metrics package depending on
// internal/core, or internal/core depending on the OTel SDK's concrete
// exporter types.
//
// This is a DIFFERENT default from Config.Meter()'s own documented default
// (the no-op provider, INV-OBS-1 / Task 3.3 binding decision: "core stays
// unaware of any concrete monitoring backend"): a no-op provider's
// instruments never record anything, so it can never answer a read-back
// query. cmd/pg-router's bootCore is expected to call this ONLY when no
// deployment-bound MeterProvider is configured (cfg.MeterProvider unset) —
// see its resolveMeterProvider — never as a second reader retrofitted onto
// an already-constructed external provider, which the OTel SDK does not
// support.
func NewReadableProvider() (metric.MeterProvider, *Reader) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	return mp, &Reader{reader: reader}
}

// Snapshot collects the catalog's current values from every instrument
// registered on the MeterProvider NewReadableProvider returned alongside
// this Reader. It returns OTel's own neutral snapshot type
// (metricdata.ResourceMetrics — see the package doc's "a neutral standard,
// not a mandated backend") rather than a pg-router-specific shape: filtering
// it down to one sink's configured subset and translating it into the
// mon.read-reply wire shape is Task 3.6's job, not this prereq's (Task 3.6
// Binding decisions).
func (r *Reader) Snapshot(ctx context.Context) (metricdata.ResourceMetrics, error) {
	var rm metricdata.ResourceMetrics
	if err := r.reader.Collect(ctx, &rm); err != nil {
		return metricdata.ResourceMetrics{}, err
	}
	return rm, nil
}

// Flush forces every metric reader registered on mp to collect and export
// immediately, rather than waiting for its own periodic tick. This is what
// lets a short run — one that starts and finishes between two periodic
// collections — still report what it emitted (INV-OBS-1): callers that are
// about to exit (e.g. `run-until-idle`) call this right before returning.
//
// mp that does not support flushing (the no-op default,
// go.opentelemetry.io/otel/metric/noop.NewMeterProvider) is left untouched —
// that MUST be a safe no-op, never an error, since a MeterProvider is free to
// not implement ForceFlush at all.
func Flush(ctx context.Context, mp metric.MeterProvider) error {
	if f, ok := mp.(interface {
		ForceFlush(context.Context) error
	}); ok {
		return f.ForceFlush(ctx)
	}
	return nil
}

// registerLogLimitGauges registers the log-size limit's observable gauges over
// fn (see WithLogLimitStatus). Each observes nothing while ready (WithQueueReady)
// says the queue fn reads is not there yet.
func registerLogLimitGauges(m metric.Meter, fn func() eventqueue.LimitStatus, ready func() bool) error {
	if _, err := m.Int64ObservableGauge(
		MetricQueueLogLimitBytes,
		metric.WithUnit("By"),
		metric.WithDescription("the hard size limit of the event-queue write-ahead log (max_log_bytes); at or above it new events are rejected"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if !ready() {
				return nil
			}
			o.Observe(fn().HardBytes)
			return nil
		}),
	); err != nil {
		return err
	}
	if _, err := m.Float64ObservableGauge(
		MetricQueueLogPercent,
		metric.WithUnit("%"),
		metric.WithDescription("size of the event-queue write-ahead log as a percentage (0-100, may exceed 100) of its hard limit"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			if !ready() {
				return nil
			}
			o.Observe(fn().Percent())
			return nil
		}),
	); err != nil {
		return err
	}
	if _, err := m.Int64ObservableGauge(
		MetricEmittersHalted,
		metric.WithUnit("{state}"),
		metric.WithDescription("1 while polled command-source emitters are not being polled because the event log is past its soft size threshold or unwritable, else 0; not a gate (timers, listeners and pushed events keep running)"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if !ready() {
				return nil
			}
			v := int64(0)
			if fn().EmittersHalted {
				v = 1
			}
			o.Observe(v)
			return nil
		}),
	); err != nil {
		return err
	}
	if _, err := m.Int64ObservableGauge(
		MetricLogRejecting,
		metric.WithUnit("{state}"),
		metric.WithDescription("1 per reason (log_full, log_unwritable) while the event log is in that state and refusing new events, else 0"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if !ready() {
				return nil
			}
			st := fn().State
			for _, reason := range []string{eventqueue.ReasonLogFull, eventqueue.ReasonLogUnwritable} {
				v := int64(0)
				if st == reason {
					v = 1
				}
				o.Observe(v, metric.WithAttributes(attribute.String("reason", reason)))
			}
			return nil
		}),
	); err != nil {
		return err
	}
	return nil
}

// OnProducerTick records the outcome of one producer tick (the load-backoff
// decision in cmd/pg-router's runOneTick): skipped=true sets the
// MetricProducerLoadBackoff gauge and counts a skipped tick; skipped=false
// clears the gauge.
func (e *Emitter) OnProducerTick(skipped bool) {
	if !skipped {
		e.loadBackoff.Store(0)
		return
	}
	e.loadBackoff.Store(1)
	e.ticksSkipped.Add(context.Background(), 1)
}
