package executor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/phillipgreenii/pg-failsig"
	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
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
	res, err := beads.SettleTriageWait(ctx, r.deps.BD, d.Item.ID, beads.WaitRequest{
		Now: r.deps.clock(), Kind: beads.WaitByHandler, EndKind: ns.kind, Counted: !ns.exempt,
		Defer: cc.WaitFallbackOr(), MinWait: cc.MinWaitOr(), MaxWaits: cc.MaxWaitsOr(),
	})
	r.logTriageWait(d, ns.kind, string(ns.signature), res, err)
	if err != nil {
		return participant.Report{}, fmt.Errorf("%s: triage end fallback: %w", d.Item.ID, err)
	}
	return participant.Report{}, nil
}

// triageSettled runs after a close-or-triage dispatch Done succeeded. A closed or
// de-escalated bead resets the wait counter; a bead left with an open blocker is a
// block, which is not counted; a bead the triager deferred to a future time is a
// counted wait (extended to the minimum wait when shorter), or a hand-off when the
// counter is at the limit.
func (r *ccpoolRun) triageSettled(ctx context.Context, cc *roles.CCPoolConfig, d DispatchContext) {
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
		// A block is not a wait: it returns when the blocker closes.
	case iss.DeferredUntilAfter(now):
		res, err := beads.SettleTriageWait(ctx, r.deps.BD, d.Item.ID, beads.WaitRequest{
			Now: now, Kind: beads.WaitByTriager, EndKind: "the triager deferred the bead", Counted: true,
			MinWait: cc.MinWaitOr(), MaxWaits: cc.MaxWaitsOr(),
		})
		r.logTriageWait(d, "triager deferral", "", res, err)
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
