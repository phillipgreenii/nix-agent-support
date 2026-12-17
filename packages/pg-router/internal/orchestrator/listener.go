package orchestrator

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/backoff"
	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/discover"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/roles"
	"github.com/phillipgreenii/pg-router/internal/wireclient"
)

// ResourceLimitObserver is notified when one Offer's dispatch ends because
// the role hit its OWN resource ceiling — the glossary's "resource-limit"
// outcome (`packages/pg-router/docs/behavior/glossary.md`'s "Outcomes"
// section): "a capacity or quota ceiling was reached... not a defect, and
// the handler will be able again once the ceiling lifts." Before docket
// pg2-oju6w's Task 5.4 the only producer was the budget watchdog's hard
// stop (watchdog.ErrBudgetExceeded, internal/watchdog) racing a ccpool
// role's wait in-process (executor's workerWaitWithWatchdog); Task 5.2/5.3
// moved that entire mechanism out to the registered handler participant
// (packages/pg-router-handlers), so this hook currently has NO
// producer left to fire it at all — the wire protocol has no equivalent
// signal yet (docs/decisions/wire.md names no resource-limit exit code or
// reply field). This is not a NEW gap Task 5.4 introduces: it widens the
// SAME already-recorded realization gap the note below describes, one
// level further than "surfaced only on the handler's own surface" — for
// now, not surfaced at all. Offer would observe it INLINE, before it
// returns its (accepted) OfferResult — the same synchronous dispatch-reply
// path Offer already reports every other outcome through (its own doc: "no
// deferred/async form on this bridge"), never the async session-status
// callback internal/core dropped 2026-07-28 (that package's own doc) — so
// this hook does not reopen that decision, nor the internal/metrics
// post-accept scope-cut (metrics.go's package doc): it is a separate,
// ring-only signal cmd/pg-router/run.go's activityObserver wires into
// internal/activity.Ring, not a metrics counter.
//
// (Realization note, `packages/pg-router/docs/behavior/README.md`'s
// "Realization gaps" register: the generic contract's INV-FAIL-1 states a
// post-accept outcome is surfaced only "on the handler's own surface,"
// never back to the core. roleListener IS the INTF-HANDLER boundary from
// the queue's own point of view, so this hook is a recorded gap against
// that invariant — a similar-shaped core/handler-boundary gap to the one
// INV-WORKFLOW-1's work-outcome row used to carry against buildResult,
// before docket pg2-oju6w's Task 5.5 closed it (bead pg2-ctqo2); not a new
// exception invented here.)
type ResourceLimitObserver interface {
	// OnResourceLimit fires once per dispatch whose handler-side outcome
	// was a resource-limit hit. eventID is the accepted event's own ID —
	// the SAME id eventqueue.Observer.OnAccept receives moments later for
	// this identical accept (both derive from this one synchronous Offer
	// call) — so a consumer can correlate this signal with, and override,
	// the eventqueue's own default "delivered" recording for that accept.
	// evtType is the event's Type, matching every other per-event Observer
	// hook in this codebase (e.g. eventqueue.Observer.OnDispatchFailure).
	OnResourceLimit(eventID, evtType string)
}

// HandlerFailureObserver is notified when Offer's synchronous dispatch to
// the registered handler participant returns a genuine, non-panic error the
// handler itself reported — bead pg2-97539's gap. Per ADR 0056's "A
// queue->executor Listener bridge" (this file's own package doc pointer),
// Offer runs wireclient.Dispatch synchronously and "always reports
// acceptance": a handler-internal error (e.g. wireclient: role "review"
// exited 1: <bead>: session exited before completing) is neither the
// pre-accept eventqueue.Observer.OnDeclined case (a graceful busy/
// unavailable decline, checked BEFORE dispatch even runs) nor the
// eventqueue.Observer.OnDispatchFailure case (fed ONLY from a panic
// recovered by the queue's own offerSafely, never from this Offer's own
// error return) — so before this hook existed, that error was logged by
// emitResult and otherwise dropped: pg_router_failures_total never
// incremented for it. errBusy (wireclient.ErrBusy, mapped to
// eventqueue.DeclineBusy) is deliberately EXCLUDED from this hook — that
// case already lands on FailureClassDeclined via the eventqueue.Observer
// path, so routing it here too would double-count it under a second class.
// eventID/evtType match ResourceLimitObserver's own signature and
// capture-at-construction pattern (the same roleListener field group,
// nil-safe: no configured observer is a no-op, matching every other hook in
// this group). listenerID is the role name (roleListener.ID()) that
// produced the failure -- added by this task so a per-listener failure
// count can be recorded, mirroring eventqueue.Observer.OnDeclined's own
// listenerID parameter.
type HandlerFailureObserver interface {
	OnHandlerFailure(eventID, evtType, listenerID string, err error)
}

// SkippedObserver is notified when Offer's dispatch was ACCEPTED and COMPLETED
// by the handler as skipped (bead pg2-6t91v7): the handler's reply carried the
// optional skipped reason because the event was moot (its bead already closed, its
// PR merged, ...). The offer is an ordinary accept for the queue, which settles
// the event on its first offer, so the head of a serial per-handler queue is never
// blocked by a dead event. The observer is what keeps that no-op out of the
// progress signals: OnSkipped fires before Offer returns, so the queue's OnAccept
// for the same (eventID, listenerID) that follows moments later can be told apart
// from a real completion. internal/metrics.Emitter counts it on
// pg_router_skipped_total and does NOT advance pg_router_throughput_total (the
// progress clause of the pg-router-queue-stalled rule), so a stream of moot skips
// cannot make a stuck queue look like it is progressing. A skipped offer is also
// not role progress (RoleProgressObserver is not told it succeeded).
type SkippedObserver interface {
	OnSkipped(eventID, evtType, listenerID, reason string)
}

// ReofferObserver is notified when Offer hands an event back because the run
// context was cancelled (the shutdown decline): the next router re-offers such an
// event by construction, and the queue keeps no attempt history to detect it
// later, so the hand-back itself is the place to count it. It fires before Offer
// returns, which is before the shutdown path flushes and exits.
// internal/metrics.Emitter counts it on
// pg_router_events_reoffered_after_shutdown_total{role}.
type ReofferObserver interface {
	OnReofferedAfterShutdown(listenerID string)
}

// SupervisionObserver is notified of the supervision report a finished dispatch's
// reply carried (the ccpool session's external id and the supervisor count a lease
// takeover returned), only when both were present and valid.
// internal/metrics.Emitter sets pg_router_supervisors_per_session{role,session}
// from it (last write wins).
type SupervisionObserver interface {
	OnSupervision(listenerID, session string, supervisors int)
}

// DispatchActionsObserver is notified of the actions a finished dispatch's
// reply outcome reported. internal/metrics.Emitter adds one per action to
// pg_router_role_dispatch_actions_total{role,verb}.
type DispatchActionsObserver interface {
	OnDispatchActions(listenerID string, actions []participant.Action)
}

// SideEffectCallsObserver is notified of the side-effect calls a finished
// dispatch's reply outcome carried in its "calls" trailer (DEC-OBS-16): the
// validated calls and the count of entries the handler dropped as malformed.
// internal/metrics.Emitter adds each call's n to
// pg_router_role_side_effect_calls_total{role,site,callee,reason}.
type SideEffectCallsObserver interface {
	OnSideEffectCalls(listenerID string, calls []participant.Call, rejects int)
}

// RoleProgressObserver is notified of what each offer to a role came to, for
// the per-role progress gauges (pg_router_role_last_progress_age_seconds,
// pg_router_role_unsuccessful_since_progress, pg_router_role_busy_since_progress;
// docket pg2-12gr4.8, design section 5). Offer calls it where the handler error
// and the decline kind are in hand. The observer, not Offer, decides what counts:
// internal/metrics.Emitter treats a nil error and a routine-sentinel error as
// progress, any other error as unsuccessful, and classifies a decline kind
// (fault: unsuccessful, neutral: neither, anything else: busy).
//
// Stated gaps in the design, implemented as the literal list: an unavailable
// role (Offer's first return, no handler called) moves no counter, and "a
// dispatch-retry hand-back is counted once" is read as the handler error that
// precedes the hand-back being counted once (OnRoleFailed), the hand-back itself
// adding nothing. A shutdown hand-back is not counted.
type RoleProgressObserver interface {
	// OnRoleSucceeded: an accepted offer whose handler returned no error.
	OnRoleSucceeded(role string)
	// OnRoleFailed: the handler returned err (not a decline, not a shutdown
	// hand-back); the offer may then be handed back for a dispatch retry.
	OnRoleFailed(role string, err error)
	// OnRoleDeclined: the handler declined with exit 9; kind is the body's raw
	// optional kind, "" when absent.
	OnRoleDeclined(role, kind string)
}

// roleListener implements eventqueue.BackoffListener (INV-FAIL-2, Task 1.3):
// a compile-time check that a future signature drift on either interface
// fails the build here rather than silently degrading a role back to the
// queue's own WithRetryBackoff default.
var (
	_ eventqueue.BackoffListener = (*roleListener)(nil)
)

// roleListener bridges the durable event queue to wireclient.Dispatch, which
// sends handler.dispatch to whichever handler participant is registered for
// role (INTF-HANDLER, core side; Task 5.4 replaces the retired in-process
// executor.For(role).Dispatch call here) — the queue->handler Listener
// bridge (bead
// pg2-f3mcb.2, queue-as-universal-intermediary). ID/Matches close over the
// configured role; Offer runs the dispatch INLINE and reports an INLINE
// completion (interfaces.md "Reply (sync)"): the offer call itself IS the
// handler session, so by the time Offer returns an ACCEPTED OfferResult, the
// event has been fully worked, never merely accepted.
//
// *** It deliberately tracks NO count of its own — no in-flight tally, no busy
// threshold. *** INV-CONC-1 forbids the core (and this adapter is core-side)
// from holding any such number: capacity is the handler's own business. The
// ONLY concurrency control here is structural and comes free from
// eventqueue.Queue.Dispatch itself — one outstanding offer per registered
// Listener per pass (the per-handler serial FIFO, ADR 0031 / DEC-EVENT-2) — so
// this type MUST NOT grow an inflight/busy field. Today (Task 2.2) it always
// reports OfferResult{Accepted: true, Decline: eventqueue.DeclineNone}: a
// synchronous handler that can always take custody has, as yet, no signal to
// decline on. Task 2.3 wires a genuine DeclineBusy through this SAME method,
// but from an OBSERVED command-exit signal (executor.ErrBusy), never from a
// core-tracked capacity number — the boundary this bead's convergence
// established (the former `n := r.Cap - bus.Inflight(r.Name)`) stays intact.
type roleListener struct {
	o    *Orchestrator
	role roles.Role
	// ctx is the run's own long-lived context (from `run` / `run-until-idle`),
	// carried here because eventqueue.Listener.Offer takes no context of its
	// own — the queue's Dispatch loop offers synchronously and does not thread
	// one through. Using the run's ctx (rather than context.Background()) keeps
	// a dispatch responsive to the run's own cancellation (e.g. SIGINT), since
	// the executor and its watchdog/budget polling already select on it.
	ctx context.Context
	// poolDefault is the pool-wide handler retry cadence (cfg.RetryBackoff,
	// INV-FAIL-2) this listener falls back to when its own role carries the
	// zero backoff.Policy — Task 1.3. Config decode already merges
	// [role.retry] onto the pool default for a CONFIG-decoded role (so
	// role.RetryBackoff is never zero there even absent an override), which
	// means in practice this fallback matters only for a BUILT-IN role
	// (roles.BuiltinRoleSet never sets RetryBackoff at all). Captured once at
	// construction (NewListener) rather than read from o.Cfg live, so a
	// listener's cadence stays stable for its whole life even if o.Cfg were
	// ever mutated after boot.
	poolDefault backoff.Policy
	// reg is the core.Registry Offer consults for this role's self-status /
	// lifecycle availability (Task 2.3, pg2-84o3m.22 Step 2.3.3) — captured
	// once at construction from o.Registry, the same capture-at-construction
	// pattern poolDefault uses. nil (o.Registry unset, every pre-Task-2.3
	// test) disables the check: Offer never consults it and behaves exactly
	// as before this field existed.
	reg *core.Registry
	// resourceLimitObs is notified of a resource-limit hit (this bead,
	// pg2-fm2gw) — captured once at construction from o.ResourceLimitObserver,
	// the same capture-at-construction pattern reg/poolDefault use. nil (the
	// default, and every pre-this-bead test) disables the notification
	// entirely: Offer still runs the identical errors.Is check but skips the
	// call, matching this package's behavior before this field existed.
	resourceLimitObs ResourceLimitObserver
	// handlerFailureObs is notified of a genuine, non-panic handler error
	// (this bead, pg2-97539) — captured once at construction from
	// o.HandlerFailureObserver, the same capture-at-construction pattern
	// reg/resourceLimitObs use. nil (the default, and every pre-this-bead
	// test) disables the notification entirely: Offer still runs the
	// identical error check but skips the call.
	handlerFailureObs HandlerFailureObserver
	// retryObs is notified of each scheduled re-run of a transiently failed
	// dispatch (bead pg2-yu5y2), captured at construction like the observers
	// above; nil disables the notification, not the retry.
	retryObs DispatchRetryObserver
	// failedObs is notified of a dispatch that ended failed (not re-run),
	// captured at construction like the observers above; nil disables it.
	failedObs DispatchFailedObserver
	// refusedObs is notified of a dispatch that ended on a refused work-item
	// lookup instead of failedObs; nil disables it.
	refusedObs DispatchRefusedObserver
	// levelObs snapshots levels at dispatch start and books the outcome against
	// them, captured at construction like the observers above; nil disables it.
	levelObs DispatchLevelObserver
	// progressObs is notified of each offer's outcome for the role-progress
	// gauges, captured at construction like the observers above; nil disables it.
	progressObs RoleProgressObserver
	// skippedObs is notified of an accepted-and-completed-as-skipped offer
	// (bead pg2-6t91v7), captured at construction like the observers above; nil
	// disables the notification, not the accept.
	skippedObs SkippedObserver
	// reofferObs and supervisionObs are the shutdown hand-back and supervision
	// report observers, captured at construction; nil disables each.
	reofferObs     ReofferObserver
	supervisionObs SupervisionObserver
	// callsObs is notified of the side-effect calls a reply's outcome carries
	// (DEC-OBS-16), captured at construction; nil disables it.
	callsObs SideEffectCallsObserver
	// actionsObs is notified of the actions a reply's outcome carries.
	actionsObs DispatchActionsObserver
	// maxRetries is role.MaxDispatchRetries clamped to
	// roles.MaxDispatchRetriesCap; 0 disables the retry entirely.
	maxRetries int
	// maxRedrives and redriveDelay are the role's redrive bound (clamped to
	// roles.MaxRedrivesCap) and delay (ADR 0121); redriveQ nil disables redrives.
	maxRedrives  int
	redriveDelay time.Duration
	redriveQ     RedriveQueue
	redriveObs   DispatchRedriveObserver
	// retries tracks the re-runs already scheduled per event id. It is NOT a
	// capacity count (INV-CONC-1): it bounds how often ONE event is re-run.
	retries retryLedger
	// failedLog and now record and time the dead letter of a dispatch that ended
	// terminally failed, captured at construction; nil failedLog records nothing.
	failedLog FailedLog
	now       func() time.Time
}

// NewListener returns the eventqueue.Listener for role, run under ctx — the
// queue->executor bridge a real `run` / `run-until-idle` command path
// registers on the queue (not just a test double). ctx is retained for the
// life of the listener; cancel it to make every future Offer observe the
// cancellation through the executor's own ctx-aware waits. It is injected
// with o.Cfg.RetryBackoff (the pool-wide default, RetryBackoff's fallback —
// Task 1.3) at construction, the same way bootCore threads cfg.RetryBackoff
// into eventqueue.WithRetryBackoff. o.Registry (Task 2.3) is captured the
// same way: a nil o.Registry disables the availability check entirely.
// o.ResourceLimitObserver (this bead, pg2-fm2gw) is captured identically.
// o.HandlerFailureObserver (bead pg2-97539) is captured identically.
func (o *Orchestrator) NewListener(ctx context.Context, role roles.Role) eventqueue.Listener {
	return &roleListener{
		retries: retryLedger{log: o.RetryLog, listenerID: role.Name},
		o:       o, role: role, ctx: ctx, poolDefault: o.Cfg.RetryBackoff,
		reg: o.Registry, resourceLimitObs: o.ResourceLimitObserver,
		handlerFailureObs: o.HandlerFailureObserver,
		retryObs:          o.DispatchRetryObserver,
		failedObs:         o.DispatchFailedObserver,
		refusedObs:        o.DispatchRefusedObserver,
		levelObs:          o.DispatchLevelObserver,
		progressObs:       o.RoleProgressObserver,
		skippedObs:        o.SkippedObserver,
		reofferObs:        o.ReofferObserver,
		supervisionObs:    o.SupervisionObserver,
		callsObs:          o.SideEffectCallsObserver,
		actionsObs:        o.DispatchActionsObserver,
		maxRetries:        clampRetries(role.MaxDispatchRetries),
		maxRedrives:       clampRedrives(role.MaxRedrives),
		redriveDelay:      role.RedriveDelay,
		redriveQ:          o.RedriveQueue,
		redriveObs:        o.DispatchRedriveObserver,
		failedLog:         o.FailedLog,
		now:               o.failedNow,
	}
}

func clampRetries(n int) int {
	if n < 0 {
		return 0
	}
	if n > roles.MaxDispatchRetriesCap {
		return roles.MaxDispatchRetriesCap
	}
	return n
}

func clampRedrives(n int) int {
	if n < 0 {
		return 0
	}
	if n > roles.MaxRedrivesCap {
		return roles.MaxRedrivesCap
	}
	return n
}

// clock is the failure-instant clock: time.Now unless a test set one.
func (l *roleListener) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *roleListener) ID() string { return l.role.Name }

// RetryBackoff implements eventqueue.BackoffListener (INV-FAIL-2, Task 1.3):
// a role carrying its OWN non-zero backoff.Policy (a [role.retry] override,
// already merged onto the pool default at config decode) uses that; a role
// carrying the zero Policy — every BUILT-IN role, which decodes no retry
// table at all — uses the pool-wide default (poolDefault) instead of falling
// through to backoff.Default() via Policy.Duration's own sanitized(). Without
// this, a built-in role under a customized [pool.retry] would silently keep
// the package's hardcoded default cadence rather than the operator's own.
func (l *roleListener) RetryBackoff() backoff.Policy {
	if l.role.RetryBackoff != (backoff.Policy{}) {
		return l.role.RetryBackoff
	}
	return l.poolDefault
}

// BackoffState exposes this listener's live backoff streak/next-eligible
// state as a queryable (streak int, nextEligible time.Time, ok bool) —
// Task 4.1's schema-generality requirement for listeners[].backoff (spec
// §5): the plumbing must exist even though ok is always false in the
// shipped production listener today. RetryBackoff above names only the
// retry POLICY (the schedule to use IF a streak were ever accruing); it is
// eventqueue.Queue's own Dispatch loop — not this type — that would own
// any actual running streak, since Queue is what schedules a listener's
// re-offer after a decline (see queue.go's lock-order/backoff doc). This
// roleListener never tracks such a streak itself, so ok is unconditionally
// false: there is nothing live to report, corr-6's stated conclusion for
// the shipped production listener, which today either accepts outright or
// declines instantaneously (busy/unavailable) rather than ever entering an
// observable backoff wait of its own.
func (l *roleListener) BackoffState() (streak int, nextEligible time.Time, ok bool) {
	return 0, time.Time{}, false
}

// Matches implements the dispatch flowchart's binding check (INV-DISP-1): the
// event's type MUST match one of the role's declared Binds.
//
// A binding's optional payload-path narrowing predicate (interfaces.md,
// INV-DISP-1's "a binding MAY then carry one narrowing predicate over a
// payload path") is NOT modeled here: no config surface names one yet
// (OQ-CONFIG, the full config schema, and OQ-EVT-CATALOG, a declared per-type
// payload shape, are both still open), so every binding this package builds is
// a bare type match. When a payload path IS declared, the rule to add here is
// exactly INV-DISP-1's: a named path ABSENT on the event is a NON-MATCH, never
// an error.
func (l *roleListener) Matches(evt eventqueue.Event) bool {
	for _, b := range l.role.Binds {
		if b == evt.Type {
			return true
		}
	}
	return false
}

// DeclineDetailDispatchRetry is the DeclineDetail (the `reason` label of
// pg_router_failures_total{class="declined"}) of an Offer that was handed back
// to the queue to re-run a transiently failed dispatch (bead pg2-yu5y2), so a
// retry is distinguishable from a busy/unavailable decline.
const DeclineDetailDispatchRetry = "dispatch-retry"

// DeclineDetailShutdown is the DeclineDetail (the `reason` the queue reports to
// Observer.OnDeclined) of an Offer whose handler was cut short because the run's
// context was cancelled, i.e. the daemon is shutting down (bead pg2-bn5io). The
// hand-back is not a delivery failure: internal/metrics.ReasonShutdown carries
// the same string and its OnDeclined does not count it.
const DeclineDetailShutdown = "shutdown"

// InterruptedByDaemonShutdown is the value of the `interrupted_by` log field on
// the line that records a dispatch cut short because the daemon is stopping (a
// pn workspace apply replaces the daemon, or any other stop). A handler failure
// never carries the field.
const InterruptedByDaemonShutdown = "daemon_shutdown"

// shouldRetry reports whether this failed attempt gets re-run: the role opted
// in (maxRetries > 0), the run is not shutting down, the event has not already
// expired (the queue treats an attempt past expiresAt as the last one), the
// error is a transient class, and fewer than maxRetries re-runs were already
// spent on this event. When it returns true it has consumed one retry and
// notified retryObs.
func (l *roleListener) shouldRetry(evt eventqueue.Event, err error) bool {
	if l.maxRetries <= 0 || l.ctx.Err() != nil || (!evt.ExpiresAt.IsZero() && evt.Expired(l.clock())) {
		return false
	}
	class, ok := classifyTransient(err)
	if !ok || !l.retries.take(evt.ID, l.maxRetries) {
		return false
	}
	if l.retryObs != nil {
		l.retryObs.OnDispatchRetry(l.role.Name, class)
	}
	return true
}

// redrive enqueues one redrive of evt after its dispatch failed with err and
// reports whether a redrive is now pending for it (ADR 0121 D3). It does so only
// when the role opted in, the run is not shutting down, the failure is a
// transient class, the event's generation is below max_redrives, and the role has
// not already accepted a later event of the same entity. The copy has a new id,
// generation + 1, a notBefore of now + redrive_delay, a window the length of the
// original's starting at notBefore, and (being a new event) a fresh retry count.
// A redrive that cannot be enqueued is logged and reported false, so the failure
// counts as a normal terminal one.
func (l *roleListener) redrive(evt eventqueue.Event, err error) bool {
	if l.maxRedrives <= 0 || l.redriveQ == nil || l.ctx.Err() != nil || evt.Generation >= l.maxRedrives {
		return false
	}
	class, ok := classifyTransient(err)
	if !ok {
		return false
	}
	now := l.clock()
	if l.redriveQ.AcceptedAfter(l.role.Name, evt.ID, evt.At) {
		slog.Info("orchestrator: redrive skipped; a later event for the same entity was already accepted",
			"role", l.role.Name, "event", evt.ID, "generation", evt.Generation)
		return false
	}
	delay := l.redriveDelay
	if delay <= 0 {
		delay = roles.DefaultRedriveDelay
	}
	window := evt.ExpiresAt.Sub(evt.At)
	if window < 0 {
		window = 0
	}
	next := evt
	next.ID = eventqueue.RedriveID(evt.ID, evt.Generation+1)
	next.Generation = evt.Generation + 1
	next.At = now
	next.NotBefore = now.Add(delay)
	next.ExpiresAt = next.NotBefore.Add(window)
	res, qerr := l.redriveQ.Enqueue(next)
	if qerr != nil {
		slog.Warn("orchestrator: redrive not enqueued; counting the failure as final",
			"role", l.role.Name, "event", evt.ID, "generation", next.Generation, "err", qerr)
		return false
	}
	if res == eventqueue.Deduped {
		// An earlier attempt at this very redrive is still held (a crash between
		// the enqueue and the accept record): it is the pending redrive.
		return true
	}
	if l.redriveObs != nil {
		l.redriveObs.OnDispatchRedrive(l.role.Name, class)
	}
	slog.Info("orchestrator: dispatch redriven",
		"role", l.role.Name, "event", evt.ID, "event_type", evt.Type,
		"redrive_id", next.ID, "generation", next.Generation, "not_before", next.NotBefore, "class", class)
	return true
}

// Offer dispatches the event to this role's registered handler participant
// over the wire (internal/wireclient.Dispatch, Task 5.4 — before it, this
// ran the OLD in-process executor, ensure -> send -> wait for a ccpool
// role, or run-to-completion for a command role). The call is still
// synchronous end-to-end, so an ACCEPTED OfferResult and "worked to
// completion" coincide here — there is no deferred/async form on this
// bridge. The dispatch's own participant.Report — the handler's opaque
// reply.Outcome, stored verbatim rather than re-derived from bead status
// (Task 5.5) — is logged/emitted exactly as it was under the retired
// drain()/DrainOnce path, via the SAME Orchestrator helpers. Task 2.2 widened the signature to
// Offering/OfferResult (a dispatch tracking id in, an Accepted/DeclineReason
// pair out); before Task 2.3 this method always accepted.
//
// Task 2.3 (pg2-84o3m.22) adds the two genuine pre-accept decline paths, both
// checked here in Dispatch's UNLOCKED phase 2 — never in Matches/ID, which
// run under q.mu via headFor (perf-F11's lock-order pin):
//
//  1. Unavailable self-status / lifecycle: l.reg (nil unless o.Registry is
//     set) is consulted FIRST, before any actual dispatch work, so a
//     currently-unavailable participant costs nothing beyond the registry
//     lookup.
//  2. A busy handler exit: workOne's error, when it resolves to
//     wireclient.ErrBusy through the existing %w chain (errors.Is) — DEC-
//     WIRE-1's coarse exit code 9 — means the dispatch attempt itself
//     signaled "not right now" rather than completing — so it is reported
//     as a decline, not run through the normal buildResult/emitResult
//     completed-dispatch accounting (nothing meaningful happened to the
//     bead for the caller to record). Before Task 5.4 this was the retired
//     in-process executor.ErrBusy.
//
// This bead (pg2-fm2gw) added a THIRD, post-accept signal, checked after the
// two pre-accept declines above: a budget hard-stop was a genuine ACCEPT,
// never a decline. As of Task 5.4 that signal (watchdog.ErrBudgetExceeded)
// has no wire-level successor — ResourceLimitObserver's own doc comment
// above records why — so l.resourceLimitObs is never notified today; the
// field and the doc below describe the pre-Task-5.4 behavior this hook is
// meant to widen back to once the wire protocol carries an equivalent
// signal.
//
// bead pg2-97539 added a FOURTH signal, checked after the busy decline: any
// OTHER non-nil err (not wireclient.ErrBusy) is a genuine, non-panic
// handler-internal error — the offer is still an ACCEPT (this bridge's
// "always reports acceptance," unchanged), but l.handlerFailureObs (nil-safe,
// same idiom as l.resourceLimitObs) is notified so
// pg_router_failures_total can record it under its own class rather than
// falling through both existing failure classes uncounted, as it did before
// this bead (see HandlerFailureObserver's own doc comment above).
//
// bead pg2-yu5y2 adds an OPT-IN exception to the "always reports acceptance"
// rule above: a role with MaxDispatchRetries > 0 whose dispatch failed with a
// TRANSIENT class (killed / deadline / unavailable, classifyTransient) is
// returned as a pre-accept decline (DeclineDetailDispatchRetry) instead of an
// accept, at most MaxDispatchRetries times per event, so the queue re-offers
// it at the role's RetryBackoff cadence while it is unexpired. Every failed
// attempt still reaches handlerFailureObs; each scheduled re-run also reaches
// retryObs. A deterministic failure or an exhausted budget falls through to the
// unchanged accept. A failure while the run context is cancelled (shutdown) is
// neither: it is handed back as DeclineDetailShutdown (bead pg2-bn5io).
//
// bead pg2-dm6de adds the one field an accepted OfferResult now carries: a
// handler that adopted a dispatch an earlier daemon had started reports its
// original start in the reply (DEC-EVENT-5), and Offer relays it as
// OfferResult.StartedAt, after vetting it (adoptedStart), and times the
// events.jsonl row from it. A reply without the field changes nothing.
func (l *roleListener) Offer(o eventqueue.Offering) eventqueue.OfferResult {
	if l.reg != nil && !l.reg.Available(l.role.Name) {
		// Role progress: the role is unavailable, so no handler runs. The design's
		// progress list (section 5) does not name this path (a stated gap), so it is
		// implemented as the literal list: it moves no counter and does not reset the
		// age.
		return eventqueue.OfferResult{Accepted: false, Decline: eventqueue.DeclineUnavailable}
	}
	evt := o.Event
	// A redrive that has come due is re-checked: a later delivery of the same
	// entity may have been accepted while it waited, and then re-running this one
	// is pointless (the handler works from the entity's current state). It is
	// settled without a dispatch.
	if evt.Generation > 0 && l.redriveQ != nil && l.redriveQ.SupersededRedrive(l.role.Name, evt.ID) {
		slog.Info("orchestrator: redrive skipped when due; a later event for the same entity was already accepted",
			"role", l.role.Name, "event", evt.ID, "generation", evt.Generation)
		return eventqueue.OfferResult{Accepted: true, Decline: eventqueue.DeclineNone}
	}
	d := discover.DeriveContextFromQueueEvent(l.role, evt)
	// started is the wall instant this run began; the queue's own in-flight instant
	// (Offering.StartedAt) is preferred for the row so events.jsonl and the
	// queue-wait/run histograms share one start (bead pg2-n7da9).
	var atLevels [][2]string
	if l.levelObs != nil {
		atLevels = l.levelObs.DispatchLevels()
	}
	begun := time.Now()
	reply, err := l.o.workOne(l.ctx, d, evt)
	ran := time.Since(begun)
	started := o.StartedAt
	if started.IsZero() {
		started = begun
	}
	// A handler that adopted this dispatch from an earlier daemon's offer reports
	// the dispatch's own start (DEC-EVENT-5, bead pg2-dm6de). The row then times it
	// from there, exactly as the queue does for the accept record and the wait and
	// run metrics: the run is the time before this offer plus the offer's own.
	adopted := time.Time{}
	if err == nil {
		adopted = l.adoptedStart(evt, started, reply)
	}
	if !adopted.IsZero() {
		ran += started.Sub(adopted)
		started = adopted
	}
	meta := newDispatchMeta(evt, started, ran)
	if err == nil {
		meta.DispatchID = reply.ID
	}
	if errors.Is(err, wireclient.ErrBusy) {
		// Decline stays eventqueue.DeclineBusy regardless of detail (INV-
		// FAIL-1: every DeclineReason re-offers alike) — DeclineDetail is a
		// SECOND, additive, OPAQUE field (bead pg2-j4uwg): whatever reason
		// tag the participant's OPTIONAL exit-9 reply body carried
		// (wireclient.BusyDecline.Reason — "" when it supplied none),
		// forwarded verbatim. This package interprets nothing about what
		// the tag means (GOAL-MIN-1: the core stays agnostic of any one
		// handler's own busy-decline vocabulary); it only relays a string a
		// downstream consumer (metrics/status) may show as-is.
		//
		// DeclineKind is the body's optional kind, verbatim ("" when absent);
		// the body's free-text detail is observability text and is not
		// forwarded into the result (it MUST NOT become a metric label).
		var detail, kind string
		var bd *wireclient.BusyDecline
		if errors.As(err, &bd) {
			detail = bd.Reason
			kind = bd.Kind
		}
		if l.progressObs != nil {
			l.progressObs.OnRoleDeclined(l.role.Name, kind)
		}
		return eventqueue.OfferResult{Accepted: false, Decline: eventqueue.DeclineBusy, DeclineDetail: detail, DeclineKind: kind}
	}
	if err != nil && l.ctx.Err() != nil {
		// The run context was cancelled while the handler ran: this daemon is
		// shutting down (for the daemon, after its drain budget; runLongRunningBody
		// cancels the dispatch context only then), and the handler was killed by
		// that cancellation rather than failing on its own (bead pg2-bn5io, the
		// "role desk-pr exited -1" of a restart). Hand the event back as a pre-accept
		// decline instead of accepting a failure: nothing durable is written, so the
		// event stays un-accepted and the next daemon re-offers it on replay (the
		// same mechanism ADR 0085 relies on for a surviving dispatch). It is not a
		// handler error, so handlerFailureObs is NOT notified and no failure is
		// counted, and it is not a retry (no ledger slot, no retryObs). A handler
		// that finished (err == nil) in the same instant is accepted as usual below.
		l.retries.forget(evt.ID)
		if l.reofferObs != nil {
			l.reofferObs.OnReofferedAfterShutdown(l.role.Name)
		}
		slog.Info("orchestrator: dispatch cut short by shutdown; leaving the event for the next daemon to re-offer",
			"role", l.role.Name, "event", evt.ID, "event_type", evt.Type,
			// A distinct field so a dispatch cut short by a stop (an apply replaces
			// the daemon) is told from a handler failure in the log (ADR 0130).
			"interrupted_by", InterruptedByDaemonShutdown, "err", err)
		return eventqueue.OfferResult{Accepted: false, Decline: eventqueue.DeclineNone, DeclineDetail: DeclineDetailShutdown}
	}
	// A resource-limit hit (l.resourceLimitObs) has no wire-level signal to
	// detect it from anymore — see ResourceLimitObserver's own doc comment
	// above for why this is a widened, already-recorded gap rather than a
	// regression this task introduces.
	if err != nil && l.handlerFailureObs != nil {
		l.handlerFailureObs.OnHandlerFailure(evt.ID, evt.Type, l.role.Name, err)
	}
	// Role progress (design section 5): a handler error is counted here, once,
	// whether or not the failed attempt is then handed back for a dispatch retry
	// (the hand-back adds nothing); a clean finish is progress. A routine-sentinel
	// error is progress too, which the observer decides.
	//
	// A reply that completed the event as skipped (bead pg2-6t91v7) did no work, so
	// it is not progress either: the observer is told it was skipped instead, before
	// Offer returns and the queue reports the accept.
	if err == nil && l.supervisionObs != nil && reply.Session != "" && reply.Supervisors >= 1 {
		l.supervisionObs.OnSupervision(l.role.Name, reply.Session, reply.Supervisors)
	}
	if err == nil && l.callsObs != nil && reply.Outcome != "" {
		if rep := participant.FromOutcome(reply.Outcome, nil); len(rep.Calls) > 0 || rep.CallRejects > 0 {
			l.callsObs.OnSideEffectCalls(l.role.Name, rep.Calls, rep.CallRejects)
		}
	}
	if err == nil && l.actionsObs != nil && reply.Outcome != "" {
		if rep := participant.FromOutcome(reply.Outcome, nil); len(rep.Actions) > 0 {
			l.actionsObs.OnDispatchActions(l.role.Name, rep.Actions)
		}
	}
	skipped := err == nil && reply.Skipped != ""
	if skipped && l.skippedObs != nil {
		l.skippedObs.OnSkipped(evt.ID, evt.Type, l.role.Name, reply.Skipped)
	}
	if l.progressObs != nil && !skipped {
		if err != nil {
			l.progressObs.OnRoleFailed(l.role.Name, err)
		} else {
			l.progressObs.OnRoleSucceeded(l.role.Name)
		}
	}
	// attempt is 1-based: the re-runs already scheduled for this event plus this
	// one (bead pg2-974a9m). Read before shouldRetry consumes a retry.
	meta.Attempt = l.retries.used(evt.ID) + 1
	if err != nil && l.shouldRetry(evt, err) {
		// A transient failure with retries left: hand the event back as a
		// pre-accept decline so the queue re-offers it at the role's
		// RetryBackoff cadence (bead pg2-yu5y2). emitResult still logs the
		// failed attempt (at INFO with will_retry=true, bead pg2-974a9m: it is
		// not a terminal failure); the event is NOT accepted, so it is not settled.
		meta.WillRetry = true
		l.o.emitResult(l.ctx, l.role, d.Item.ID, participant.Report{}, err, meta)
		return eventqueue.OfferResult{Accepted: false, Decline: eventqueue.DeclineNone, DeclineDetail: DeclineDetailDispatchRetry}
	}
	l.retries.forget(evt.ID)
	// A transient failure whose retries are spent or whose window closed may be
	// redriven (ADR 0121): then it is not the last generation, so it is neither
	// counted as a failed dispatch nor recorded as a dead letter.
	redriven := err != nil && l.redrive(evt, err)
	if err != nil && !redriven && isLookupRefused(err) {
		// A refused work-item lookup is a standing refusal, not a failed dispatch:
		// it has its own series and never reaches the dispatch-failed one.
		if l.refusedObs != nil {
			l.refusedObs.OnDispatchRefused(evt.Type, l.role.Name)
		}
	} else if err != nil && !redriven && l.failedObs != nil {
		// The dispatch ended failed: no re-run follows (shouldRetry said no above).
		l.failedObs.OnDispatchFailed(evt.Type, l.role.Name)
	}
	if err != nil && !redriven && l.failedLog != nil {
		dl := DeadLetterFor(evt, l.role.Name, err, meta.Attempt, l.clock())
		if rerr := l.failedLog.RecordFailed(dl); rerr != nil {
			slog.Warn("orchestrator: failed record not persisted",
				"role", l.role.Name, "event", evt.ID, "err", rerr)
		}
	}
	if l.levelObs != nil && !skipped {
		l.levelObs.OnDispatchAtLevel(l.role.Name, atLevels, ran, err != nil)
	}
	l.o.emitResult(l.ctx, l.role, d.Item.ID, l.o.buildResult(d, reply, err), err, meta)
	return eventqueue.OfferResult{Accepted: true, Decline: eventqueue.DeclineNone, StartedAt: adopted}
}

// adoptedStart returns the start the handler reported in reply for a dispatch it
// adopted (DEC-EVENT-5, bead pg2-dm6de), or the zero time when the reply reported
// none, or one outside [the event's At, offerStart] (eventqueue.CheckAdoptedStart),
// which is ignored with a warning and not clamped: the dispatch is then timed from
// the offer, exactly as a reply without the field is. The queue applies the same
// check to what Offer returns, so the accept record and the events.jsonl row can
// never disagree about which start was used.
func (l *roleListener) adoptedStart(evt eventqueue.Event, offerStart time.Time, reply wireclient.Reply) time.Time {
	if reply.StartedAt.IsZero() {
		return time.Time{}
	}
	if err := eventqueue.CheckAdoptedStart(reply.StartedAt, evt.At, offerStart); err != nil {
		slog.Warn("orchestrator: ignoring a start the handler reported for a dispatch; timing it from the offer",
			"role", l.role.Name, "event", evt.ID, "err", err)
		return time.Time{}
	}
	return reply.StartedAt
}
