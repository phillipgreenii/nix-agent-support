package eventqueue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/phillipgreenii/pg-router/internal/backoff"
)

// Listener is a bound event handler as the queue sees it (INTF-HANDLER, core
// side). It declares which events it binds (Matches, INV-DISP-1) and accepts or
// declines an offer (Offer). Offer takes an Offering — this attempt's dispatch
// tracking id (Task 2.2, dsp-<12 hex>, minted before q.mu is taken for the
// pass) plus the event — and returns an OfferResult. An OfferResult with
// Accepted=false is a PRE-ACCEPT decline (busy / unavailable, INV-CONC-1 /
// INV-FAIL-1, classified by DeclineReason): the core re-offers the event while
// it is unexpired, at the cadence INV-FAIL-2 defines (WithRetryBackoff, or a
// per-listener override via BackoffListener). Once Offer returns
// Accepted=true the event is ACCEPTED and the core's delivery responsibility
// ends (INV-EVT-1); post-accept retry/resume is the handler's. "Accept is not
// settle": ACCEPTANCE is this method returning true; SETTLEMENT is Dispatch's
// phase-3 bookkeeping for the (event, listener) pair — a distinction the
// deferred form (Phase 5) widens further, once acceptance and completion can
// happen in different calls entirely.
type Listener interface {
	ID() string
	Matches(evt Event) bool
	Offer(o Offering) OfferResult
}

// Offering is one dispatch attempt handed to Listener.Offer: the tracking id
// minted for this attempt (Task 2.2) plus the event being offered. ID fills
// deliveries[].id (Task 0.4) once dispatch surfaces through status (Task 3.0).
type Offering struct {
	ID    string
	Event Event
	// StartedAt is the instant (the queue's clock) this attempt became in-flight
	// — the same instant the queue reports as DispatchTiming.StartedAt. A Listener
	// MAY use it to stamp its own per-dispatch records (bead pg2-n7da9); it is the
	// zero time for an Offering a caller built by hand.
	StartedAt time.Time
}

// OfferResult is what Listener.Offer reports back for one Offering: whether
// the offer was accepted, and if not, why (DeclineReason).
type OfferResult struct {
	Accepted bool
	Decline  DeclineReason
	// DeclineDetail is an OPTIONAL, OPAQUE refinement of Decline a Listener
	// MAY supply (bead pg2-j4uwg, extending Task 2.3's Observer widening):
	// observability text only, exactly like Decline.String() itself — the
	// queue's own re-offer/backoff treatment (INV-FAIL-1) NEVER reads it and
	// it MUST NOT become a second control-flow signal. "" (the default)
	// means the Listener had nothing more specific to add than Decline's own
	// coarse classification, and Observer.OnDeclined's reason parameter
	// falls back to Decline.String() in that case (fanOut, below). A
	// Listener that DOES have something more specific (e.g.
	// orchestrator.roleListener, forwarding a participant's own wire-level
	// busy-decline reason tag verbatim, opaque to this package) sets this
	// instead — the queue never interprets what it means, only forwards it.
	DeclineDetail string
	// DeclineKind is the OPTIONAL kind the participant's pre-accept decline body
	// sent (busy | fault | neutral), held exactly as the body sent it, and ""
	// when the body carried none (or no body). Like DeclineDetail the queue's own
	// re-offer treatment never reads it; it is what the progress gauges count. A
	// consumer maps "" and an unknown value to busy (an absent kind means busy);
	// this field does not.
	DeclineKind string
	// StartedAt is the instant the dispatch this ACCEPTED offer ran actually
	// began, for a Listener whose handler ADOPTED a dispatch an earlier core's
	// offer started and left running (DEC-EVENT-5, bead pg2-dm6de): the handler
	// reports that start in its reply and the Listener relays it here. The queue
	// then uses it in place of Offering.StartedAt for the durable accept record
	// and for DispatchTiming, so the queue wait ends and the run begins at the
	// dispatch's own start rather than at the re-offer. The zero time (the
	// default, and every Listener that predates this field) means this offer's
	// own start, exactly as before. It is read only for an accepted offer, and a
	// value CheckAdoptedStart rejects is ignored with a warning, so a Listener
	// cannot move a start outside [the event's At, Offering.StartedAt].
	StartedAt time.Time
}

// CheckAdoptedStart reports why start cannot be the start of a dispatch adopted
// by the handler of an offer that began at offerStart, for an event enqueued at
// enqueuedAt, or nil when it can (DEC-EVENT-5, bead pg2-dm6de). The range is
// [enqueuedAt, offerStart], both ends inclusive: a dispatch cannot have begun
// before its event existed, and an adopted one by definition began before this
// offer, so a start after the offer's own is a handler's mistake, not an
// adoption. A start outside it is IGNORED by every caller, never clamped to the
// nearer end, because a value that wrong says nothing about where the true one
// lies. A zero bound is not checked: an Event with no resolved At, or an
// Offering built by hand without a StartedAt, leaves that side open.
func CheckAdoptedStart(start, enqueuedAt, offerStart time.Time) error {
	if !enqueuedAt.IsZero() && start.Before(enqueuedAt) {
		return fmt.Errorf("start %s is before the event's enqueue instant %s", start.Format(time.RFC3339Nano), enqueuedAt.Format(time.RFC3339Nano))
	}
	if !offerStart.IsZero() && start.After(offerStart) {
		return fmt.Errorf("start %s is after this offer's own start %s", start.Format(time.RFC3339Nano), offerStart.Format(time.RFC3339Nano))
	}
	return nil
}

// DeclineReason classifies a pre-accept decline (an OfferResult with
// Accepted=false). The queue's re-offer/backoff behavior (INV-FAIL-1 /
// INV-FAIL-2) is IDENTICAL for every reason — DeclineNone re-offers exactly
// like DeclineBusy; the classification exists purely for observability
// (Task 2.3's Observer widening), never for queue control flow.
type DeclineReason int

const (
	// DeclineNone is the catch-all: a decline that is neither a graceful busy
	// signal nor an unavailable participant. Every in-tree Listener
	// implementation Task 2.2 lands always accepts (none has a reason to
	// decline yet), so this is also what an implementation with no more
	// specific reason to offer would report; Task 2.3 wires the first
	// genuine non-None reasons.
	DeclineNone DeclineReason = iota
	// DeclineBusy is a graceful "not right now" decline (INV-CONC-1): the
	// handler could take this event, just not yet.
	DeclineBusy
	// DeclineUnavailable is a decline because the handler itself is not
	// currently reachable/ready (its registered lifecycle state, Task 2.1).
	DeclineUnavailable
)

// String renders d for the Observer's OnDeclined `reason` argument (Task
// 2.3): observability text only, never consulted by the queue's own control
// flow (every DeclineReason re-offers identically, per this type's own doc).
func (d DeclineReason) String() string {
	switch d {
	case DeclineBusy:
		return "busy"
	case DeclineUnavailable:
		return "unavailable"
	default:
		return "none"
	}
}

// BackoffListener is a Listener that declares its OWN handler retry cadence
// (INV-FAIL-2), overriding the queue's default (WithRetryBackoff) for just this
// handler. Handlers differ in how long they typically stay busy, so the cadence
// is per-handler, not pool-wide only — a Listener that does not implement this
// simply uses the queue's default.
type BackoffListener interface {
	Listener
	RetryBackoff() backoff.Policy
}

// Observer receives queue lifecycle signals for metric emission (INV-OBS-1).
// The OTel emitter (bead pg2-hvlyj.18) implements it; the default is a no-op.
type Observer interface {
	OnEnqueue(evt Event)
	OnAccept(eventID, listenerID string)
	OnUnconsumedExpired(evtType string)
	// OnDeclined fires on a PRE-ACCEPT decline — Listener.Offer returning false
	// without panicking (INV-FAIL-1): a graceful `busy` or `unavailable` reply.
	// It fires on EVERY declined offer for evtType, not only the terminal
	// (INV-EVT-4 last-attempt) one, so a chronically busy handler's backlog is
	// never under-counted until its final, expiry-bound attempt.
	//
	// (operator scope-cut 2026-07-28: everything post-accept stays permanently
	// out of scope.)
	//
	// Task 2.3 widens the signature with listenerID (which handler declined)
	// and reason (DeclineReason.String(), observability text only — the
	// queue's own re-offer/backoff treatment stays IDENTICAL for every
	// DeclineReason, per that type's doc). This is purely additive data for a
	// consumer (Task 3.0's activity ring/metrics) — it does not change WHEN
	// or how often OnDeclined fires.
	OnDeclined(evtType, listenerID, reason string)
	// OnDispatchFailure fires on the OTHER delivery-side failure class
	// (INV-OBS-1): an outright dispatch failure where the core's own attempt to
	// hand the event to a listener broke outright rather than returning a
	// graceful accept/decline reply — currently, a recovered panic from
	// Listener.Offer (see offerSafely). It is distinct from OnDeclined: a
	// single Offer()==false used to be the only signal at this boundary,
	// covering both a graceful busy decline and an outright dispatch failure
	// with no way to tell them apart; this hook is what makes them separable
	// (bead pg2-icm3u). Like OnDeclined it fires on EVERY occurrence and
	// follows the identical settlement/retry mechanics (INV-FAIL-1 / INV-EVT-4)
	// — only the failure-rate metric class differs.
	OnDispatchFailure(evtType, listenerID string)
	// OnDeduped fires when Enqueue drops a re-emit of a still-RETAINED id
	// (INV-EVT-3, the Deduped EnqueueResult) — a signal that, before Task
	// 2.3, had no observer hook at all (the review digest's corr-5 gap:
	// "Nonexistent data: ... `deduped` hook").
	OnDeduped(evtType string)
}

// RestoreObserver is an OPTIONAL extension of Observer (bead pg2-0efop): an
// Observer that also implements it is told, once per event, about every event
// New's replay() RESTORED from the durable queue and left retained. Without it
// an Observer that correlates OnAccept(eventID, ...) with state recorded in
// OnEnqueue (metrics.Emitter, the activity observer) is blind to every event
// queued before a restart, because replay is not an enqueue: the event was
// already counted/recorded by the process that originally enqueued it.
//
// It is a separate interface, not a sixth method on Observer, so every
// existing Observer implementation and test fake keeps compiling unchanged,
// and a restore stays distinguishable from a fresh enqueue: an implementer
// MUST seed only its OnAccept correlation state and MUST NOT emit enqueue
// counters or activity rows (the event was already reported once, pre-restart).
// evt is the resolved durable event, so evt.At is the ORIGINAL enqueue instant.
type RestoreObserver interface {
	OnRestore(evt Event)
}

// DispatchTiming is the timeline of one ACCEPTED dispatch (bead pg2-n7da9): when
// the event was enqueued, when this listener's offer began (the listener became
// in-flight), and when the offer settled. Wait is the time the event sat before
// the listener could take it; Run is the (synchronous) handler run itself. They
// are separate because the listener's run time is the listener's own, while the
// wait is dominated by INV-CONC-1's one-at-a-time rule and queue depth — the two
// answer different questions and the old enqueue-to-settle latency conflated them.
type DispatchTiming struct {
	EventID    string
	EventType  string
	ListenerID string
	// EnqueuedAt is the event's resolved enqueue instant (Event.At), the same
	// origin the dispatch-latency histogram has always measured from.
	EnqueuedAt time.Time
	// StartedAt is when the accepted offer became in-flight (queue clock) or, for a
	// dispatch its handler adopted from an earlier core's offer, the start that
	// handler reported (OfferResult.StartedAt, DEC-EVENT-5): never later than the
	// former and never earlier than EnqueuedAt.
	StartedAt time.Time
	// SettledAt is when the offer settled, i.e. the handler run returned (queue clock).
	SettledAt time.Time
}

// Wait is StartedAt - EnqueuedAt, floored at zero (a source-stamped At may be in
// the future of the queue's clock).
func (t DispatchTiming) Wait() time.Duration { return nonNegative(t.StartedAt.Sub(t.EnqueuedAt)) }

// Run is SettledAt - StartedAt, floored at zero.
func (t DispatchTiming) Run() time.Duration { return nonNegative(t.SettledAt.Sub(t.StartedAt)) }

func nonNegative(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d
}

// TimingObserver is an OPTIONAL extension of Observer (bead pg2-n7da9): an
// Observer that also implements it is told, right after OnAccept for the same
// accept, the DispatchTiming of that dispatch. It is a separate interface, not a
// seventh method on Observer, for the reason RestoreObserver is: every existing
// Observer implementation and test fake keeps compiling unchanged. It fires only
// for an accepted offer — a decline or dispatch failure has no completed run.
type TimingObserver interface {
	OnAcceptTiming(t DispatchTiming)
}

// ExpiredPendingObserver is an OPTIONAL extension of Observer: an Observer that
// also implements it is told, once per (event, listener) pair, when an event's
// retention ends (it is swept by Expire, or retired by a re-emit of its id) while
// a listener that Matches it never ACCEPTED it. Every matching listener is
// settled by then (retention waits for each one's final attempt, INV-EVT-4), so
// "unprocessed" means settled without accepting: it declined its post-expiry
// attempt, or a gate dropped the event for it. It is the per-listener view
// OnUnconsumedExpired lacks: that fires only when NO listener accepted and
// carries no listener id. Gate Registry events and events no listener matches
// fire nothing, and an event is retired exactly once, so a pair counts once; a
// restart replays only retained events, so a pair already retired is not
// recounted. It is a separate interface for the reason RestoreObserver is.
type ExpiredPendingObserver interface {
	OnExpiredPending(evtType, listenerID string)
}

// expiredPending is one unprocessed (event type, listener id) pair collected
// under q.mu and fanned out after the lock is released.
type expiredPending struct{ evtType, listenerID string }

// unprocessedLocked returns the listeners that match e and never accepted it.
// Caller holds q.mu.
func (q *Queue) unprocessedLocked(e *entry) []expiredPending {
	var out []expiredPending
	for _, ls := range q.listeners {
		if lid := ls.l.ID(); !e.accepted[lid] && ls.l.Matches(e.evt) {
			out = append(out, expiredPending{e.evt.Type, lid})
		}
	}
	return out
}

// notifyExpiredPending fans pairs out to the observer when it implements
// ExpiredPendingObserver. Caller MUST NOT hold q.mu.
func (q *Queue) notifyExpiredPending(pairs []expiredPending) {
	if len(pairs) == 0 {
		return
	}
	if o, ok := q.obs.(ExpiredPendingObserver); ok {
		for _, p := range pairs {
			o.OnExpiredPending(p.evtType, p.listenerID)
		}
	}
}

type noopObserver struct{}

func (noopObserver) OnEnqueue(Event)                   {}
func (noopObserver) OnAccept(string, string)           {}
func (noopObserver) OnUnconsumedExpired(string)        {}
func (noopObserver) OnDeclined(string, string, string) {}
func (noopObserver) OnDeduped(string)                  {}
func (noopObserver) OnDispatchFailure(string, string)  {}

// EnqueueResult reports whether an enqueue added a new event or was dropped as
// a duplicate of a still-retained id (INV-EVT-3).
type EnqueueResult int

const (
	// Enqueued means the event was newly appended to the durable queue.
	Enqueued EnqueueResult = iota
	// Deduped means an event with the same id is still RETAINED, so this re-emit
	// was dropped (INV-EVT-3). Because the retained-id set lives exactly as long
	// as the event does, the de-dup window narrows with `expiresAt`: under the
	// born-expired default it is roughly one dispatch cycle, so a pull source's
	// next-trigger re-emit is NOT absorbed — "re-emission, not resurrection"
	// (DEC-EVENT-1).
	Deduped
)

type entry struct {
	evt Event // RESOLVED (Event.Resolve): both instants are concrete
	// accepted tracks ACCEPTANCE per (event, listener) (INV-EVT-1) and is the
	// durable half of the pair (opAccept records).
	accepted map[string]bool
	// settled tracks which listeners are owed NO FURTHER ATTEMPT for this event:
	// they accepted it, or they made an attempt while it was already expired,
	// which INV-EVT-4 makes the last one. It is a TERMINAL MARKER, not an attempt
	// log — there is no count here and none is persisted (DEC-EVENT-1): a decline
	// before `expiresAt` records nothing at all, so it is simply re-offered
	// (INV-FAIL-1). settled is a superset of accepted.
	settled map[string]bool
	// retries is the durable count of re-runs scheduled per listener for a
	// transiently failed dispatch (opRetry records, ADR 0121). It exists only while
	// the event is retained and a listener has not accepted it.
	retries map[string]int
	// failed holds the dead-letter record per role for a dispatch that ended
	// terminally failed (opFailed records); kept while the event is retained.
	failed map[string]DeadLetter

	// anchor is the queue clock's reading when this process first held the entry
	// (Enqueue, reopen, log replay), and offset is anchor minus evt.At: the age
	// the event already had at that moment. Neither is persisted. The pending-age
	// gauges report offset plus the AWAKE time since anchor (Queue.ageOf), so a
	// host sleep does not age the event. Keep anchor as the raw q.now() value:
	// its monotonic reading is what excludes the sleep; do not .UTC() or Round(0).
	anchor time.Time
	offset time.Duration
}

func newEntry(evt Event) *entry {
	return &entry{evt: evt, accepted: map[string]bool{}, settled: map[string]bool{}}
}

// newEntryAt builds an entry anchored at now (see entry.anchor).
func newEntryAt(evt Event, now time.Time) *entry {
	e := newEntry(evt)
	e.anchor = now
	e.offset = now.Sub(evt.At)
	return e
}

type listenerState struct {
	l Listener
	// blockedBy is the resource that blocked this listener at its last admission
	// check, "" when it was admitted (levelgate.go). Guarded by q.mu; it only
	// drives the role paused / resumed observer events.
	blockedBy string
	// staggerDone is set once the start stagger no longer applies to this
	// listener: it has been offered once. Guarded by q.mu; never persisted.
	staggerDone bool

	// Handler retry cadence bookkeeping (INV-FAIL-2). declineEventID/declineStreak
	// track CONSECUTIVE pre-accept declines against the CURRENT head, so a streak
	// resets when the head moves on (accepted, or settled by expiry) or when a
	// decline lands against a DIFFERENT event id than the one currently tracked.
	// nextEligible is the earliest instant the core will offer this listener its
	// head again. All three are TRANSIENT (never persisted): a restart simply
	// re-offers immediately, which is always a legal (if perhaps premature) retry
	// — the cadence is a courtesy to a busy handler, not a correctness guarantee.
	declineEventID string
	declineStreak  int
	nextEligible   time.Time

	// delivered/declined are Task 2.3's per-listener delivery counters (Step
	// 2.3.6), incremented inside Dispatch's phase 3 ONLY — under the
	// ALREADY-HELD q.mu, never from an observer hook (those fire unlocked,
	// Step 2.3.5) and never behind a separate mutex. Task 6.4 (bead
	// pg2-3brwx.4) widens these from plain int to atomic.Int64, matching
	// Queue's own pool-wide delivered/declined below: phase 3's increments
	// themselves stay under q.mu (so remain single-writer even now that
	// Task 6.2 made phase 2 concurrent — that concurrency never reaches
	// phase 3's bookkeeping), but the atomic type keeps this field's access
	// discipline identical to the pool-wide counters it mirrors.
	delivered atomic.Int64
	declined  atomic.Int64
}

// eligibleNow reports whether ls's retry-cadence cool-down (if any) for head
// event id has elapsed. It is deliberately SEPARATE from headFor: headFor picks
// WHICH event is owed an attempt (structural, expiry-blind, INV-EVT-4); this
// decides WHEN the core may next spend an attempt on it (cadence, INV-FAIL-2).
// Idle() and DepthByType() must keep using headFor alone — a cooling-down head
// is still owed work, so the queue must not read as idle nor its depth as
// drained merely because the cadence is withholding the next attempt.
func (ls *listenerState) eligibleNow(id string, now time.Time) bool {
	return ls.declineEventID != id || !now.Before(ls.nextEligible)
}

// recordDecline advances ls's consecutive-decline streak against event id and
// sets the next instant the core may offer this listener its head again
// (INV-FAIL-2). A decline against a DIFFERENT event id than the one currently
// tracked starts a fresh streak — the cadence backs off per (listener, head),
// not across unrelated heads a listener happens to decline over its lifetime.
func (ls *listenerState) recordDecline(id string, now time.Time, p backoff.Policy) {
	if ls.declineEventID != id {
		ls.declineEventID = id
		ls.declineStreak = 0
	}
	ls.declineStreak++
	ls.nextEligible = now.Add(p.Duration(ls.declineStreak))
}

// resetBackoff clears ls's decline streak: the listener accepted its head, or
// its last owed attempt just settled, so there is nothing left to back off
// from.
func (ls *listenerState) resetBackoff() {
	ls.declineEventID = ""
	ls.declineStreak = 0
	ls.nextEligible = time.Time{}
}

// depthCell is the immutable snapshot published under q.mu after every
// mutation to q.entries/q.order (Task 3.2's four mutation sites: Enqueue's
// add, retireLocked, maybeEvict, replay's opEnqueue/opEvict handling).
// DepthByType and UnmatchedBindings read it lock-free (cell.Load()) instead of
// scanning q.entries under q.mu. Never mutated in place once stored — a
// mutation site builds a NEW depthCell (copy-on-write) and Stores it, so a
// concurrent lock-free reader always sees either the pre- or the fully
// post-mutation state, never a half-applied one.
type depthCell struct {
	depth    map[string]int      // per-type retained count
	everSeen map[string]struct{} // per-type "enqueued at least once this run" (add-only)
}

// Queue is the durable, ordered, de-duped, retention-bounded event queue
// (ADR 0031, expiry bound amended by DEC-EVENT-1). It is safe for concurrent use.
type Queue struct {
	// acceptHook is WithAcceptHook's callback; nil when unset.
	acceptHook func(eventID string)
	// laneHeld is WithLaneRetention's callback; nil when unset. It is called
	// under q.mu and MUST NOT call back into the queue.
	laneHeld func(eventID string) bool
	// mu guards every mutable field below.
	//
	// LOCK-ORDER INVARIANT (Task 2.3, pg2-84o3m.22; review-digest perf-F11):
	// q.mu is a LEAF w.r.t. internal/core's Registry.mu and the (future,
	// Task 3.0) activity ring — no code path may acquire q.mu while holding
	// either of those, in either order. This is why the registry-aware
	// unavailable check lives in internal/orchestrator's Offer, consulted in
	// Dispatch's UNLOCKED phase 2, and never in Matches/ID (which run under
	// q.mu via headFor): a check reachable from headFor would need to take
	// Registry.mu WHILE q.mu is held, an AB/BA deadlock risk the moment
	// anything else ever takes q.mu while holding Registry.mu. It is also
	// why Task 2.3's observer hooks (Step 2.3.5) fire strictly AFTER q.mu is
	// released — a ring with its own mutex, or an OTel gauge callback that
	// reads back into the queue (DepthByType), must never be called while
	// q.mu is held, for the identical reason.
	mu   sync.Mutex
	cell atomic.Pointer[depthCell]
	now  func() time.Time
	// awakeSince measures the time elapsed since t on a clock that does not
	// advance while the host sleeps (default now.Sub(t), which uses Go's
	// monotonic reading in production). Only a test overrides it (WithAwakeSince).
	awakeSince func(t time.Time) time.Duration
	// after is the wait seam RunUntilIdle blocks on between passes (default
	// time.After). It is paired with the `now` clock seam so a mock clock can
	// drive BOTH coherently: a mock `after` advances virtual time by the tick and
	// fires immediately, so RunUntilIdle terminates on expiry deterministically
	// without real sleeping (see WithSleeper). The real default genuinely waits.
	after func(time.Duration) <-chan time.Time
	store Store
	obs   Observer
	// adm is the level-based admission state (levelgate.go).
	adm admission

	// retryBackoff is the DEFAULT handler retry cadence (INV-FAIL-2) — how long
	// the core waits before re-offering a listener its head after a pre-accept
	// decline, before expiresAt bounds it (INV-EVT-4). A BackoffListener overrides
	// this per-handler; every other listener uses this default (backoff.Default()
	// unless overridden by WithRetryBackoff).
	retryBackoff backoff.Policy

	entries map[string]*entry // by event id; the retained set (and so the dedup id set)
	order   []string          // enqueue order (event ids) — the FIFO spine

	listeners []*listenerState // registration order; stable per-listener cursors
	// listenerCount mirrors len(listeners) and is updated (under q.mu) every
	// time Register appends. Dispatch reads it WITHOUT q.mu, atomically, to
	// size the batch of dispatch ids it mints before taking the phase-1 lock
	// (Task 2.2) — len(listeners) itself cannot be read safely outside q.mu
	// (the slice header mutates on append), so this lock-free mirror is what
	// makes "minted before q.mu is taken" possible without guessing.
	listenerCount atomic.Int64

	// chainStopped, once set by StopChaining, makes Kick's offer goroutines stop
	// re-offering a listener's next head on settle (bead pg2-ag31a).
	chainStopped atomic.Bool

	// evictWhenAllAccept is the opt-in early-eviction switch (ADR 0031). Default
	// off: keep every event until its retention ends. On: evict once all
	// currently-bound listeners have accepted (disk savings; shortens the dedup
	// window — safe only when the consumer set is fixed).
	evictWhenAllAccept bool

	// earlyEvictTypes is the per-TYPE form of evictWhenAllAccept (pg2-u0p2d,
	// `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions ·
	// DEC-EVENT-2`): an event whose type is named here is evicted once every
	// currently-bound listener has accepted it, while every other type keeps its
	// full retention. nil/empty (the default) leaves every type unaffected.
	earlyEvictTypes map[string]bool

	// serializeTypes is the set of event TYPES marked to serialize (INV-CONC-1,
	// mechanism resolved by
	// `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions ·
	// DEC-CONC-1`, closing the former OQ-CONC-MARK): headFor never returns more
	// than one entry of a marked type at a time as ANY listener's head — across
	// every bound listener, not merely the same one — until that entry is
	// RELEASED (releasedLocked). nil/empty (the default) leaves every type's
	// dispatch completely unaffected.
	serializeTypes map[string]bool

	// custody holds exactly the offers OUTSTANDING in phase 2 of the CURRENT
	// dispatch/Kick pass (Task 2.2; Kick per this package's design doc,
	// "decouple pg-router-core's tick loop from per-dispatch-pass
	// completion"): recorded (under q.mu) the moment each offer's dispatch id
	// is assigned in phase 1 (snapshotPending, shared by both methods),
	// deleted (under q.mu) in phase 3 once that offer's outcome is known —
	// WHATEVER that outcome is (accept, a final decline that settles the
	// pair, a decline that simply re-offers next pass, or the underlying
	// entry vanishing mid-offer and never settling at all — retireLocked's
	// return covers that last case reaching phase 3 the same way). "Accept is
	// not settle": a custody entry's removal in phase 3 means only that THIS
	// OFFER has concluded, never that the (event, listener) pair itself is
	// done — a re-offer next pass mints an entirely fresh dispatch id and a
	// fresh custody entry. SessionsInFlight reads this map LIVE under q.mu at
	// call time; it is NEVER cached in any periodic snapshot. Task 6.2's
	// concurrent phase 2 already lets len(custody) exceed 1 within a single
	// Dispatch pass (up to len(q.listeners)); Kick widens this further: its
	// entries can each persist for an arbitrary, independent duration across
	// many Kick calls, since Kick's phase 3 is detached per-offer rather than
	// batched at one pass's end.
	custody map[string]custody

	// inFlight is a SECOND index alongside custody, keyed by LISTENER id rather
	// than dispatch id (Task 6.1, bead pg2-84o3m.31, INV-CONC-1: "one
	// outstanding offer per handler" at a time — enforced identically for
	// Dispatch and Kick, since both share this same map via snapshotPending).
	// Set in phase 1 the moment a pendingOffer is minted for a listener (same
	// critical section as q.custody[id] = custody{}), deleted in phase 3 at
	// the same point that pair's custody entry is deleted — WHATEVER the
	// offer's outcome, exactly like custody's own lifecycle above. Phase 1
	// SKIPS a listener already present here — headFor is not called and no
	// pendingOffer is minted for it this pass — whichever concurrent/reentrant
	// Dispatch/Kick pass set it (operator ruling 2026-09-16, reverting an
	// intervening panic-based ruling from 2026-09-15): the busy listener is
	// naturally offered again on a later pass once its outstanding offer has
	// settled. Neither shape that can trigger this (a genuinely concurrent
	// racing goroutine, or a listener calling Dispatch/Kick reentrantly from
	// inside its own Offer) is exercised by any shipped caller today, so no
	// machinery distinguishes them — skip handles both identically. custody
	// alone cannot do this job since it is keyed per-attempt, not per-listener.
	//
	// The value is the offered event's Type, not an empty struct (widened by
	// DEC-OBS-2, bead pg2-ugcrb): this map's span already IS the real
	// "currently has an outstanding attempt" window INV-OBS-2's per-listener
	// in-flight signal wants, so InFlightListeners exposes it read-only
	// rather than tracking that fact a second time.
	inFlight map[string]string

	// delivered/declined are Task 2.3's POOL-WIDE delivery counters (Step
	// 2.3.6) — the aggregate counterpart to each listenerState's own
	// per-listener tally above. Written from Dispatch's phase 3, which
	// already holds q.mu (same discipline as listenerCount's write side);
	// atomic.Int64 because they are meant to be READ WITHOUT q.mu (a future
	// status surface, Task 3.0) — the same read-without-the-lock rationale
	// listenerCount already documents.
	delivered atomic.Int64
	declined  atomic.Int64

	// Log compaction (compact.go). compactThreshold/compactOnStart are set once
	// by WithCompaction; compactNext is the log size that triggers the next
	// runtime compaction; compacting is the single-flight guard and compactWG
	// lets a test (or shutdown) wait for the background run.
	compactThreshold int64
	compactOnStart   bool
	// level is the durable level path's state (level.go).
	level          levelState
	compactNext    atomic.Int64
	compacting     atomic.Bool
	compactWG      sync.WaitGroup
	compactions    atomic.Int64
	lastCompaction atomic.Pointer[CompactionInfo]

	// lim is the log-size limit enforcement state (limits.go, bead pg2-5d3ui).
	lim limitState
}

// custody is one outstanding-offer record in Queue.custody. It carries no
// payload today — Task 2.2 needs only presence/cardinality (SessionsInFlight,
// the custody-pin test) — but is a NAMED type per the design ("a custody
// map[string]custody"), not a bare map[string]struct{}, so a later task can
// widen it (e.g. the listener/event a given dispatch id belongs to) without
// changing Queue.custody's declared shape. See that field's doc for the full
// lifecycle.
type custody struct{}

// Option configures a Queue.
type Option func(*Queue)

// WithClock injects a clock seam (default time.Now) for deterministic expiry
// tests.
func WithClock(now func() time.Time) Option { return func(q *Queue) { q.now = now } }

// WithAwakeSince injects how the pending-age gauges (OldestPendingAgeByType,
// PendingByListener) measure the time since an entry was anchored: elapsed time
// on a clock that does NOT advance while the host sleeps. The default is
// now.Sub(anchor); in production both operands carry Go's monotonic reading,
// so Sub already excludes sleep. Only a test needs to override it: a time.Time
// cannot be built with a wall reading that jumped ahead of its monotonic
// reading, so a test models a sleep with a function that excludes it while its
// WithClock clock moves on. Same shape as metrics.WithAwakeSince.
func WithAwakeSince(since func(t time.Time) time.Duration) Option {
	return func(q *Queue) { q.awakeSince = since }
}

// ageOf is the pending age of e: the age it had when this process first held it
// plus the awake time since. It keeps "age since the source stamp" but leaves out
// host sleep (a verify that runs across a laptop sleep is not an old backlog).
func (q *Queue) ageOf(e *entry, now time.Time) time.Duration {
	if e.anchor.IsZero() { // built without an anchor (tests): fall back to the stamp
		return nonNegative(now.Sub(e.evt.At))
	}
	since := q.awakeSince
	if since == nil {
		since = func(t time.Time) time.Duration { return now.Sub(t) }
	}
	return nonNegative(e.offset + since(e.anchor))
}

// WithSleeper injects the wait seam RunUntilIdle blocks on between passes
// (default time.After). It is the companion to WithClock: a mock clock supplies
// an `after` that ADVANCES its virtual time by the requested tick and fires
// immediately, so RunUntilIdle drains and terminates on expiry deterministically
// without sleeping real time (and without the frozen-clock busy-loop the real
// time.After caused under a mock clock).
func WithSleeper(after func(time.Duration) <-chan time.Time) Option {
	return func(q *Queue) { q.after = after }
}

// WithAcceptHook registers fn to be called (outside q.mu) with the id of an
// event that carries an ack handle each time an accept completes that event's
// settlement: every listener that matches it has accepted it. It is the queue's
// half of the settlement report; fn MUST NOT block.
func WithAcceptHook(fn func(eventID string)) Option { return func(q *Queue) { q.acceptHook = fn } }

// WithLaneRetention registers held, which reports whether an event's lane
// frontier has not yet passed it. An accepted event that carries an ack lane for
// which held is true keeps its id in the retained id set (INV-EVT-3 lane
// retention) even once its own attempts are complete, so the source's re-offer
// while the frontier is held is absorbed. held runs under q.mu and MUST NOT call
// back into the queue.
func WithLaneRetention(held func(eventID string) bool) Option {
	return func(q *Queue) { q.laneHeld = held }
}

// laneHeldLocked reports whether e's id is held by lane retention. Caller holds q.mu.
func (q *Queue) laneHeldLocked(e *entry) bool {
	return e.evt.AckLane != "" && q.laneHeld != nil && q.laneHeld(e.evt.ID)
}

// reopenLocked is the fan-out re-open (INV-EVT-3 amendment): a duplicate hit on a
// retained, still-unsettled lane event gives each handler that has NOT accepted
// it a new attempt window (at and expiresAt of the duplicate emit, or, when the
// duplicate's own window is already over, a window of the original length
// starting now). A handler that accepted it is not re-run: its accepted marker
// stays. Clearing a settled marker never creates a second outstanding offer,
// since a listener with an offer in flight is skipped by phase 1 of Dispatch.
// The re-open is recorded durably (opReopen) before the in-memory change; a
// failed write leaves the entry as it was. Caller holds q.mu.
func (q *Queue) reopenLocked(e *entry, dup Event, now time.Time) {
	if e.evt.AckLane == "" || q.ackSettledLocked(e) {
		return
	}
	at, exp := dup.At, dup.ExpiresAt
	if !exp.After(now) {
		window := e.evt.ExpiresAt.Sub(e.evt.At)
		if window <= 0 {
			return
		}
		at, exp = now, now.Add(window)
	}
	if q.admitLocked() != nil {
		return
	}
	if err := q.appendLocked(Record{Op: opReopen, EventID: e.evt.ID, At: at, ExpiresAt: exp}); err != nil {
		slog.Error("eventqueue: reopen-append failed; the duplicate is absorbed without re-opening", "eventId", e.evt.ID, "err", err)
		return
	}
	e.evt.At, e.evt.ExpiresAt = at, exp
	e.anchor, e.offset = now, now.Sub(at) // re-anchor on the new stamp
	for lid := range e.settled {
		if !e.accepted[lid] {
			delete(e.settled, lid)
		}
	}
}

// ackSettledLocked reports whether nothing more is owed to e for the settlement
// report: every currently-bound listener that matches it has accepted it (an
// event no listener matches is vacuously settled, INV-DISP-3). An event that
// expired with a matching listener never having accepted it is NOT settled.
// Caller holds q.mu.
func (q *Queue) ackSettledLocked(e *entry) bool {
	for _, ls := range q.listeners {
		if ls.l.Matches(e.evt) && !e.accepted[ls.l.ID()] {
			return false
		}
	}
	return true
}

// AckSettled reports whether the retained event id is settled for the
// settlement report (see ackSettledLocked). An id the queue no longer holds, or
// never held (an event refused at ingest), reports false.
func (q *Queue) AckSettled(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	e, ok := q.entries[id]
	return ok && q.ackSettledLocked(e)
}

// WithObserver installs a metrics Observer (INV-OBS-1).
func WithObserver(o Observer) Option { return func(q *Queue) { q.obs = o } }

// WithEarlyEviction opts into evicting an event once all bound listeners have
// accepted it (ADR 0031 "opt-in early eviction").
func WithEarlyEviction() Option { return func(q *Queue) { q.evictWhenAllAccept = true } }

// WithEarlyEvictionTypes is the per-TYPE form of WithEarlyEviction (pg2-u0p2d):
// each named event TYPE is evicted once every currently-bound listener that
// matches it has accepted it; a type never named here keeps its full retention
// (and de-duplication window). Additive and opt-in, per type; passing the same
// name more than once (in one call or across calls) is harmless.
func WithEarlyEvictionTypes(types ...string) Option {
	return func(q *Queue) {
		if q.earlyEvictTypes == nil {
			q.earlyEvictTypes = map[string]bool{}
		}
		for _, t := range types {
			q.earlyEvictTypes[t] = true
		}
	}
}

// WithSerializeTypes marks each named event TYPE to serialize (INV-CONC-1,
// `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions ·
// DEC-CONC-1`): the queue offers at most one entry of a marked type at a
// time — across EVERY bound listener, not merely per-listener, which the
// existing per-listener FIFO already guarantees on its own — until that entry
// is RELEASED: settled (accepted, or given its one attempt past `expiresAt`,
// INV-EVT-4) for every CURRENTLY-BOUND listener that matches it. Release is
// deliberately NOT eviction/retirement — see releasedLocked and headFor for
// why. A type never named here dispatches exactly as before; this option is
// additive and opt-in, per type. Passing the same name more than once (in one
// call or across calls) is harmless.
func WithSerializeTypes(types ...string) Option {
	return func(q *Queue) {
		if q.serializeTypes == nil {
			q.serializeTypes = map[string]bool{}
		}
		for _, t := range types {
			q.serializeTypes[t] = true
		}
	}
}

// WithRetryBackoff overrides the queue's DEFAULT handler retry cadence
// (INV-FAIL-2): how long the core waits before re-offering a listener its head
// after a pre-accept decline. A Listener MAY override this per-handler by
// implementing BackoffListener; this Option sets what every OTHER listener
// uses. Default: backoff.Default().
func WithRetryBackoff(p backoff.Policy) Option {
	return func(q *Queue) { q.retryBackoff = p }
}

// retryBackoffFor returns the policy that governs l's re-offer cadence: l's own
// override when it implements BackoffListener, else the queue's default.
func (q *Queue) retryBackoffFor(l Listener) backoff.Policy {
	if bl, ok := l.(BackoffListener); ok {
		return bl.RetryBackoff()
	}
	return q.retryBackoff
}

// unlockOnce returns a function that unlocks q.mu exactly once, no matter how
// many times it is called (Task 2.3, Step 2.3.5's panic-safe-unlock
// pattern). A caller that needs to fire an observer hook AFTER releasing
// q.mu — never while it is held, per the lock-order invariant on q.mu's own
// doc — calls the returned function explicitly at that point, while ALSO
// deferring it as usual: a panic anywhere between Lock and the explicit call
// (e.g. a panicking Store double) still releases the lock exactly once,
// because the explicit call and the deferred fallback share the same
// sync.Once. A raw q.mu.Unlock() call is forbidden in any function using
// this pattern — it would defeat exactly the panic safety this exists for.
func (q *Queue) unlockOnce() func() {
	var once sync.Once
	return func() { once.Do(q.mu.Unlock) }
}

// New constructs a Queue over store, replaying any prior durable state so
// delivery survives a restart (INV-EVT-1). Evicted ids are not resurrected.
func New(store Store, opts ...Option) (*Queue, error) {
	q := &Queue{
		now:          time.Now,
		after:        time.After,
		store:        store,
		obs:          noopObserver{},
		adm:          newAdmission(),
		retryBackoff: backoff.Default(),
		entries:      map[string]*entry{},
		custody:      map[string]custody{},
		inFlight:     map[string]string{},
	}
	q.cell.Store(&depthCell{depth: map[string]int{}, everSeen: map[string]struct{}{}})
	for _, opt := range opts {
		opt(q)
	}
	// History kept by compaction (opArchive) must never be what holds the log above
	// its limits: budget it to a fraction of the soft (else hard) limit. This runs
	// before the startup compaction below.
	if ab, ok := q.store.(ArchiveBudgeter); ok {
		limit := q.lim.soft
		if limit <= 0 {
			limit = q.lim.hard
		}
		if limit > 0 {
			ab.SetArchiveBudget(limit / archiveBudgetDivisor)
		}
	}
	if dr, ok := q.store.(DroppedGateReporter); ok {
		dr.SetDroppedGateSink(q.logLegacyGateDropped)
	}
	q.compactNext.Store(q.compactThreshold)
	if q.compactOnStart {
		// Before the queue replays or accepts anything. A failure is not fatal:
		// the uncompacted log is intact and replays as it always did.
		if _, err := q.compact("startup"); err != nil && !errors.Is(err, ErrCompactionUnsupported) {
			slog.Error("eventqueue: startup queue log compaction failed; replaying the uncompacted log", "err", err)
		}
	}
	if err := q.replay(); err != nil {
		return nil, err
	}
	q.adm.startedAt = q.now()
	return q, nil
}

// replay reconstructs in-memory state from the durable log. Accept records write
// after acceptance is confirmed (ADR 0031 req 4), so an event whose accept
// record was lost to a crash window replays as un-accepted and is re-offered
// (at-least-once, at-most-one redelivery).
//
// Every enqueued-and-not-evicted event is restored, INCLUDING one already past
// its `expiresAt`. Skipping those would break the delivery-opportunity guarantee
// outright (INV-EVT-1, "nothing is ever dropped un-offered"): under the
// born-expired default EVERY event is past expiry the instant it lands, so a
// past-expiry filter here would mean the durable queue survived no restart at
// all. The log is authoritative instead — a retired event carries an explicit
// opEvict record (see retireLocked), so replay drops exactly what actually left
// the queue and nothing else.
func (q *Queue) replay() error {
	recs, offs, err := q.replayRecords()
	if err != nil {
		return err
	}
	lf := newLevelFold()
	levelHi := int64(-1)
	for i, r := range recs {
		switch r.Op {
		case opLevelSet, opLevelCleared:
			// The level path (level.go): folded here, handed to the projection by
			// ReplayLevels. They are not queue events and change no queue state.
			lf.apply(r, offs[i])
			if offs[i] > levelHi {
				levelHi = offs[i]
			}
		case opEnqueue:
			e := newEntryAt(r.event(), q.now())
			if _, seen := q.entries[e.evt.ID]; !seen {
				q.order = append(q.order, e.evt.ID)
				// A genuinely new retained entry (the `!seen` branch, mirrored from
				// everSeen's own doc): count it and mark its type ever-enqueued.
				q.publishCellLocked("", e.evt.Type, e.evt.Type)
			}
			q.entries[e.evt.ID] = e
		case opReopen:
			if e, ok := q.entries[r.EventID]; ok {
				e.evt.At, e.evt.ExpiresAt = r.At, r.ExpiresAt
				e.offset = e.anchor.Sub(r.At)
			}
		case opAccept:
			if e, ok := q.entries[r.EventID]; ok {
				e.accepted[r.ListenerID] = true
				e.settled[r.ListenerID] = true
				delete(e.retries, r.ListenerID)
			}
		case opRetry:
			if e, ok := q.entries[r.EventID]; ok && r.RetryCount > 0 {
				if e.retries == nil {
					e.retries = map[string]int{}
				}
				e.retries[r.ListenerID] = r.RetryCount
			}
		case opFailed:
			if e, ok := q.entries[r.EventID]; ok {
				if e.failed == nil {
					e.failed = map[string]DeadLetter{}
				}
				e.failed[r.ListenerID] = deadLetterOf(r)
			}
		case opEvict:
			if e, ok := q.entries[r.EventID]; ok {
				q.publishCellLocked(e.evt.Type, "", "")
			}
			delete(q.entries, r.EventID)
			q.dropFromOrder(r.EventID) // no tombstone: a re-emit must re-append fresh
		case opSeen:
			// Written only by compaction: a type enqueued earlier whose events are
			// all gone (see opSeen).
			q.publishCellLocked("", "", r.Type)
		case opArchive:
			// Written only by compaction: timestamped history of a departed event.
			// It changes no queue state (see opArchive).
		case opGateSet, opGateCleared, opGateExpired:
			// A legacy gate record (the removed gate mechanism): ignored on
			// replay; compaction drops it.
		}
	}
	q.level.replayed = lf.items(time.Time{}, false)
	q.level.hi = levelHi
	// Tell a RestoreObserver about each event that survived replay (pg2-0efop),
	// in FIFO order and exactly once per retained id — AFTER the loop, so an
	// event enqueued and then evicted within the log is never reported. Not
	// OnEnqueue: see RestoreObserver. New runs this before the queue is shared,
	// so no lock is needed (replay already mutates q.entries unlocked).
	if ro, ok := q.obs.(RestoreObserver); ok {
		for _, id := range q.order {
			if e, ok := q.entries[id]; ok {
				ro.OnRestore(e.evt)
			}
		}
	}
	return nil
}

// replayRecords reads the log back with each record's offset: the store's own
// (OffsetReplayer) when it has them, else the record index.
func (q *Queue) replayRecords() ([]Record, []int64, error) {
	if or, ok := q.store.(OffsetReplayer); ok {
		return or.ReplayOffsets()
	}
	recs, err := q.store.Replay()
	offs := make([]int64, len(recs))
	for i := range offs {
		offs[i] = int64(i)
	}
	return recs, offs, err
}

// Register binds a listener to the queue. Its per-listener cursor is
// independent of every other listener's (ADR 0031); fan-out delivers a matching
// event to each bound listener.
func (q *Queue) Register(l Listener) {
	q.mu.Lock()
	defer q.mu.Unlock()
	ls := &listenerState{l: l}
	q.listeners = append(q.listeners, ls)
	q.listenerCount.Store(int64(len(q.listeners)))
}

// Enqueue durably appends an event (INV-EVT-1). A malformed event is rejected
// (Validate). Its optional instants are RESOLVED here, against the core's own
// clock, because ingest is where INV-EVT-1 says the defaults come from. A re-emit
// of an id still RETAINED is dropped as a duplicate (INV-EVT-3). The enqueue
// record is persisted BEFORE the in-memory add, so an accepted-then-crashed event
// is never lost. A re-emit of an id whose retention is OVER (the stale-retire
// branch below) batches the old entry's evict record with the new enqueue record
// into one AppendBatch call, still persisted before either entry's in-memory
// mutation: a batch failure returns the error with NEITHER the stale entry
// retired NOR the re-emit admitted, exactly as a plain single-append failure
// already left the re-emit un-admitted.
//
// Task 2.3 (Step 2.3.5): every observer hook below fires AFTER q.mu is
// released, via the panic-safe unlockOnce helper — never synchronously while
// locked (the lock-order invariant on q.mu's own doc). Because the
// stale-retire branch's evict+enqueue is now ONE atomic AppendBatch call
// (above), a batch failure leaves NOTHING changed — neither the stale entry
// retired nor the re-emit admitted — so, unlike an unbatched retire, that
// failure return owes no hook at all; only the Deduped return and the two
// success returns do.
//
// LOG-SIZE LIMIT (limits.go, bead pg2-5d3ui). A re-emit that would be WRITTEN is
// first checked for admission: at or above the hard size limit it is refused with
// *ErrLogFull, and while the log is marked unwritable with *ErrLogUnwritable (as
// is an event whose own write fails) — the event is NOT queued, the caller is
// told why, the refusal is counted and a RejectObserver is notified. A Deduped
// re-emit writes nothing and is therefore never refused. This is the ONE
// sanctioned ingest refusal of a well-formed, declared event (INV-EVT-1) and it
// is never silent.
func (q *Queue) Enqueue(evt Event) (EnqueueResult, error) {
	if err := evt.Validate(); err != nil {
		return Enqueued, err
	}
	q.mu.Lock()
	unlock := q.unlockOnce()
	defer unlock()
	now := q.now()
	evt = evt.Resolve(now)
	enqueueRecord := recordFromEvent(evt, now)
	// reject refuses the admission with err: counted here, the observer told after
	// q.mu is released (the lock-order rule on q.mu's doc).
	reject := func(err error) (EnqueueResult, error) {
		reason := q.countReject(err)
		unlock()
		q.notifyRejected(evt.Type, reason)
		return Enqueued, err
	}
	if e, ok := q.entries[evt.ID]; ok {
		if q.retainedLocked(e, now) {
			q.reopenLocked(e, evt, now)
			unlock()
			q.obs.OnDeduped(evt.Type)
			return Deduped, nil // still-retained duplicate id (INV-EVT-3)
		}
		// The id exists but its retention is over and the sweep has not run yet. A
		// re-emit is a FRESH event and MUST go to the tail (FIFO), not reuse the
		// stale position — so retire the stale entry first, on exactly the terms
		// Expire would have retired it on (same miss accounting, same durable
		// record), so which of the two removes it cannot change what is observed.
		// The evict half is built (recordEvictLocked) but not yet applied to
		// q.entries/q.order — both mutations wait until the batch below succeeds.
		if err := q.admitLocked(); err != nil {
			return reject(err)
		}
		evictRecord := q.recordEvictLocked(e.evt.ID, EvictReasonReemit)
		if err := q.appendBatchLocked([]Record{evictRecord, enqueueRecord}); err != nil {
			return reject(classifyWriteErr(err))
		}
		staleMiss := len(e.accepted) == 0
		stalePending := q.unprocessedLocked(e)
		delete(q.entries, e.evt.ID)
		q.publishCellLocked(e.evt.Type, evt.Type, evt.Type)
		q.dropFromOrder(evt.ID)
		q.entries[evt.ID] = newEntryAt(evt, q.now())
		q.order = append(q.order, evt.ID)
		unlock()
		if staleMiss {
			q.obs.OnUnconsumedExpired(e.evt.Type)
		}
		q.notifyExpiredPending(stalePending)
		q.obs.OnEnqueue(evt)
		return Enqueued, nil
	}
	if err := q.admitLocked(); err != nil {
		return reject(err)
	}
	if err := q.appendLocked(enqueueRecord); err != nil {
		return reject(classifyWriteErr(err))
	}
	q.entries[evt.ID] = newEntryAt(evt, q.now())
	q.order = append(q.order, evt.ID)
	q.publishCellLocked("", evt.Type, evt.Type)
	unlock()
	q.obs.OnEnqueue(evt)
	return Enqueued, nil
}

// classifyWriteErr maps a failed enqueue write to ErrLogUnwritable — the event
// was NOT queued, and the log could not be written — unless the failure was an
// EncodeError (a fault in the event itself, which stays a plain error).
func classifyWriteErr(err error) error {
	var enc *EncodeError
	if errors.As(err, &enc) {
		return err
	}
	return &ErrLogUnwritable{Err: err}
}

// dropFromOrder removes every occurrence of id from the FIFO spine so the spine
// never carries a stale duplicate position for a re-enqueued id. Caller holds
// q.mu.
func (q *Queue) dropFromOrder(id string) {
	kept := q.order[:0:0]
	for _, x := range q.order {
		if x != id {
			kept = append(kept, x)
		}
	}
	q.order = kept
}

// retainedLocked reports whether an entry must stay in the queue. Retention ends
// only when BOTH halves of INV-EVT-1's retention rule are satisfied — the event
// is past `expiresAt` (so its id no longer bounds a de-dup window, INV-EVT-3) AND
// no currently-bound matching listener is still owed the one attempt INV-EVT-1
// guarantees it.
//
// The second half is what keeps the born-expired default honest. Such an event is
// past expiry the moment it lands, so expiry alone would drop it before anything
// was offered it; holding it for the outstanding attempt is what makes
// "unconsumed-expired" a GENUINE miss rather than a scheduling artifact
// (INV-DISP-3). An event no bound listener matches satisfies the second half
// vacuously and is dropped at expiry, which is INV-DISP-3's SECOND case — a type
// a configured binding declares whose binding is inactive this run, expected and
// neither an error nor a warning. It is NOT the no-binding case: an event whose
// type no configured binding declares at all is rejected at ingest and never
// reaches this queue (internal/core's handleIngestEvent).
//
// Caller holds q.mu.
func (q *Queue) retainedLocked(e *entry, now time.Time) bool {
	if !e.evt.Expired(now) {
		return true
	}
	if q.laneHeldLocked(e) {
		return true // lane retention (INV-EVT-3): the lane's frontier has not passed it
	}
	if e.evt.NotYetEligible(now) {
		// expiresAt bounds a gated event (ADR 0121 D3): one whose window closed
		// before its notBefore was never offered, owes nothing and is dropped.
		return false
	}
	for _, ls := range q.listeners {
		if ls.l.Matches(e.evt) && !e.settled[ls.l.ID()] {
			return true // a bound listener is still owed its final attempt
		}
	}
	return false
}

// releasedLocked reports whether e — an event of a SERIALIZE-marked type
// (INV-CONC-1) — has been released by every currently-bound listener: each
// listener that Matches it is settled (accepted, or given its one attempt
// after `expiresAt`, INV-EVT-4). Once released, e no longer occupies its
// type's serialize slot (headFor), even though it may still be RETAINED in
// the queue (retainedLocked) — release is a DELIVERY question ("has every
// bound handler had its one attempt"), retention is a DEDUP-WINDOW question
// ("how long does the id stay live"), and the two genuinely diverge exactly
// when an event is fully settled before its own `expiresAt`: absent
// WithEarlyEviction, ADR 0031 keeps it retained until `expiresAt` regardless,
// but INV-CONC-1's release condition is worded "completes **or expires**" —
// completing means HANDLED, not evicted. Gating release on
// eviction/retirement instead would let a promptly-and-fully-accepted
// serialized event go on blocking its successor for the rest of its retention
// window even though every bound handler already took it, which is the
// reading INV-CONC-1 documents as rejected.
//
// An event no currently-bound listener matches is released VACUOUSLY (the
// loop finds nothing unsettled) — the same vacuous reading retainedLocked's
// second half uses for retention, so an orphan serialize-marked event never
// occupies a slot it could never be delivered through anyway.
//
// Caller holds q.mu.
func (q *Queue) releasedLocked(e *entry) bool {
	for _, ls := range q.listeners {
		if ls.l.Matches(e.evt) && !e.settled[ls.l.ID()] {
			return false
		}
	}
	return true
}

// headFor returns the head deliverable event for a listener: the earliest (by
// enqueue order) event that matches the listener's binding and that the listener
// is still owed an attempt on. Per-listener serial FIFO with head-of-line
// blocking (ADR 0031): only the head is offered; a declined head is re-offered
// until accepted, or until an attempt made past `expiresAt` settles it.
//
// Head selection is deliberately EXPIRY-BLIND. Under INV-EVT-4 the expiry check
// happens AT ATTEMPT TIME and decides whether that attempt is the last one — it
// is not a filter on whether to attempt at all. Skipping expired events here (as
// a duration-bounded queue could) would drop the born-expired default's only
// opportunity un-offered, violating INV-EVT-1.
//
// SERIALIZE OCCUPANCY (INV-CONC-1, active only for a type in q.serializeTypes).
// The scan additionally tracks, per marked TYPE, whether an earlier entry of
// that type already occupies the slot for the WHOLE scan — across every
// listener, not just l. The first not-yet-RELEASED entry of a marked type
// encountered occupies it; every LATER entry of that same type is skipped
// outright for the rest of this scan, even one that otherwise matches l and is
// not settled for l, until the occupant is released (releasedLocked). This is
// why the occupancy bookkeeping runs unconditionally over every entry of a
// marked type passed, not only ones that reach l's own settled/Matches checks
// below — occupancy is a property of the TYPE, not of which listener is asking,
// so every call to headFor (one per listener, per Dispatch pass) independently
// re-derives the same answer from the same entries.
//
// Caller holds q.mu.
func (q *Queue) headFor(l Listener) *entry {
	var occupied map[string]bool // lazily built only when serialize marks exist
	if len(q.serializeTypes) > 0 {
		occupied = map[string]bool{}
	}
	for _, id := range q.order {
		e, ok := q.entries[id]
		if !ok {
			continue // evicted
		}
		if occupied != nil && q.serializeTypes[e.evt.Type] {
			if occupied[e.evt.Type] {
				continue // an earlier, still-unreleased same-type entry occupies the slot
			}
			if !q.releasedLocked(e) {
				occupied[e.evt.Type] = true // this entry is now the type's occupant
			}
		}
		if e.settled[l.ID()] {
			continue // accepted, or its final attempt is already made
		}
		if !l.Matches(e.evt) {
			continue // not bound
		}
		if e.evt.NotYetEligible(q.now()) {
			continue // not offered before its notBefore (ADR 0121 D3); later events are not blocked
		}
		return e
	}
	return nil
}

// pendingOffer is one (listener, event) attempt for this pass — a snapshot taken
// under q.mu so the listener callback (Listener.Offer) runs UNLOCKED.
type pendingOffer struct {
	ls  *listenerState
	evt Event // value copy: Offer never sees queue-internal state
	// id is this attempt's dispatch tracking id (Task 2.2): dsp-<12 hex>,
	// minted before q.mu was taken for this pass (see Dispatch). It is the
	// Offering.ID handed to Listener.Offer and the Queue.custody key for the
	// pass's phase 2.
	id string
	// startedAt is the queue-clock instant this attempt became in-flight (the same
	// critical section that sets q.inFlight), the origin of the run time and the
	// end of the queue wait (bead pg2-n7da9).
	startedAt time.Time
	// lastAttempt is the INV-EVT-4 decision for THIS attempt: the event was
	// already expired when the attempt was made, so accept or decline, the core
	// never offers it to this listener again. It is evaluated once, from the
	// snapshot's clock reading — the last reading before the offer — and carried
	// forward rather than recomputed, so one attempt cannot be judged against two
	// different "now"s.
	lastAttempt bool
	// result is what Offer returned (filled in by the offer phase).
	result OfferResult
	// dispatchFailed is true when the offer phase never got a graceful
	// accept/decline reply out of Offer at all — currently, a recovered panic
	// (see offerSafely). It is meaningless when result.Accepted is true. This
	// is what lets the record phase tell INV-OBS-1's two delivery-side
	// failure classes apart even though both currently share the same
	// result.Accepted==false shape.
	dispatchFailed bool
}

// signalKind classifies one dispatchSignal (Task 2.3, Step 2.3.5). Dispatch's
// phase 3 is the only producer today — Enqueue and Expire each fire their
// own (single-kind) OnDeduped/OnUnconsumedExpired signal directly after their
// own unlock, since neither ever needs to mix signal kinds within one pass.
type signalKind int

const (
	signalAccept signalKind = iota
	signalDeclined
	// signalDispatchFailure carries offerSafely's recovered-panic class
	// (INV-OBS-1's OTHER delivery-side failure, bead pg2-icm3u) — distinct
	// from signalDeclined so it fans out via OnDispatchFailure, never
	// OnDeclined, and never touches the declined counters (Task 2.3, Step
	// 2.3.6): a dispatch failure is not a graceful decline.
	signalDispatchFailure
)

// dispatchSignal is one observer notification Dispatch's phase 3 queues while
// q.mu is held and fans out AFTER releasing it (Task 2.3, Step 2.3.5) —
// never synchronously while locked, per the lock-order invariant on q.mu's
// own doc. It is pass-local: built fresh by each Dispatch call, never
// retained across calls.
type dispatchSignal struct {
	kind     signalKind
	evtType  string
	eventID  string
	listener string
	reason   DeclineReason
	// detail is OfferResult.DeclineDetail, carried forward from the SAME
	// Offer call that produced reason above (bead pg2-j4uwg). "" for every
	// pre-this-bead Listener, matching OfferResult.DeclineDetail's own "no
	// detail" default.
	detail string
	// timing is the accepted dispatch's timeline (signalAccept only; bead
	// pg2-n7da9), delivered to a TimingObserver right after OnAccept.
	timing DispatchTiming
	// ackSettled is true when the accepted event carries an ack handle and this
	// accept completed its settlement (every matching listener accepted).
	ackSettled bool
}

// fanOut delivers each queued signal to q.obs, in the order phase 3 recorded
// them. Callers MUST call this only AFTER releasing q.mu — the whole point
// of collecting signals into sigs in the first place.
func (q *Queue) fanOut(sigs []dispatchSignal) {
	for _, s := range sigs {
		switch s.kind {
		case signalAccept:
			q.obs.OnAccept(s.eventID, s.listener)
			if s.ackSettled && q.acceptHook != nil {
				q.acceptHook(s.eventID)
			}
			if to, ok := q.obs.(TimingObserver); ok {
				to.OnAcceptTiming(s.timing)
			}
		case signalDeclined:
			// reason defaults to DeclineReason's own coarse text
			// ("busy"/"unavailable"/"none"); a Listener-supplied detail
			// (bead pg2-j4uwg) overrides it — purely additive data for a
			// consumer (Task 2.3's own framing), never a second control-flow
			// signal.
			reason := s.reason.String()
			if s.detail != "" {
				reason = s.detail
			}
			q.obs.OnDeclined(s.evtType, s.listener, reason)
		case signalDispatchFailure:
			q.obs.OnDispatchFailure(s.evtType, s.listener)
		}
	}
}

// newDispatchID mints a fresh dispatch tracking id: "dsp-" followed by 12 hex
// characters of crypto/rand entropy — the same token-minting pattern
// internal/core/socket.go's newToken uses (crypto/rand + encoding/hex), at a
// shorter length: nothing here needs socket.go's full 32-byte auth-token
// entropy budget, since a dispatch id only has to be practically unique for
// the life of one in-flight offer, never secret. These values fill
// deliveries[].id (Task 0.4) once dispatch surfaces through status.
func newDispatchID() (string, error) {
	b := make([]byte, 6) // 6 bytes -> 12 hex chars
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("eventqueue: mint dispatch id: %w", err)
	}
	return "dsp-" + hex.EncodeToString(b), nil
}

// offerSafely calls l.Offer(o), recovering a panic from the listener's own
// implementation so that one bad handler cannot take down the whole Dispatch
// pass — and, transitively, every OTHER registered listener's delivery this
// pass (INV-PREC-1: safety/isolation ranks above continuity, which ranks
// above efficiency). A recovered panic is reported as a genuine dispatch
// failure (INV-OBS-1's "the core could not hand the event over at all") —
// this IS a case of that: the offer never produced a reply at all, graceful
// or otherwise. The panic value and a stack trace are logged with the
// listener and event ids so the underlying bug stays diagnosable; Dispatch's
// RECORD phase then settles the pair exactly as it would a graceful decline
// (see Dispatch's own doc), just under the other metric class.
func offerSafely(l Listener, o Offering) (result OfferResult, dispatchFailed bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("eventqueue: listener Offer panicked; treating as a dispatch failure (INV-OBS-1)",
				"listenerId", l.ID(), "eventId", o.Event.ID, "eventType", o.Event.Type,
				"panic", r, "stack", string(debug.Stack()))
			result, dispatchFailed = OfferResult{Accepted: false}, true
		}
	}()
	return l.Offer(o), false
}

// snapshotPending performs PHASE 1 (SNAPSHOT, locked) — the logic shared,
// byte-for-byte, between Dispatch() and Kick() (this package's design doc,
// "decouple pg-router-core's tick loop from per-dispatch-pass completion":
// both methods share phase 1 via one private helper; that logic does not
// change either way). For each registered listener not already busy (an
// outstanding offer recorded in q.inFlight, from either method — see that
// field's own doc), it computes the listener's head deliverable event
// (headFor, which is what makes the WithSerializeTypes occupancy gate,
// INV-CONC-1, apply identically to both callers) and skips it if its retry
// cadence has not elapsed (eligibleNow, INV-FAIL-2); otherwise it mints a
// dispatch id, marks q.custody/q.inFlight for it, and appends a
// pendingOffer to the pass.
//
// Dispatch ids (Task 2.2) are minted BEFORE q.mu is taken: a pass offers
// each registered listener at most once, so listenerCount — a lock-free
// atomic mirror of len(q.listeners), maintained by Register — is always a
// sufficient supply. Minting the whole batch up front keeps every
// crypto/rand call outside every lock this function takes; the one
// fallback below (for a listener registered in the narrow window between
// the mint and the lock) mints on the spot but is, itself, still outside
// q.mu.
//
// Returns the pass's pending offers plus the clock reading (q.now()) taken
// at snapshot time. Both callers need that reading, but for different
// reasons: Dispatch carries it forward into its own single,
// immediately-following phase 3, so its whole pass is judged against
// exactly one "now" (pendingOffer's own doc) — unchanged from before this
// helper was extracted. Kick discards it (each of its per-offer goroutines
// reads its OWN fresh q.now() when IT reaches phase 3, since that can
// happen arbitrarily later than snapshot time, independently of every other
// offer's — see Kick's own doc).
func (q *Queue) snapshotPending() (pending []pendingOffer, now time.Time) {
	// Dispatch ids minted BEFORE q.mu is taken (see doc above): a batch sized
	// to the current listener count, read without a lock.
	ids := make([]string, q.listenerCount.Load())
	for i := range ids {
		id, err := newDispatchID()
		if err != nil {
			// crypto/rand failure is unrecoverable in line; degrade the same
			// way a swallowed durable write does elsewhere in this file (log
			// and continue) rather than panicking a whole dispatch pass.
			slog.Error("eventqueue: mint dispatch id failed", "err", err)
		}
		ids[i] = id
	}
	nextID := 0
	takeID := func() string {
		if nextID < len(ids) {
			id := ids[nextID]
			nextID++
			return id
		}
		// A listener registered in the narrow window between the mint above
		// and the lock below. Minting here is still outside q.mu.
		id, err := newDispatchID()
		if err != nil {
			slog.Error("eventqueue: mint dispatch id failed", "err", err)
		}
		return id
	}

	var sig admissionSignals
	pending, now = q.snapshotLocked(takeID, &sig)
	// The level observer's hooks fire strictly AFTER q.mu is released (q.mu's
	// lock-order invariant), like every other Observer notification.
	q.fireAdmissionSignals(sig)
	return pending, now
}

// snapshotLocked is snapshotPending's locked body: it takes q.mu itself, and
// leaves any level observer notifications in *sig for the caller to fire once
// the lock is released. It is admission site 1 of 4 (levelgate.go).
func (q *Queue) snapshotLocked(takeID func() string, sig *admissionSignals) (pending []pendingOffer, now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now = q.now()
	view := q.admissionViewLocked()
	pending = make([]pendingOffer, 0, len(q.listeners))
	for _, ls := range q.listeners {
		lid := ls.l.ID()
		if _, busy := q.inFlight[lid]; busy {
			// Task 6.1 (pg2-84o3m.31), operator ruling 2026-09-16 (reverting
			// an intervening panic-based ruling from 2026-09-15): an
			// outstanding offer from another, still in-flight Dispatch/Kick
			// pass for this SAME listener simply means this pass SKIPS it —
			// headFor is not called and no pendingOffer is minted for it —
			// the busy listener is naturally offered again on a later pass
			// once its outstanding offer has settled. Neither shape that can
			// trigger this (a genuinely concurrent racing goroutine, or a
			// listener calling Dispatch/Kick reentrantly from inside its own
			// Offer) is exercised by any shipped caller today; skip handles
			// both identically, with no need to tell them apart.
			continue
		}
		var e *entry
		res, blocked := q.levelAdmitLocked(ls, view, now, sig)
		if blocked {
			// A requirement acts on this LISTENER, never on events (levelgate.go):
			// it is not dispatched to, queued events stay queued, and an event
			// whose final attempt falls due while it is blocked goes away for it.
			if q.dropBlockedLocked(ls, res, now, sig) {
				sig.blocks = append(sig.blocks, admissionBlock{participant: lid, resource: firstResource(res), kind: firstKind(res)})
			}
			continue
		}
		e = q.headFor(ls.l)
		if e == nil {
			continue
		}
		if !ls.eligibleNow(e.evt.ID, now) {
			continue // still cooling down from a prior pre-accept decline (INV-FAIL-2)
		}
		if q.staggeredLocked(ls, view, now, e.evt.Expired(now)) {
			continue // the start stagger (ADM-2); a final-attempt offer is never delayed
		}
		ls.staggerDone = true
		pending = append(pending, q.markOfferLocked(ls, e, takeID(), now))
	}
	return pending, now
}

// markOfferLocked records one new outstanding offer of e to ls — the custody
// entry and the per-listener inFlight slot (INV-CONC-1) — and returns the
// pendingOffer for it. The ONE place an offer is minted, shared by
// snapshotLocked and chainNextLocked. Caller holds q.mu and has already
// checked ls is not busy.
func (q *Queue) markOfferLocked(ls *listenerState, e *entry, id string, now time.Time) pendingOffer {
	q.custody[id] = custody{}
	q.inFlight[ls.l.ID()] = e.evt.Type
	return pendingOffer{ls: ls, evt: e.evt, id: id, startedAt: now, lastAttempt: e.evt.Expired(now)}
}

// chainNextLocked is Kick's re-offer-on-settle step (bead pg2-ag31a): called
// from a Kick offer goroutine under q.mu, immediately after settleOfferLocked
// cleared ls's inFlight slot for an ACCEPTED offer, it mints ls's NEXT head
// offer in that same critical section, so the listener goes from "one
// outstanding offer" straight to "one outstanding offer" with no instant at
// which inFlight is empty (INV-CONC-1 holds throughout; WaitForInFlightDrain
// cannot observe a false idle between two chained offers). It applies the
// same per-listener checks as snapshotLocked (not busy, no blocking gate,
// headFor including the serialize-types occupancy gate, eligibleNow), so FIFO
// order and every gate are unchanged; the only difference is WHEN the offer
// is made. It returns false, minting nothing, when chaining has been stopped
// (StopChaining), the listener is gated or busy, or it has no eligible head;
// a gated listener is then picked up by the next tick's Kick as before.
// id was minted by the caller before taking q.mu (no crypto/rand under the
// lock). Caller holds q.mu.
func (q *Queue) chainNextLocked(ls *listenerState, id string, now time.Time) (pendingOffer, bool) {
	if q.chainStopped.Load() {
		return pendingOffer{}, false
	}
	if _, busy := q.inFlight[ls.l.ID()]; busy {
		return pendingOffer{}, false
	}
	// Admission site 2 of 4 (levelgate.go): the same decision and the same
	// stagger as snapshotLocked, evaluated in the same critical section as the
	// settle so no empty in-flight window opens.
	view := q.admissionViewLocked()
	// No transition is recorded here (the signals could not be fired under
	// q.mu); the next pass's snapshotLocked reports a block.
	_, blocked := q.levelAdmitLocked(ls, view, now, nil)
	if blocked {
		return pendingOffer{}, false
	}
	e := q.headFor(ls.l)
	if e == nil || !ls.eligibleNow(e.evt.ID, now) {
		return pendingOffer{}, false
	}
	if q.staggeredLocked(ls, view, now, e.evt.Expired(now)) {
		return pendingOffer{}, false
	}
	ls.staggerDone = true
	return q.markOfferLocked(ls, e, id, now), true
}

// StopChaining stops Kick's offer goroutines from re-offering their listener's
// next head when an offer settles (bead pg2-ag31a). The daemon calls it the
// moment shutdown is requested, so a handler that accepts instantly cannot
// keep launching new offers through the backlog while the shutdown drain waits
// (the same "no new offers once shutdown has been requested" rule Kick's own
// caller applies per tick). Irreversible for the life of the queue.
func (q *Queue) StopChaining() { q.chainStopped.Store(true) }

// settleOfferLocked is PHASE 3 (RECORD, locked) for exactly ONE pending
// offer p, evaluated against now: it deletes p's custody/inFlight entries
// FIRST — this offer's phase 2 has concluded either way, whatever its
// outcome, including one whose underlying entry vanished mid-offer and so
// never reaches the settle logic below at all — then re-validates against
// CURRENT state and settles the pair: marking acceptance, appending the
// durable opAccept record, updating counters, and queuing any resulting
// Observer dispatchSignal into *signals, or (for a final decline or
// dispatch failure) recording nothing but the terminal marker. This is the
// ONE copy of phase-3 settlement logic in the package (this package's
// design doc's round-2 review explicitly asked for a shared helper rather
// than two independently-maintained copies): Dispatch's own phase-3 loop and
// Kick's per-offer goroutine both call this and nothing else to settle an
// offer.
//
// now is Dispatch's own phase-1 reading, carried forward unchanged from
// before this helper was extracted (so Dispatch's pass is still judged
// against exactly one "now"), or Kick's own fresh q.now() read at THIS
// offer's own settle time, which can happen arbitrarily later than phase 1
// and independently of every other offer's — see snapshotPending's and
// Kick's own docs for why the two callers differ here. It is used only for
// the pre-expiry recordDecline branch below; lastAttempt (the INV-EVT-4
// verdict) was already decided once, in phase 1, and is never
// re-evaluated here.
//
// *signals accumulates dispatchSignal values the caller MUST fan out via
// q.fanOut strictly AFTER releasing q.mu — never while still holding it, per
// the lock-order invariant on q.mu's own doc; this function never fans out
// itself.
//
// Returns any evict Record maybeEvict produced for e (evicted reports
// whether one was produced): PERSISTING it is the CALLER's job, exactly as
// maybeEvict's own contract already requires — Dispatch's caller batches a
// whole pass's evicts into one AppendBatch call; Kick's caller (one
// per-offer goroutine) persists its own single offer's evict, if any, by
// itself, while STILL holding q.mu (see Kick's own doc: the Store is not
// internally synchronized, so every persist stays under q.mu exactly like
// Dispatch's). accepted reports whether this offer incremented the ACCEPTED
// count; Dispatch sums these across its pass for its own return value —
// Kick does not use this for ITS OWN return value, which means "launched,"
// never "accepted" (see Kick's own doc).
//
// Caller holds q.mu.
func (q *Queue) settleOfferLocked(p pendingOffer, now time.Time, signals *[]dispatchSignal) (evictRec Record, evicted bool, accepted bool) {
	lid := p.ls.l.ID()
	// This offer's phase 2 has concluded either way — delete custody and
	// inFlight FIRST, before any of the skip/settle branches below, so an
	// entry that never reaches settlement (e.g. gone by the time this runs)
	// still leaves both accurately empty. This listener is no longer
	// in-flight regardless of outcome (Task 6.1, pg2-84o3m.31): the next
	// Dispatch/Kick pass mints an entirely fresh pendingOffer for it,
	// exactly like a fresh custody entry.
	delete(q.custody, p.id)
	delete(q.inFlight, lid)
	e, ok := q.entries[p.evt.ID]
	if !ok {
		return Record{}, false, false // entry left the queue mid-dispatch (retired/evicted): skip
	}
	if !p.result.Accepted {
		// A PRE-ACCEPT decline OR a dispatch failure (offerSafely recovered a
		// panic) — INV-OBS-1's two delivery-side classes. Nothing DURABLE about
		// the attempt is recorded — no counter, nothing on disk (DEC-EVENT-1:
		// the core keeps no attempt history) — but it IS a delivery-side
		// failure signal (INV-OBS-1 / INV-FAIL-1), so the observer sees every
		// occurrence regardless of lastAttempt (see OnDeclined's doc), whatever
		// the DeclineReason. Both classes settle IDENTICALLY from here: the
		// single expiry comparison already made in phase 1 is the whole
		// retention decision: past `expiresAt` that attempt was the last one
		// this listener is owed (INV-EVT-4), so settle the pair and let its
		// head advance; before it, the failure is simply a re-offer condition
		// (INV-FAIL-1) — every DeclineReason re-offers identically — and the
		// IN-MEMORY (transient, unpersisted) retry-cadence bookkeeping advances
		// so the next offer waits at least INV-FAIL-2's cadence rather than the
		// very next pass. Only which Observer hook fires — and so which
		// failure-rate metric class counts it — differs.
		if p.dispatchFailed {
			*signals = append(*signals, dispatchSignal{kind: signalDispatchFailure, evtType: p.evt.Type, listener: lid})
		} else {
			p.ls.declined.Add(1)
			q.declined.Add(1)
			*signals = append(*signals, dispatchSignal{kind: signalDeclined, evtType: p.evt.Type, listener: lid, reason: p.result.Decline, detail: p.result.DeclineDetail})
		}
		if p.lastAttempt && !e.evt.ExpiresAt.After(p.evt.ExpiresAt) {
			// (An attempt whose window the fan-out re-open extended while it was
			// outstanding is not the last one: the new window owes another.)
			e.settled[lid] = true
			p.ls.resetBackoff() // nothing left to back off from once settled
		} else {
			p.ls.recordDecline(p.evt.ID, now, q.retryBackoffFor(p.ls.l))
		}
		return Record{}, false, false
	}
	if e.accepted[lid] {
		return Record{}, false, false // already recorded by a concurrent/re-entrant pass: at-most-once
	}
	// Accepted: nothing left to back off from (INV-FAIL-2's cadence is moot
	// once the pair is settled).
	p.ls.resetBackoff()
	// In-memory accept first; the durable accept record is written AFTER
	// (ADR 0031 req 4) — the crash window that yields the at-least-once
	// redelivery (one extra re-offer per crash window).
	e.accepted[lid] = true
	e.settled[lid] = true
	// settledAt is read FRESH, not taken from now: Dispatch carries ONE phase-1
	// reading across its whole pass (so the pass is judged against a single
	// "now"), which would make every Dispatch-settled run time zero. Only the
	// timing/audit fields use it; no control-flow decision does.
	settledAt := q.now()
	startedAt := p.startedAt
	if reported := p.result.StartedAt; !reported.IsZero() {
		// An adopted dispatch began before this offer (DEC-EVENT-5, bead pg2-dm6de):
		// its handler reported the start, and the accept record and the timing below
		// read it instead of the re-offer. A Listener that already vetted the value
		// (orchestrator.roleListener does) never reaches the warning; the queue
		// checks it again because the accept record is durable and one bad start
		// would be replayed and compacted forever.
		if err := CheckAdoptedStart(reported, p.evt.At, p.startedAt); err != nil {
			slog.Warn("eventqueue: ignoring a start a listener reported for an accepted dispatch; timing it from the offer",
				"eventId", p.evt.ID, "listenerId", lid, "err", err)
		} else {
			startedAt = reported
		}
	}
	if e, ok := q.entries[p.evt.ID]; ok {
		delete(e.retries, lid)
	}
	if err := q.appendLocked(Record{Op: opAccept, EventID: p.evt.ID, ListenerID: lid, At: settledAt, StartedAt: startedAt}); err != nil {
		// The in-memory accept already happened and the listener has taken
		// delivery responsibility (INV-EVT-1); we do NOT roll back or change
		// delivery semantics. But a swallowed accept-write is a durability
		// degradation — the event replays as un-accepted on EVERY restart and
		// is redelivered forever with no signal. Enqueue surfaces its append
		// error by returning it; settlement cannot return here without altering
		// delivery, so it surfaces the failure via a structured log instead
		// (matching the codebase's slog convention for a swallowed durable
		// write, cf. orchestrator "event log emit failed").
		slog.Error("eventqueue: accept-append failed; event will redeliver on restart until the write succeeds",
			"eventId", p.evt.ID, "listenerId", lid, "err", err)
	}
	p.ls.delivered.Add(1)
	q.delivered.Add(1)
	*signals = append(*signals, dispatchSignal{kind: signalAccept, eventID: p.evt.ID, listener: lid, timing: DispatchTiming{
		EventID: p.evt.ID, EventType: p.evt.Type, ListenerID: lid,
		EnqueuedAt: p.evt.At, StartedAt: startedAt, SettledAt: settledAt,
	}, ackSettled: e.evt.AckLane != "" && q.ackSettledLocked(e)})
	rec, didEvict := q.maybeEvict(e)
	return rec, didEvict, true
}

// Dispatch offers each listener its head deliverable event once, in
// registration order, and returns how many events were accepted this pass. A
// pre-accept decline OR a recovered dispatch-failure panic (offerSafely) on an
// UNEXPIRED event leaves the head in place for a later pass (re-offer,
// INV-FAIL-1 / INV-CONC-1); either one on an ALREADY-EXPIRED event was that
// listener's last attempt (INV-EVT-4), so the pair is settled and the head
// advances. The two are handled identically here and differ only in which
// Observer hook — and so which INV-OBS-1 failure-rate class — records them
// (bead pg2-icm3u).
//
// Dispatch is UNCHANGED in contract and behavior by the addition of Kick
// (this package's design doc, "decouple pg-router-core's tick loop from
// per-dispatch-pass completion"): it still joins a pass-scoped WaitGroup
// across phase 2 and still runs phase 3 as one batched, locked step
// afterward, returning the accepted count once every offer in THIS pass has
// settled. `Queue.RunUntilIdle` is, and remains, its only caller with zero
// production callers of its own. A caller that must never block a whole
// pass on one stuck listener wants Kick instead.
//
// Locking discipline (bead pg2-56186). The pass is three phases and the queue
// lock is held only in phases 1 and 3, NEVER across the listener callback:
//
//  1. SNAPSHOT (locked): snapshotPending — compute each listener's head
//     deliverable event, capture the (listener, event) pairs and the
//     INV-EVT-4 expiry verdict for each, assign each one its pre-minted
//     dispatch id, and record a custody entry for it (Task 2.2) — the offer
//     is now OUTSTANDING. No Offer, no store write here. Shared with Kick
//     (see snapshotPending's own doc).
//  2. OFFER (UNLOCKED): call Listener.Offer for each pair, passing its dispatch
//     id, via offerSafely so a panicking listener implementation cannot abort
//     the pass (INV-PREC-1; see offerSafely's own doc). Releasing the lock is
//     what makes a synchronous listener's accept path free to re-enter the
//     queue (Enqueue / push-inject a follow-on event) without self-deadlocking
//     on the non-reentrant q.mu, and stops all ingest from serializing behind
//     an in-flight (possibly long) handler offer. Task 6.2 (bead pg2-3brwx.2):
//     offers within a pass now run CONCURRENTLY, one goroutine per pending
//     offer, bounded by len(pending) <= len(q.listeners).
//  3. RECORD (locked): settleOfferLocked, once per pending offer — delete each
//     pair's custody entry FIRST — the offer is no longer outstanding whatever
//     its outcome, including one whose underlying entry vanished mid-offer and
//     so never reaches the settle logic below at all — then re-validate
//     against CURRENT state and settle the pair: marking acceptance, appending
//     the durable opAccept record, notifying the observer and maybe-evicting,
//     or (for a final decline or dispatch failure) recording nothing but the
//     terminal marker. Shared with Kick (see settleOfferLocked's own doc).
//
// Between phases 2 and 3 the queue can change (concurrent Enqueue / Expire /
// Dispatch / Kick, or a re-entrant call from inside Offer), so RECORD looks
// the entry up FRESH by id and skips two ways rather than mutating a stale
// snapshot:
//   - entry no longer present (retired and swept, or early-evicted): the event
//     has legitimately left the queue, so there is nothing to record and
//     nothing to redeliver; drop the acceptance record (a stray opAccept for a
//     gone id is a no-op on replay anyway). Delivery is unaffected — the listener
//     already took responsibility when Offer returned Accepted=true (INV-EVT-1).
//   - already accepted by this listener (a concurrent/re-entrant Dispatch offered
//     the same head and recorded first): skip, preserving at-most-once acceptance
//     per (event, listener) binding — the duplicate Offer is absorbed by the
//     idempotent-listener contract (INV-EVT-2).
//
// The store append(s) stay under q.mu in phase 3 on purpose: the Store is not
// internally synchronized (its writes are serialized solely by q.mu), so moving
// them out would introduce a data race. Phase 3 is short and calls no listener
// code, unlike the original monolithic pass that held the lock across every
// Offer. Every accept record still persists via its own Append call (delivery
// depends on that ordering, see below); every early-eviction record this pass
// produces (maybeEvict, opt-in via WithEarlyEviction) is instead collected and
// persisted once, after the loop, via a single AppendBatch call — one fsync for
// the whole pass's evictions rather than one per evicted id.
func (q *Queue) Dispatch() (accepted int) {
	pending, now := q.snapshotPending()
	if len(pending) == 0 {
		return 0
	}

	// Phase 2 — OFFER (UNLOCKED). ls.l is set once at Register and never mutated,
	// so reading it here without the lock is safe. offerSafely recovers a
	// panicking Offer so one listener's bug cannot abort the rest of this
	// pass's offers (see its own doc). Task 6.2 (bead pg2-3brwx.2): fan out one
	// goroutine per pending offer, joined by wg.Wait() below before phase 3
	// begins; each goroutine writes only its own distinct pending[i] slice
	// index, so there is no shared mutable state between them and no extra
	// semaphore/worker-pool limiter is needed — the bound is already
	// len(pending) <= len(q.listeners), enforced in phase 1 above.
	var wg sync.WaitGroup
	wg.Add(len(pending))
	for i := range pending {
		go func(i int) {
			defer wg.Done()
			pending[i].result, pending[i].dispatchFailed = offerSafely(pending[i].ls.l, Offering{ID: pending[i].id, Event: pending[i].evt, StartedAt: pending[i].startedAt})
		}(i)
	}
	wg.Wait()

	// Phase 3 — RECORD (locked), re-validating each outcome against current state
	// (see the locking-discipline note above). settleOfferLocked does the actual
	// per-offer settlement (shared with Kick); this loop's only job is to run it
	// for every offer in THIS pass and batch the results.
	//
	// Task 2.3 (Steps 2.3.5 + 2.3.6) adds two things here, both staying strictly
	// under the ALREADY-HELD q.mu (inside settleOfferLocked):
	//   - per-listener delivered/declined counters (p.ls.delivered/declined,
	//     atomic.Int64 since Task 6.4 — see listenerState's own doc) and the
	//     pool-wide atomic counterparts (q.delivered/q.declined) —
	//     incremented via .Add(1), never from an observer hook, never
	//     behind a separate mutex;
	//   - every OnAccept/OnDeclined observer notification is queued into
	//     `signals` instead of firing inline, and fanned out ONLY after q.mu
	//     is released below (panic-safe unlockOnce) — the lock-order
	//     invariant on q.mu's own doc forbids calling into an observer
	//     while holding it.
	q.mu.Lock()
	unlock := q.unlockOnce()
	defer unlock()
	var evicts []Record
	var signals []dispatchSignal
	for _, p := range pending {
		rec, didEvict, didAccept := q.settleOfferLocked(p, now, &signals)
		if didEvict {
			evicts = append(evicts, rec)
		}
		if didAccept {
			accepted++
		}
	}
	if len(evicts) > 0 {
		if err := q.appendBatchLocked(evicts); err != nil {
			// Matching the accept-append precedent above: the in-memory eviction(s)
			// already happened and delivery is unaffected, but a swallowed
			// evict-append is a durability degradation — the evicted id(s) replay as
			// retained and are re-offered after a restart until the write succeeds.
			slog.Error("eventqueue: evict-append failed; the event(s) will replay as retained and be re-offered after a restart",
				"count", len(evicts), "err", err)
		}
	}
	unlock()
	q.fanOut(signals)
	return accepted
}

// Kick launches, for each currently-eligible, non-busy listener with a
// deliverable head, that listener's offer as an independent goroutine that
// proceeds directly into its OWN phase 3 the instant its Offer call
// returns — never joining a caller-blocking WaitGroup the way Dispatch's
// phase 2/3 does. Kick itself returns as soon as every eligible offer has
// been LAUNCHED, reporting THAT count — the return value means "launched,"
// NEVER "accepted" and never "settled." A caller that wants "how many have
// settled/accepted so far" reads q.delivered / SessionsInFlight /
// DepthByType instead (all already exported) — conflating "launched" with
// "accepted" is exactly the mistake this doc note (and
// TestKickReturnValueMeansLaunchedNotAccepted) guards against; the two
// numbers can and generally will differ, since most offers have not
// finished yet the instant Kick returns.
//
// Phase 1 is snapshotPending — byte-identical to Dispatch's own phase 1 (see
// that function's doc): same busy-skip via q.inFlight, same headFor
// (including the WithSerializeTypes occupancy gate, INV-CONC-1), same
// dispatch-id minting, same q.custody/q.inFlight marking. Because that
// invariant lives entirely in phase 1, "at most one outstanding offer per
// listener" (INV-CONC-1) holds identically whether an offer was launched by
// Dispatch or Kick, and a later Dispatch/Kick call's phase 1 always sees
// whatever has actually settled so far, regardless of which method's
// goroutine settled it last — occupancy (headFor) and release
// (releasedLocked) derive solely from e.settled, mutated only under q.mu by
// settleOfferLocked, however it was reached.
//
// Each offer's phase 3 (settleOfferLocked, the SAME helper Dispatch's own
// phase-3 loop calls) re-acquires q.mu independently, at whatever instant
// its own Offer call returns — never batched with any other offer's, unlike
// Dispatch's single end-of-pass phase 3. Kick's per-offer accept/evict
// durable writes and Observer signals are therefore NOT batched with each
// other the way a Dispatch pass's are (this package's design doc's
// "batching tradeoff": each offer persists and signals on its own
// schedule, independent of every other offer this — or a later — Kick call
// launched). The evict-append (if maybeEvict fires) stays under q.mu here
// too, exactly like Dispatch's: the Store is not internally synchronized,
// so every persist across every offer, from either method, is serialized
// solely by q.mu.
//
// Kick's launched goroutines are DETACHED from the caller — nothing joins
// them. A caller that must know no Kick-launched offer is still outstanding
// before doing something that requires that (e.g. closing the durable store
// at shutdown — this package's design doc's "shutdown ordering" note) needs
// WaitForInFlightDrain.
//
// RE-OFFER ON SETTLE (bead pg2-ag31a): when a Kick-launched offer is ACCEPTED,
// its goroutine immediately offers the same listener its NEXT eligible head
// (chainNextLocked), in the same critical section that settled the accepted
// offer, instead of leaving the listener idle until a later Kick call (the
// daemon's Kick runs once per ProduceTick-bearing tick, ~10-13 s). Without it a
// handler needing 0.1 s per event was capped at one event per tick (about 300
// events/hour) and a backlog of thousands never drained. Exactly one offer per
// listener stays outstanding at every instant (INV-CONC-1: inFlight is never
// empty between two chained offers, so no concurrent Kick can interleave a
// second one), FIFO order and the serialize-types occupancy gate are untouched
// (the next head comes from the same headFor), and a gated, declined or
// cooling-down listener is NOT chained: those wait for the next tick exactly as
// before (retry cadence INV-FAIL-2 is unchanged). Trade-off: one goroutine
// loops through a fast handler's whole backlog, so a handler that accepts
// instantly and enqueues many events is served back to back; StopChaining ends
// it at shutdown. The alternative (Kick on a faster timer than ProduceTick) was
// rejected: it polls every listener's head on a clock instead of reacting to
// the one event that frees a listener.
func (q *Queue) Kick() (launched int) {
	pending, _ := q.snapshotPending()
	for _, p := range pending {
		go q.runOffer(p)
	}
	return len(pending)
}

// runOffer runs p, then (see Kick's RE-OFFER ON SETTLE) every offer chained
// from it, one after another on this goroutine, until a settle chains nothing.
func (q *Queue) runOffer(p pendingOffer) {
	for {
		next, ok := q.runOfferOnce(p)
		if !ok {
			return
		}
		p = next
	}
}

// runOfferOnce is one Kick offer's phases 2 and 3: it offers p, settles it
// under q.mu, and, when the offer was accepted, mints the listener's next head
// offer in that same critical section (chainNextLocked), returning it with
// true for runOffer to run.
func (q *Queue) runOfferOnce(p pendingOffer) (next pendingOffer, chained bool) {
	p.result, p.dispatchFailed = offerSafely(p.ls.l, Offering{ID: p.id, Event: p.evt, StartedAt: p.startedAt})

	// The next offer's dispatch id is minted BEFORE q.mu is taken, like
	// snapshotPending's (no crypto/rand under the lock); skipped when this
	// offer cannot chain.
	var nextID string
	if p.result.Accepted && !p.dispatchFailed && !q.chainStopped.Load() {
		id, err := newDispatchID()
		if err != nil {
			slog.Error("eventqueue: mint dispatch id failed", "err", err)
		}
		nextID = id
	}

	q.mu.Lock()
	unlock := q.unlockOnce()
	defer unlock()
	now := q.now()
	var signals []dispatchSignal
	rec, evicted, accepted := q.settleOfferLocked(p, now, &signals)
	if evicted {
		// Kept under q.mu, exactly like Dispatch's batched evict-append
		// (see Kick's own doc: the Store is not internally synchronized).
		if err := q.appendLocked(rec); err != nil {
			slog.Error("eventqueue: evict-append failed; the event will replay as retained and be re-offered after a restart",
				"eventId", p.evt.ID, "err", err)
		}
	}
	if accepted && nextID != "" {
		next, chained = q.chainNextLocked(p.ls, nextID, now)
	}
	unlock()
	q.fanOut(signals)
	return next, chained
}

// maybeEvict evicts an event early when opted-in and every currently-bound
// listener has accepted it (ADR 0031). Returns the durable evict Record and true
// when an eviction happened, so the caller (settleOfferLocked, shared by
// Dispatch's phase 3 and Kick's per-offer phase 3) can persist it instead of
// persisting here — Dispatch's caller collects a whole pass's evicts into
// one AppendBatch call (matching Expire's per-pass batching, one fsync per
// pass instead of one per record); Kick's caller persists its own single
// offer's evict, if any, by itself. Caller holds q.mu.
func (q *Queue) maybeEvict(e *entry) (Record, bool) {
	if !q.evictWhenAllAccept && !q.earlyEvictTypes[e.evt.Type] {
		return Record{}, false
	}
	if q.laneHeldLocked(e) {
		return Record{}, false // its id stays in the retained set until the frontier passes it
	}
	for _, ls := range q.listeners {
		if ls.l.Matches(e.evt) && !e.accepted[ls.l.ID()] {
			return Record{}, false // a bound listener has not accepted yet
		}
	}
	rec := q.recordEvictLocked(e.evt.ID, EvictReasonAllAccepted)
	delete(q.entries, e.evt.ID)
	q.publishCellLocked(e.evt.Type, "", "")
	// Drop the evicted id from the FIFO spine too. Leaving it as a tombstone lets
	// a re-emit BEFORE the next Expire() append a SECOND spine entry (the stale-
	// removal branch in Enqueue only fires while q.entries still holds the id),
	// which double-counts the id (INV-OBS-1) and reorders delivery (ADR-0031
	// req 1). Bead pg2-f8btt.
	q.dropFromOrder(e.evt.ID)
	return rec, true
}

// retireLocked removes an entry whose RETENTION IS OVER from q.entries and
// returns the durable opEvict Record so a replay does not resurrect it, along
// with whether it was an unconsumed-expired MISS (no listener ever accepted
// it, INV-DISP-3 / INV-OBS-1) — a signal a never-settled custody entry (Task
// 2.2) also funnels through, since an entry retired mid-offer never reaches
// Dispatch's own settle logic. Persisting the record and firing the observer
// hook are both the CALLER's responsibility: persistence is batched with the
// rest of the current pass into one AppendBatch call (one fsync per pass
// instead of one per record), and the observer fires from the returned
// signal, still synchronously and still under the SAME lock as before
// (today's timing is unchanged) — preparatory plumbing (Task 2.2) so a future
// caller can instead collect the signal into a pass-local list and fan it out
// AFTER releasing q.mu (Task 2.3's panic-safe-unlock restructuring) without
// retireLocked's own signature changing again. This function itself makes no
// Store call. The caller fixes up the FIFO spine — Expire rebuilds the whole
// spine in one pass, Enqueue drops the single stale id — so this does not
// touch q.order.
//
// Caller holds q.mu.
func (q *Queue) retireLocked(e *entry) (rec Record, unconsumedExpired bool) {
	unconsumedExpired = len(e.accepted) == 0
	rec = q.recordEvictLocked(e.evt.ID, EvictReasonRetired)
	delete(q.entries, e.evt.ID)
	q.publishCellLocked(e.evt.Type, "", "")
	return rec, unconsumedExpired
}

// recordEvictLocked returns the durable opEvict Record marking id as gone from
// the queue. It has no side effect on q.entries/q.order and makes no Store call:
// persisting the record — and, on Enqueue's stale-retire path, removing id from
// q.entries — is the caller's responsibility, since persistence is now batched
// (one AppendBatch call per pass in Dispatch/Expire, or per stale re-emit in
// Enqueue) rather than one Append per record. The record carries the eviction
// instant (At) and why (Reason, an EvictReason* value) so the log is a timeline,
// not just a set (bead pg2-n7da9). Caller holds q.mu.
func (q *Queue) recordEvictLocked(id, reason string) Record {
	return Record{Op: opEvict, EventID: id, At: q.now(), Reason: reason}
}

// publishCellLocked atomically publishes a new depthCell derived from the one
// currently published: decType's retained count -1 (if non-empty, deleting
// the key rather than leaving a zero so DepthByType agrees with a fresh
// per-type scan that would never produce a zero-count entry), incType's count
// +1 (if non-empty), and seenType added to everSeen (if non-empty and not
// already present — add-only, INV: nothing ever deletes from everSeen). It
// never mutates the maps of the cell currently published (copy-on-write), so
// a concurrent lock-free DepthByType/UnmatchedBindings reader never observes
// a half-applied update — only ever the pre- or the fully post-mutation
// state. Passing decType == incType (a stale-retire re-emit of the same type)
// nets to no depth change, exactly as a full recompute would show. Caller
// holds q.mu.
func (q *Queue) publishCellLocked(decType, incType, seenType string) {
	cur := q.cell.Load()
	depth := cur.depth
	if decType != "" || incType != "" {
		next := make(map[string]int, len(cur.depth))
		for k, v := range cur.depth {
			next[k] = v
		}
		if decType != "" {
			if next[decType] <= 1 {
				delete(next, decType)
			} else {
				next[decType]--
			}
		}
		if incType != "" {
			next[incType]++
		}
		depth = next
	}
	everSeen := cur.everSeen
	if seenType != "" {
		if _, ok := cur.everSeen[seenType]; !ok {
			next := make(map[string]struct{}, len(cur.everSeen)+1)
			for k := range cur.everSeen {
				next[k] = struct{}{}
			}
			next[seenType] = struct{}{}
			everSeen = next
		}
	}
	q.cell.Store(&depthCell{depth: depth, everSeen: everSeen})
}

// Expire drops every event whose retention is over and returns how many were
// dropped. Retention is NOT the expiry instant alone: an event stays until every
// matching handler has had the one attempt it is owed (retainedLocked), which is
// why an event that expires with NO listener having accepted it is a genuine
// unconsumed-expired miss (INV-DISP-3 / INV-OBS-1) rather than a scheduling
// artifact. Retention is independent of consumer HEALTH: an event is never
// dropped merely because a consumer is down or disabled — such a consumer just
// leaves its events to expire unconsumed.
//
// Every eviction this pass produces persists as one AppendBatch call after the
// loop, rather than one Append (one fsync) per record. A batch failure is
// logged — matching the accept-append precedent in Dispatch — and does not
// block or roll back the pass: the in-memory drops already happened, same as an
// individual evict-append failure was already swallowed before this task.
//
// Task 2.3 (Step 2.3.5): every OnUnconsumedExpired signal this sweep finds is
// collected into a pass-local slice and fanned out AFTER q.mu is released
// (panic-safe unlockOnce), never synchronously while locked — the mirror of
// Enqueue's own stale-retire handling and Dispatch phase 3's fan-out below.
func (q *Queue) Expire() (dropped int) {
	q.mu.Lock()
	unlock := q.unlockOnce()
	defer unlock()
	now := q.now()
	kept := q.order[:0:0]
	var evicts []Record
	var misses []string // evt types of unconsumed-expired misses this sweep found
	var unprocessed []expiredPending
	for _, id := range q.order {
		e, ok := q.entries[id]
		if !ok {
			continue // already evicted
		}
		if q.retainedLocked(e, now) {
			kept = append(kept, id)
			continue
		}
		unprocessed = append(unprocessed, q.unprocessedLocked(e)...)
		rec, unconsumedExpired := q.retireLocked(e)
		evicts = append(evicts, rec)
		if unconsumedExpired {
			misses = append(misses, e.evt.Type)
		}
		dropped++
	}
	q.order = kept
	if len(evicts) > 0 {
		if err := q.appendBatchLocked(evicts); err != nil {
			slog.Error("eventqueue: evict-append failed; the event(s) will replay as retained and be re-offered after a restart",
				"count", len(evicts), "err", err)
		}
	}
	unlock()
	for _, t := range misses {
		q.obs.OnUnconsumedExpired(t)
	}
	q.notifyExpiredPending(unprocessed)
	q.maybeCompact()
	return dropped
}

// Idle reports whether no (event, listener) pair is still deliverable — every
// enqueued event is settled for each bound listener or is past its expiry with
// nothing owed — the condition run-until-idle exits on (INV-LIFE-1). Caller must
// NOT hold q.mu.
func (q *Queue) Idle() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	for _, ls := range q.listeners {
		if q.headFor(ls.l) != nil {
			return false // a deliverable head is still outstanding (incl. fan-out)
		}
	}
	// An UNEXPIRED event that no one has accepted is still pending — an orphan
	// (no binding) or a disabled/absent consumer's event waiting to reach its
	// expiry. It is neither accepted nor expired, so the queue is NOT drained
	// (INV-LIFE-1).
	for _, id := range q.order {
		if e, ok := q.entries[id]; ok && !e.evt.Expired(now) && len(e.accepted) == 0 {
			return false
		}
	}
	return true
}

// DepthByType returns the per-type count of RETAINED events — the "queue depth"
// gauge source (INV-OBS-1). It counts what is in the queue, expired or not,
// because under INV-EVT-4 "expired" no longer means "gone": a past-expiry event
// is still held, and still owed an attempt, until every matching handler has had
// one. Excluding those would hide real backlog — including, under the
// born-expired default, essentially all of it.
//
// Lock-free (Task 3.2): reads the depthCell published under q.mu at each of
// the four mutation sites (Enqueue's add, retireLocked, maybeEvict, replay's
// opEnqueue/opEvict handling) instead of scanning q.entries under lock. This
// is why internal/discover.produce's threshold-cascade fixpoint and
// cmd/pg-router/run.go's metrics gauge closure — both existing callers — can
// call it as often as they like without contending on q.mu, and cannot
// self-deadlock even if a future caller reached it while already holding
// q.mu. The returned map is the cell's own map, immutable by convention —
// callers MUST NOT mutate it. Caller must NOT hold q.mu (though, per the
// above, holding it would no longer be harmful either).
func (q *Queue) DepthByType() map[string]int {
	return q.cell.Load().depth
}

// UnmatchedBindings returns every type in declared that this run's queue has
// NEVER enqueued — a lock-free read of the cell's everSeen set (add-only:
// eviction/expiry never un-sees a type once it has been enqueued at least
// once). declared is the caller's own declared-types list (e.g.
// core.Bindings); this method does not resolve where that list comes from —
// see Binding Decision 2. Order follows declared, not everSeen's own
// (unordered) iteration. Caller must NOT hold q.mu.
func (q *Queue) UnmatchedBindings(declared []string) []string {
	seen := q.cell.Load().everSeen
	var unmatched []string
	for _, t := range declared {
		if _, ok := seen[t]; !ok {
			unmatched = append(unmatched, t)
		}
	}
	return unmatched
}

// SessionsInFlight reports how many offers are currently outstanding in phase
// 2 of a dispatch pass (custody, Task 2.2) — the eventual "N in flight" the
// status banner surfaces (Task 3.0). It is read LIVE under q.mu at call time,
// the same as DepthByType, and is NEVER cached in a periodic snapshot:
// querying it while a listener's Offer call is blocked mid-pass must observe
// that offer. Task 6.2's concurrent phase 2 already lets this exceed 1 within
// a single Dispatch pass (up to len(q.listeners)); Kick widens this further
// still, since its launched offers are detached and can each remain
// outstanding for an arbitrary, independent duration across many Kick calls,
// not just within one synchronous pass. Caller must NOT hold q.mu.
func (q *Queue) SessionsInFlight() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.custody)
}

// InFlightListeners reports, per listener id, the Type of the event that
// listener currently has an outstanding offer for (DEC-OBS-2, bead
// pg2-ugcrb; INV-OBS-2's per-listener "processing now" signal) — a
// read-only snapshot of q.inFlight, the SAME index snapshotPending already
// mints/clears to enforce INV-CONC-1's "one outstanding offer per handler."
// A listener id absent from the returned map has no offer outstanding right
// now. Like SessionsInFlight, this is read LIVE under q.mu and never
// cached: a listener id present here reflects an offer genuinely in
// progress at the moment of the call, for however long that listener's own
// Offer call actually takes, whether reached via Dispatch or one of Kick's
// detached goroutines. Caller must NOT hold q.mu.
func (q *Queue) InFlightListeners() map[string]string {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make(map[string]string, len(q.inFlight))
	for lid, typ := range q.inFlight {
		out[lid] = typ
	}
	return out
}

// OldestPendingAgeByType reports, per event type, the age (now - Event.At) of the
// OLDEST retained event of that type that some bound listener has not yet settled
// — the head-of-line wait the queue is imposing right now (bead pg2-n7da9). A type
// with nothing still owed to any listener is absent. It is the live counterpart to
// the queue-wait histogram: the histogram only learns of a wait when it ENDS, so a
// stuck head is invisible to it until it clears; this gauge shows it growing.
// Read LIVE under q.mu (a scan of the retained entries); caller must NOT hold q.mu.
func (q *Queue) OldestPendingAgeByType() map[string]time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	out := map[string]time.Duration{}
	for _, id := range q.order {
		e, ok := q.entries[id]
		if !ok {
			continue
		}
		owed := false
		for _, ls := range q.listeners {
			if ls.l.Matches(e.evt) && !e.settled[ls.l.ID()] {
				owed = true
				break
			}
		}
		if !owed {
			continue
		}
		age := q.ageOf(e, now)
		if cur, seen := out[e.evt.Type]; !seen || age > cur {
			out[e.evt.Type] = age
		}
	}
	return out
}

// InFlightByListener reports, for EVERY registered listener id, 1 when it has an
// offer outstanding right now and 0 when it does not (bead pg2-n7da9) — the
// per-listener gauge counterpart of the scalar SessionsInFlight, over the same
// q.inFlight index INV-CONC-1 enforces, so each value is 0 or 1 by construction.
// Idle listeners are present (as 0) so a gauge built on it exports a continuous
// series per role rather than one that appears and vanishes. Read LIVE under q.mu;
// caller must NOT hold q.mu.
func (q *Queue) InFlightByListener() map[string]int {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make(map[string]int, len(q.listeners))
	for _, ls := range q.listeners {
		lid := ls.l.ID()
		if _, busy := q.inFlight[lid]; busy {
			out[lid] = 1
		} else {
			out[lid] = 0
		}
	}
	return out
}

// ListenerPending is one listener's backlog as PendingByListener reports it: how
// many retained events it matches and has not settled, and the age (from the
// event's own stamped time) of the oldest of them; zero values when caught up.
type ListenerPending struct {
	Count     int
	OldestAge time.Duration
}

// PendingByListener reports, for EVERY registered listener id, the retained
// events it still owes (DEC-OBS-12, epic pg2-u1cxx0): an event is pending for L
// when it is retained (in q.entries/q.order), L matches it and it is NOT settled
// for L. Settled, not accepted: settled also covers a post-expiry decline, as
// retention, release and head-of-line all read it. There is NO expiry filter: an
// event with no ExpiresAt is born expired, and filtering on it would hide exactly
// the head-of-line backlog. Idle listeners are present as the zero value.
//
// An event whose NotBefore has not arrived (a redrive waiting out its delay,
// ADR 0121 D3) is NOT counted: dispatch does not offer it either, so the gauge
// means "offerable now". Counting it made pg-router-queue-stalled page a
// deliberate redrive delay as "events waiting, consumer idle". Consumers
// checked: the only caller is daemon.go via metrics.WithListenerPending, which
// exports pg_router_listener_pending and pg_router_listener_oldest_pending_age;
// the pg-router-queue-stalled and queue-depth-growing rules read pending to
// tell a real backlog from retention (the new meaning is what they want), and
// the oldest-pending-age rule (4 hours) no longer ages a deferred event, so a
// long redrive delay cannot trip it. pg_router_queue_depth and
// pg_router_queue_oldest_age come from separate passes and still count deferred
// events. No consumer needs the deferred count, so no separate gauge is added.
//
// Count and OldestAge come from ONE q.mu acquisition, ONE q.now() and ONE pass
// over q.order, so they cannot disagree (two calls could read count 1 with age 0
// if a settle landed between them). Cost: another scan under q.mu per scrape
// (OldestPendingAgeByType is one already; DepthByType went lock-free to avoid
// exactly this); at ~3000 entries x ~15 listeners it is a type-compare loop and
// acceptable only because it is this single merged pass. It allocates only the
// result map. Caller must NOT hold q.mu.
func (q *Queue) PendingByListener() map[string]ListenerPending {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	out := make(map[string]ListenerPending, len(q.listeners))
	for _, ls := range q.listeners {
		out[ls.l.ID()] = ListenerPending{}
	}
	for _, id := range q.order {
		e, ok := q.entries[id]
		if !ok {
			continue
		}
		if e.evt.NotYetEligible(now) {
			continue
		}
		age := q.ageOf(e, now)
		for _, ls := range q.listeners {
			lid := ls.l.ID()
			if !ls.l.Matches(e.evt) || e.settled[lid] {
				continue
			}
			p := out[lid]
			p.Count++
			if age > p.OldestAge {
				p.OldestAge = age
			}
			out[lid] = p
		}
	}
	return out
}

// WaitForInFlightDrain blocks until no offer is outstanding
// (SessionsInFlight() == 0) or ctx is done, whichever comes first, polling
// on pollInterval. It exists for the shutdown-ordering fix this package's
// design doc requires at the actual driving call sites (cmd/pg-router's
// bootCore/storeClose sequencing, out of this package's own scope): Kick's
// launched goroutines are detached from their caller, so nothing else
// guarantees an offer has finished writing to the durable store by the time
// a caller decides to close it. Dispatch needs no such wait — it already
// does not return until every offer in its own pass has settled.
//
// This adds no new synchronization primitive of its own: it polls
// SessionsInFlight, which already reads the live in-flight count under
// q.mu, and Go's mutex happens-before guarantee is exactly what this
// package's own Kick tests already lean on for the identical reason (see
// kick_test.go's shared wait helper). Returns true if the queue actually
// drained (reached zero in-flight) before ctx ended, false if ctx ended
// first — an offer that neither settled nor unwound in time. The caller
// decides what "false" means for it: e.g. proceed to shut down anyway and
// accept that an offer's write may be lost, matching this package's
// existing swallowed-write precedent elsewhere in this file (logged at
// "error", never silently discarded).
func (q *Queue) WaitForInFlightDrain(ctx context.Context, pollInterval time.Duration) bool {
	if q.SessionsInFlight() == 0 {
		return true
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return q.SessionsInFlight() == 0
		case <-ticker.C:
			if q.SessionsInFlight() == 0 {
				return true
			}
		}
	}
}

// WaitForInFlightDrainExcept is WaitForInFlightDrain over only the offers
// whose listener id ignore does NOT name: it blocks until every outstanding
// offer belonging to a listener ignore(id) reports false has settled, or ctx is
// done. It exists for a shutdown that deliberately leaves some listeners'
// offers running past the process's own exit (bead pg2-dtigc, ADR 0085): such
// an offer never settles in this process, so waiting on it would only burn the
// drain budget. Its event stays un-accepted in the durable log and is
// re-offered by the next process (replay). A nil ignore ignores nothing, which
// makes this exactly WaitForInFlightDrain. Returns true if no un-ignored offer
// remained when it returned.
func (q *Queue) WaitForInFlightDrainExcept(ctx context.Context, pollInterval time.Duration, ignore func(listenerID string) bool) bool {
	if q.inFlightExcept(ignore) == 0 {
		return true
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return q.inFlightExcept(ignore) == 0
		case <-ticker.C:
			if q.inFlightExcept(ignore) == 0 {
				return true
			}
		}
	}
}

// inFlightExcept counts the outstanding offers whose listener ignore does not
// name, read live under q.mu. Caller must NOT hold q.mu.
func (q *Queue) inFlightExcept(ignore func(listenerID string) bool) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for lid := range q.inFlight {
		if ignore != nil && ignore(lid) {
			continue
		}
		n++
	}
	return n
}

// ListenerCount reports how many listeners are currently registered with the
// queue (len(listeners)) — the "total" half of the status/TUI dispatch
// concurrency pair (Task 6.5; SessionsInFlight above is "busy"). It reads the
// same lock-free atomic mirror Dispatch itself uses to size a pass's dispatch
// ids before taking q.mu (see listenerCount's own field doc); this is simply
// a public accessor for that already-existing counter, not a new tracking
// mechanism. Caller must NOT hold q.mu (not that it would matter here).
func (q *Queue) ListenerCount() int {
	return int(q.listenerCount.Load())
}

// RunUntilIdle dispatches and expires on a fixed tick until the queue is idle
// (INV-LIFE-1) or ctx is cancelled. It is the drive loop behind the
// `run-until-idle` operator subcommand; a busy handler simply keeps its head
// re-offered until the head is accepted or the re-offer window `expiresAt` bounds
// closes.
//
// DISPATCH RUNS BEFORE EXPIRE, and the order is load-bearing under INV-EVT-4.
// Every event is owed an attempt before it may be dropped (INV-EVT-1), and the
// default event is born expired — so sweeping first would just retain it
// (retainedLocked holds it for the outstanding attempt) and cost a whole extra
// tick. Dispatching first makes the attempt, and the sweep that follows in the
// SAME pass retires the event the attempt settled, so `run-until-idle` drains a
// default workload in one pass instead of two.
//
// The between-pass wait blocks on the `after` seam (WithSleeper), NOT directly
// on time.After, so it advances on the SAME clock the expiry math uses. Under the
// real default this genuinely waits `tick`; under a mock clock whose `after`
// advances virtual time, the loop makes progress toward `expiresAt` and
// terminates deterministically without real sleeping (and without the
// frozen-clock busy-loop a real time.After caused when q.now never advanced).
func (q *Queue) RunUntilIdle(ctx context.Context, tick time.Duration) error {
	for {
		q.Dispatch()
		q.Expire()
		if q.Idle() {
			// Idle reads the clock afresh, so an event can cross its expiry
			// BETWEEN the Expire sweep above and Idle's own check (pg2-0u18y):
			// Idle then reports "past expiry, nothing owed" while the sweep
			// had still retained it. One final sweep retires such events so
			// "idle" always means drained, not merely drainable.
			q.Expire()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-q.after(tick):
		}
	}
}

// RecordRetry durably records that listenerID has scheduled count re-runs of a
// transiently failed dispatch of eventID (ADR 0121), so a restart does not start
// the count over. A listener calls it only when it schedules a re-run: never for a
// decline, a busy offer or a first attempt. It is a no-op for an event the queue
// no longer retains or a non-positive count. The record is dropped with the event
// (eviction, compaction) and when the listener accepts it.
func (q *Queue) RecordRetry(eventID, listenerID string, count int) error {
	if count <= 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	e, ok := q.entries[eventID]
	if !ok {
		return nil
	}
	if err := q.appendLocked(Record{Op: opRetry, EventID: eventID, ListenerID: listenerID, At: q.now(), RetryCount: count}); err != nil {
		return err
	}
	if e.retries == nil {
		e.retries = map[string]int{}
	}
	e.retries[listenerID] = count
	return nil
}

// RetryCount reports the re-runs recorded for (eventID, listenerID) by
// RecordRetry, surviving a restart; 0 when none.
func (q *Queue) RetryCount(eventID, listenerID string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if e, ok := q.entries[eventID]; ok {
		return e.retries[listenerID]
	}
	return 0
}

// RecordFailed durably records that a dispatch of dl.EventID to dl.Role ended
// terminally failed (a dead letter). It is a no-op for an event the queue no
// longer retains. The record is kept while the event is held and dropped with it
// on eviction and by compaction.
func (q *Queue) RecordFailed(dl DeadLetter) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	e, ok := q.entries[dl.EventID]
	if !ok {
		return nil
	}
	dl.At = dl.At.UTC().Truncate(time.Second)
	if err := q.appendLocked(dl.record()); err != nil {
		return err
	}
	if e.failed == nil {
		e.failed = map[string]DeadLetter{}
	}
	e.failed[dl.Role] = dl
	return nil
}

// DeadLetters lists the failed records of the events the queue still holds,
// ordered by event position then role.
func (q *Queue) DeadLetters() []DeadLetter {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []DeadLetter
	for _, id := range q.order {
		if e, ok := q.entries[id]; ok {
			out = append(out, sortedDeadLetters(e.failed)...)
		}
	}
	return out
}
