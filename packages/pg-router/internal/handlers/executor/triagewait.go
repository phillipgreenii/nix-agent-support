package executor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/phillipgreenii/pg-failsig"
	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/complete"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// TriageWaitKind is the eventlog kind of a close-or-triage end settled by the
// handler's wait fallback (INV-CCH-45).
const TriageWaitKind = "triage_wait"

// ErrTriageNotSettled wraps the end of a close-or-triage session that left its
// bead without a guaranteed-return state (session ended not-done, deadline, death
// of any classification, pool eviction). waitDone returns it instead of running
// the role's on_failure or on_death, which MUST NOT run for a triager; finishWait
// settles it once, after the superseded check and the settled-session close, by
// deferring the bead (INV-CCH-45). It is not a session failure: no dispatch_result
// is recorded for it, and the triage_wait record carries the failure signature.
var ErrTriageNotSettled = errors.New("triage ended without a guaranteed-return state")

// triageNotSettled is the concrete error behind ErrTriageNotSettled.
type triageNotSettled struct {
	beadID string
	// kind names the end for the bead comment and the log.
	kind string
	// exempt is a death on a usage limit or API outage: the wait is not counted.
	exempt    bool
	signature failsig.Signature
	// session is the external id of the session that ended, set by finishWait for
	// the idempotent counter write.
	session string
}

func (e *triageNotSettled) Error() string {
	return fmt.Sprintf("%s: %s (%s)", e.beadID, ErrTriageNotSettled.Error(), e.kind)
}

func (e *triageNotSettled) Is(target error) bool { return target == ErrTriageNotSettled }

// triageEnd builds the not-settled result of a close-or-triage session that
// ended (the row is gone, idle or errored) with its bead not Done. It closes the
// dead row the way an unexplained death does, and writes no bead.
func (r *ccpoolRun) triageEnd(ctx context.Context, d DispatchContext, name string) error {
	sig := r.captureSignature()
	reason := r.closeReason(ctx, name)
	kind := "session ended"
	switch {
	case externalCloseReasons[reason]:
		kind = "pool eviction (" + reason + ")"
	case sig.Signature != "":
		kind = "session ended (" + string(sig.Signature) + ")"
	}
	if reason == "" {
		_ = r.deps.CC.Close(ctx, name, false)
	}
	r.logUsageLimitOnDeath(ctx, name, d.Item.ID)
	return &triageNotSettled{beadID: d.Item.ID, kind: kind, exempt: deathExempt(sig.Signature), signature: sig.Signature}
}

// triageDeadline is the not-settled result of a close-or-triage wait that hit its deadline.
func (r *ccpoolRun) triageDeadline(d DispatchContext, wait string) error {
	sig := r.captureSignature()
	return &triageNotSettled{
		beadID: d.Item.ID, kind: "deadline (not complete within " + wait + ")",
		exempt: deathExempt(sig.Signature), signature: sig.Signature,
	}
}

// stampTriageLaunch writes the watchdog clock at dispatch launch (INV-CCH-45).
// The write queues one redundant event for the bead; the router declines it while
// the session is in flight, or as moot after the dispatch settles.
func (r *ccpoolRun) stampTriageLaunch(ctx context.Context, cc *roles.CCPoolConfig, beadID string) {
	if cc.Completion != roles.CloseOrTriage {
		return
	}
	if err := beads.StampTriageLastAt(ctx, r.deps.BD, beadID, r.deps.clock()); err != nil {
		slog.Warn("triage launch clock stamp failed", "bead", beadID, "err", err)
	}
}

// triageFallback settles a close-or-triage dispatch that ended not-done: it defers
// the bead by the role's waitFallback through the one guarded write sequence,
// counting the wait unless the end is exempt, and hands the bead to the operator
// when the counter is already at the limit. Nothing is written when the guard no
// longer holds or the bead is not waitable.
func (r *ccpoolRun) triageFallback(ctx context.Context, cc *roles.CCPoolConfig, d DispatchContext, ns *triageNotSettled) (participant.Report, error) {
	res, err := beads.SettleTriageWait(ctx, r.deps.BD, d.Item.ID, r.handlerWait(cc, ns.kind, ns.session, !ns.exempt))
	r.logTriageWait(d, ns.kind, string(ns.signature), res, err)
	if err != nil {
		return participant.Report{}, fmt.Errorf("%s: triage end fallback: %w", d.Item.ID, err)
	}
	return participant.Report{}, nil
}

// handlerWait is the end-fallback request of a counted wait (counted) or of an
// exempt end (a usage limit or API outage), which defers by waitFallback without
// counting a wait and so counts a retry instead.
func (r *ccpoolRun) handlerWait(cc *roles.CCPoolConfig, kind, session string, counted bool) beads.WaitRequest {
	return beads.WaitRequest{
		Now: r.deps.clock(), Kind: beads.WaitByHandler, EndKind: kind, Counted: counted, Session: session,
		Defer: cc.WaitFallbackOr(), MinWait: cc.MinWaitOr(), MaxWaits: cc.MaxWaitsOr(), MaxRetries: cc.MaxRetriesOr(),
	}
}

// triageSendFallback settles a close-or-triage dispatch whose nudge never took (a
// real send failure, or a retryable precheck decline): it defers the bead by
// sendRetryDefer, uncounted as a wait but counted as a retry, so the bead comes
// back without waiting on the router's own retry. It never runs for a decline
// that absorbs or yields to a live session (ErrSessionInFlight,
// ErrPoolUnreadable): those return before any caller of this. Nothing is written
// when the bead is not waitable or the guard no longer holds. Other completions
// are ignored. A write failure is logged, never returned.
func (r *ccpoolRun) triageSendFallback(ctx context.Context, cc *roles.CCPoolConfig, d DispatchContext, kind, session string) {
	if cc == nil || cc.Completion != roles.CloseOrTriage || r.deps.BD == nil || ctx.Err() != nil {
		return
	}
	req := r.handlerWait(cc, kind, session, false)
	req.Defer = cc.SendRetryDeferOr()
	res, err := beads.SettleTriageWait(ctx, r.deps.BD, d.Item.ID, req)
	r.logTriageWait(d, kind, "", res, err)
}

// TriageDeclineFallback is triageSendFallback for a retryable precheck decline of
// a close-or-triage dispatch, called by the dispatch before it replies busy.
func TriageDeclineFallback(ctx context.Context, d DispatchContext, deps Deps, reason string) {
	if d.Role.CCPool == nil {
		return
	}
	(&ccpoolRun{deps: deps}).triageSendFallback(ctx, d.Role.CCPool, d, "precheck declined ("+reason+")", "")
}

// SettleTriageOrphan settles the bead of a close-or-triage session the orphan
// reconcile is about to reclaim: the handler that supervised it is gone, so
// nobody ran finishWait. It reads the bead fresh and applies the completion rule:
// not done gets the end fallback (a counted wait); a bead the triager deferred to
// a future time gets the counted increment and minimum-wait clamp finishWait
// would have given it; a closed, de-escalated or blocked bead is left untouched.
// The counted-session mark keeps a wait finishWait already counted from being
// counted again. Best effort: failures are logged.
func SettleTriageOrphan(ctx context.Context, deps Deps, role roles.Role, beadID, session string) {
	cc := role.CCPool
	if cc == nil || cc.Completion != roles.CloseOrTriage || beadID == "" || deps.BD == nil {
		return
	}
	iss, err := beads.ShowObj(ctx, deps.BD, beadID)
	if err != nil {
		slog.Warn("triage orphan: bead unreadable", "bead", beadID, "session", session, "err", err)
		return
	}
	r := &ccpoolRun{deps: deps}
	d := DispatchContext{Role: role, Item: item.Item{ID: beadID}}
	now := deps.clock()
	obs := complete.Observation{
		Status: iss.Status, Labels: iss.Labels, Assignee: iss.Assignee,
		FutureDefer: iss.DeferredUntilAfter(now), Blocked: iss.HasOpenBlocker(),
	}
	var tr complete.Tracker
	if !tr.Done(cc.Completion, obs, true, true) {
		const kind = "session lost (orphan reclaimed)"
		res, err := beads.SettleTriageWait(ctx, deps.BD, beadID, r.handlerWait(cc, kind, session, true))
		r.logTriageWait(d, kind, "", res, err)
		return
	}
	if iss.Status != "closed" && iss.HasLabel(beads.LabelEscalated) && !obs.Blocked && obs.FutureDefer {
		r.triageDeferral(ctx, cc, d, session)
	}
}

// triageDeferral counts a triager's own deferral to a future time as a wait,
// extended to the minimum wait when shorter, or hands the bead to the operator
// when the counter is at the limit.
func (r *ccpoolRun) triageDeferral(ctx context.Context, cc *roles.CCPoolConfig, d DispatchContext, session string) {
	res, err := beads.SettleTriageWait(ctx, r.deps.BD, d.Item.ID, beads.WaitRequest{
		Now: r.deps.clock(), Kind: beads.WaitByTriager, EndKind: "the triager deferred the bead", Counted: true,
		Session: session, MinWait: cc.MinWaitOr(), MaxWaits: cc.MaxWaitsOr(), MaxRetries: cc.MaxRetriesOr(),
	})
	r.logTriageWait(d, "triager deferral", "", res, err)
}

// triageSettled runs after a close-or-triage dispatch Done succeeded. A closed or
// de-escalated bead resets the wait counter; a bead left with an open blocker is a
// block, which is not counted; a bead the triager deferred to a future time is a
// counted wait (extended to the minimum wait when shorter), or a hand-off when the
// counter is at the limit.
func (r *ccpoolRun) triageSettled(ctx context.Context, cc *roles.CCPoolConfig, d DispatchContext, session string) {
	iss, err := beads.ShowObj(ctx, r.deps.BD, d.Item.ID)
	if err != nil {
		slog.Warn("triage settle: bead unreadable", "bead", d.Item.ID, "err", err)
		return
	}
	now := r.deps.clock()
	switch {
	case iss.Status == "closed" || !iss.HasLabel(beads.LabelEscalated):
		if err := beads.ResetTriageWaits(ctx, r.deps.BD, iss); err != nil {
			slog.Warn("triage settle: counter reset failed", "bead", d.Item.ID, "err", err)
		}
	case iss.HasOpenBlocker():
		// A block is not a wait: it returns when the blocker closes. It is a
		// settled dispatch, so the retry counter resets.
		if err := beads.ResetTriageRetries(ctx, r.deps.BD, iss); err != nil {
			slog.Warn("triage settle: retry reset failed", "bead", d.Item.ID, "err", err)
		}
	case iss.DeferredUntilAfter(now):
		r.triageDeferral(ctx, cc, d, session)
	}
}

func (r *ccpoolRun) logTriageWait(d DispatchContext, kind, signature string, res beads.WaitResult, err error) {
	outcome := map[beads.WaitOutcome]string{
		beads.WaitSkipped: "skipped", beads.WaitDeferred: "deferred",
		beads.WaitHandedOff: "handed-off", beads.WaitSuperseded: "superseded",
	}[res.Outcome]
	if err != nil {
		slog.Error("triage wait write failed", "role", d.Role.Name, "bead", d.Item.ID, "end", kind, "err", err)
	} else {
		slog.Info("triage wait settled", "role", d.Role.Name, "bead", d.Item.ID, "end", kind, "outcome", outcome, "waits", res.Waits)
	}
	if r.deps.Log == nil {
		return
	}
	fields := map[string]any{
		"role": d.Role.Name, "bead": d.Item.ID, "end": kind, "outcome": outcome, "waits": res.Waits,
		"failure_signature": signature,
	}
	if err != nil {
		fields["error"] = err.Error()
	}
	AddCorrelationIDs(fields, d.EventID, d.DispatchID)
	_ = r.deps.Log.Emit("info", TriageWaitKind, "close-or-triage end settled: "+outcome, fields)
}
