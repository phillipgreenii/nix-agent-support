// Package complete holds pg-router's completion semantics: when a dispatched bead
// counts as done, and what to do when it fails. The polling loop lives in the
// orchestrator; this package is the pure decision + the failure side effects.
package complete

import (
	"context"
	"slices"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// StatusDeferred is bd's status for a bead parked until a date; the drain
// protocol's stamp-refusal release leaves a bead in it, unassigned.
const StatusDeferred = "deferred"

// DoneSignal reports whether a bead has completed for the given completion mode.
//   - close-only:        done iff status == "closed".
//   - close-or-handback: done iff "closed", OR (seenClaimed && "open") — the
//     seenClaimed guard prevents a freshly-dispatched, not-yet-claimed "open" bead
//     from being mistaken for a hand-back (the startup race).
//   - close-or-release:  done iff "closed", OR the session has ENDED (sessionEnded:
//     not merely idle, INV-CCH-28) and the bead is unassigned and either
//     "deferred" or ("open" with the claim latched). assignee is the bead's
//     current assignee; a bead anyone holds is never a hand-back. The marks that
//     let an "open" bead count without the latch need labels and dates, so they
//     live in Tracker.Done.
func DoneSignal(c roles.Completion, status string, seenClaimed bool, assignee string, sessionEnded bool) bool {
	return SignalKind(c, status, seenClaimed, assignee, sessionEnded) != NotDone
}

// Kind says how a bead completed: closed, or handed back (released open or
// deferred by a worker that could not finish it). A hand-back is not a close:
// the bead is offered again, so the handler counts hand-backs of one bead
// (INV-CCH-43).
type Kind int

const (
	// NotDone: the completion rule is not satisfied.
	NotDone Kind = iota
	// Closed: the bead is closed.
	Closed
	// HandedBack: the worker released the bead open (or deferred) instead of
	// closing it.
	HandedBack
	// Other: done by a triage outcome that is neither a close nor a hand-back
	// (the escalated label gone, a comment appended, a blocker or a deferral).
	Other
)

// SignalKind is DoneSignal returning how the bead completed rather than
// whether: NotDone, Closed or HandedBack.
func SignalKind(c roles.Completion, status string, seenClaimed bool, assignee string, sessionEnded bool) Kind {
	if status == "closed" {
		return Closed
	}
	if (c == roles.CloseOrHandback || c == roles.CloseOrTriage) && seenClaimed && status == "open" {
		return HandedBack
	}
	if c == roles.CloseOrRelease && sessionEnded && assignee == "" &&
		(status == StatusDeferred || (seenClaimed && status == "open")) {
		return HandedBack
	}
	return NotDone
}

// EscalatedLabel is the label whose removal counts as de-escalation for the
// close-or-triage completion.
const EscalatedLabel = "escalated"

// Observation is one read of the dispatched bead.
type Observation struct {
	Status string
	Labels []string
	// Assignee is the bead's assignee ("" when unassigned). close-or-release
	// reads it (claim latch, hand-back test); the other modes ignore it.
	Assignee string
	// FutureDefer is true when the bead's defer_until is later than now (the
	// caller owns the clock). Read by close-or-release and close-or-triage.
	FutureDefer bool
	// Blocked is true when the bead has an open blocks dependency, read from a
	// single-bead read. Read by close-or-release and close-or-triage.
	Blocked bool
}

// Tracker accumulates what the completion modes need across polls: the
// startup-race seenClaimed latch.
type Tracker struct {
	SeenClaimed bool
}

// Done reports whether the bead has completed under mode c, given the latest
// observation. ok=false means the read failed (transient bd hiccup): never done.
// For close-only / close-or-handback this is exactly DoneSignal. For
// close-or-triage the triager never claims its bead, so besides
// closed / hand-back it is also done when the `escalated` label is gone
// (de-escalated, or handed to the operator with human added and escalated
// removed), or when the bead is still open with an open blocker (the triager
// asked for context) or is deferred to a future time (the triager answered "not
// now"). A new comment alone is NOT done: a comment-only triage leaves the bead
// ready and escalated, and the dispatch feed only re-emits a bead that leaves and
// re-enters the ready set, so such a bead would wait for an outside edit. For
// close-or-split-triage (pg2-47rsh) the bead is done on close or once
// needs-split-review is gone (split or not-splittable both remove it); a
// hand-back is not an outcome there. sessionEnded is read by close-or-release
// only (INV-CCH-28): there the session must have ended, and an unassigned open
// bead counts as handed back even without the latch (a restarted handler lost
// it) when it carries escalated or human, a future defer_until or an open blocker.
func (t *Tracker) Done(c roles.Completion, obs Observation, ok bool, sessionEnded bool) bool {
	return t.DoneKind(c, obs, ok, sessionEnded) != NotDone
}

// DoneKind is Done returning how the bead completed: NotDone, Closed,
// HandedBack, or Other for a triage outcome that is neither. The caller that
// counts hand-backs reads the kind of the observation that ended the wait.
func (t *Tracker) DoneKind(c roles.Completion, obs Observation, ok bool, sessionEnded bool) Kind {
	if !ok {
		return SignalKind(c, "", t.SeenClaimed, "", sessionEnded)
	}
	if k := SignalKind(c, obs.Status, t.SeenClaimed, obs.Assignee, sessionEnded); k != NotDone {
		return k
	}
	if c == roles.CloseOrRelease {
		if sessionEnded && obs.Assignee == "" && obs.Status == "open" && releaseMark(obs) {
			return HandedBack
		}
		return NotDone
	}
	if c == roles.CloseOrSplitTriage {
		if !slices.Contains(obs.Labels, beads.LabelNeedsSplitReview) {
			return Other
		}
		return NotDone
	}
	if c != roles.CloseOrTriage {
		return NotDone
	}
	if !slices.Contains(obs.Labels, EscalatedLabel) || obs.Blocked || obs.FutureDefer {
		return Other
	}
	return NotDone
}

// releaseMark reports whether an open, unassigned bead carries a mark that
// only a worker's own release leaves: escalated (pb:drain-stuck's ESCALATE exit,
// the stuck bead goes to the escalation-triager; pg2-zpj6z), human (an earlier
// park, or a hand-off already made), a future defer_until (DEFER-ON-EVENT) or an
// open blocker (CONVERT).
func releaseMark(obs Observation) bool {
	return slices.Contains(obs.Labels, EscalatedLabel) ||
		slices.Contains(obs.Labels, beads.LabelHuman) || obs.FutureDefer || obs.Blocked
}

// Observe records the claim latch for a read (call after Done returned false).
// For close-or-release the latch is set only when the bead is held by actor, the
// role's own actor: a peer's claim must not make the handler treat the peer's
// bead as its worker's (INV-CCH-28). Close-or-handback and close-or-triage latch
// on any in_progress read, as before.
func (t *Tracker) Observe(c roles.Completion, obs Observation, actor string) {
	if obs.Status != "in_progress" {
		return
	}
	switch c {
	case roles.CloseOrHandback, roles.CloseOrTriage:
		t.SeenClaimed = true
	case roles.CloseOrRelease:
		if actor != "" && obs.Assignee == actor {
			t.SeenClaimed = true
		}
	}
}

// End is how a close-or-release session that has ended and was not Done is
// classified (INV-CCH-28's matrix).
type End int

const (
	// EndFailed is an end the role's on_failure handles, as in every other mode
	// (the session died holding its claim, or the bead is in a status the mode
	// does not recognise, or could not be read).
	EndFailed End = iota
	// EndPeer is a bead held by an actor other than the role's own: no bead
	// write, no strike.
	EndPeer
	// EndUnclaimed is a session that ended without claiming its bead and
	// without any mark that it gave the bead back: two-strike escalation.
	EndUnclaimed
)

// EndKind classifies the end of a close-or-release session that Done did not
// accept (the caller has already checked Done with sessionEnded true). Any other
// mode, or an unreadable bead, is EndFailed.
func (t *Tracker) EndKind(c roles.Completion, obs Observation, ok bool, actor string) End {
	if c != roles.CloseOrRelease || !ok {
		return EndFailed
	}
	switch obs.Status {
	case "in_progress", "open", StatusDeferred:
	default:
		return EndFailed
	}
	if obs.Assignee != "" && obs.Assignee == actor {
		return EndFailed
	}
	if obs.Assignee != "" || obs.Status == "in_progress" {
		return EndPeer
	}
	// open or deferred, unassigned, not Done: an open bead with no latch and no
	// release mark (a deferred one is always Done).
	if obs.Status == "open" && !t.SeenClaimed && !releaseMark(obs) {
		return EndUnclaimed
	}
	return EndFailed
}

// OnFailure applies the configured failure action:
//   - add-human: add the `human` label, never unclaim (a dead worker may hold a
//     half-built worktree; blind retry is unsafe).
//   - escalate:  add the `escalated` label (no `human`), never unclaim, for the
//     same reason as add-human.
//   - unclaim:   status=open, assignee cleared, so the next pass retries.
//
// This is the completion-policy write-back half of this module's own
// INTF-CCH-BEADS boundary crossing (docs/behavior/interfaces.md) — a handler
// session's completion policy writing a result back to bd.
func OnFailure(ctx context.Context, br beads.Runner, action roles.FailureAction, beadID string) error {
	action = action.Action()
	if action == roles.AddHuman {
		return beads.AddHuman(ctx, br, beadID)
	}
	if action == roles.Escalate {
		return beads.AddLabel(ctx, br, beadID, beads.LabelEscalated)
	}
	// A bead closed while the session was failing must stay closed: UnclaimHeld
	// reads it first and skips the write.
	return beads.UnclaimHeld(ctx, br, beadID)
}

// OnDeath applies the configured failure action for a session that is GONE
// (it exited before completing and the handler closed its row): the same
// label policy as OnFailure, plus the claim release OnFailure's add-human
// deliberately omits for a session that may still be alive.
//   - add-human: add the `human` label AND clear the claim (status open,
//     assignee cleared) in a single update, so the bead is never left
//     in_progress under a dead session (pg2-0fsuu). parkNote is written as a
//     comment first (beads.AddHumanAndUnclaim); it is unused for unclaim.
//   - escalate:  add the `escalated` label (no `human`) AND clear the claim in a
//     single update, with parkNote written as a findings comment first
//     (beads.EscalateAndUnclaimHeld), so the escalation-triager, not a person,
//     picks the bead up.
//   - unclaim:   status=open, assignee cleared (identical to OnFailure).
//
// The human label (not the claim) is what stops a blind retry of a bead whose
// dead worker may have left a half-built worktree.
//
// The release is GUARDED (`--if-assignee <observed holder> --if-status
// in_progress`): the dead session usually held the claim under a different
// actor than this handler's, and bd 1.3.1's claim guard refuses an unguarded
// cross-actor `--assignee=` overwrite, which left the bead in_progress under
// the dead assignee (pg2-qyc3h; the 2026-10-12 zr-xvbqa.2 death). The guard is
// not a bare `bd reclaim`: that would also rob a live worker whose lease merely
// lapsed (pg2-7gtae). The caller MUST surface a returned error (failDead does).
func OnDeath(ctx context.Context, br beads.Runner, action roles.FailureAction, beadID, parkNote string) error {
	action = action.Action()
	if action == roles.AddHuman {
		return beads.AddHumanAndUnclaimHeld(ctx, br, beadID, parkNote)
	}
	if action == roles.Escalate {
		return beads.EscalateAndUnclaimHeld(ctx, br, beadID, parkNote)
	}
	return beads.UnclaimHeld(ctx, br, beadID)
}
