// Package wire is the handler-to-core wire layer shared by every adapter
// binary of this module (bead pg2-12gr4.10.3, the shared library the
// pg-router-handler-ccpool and pg-router-handler-command adapters import
// alongside the existing pg-router-ccpool-handler): the request shapes of a
// handler.dispatch and a lifecycle (postStartup/preShutdown) message, the
// reply writers, and the pre-accept decline vocabulary.
//
// The failure-reason strings (BusyReason*), the decline kind values
// (DeclineKind*) and exit code 9 (participant.ExitBusy) are a
// handler-to-alert contract: they MUST stay byte for byte as they are.
//
// Moved verbatim out of package main of cmd/pg-router-handler-ccpool (a
// second main package cannot import it); no behavior change.
package wire

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phillipgreenii/pg-failsig"
	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/eventlog"
	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
	"github.com/phillipgreenii/pg-router/schemas"
)

// OutcomeReply builds the inline-outcome handler.dispatch-reply. startedAt is
// the launch time of a session this dispatch adopted (participant.Report.StartedAt,
// DEC-EVENT-5, INV-CCH-30): the reply carries it as the optional startedAt
// (RFC3339, UTC) so the core times the dispatch from its real start and not
// from the re-offer. A zero startedAt (a fresh session, or an adopted one that
// recorded no launch time) omits the field entirely.
func OutcomeReply(id, outcome string, startedAt time.Time) participant.DispatchReply {
	reply := participant.DispatchReply{SchemaVersion: schemas.SchemaVersion, ID: id, Outcome: outcome}
	reply.SetStartedAt(startedAt)
	return reply
}

// WithSupervision adds the optional session and supervisors properties to an
// outcome reply: the ccpool session's external id a lease takeover absorbed and
// the supervisor count that takeover returned. Both are added only together,
// and only for a non-empty session and supervisors of at least 1; otherwise the
// reply is left as it is, so an older router (or a dispatch without a takeover)
// sees the reply it always did.
func WithSupervision(reply participant.DispatchReply, session string, supervisors int) participant.DispatchReply {
	reply.SetSupervision(session, supervisors)
	return reply
}

// SkippedReply builds the inline-outcome handler.dispatch-reply of a MOOT
// precheck outcome (INV-CCH-22): the handler accepts the event and completes it
// without doing any work. It is an ordinary outcome reply (outcome: the
// one-action {"verb":"skipped"} report for beadID) plus the optional skipped
// field naming the reason tag, which is how pg-router core tells it from a real
// completion and counts it separately (pg_router_skipped_total, not
// pg_router_throughput_total). reason is one of the executor's moot Skip* tags.
func SkippedReply(id, reason, beadID string) participant.DispatchReply {
	res := participant.Report{Actions: []participant.Action{{
		Verb: participant.Skipped,
		Refs: []participant.Ref{{Type: "bead", ID: beadID}},
	}}}
	reply := OutcomeReply(id, participant.EncodeOutcome(res), time.Time{})
	reply.Skipped = reason
	return reply
}

// WriteReply marshals v and writes it to w. An undeliverable write is logged,
// never fatal.
func WriteReply(w io.Writer, v any) {
	b, _ := json.Marshal(v)
	if _, err := w.Write(b); err != nil {
		// Not fatal: the reader (the daemon) may be gone already, e.g. a dispatch
		// that outlived a daemon restart (ADR 0085). The dispatch's work is done.
		slog.Warn("reply undeliverable; the process that read this handler's stdout is gone", "err", err)
	}
}

// WriteErrorReply writes the schema-legal error reply carrying msg.
func WriteErrorReply(w io.Writer, msg string) {
	WriteReply(w, participant.DispatchReply{SchemaVersion: schemas.SchemaVersion, Error: msg})
}

// BusyReason* are the short, stable classification tags WriteBusyReply
// carries for executor's admission-gate sentinels (bead pg2-j4uwg). Kept as
// constants, never a free-text diagnostic sentence, so a wireclient caller on
// the other side of the wire can classify on the exact string rather than
// pattern-match prose (the slog.Warn/Info calls inside
// internal/executor/ccpool.go's run() already carry the human-readable
// detail for the operator's own logs).
const (
	BusyReasonCapacityUnknown = "capacity-unknown"
	BusyReasonAtCapacity      = "at-capacity"
	// BusyReasonUsageLimit: the account's Claude usage window is at its limit
	// (executor.ErrUsageLimited). Busy backpressure like at-capacity, but under its
	// own reason so pg-router-queue-stalled can stay quiet while the window is
	// exhausted without also going quiet for a merely full pool. Same string as the
	// core's usage-limit handler-error reason; the failure-rate rule excludes both.
	BusyReasonUsageLimit = "usage-limit"
	// BusyReasonLowDisk (bead pg2-8vn8t): the isolation step's `git worktree
	// add` failed because the filesystem ran out of room (executor.ErrLowDisk)
	// — a transient, system-wide condition, not a per-bead defect, so it is
	// mapped to the SAME busy-decline treatment as the two capacity reasons
	// above rather than an escalation (see ccpool.go's own doc comment at its
	// isolation-Ensure error branch).
	BusyReasonLowDisk = "low-disk"
	// BusyReasonCommandBusy (bead pg2-358u3): a "command" role's argv exited 9
	// (participant.ExitBusy's own code — the command's "not right now" signal),
	// which internal/executor/command.go turns into executor.ErrBusy. It gets
	// its OWN tag, not at-capacity's, because the cause is opaque to this
	// module (the command, not ccpool, decided it was busy) and the Grafana
	// failure-rate rule excludes at-capacity as routine backpressure — a
	// command that stays busy MUST remain visible, not hide inside that
	// exclusion.
	BusyReasonCommandBusy = "command-busy"
	// BusyReasonSessionInFlight (bead pg2-qaeb8, INV-CCH-30, ADR 0094): an
	// earlier attempt of the same bead and role is in flight and this dispatch
	// may not absorb it (executor.ErrSessionInFlight). Routine backpressure like
	// a full pool: the Grafana failure-rate rule excludes this reason, and the
	// decline stays visible per reason on the declined counter.
	BusyReasonSessionInFlight = "session-in-flight"
	// BusyReasonPoolUnreadable (bead pg2-s3pjt, INV-CCH-30): the pool's sessions
	// cannot be read (executor.ErrPoolUnreadable). The dispatch still declines
	// as if an attempt were in flight, but this is NOT routine backpressure, so
	// it gets its own reason: the failure-rate rule does not exclude it, and a
	// persistently unreadable pool pages (under session-in-flight it was hidden
	// by that exclusion).
	BusyReasonPoolUnreadable = "pool-unreadable"
	// BusyReasonLaunchFailed (INV-CCH-34): a failure before ccpool new returned
	// ready (executor.ErrLaunchFailed). A pre-accept decline of kind fault; it
	// mutates no bead, and the failure-rate alert counts it.
	BusyReasonLaunchFailed = "launch-failed"
	// BusyReasonFloxUnavailable: a launch failure whose captured pane tail names
	// the pg-wrap flox layer (executor.ErrFloxUnavailable). A pre-accept decline
	// of kind fault like launch-failed, but counted under its own reason: the
	// failure-rate alert excludes it because pg-router-flox-unavailable pages it,
	// critical, and the role progress rule still counts it as unsuccessful.
	BusyReasonFloxUnavailable = "flox-unavailable"
)

// The decline kinds of the wire's decline body (schemas' handler.dispatch-reply
// schema, DEC-WIRE-1): what core's progress gauges count. busy is routine
// backpressure, fault is a condition worth an operator's look, and neutral is a
// decline that says nothing about the dispatch's health.
const (
	DeclineKindBusy    = participant.DeclineKindBusy
	DeclineKindFault   = participant.DeclineKindFault
	DeclineKindNeutral = participant.DeclineKindNeutral
)

// BusyDecline is one pre-accept decline: the wire body's reason, kind and the
// optional, redacted, bounded detail. Every decline goes through one before
// WriteBusyReply.
type BusyDecline struct{ Reason, Kind, Detail string }

// NeutralDecline is a decline of kind neutral (origin-unavailable and the non-moot skipped-*):
// the dispatch was not wanted or could not run for a reason that is neither
// backpressure nor a fault. detail is redacted and bounded; "" omits it.
func NeutralDecline(reason, detail string) BusyDecline {
	return BusyDecline{Reason: reason, Kind: DeclineKindNeutral, Detail: BoundedDetail(detail)}
}

// BoundedDetail redacts text and truncates it, by bytes at a UTF-8 boundary, to
// the schema's maxLength (schemas.DeclineDetailMaxLen), keeping the START of the
// text. The schema bound is in characters, so a byte bound also satisfies it.
func BoundedDetail(text string) string {
	text = failsig.Redact(strings.TrimSpace(text))
	if len(text) <= schemas.DeclineDetailMaxLen {
		return text
	}
	cut := schemas.DeclineDetailMaxLen
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// BoundedTailDetail is BoundedDetail keeping the END of the text. A ccpool new
// error reads "ccpool new <long argv>: <exit> (<stderr>)", so the diagnosis is at
// the end, and a head cut would keep only the argv.
func BoundedTailDetail(text string) string {
	text = failsig.Redact(strings.TrimSpace(text))
	if len(text) <= schemas.DeclineDetailMaxLen {
		return text
	}
	cut := len(text) - schemas.DeclineDetailMaxLen
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:]
}

// BusyDeclineFor maps err to the wire's pre-accept decline (reason, kind and
// detail) when err is one of executor's "decline and retry later" sentinels
// (bead pg2-j4uwg's capacity pair, widened by pg2-8vn8t's low-disk sentinel,
// pg2-358u3's command-busy sentinel, pg2-qaeb8's session-in-flight sentinel,
// pg2-s3pjt's pool-unreadable sentinel and INV-CCH-34's launch-failed): ok is
// false for any other err (including nil), matching none of them. All still map
// to the SAME wire-level participant.ExitBusy, so the core's retry/backoff
// cadence never depends on which reason applied (INV-FAIL-1); the reason and the
// kind exist so pg-router core's declined metric, status breakdown and progress
// gauges can tell them apart.
//
// The kind per reason:
//
//	busy:    at-capacity, usage-limit (a usage window the account has exhausted),
//	         session-in-flight, command-busy
//	fault:   capacity-unknown, pool-unreadable, low-disk, launch-failed, flox-unavailable
//	neutral: origin-unavailable and the non-moot skipped-* outcomes (NeutralDecline);
//	         a MOOT skipped-* outcome is not a decline at all (SkippedReply)
//
// Only launch-failed and flox-unavailable carry a detail: the redacted ccpool new
// error text, its last bytes up to the schema bound (the stderr diagnosis is at
// the end).
func BusyDeclineFor(err error) (BusyDecline, bool) {
	switch {
	case errors.Is(err, executor.ErrPoolCapacityUnknown):
		return BusyDecline{Reason: BusyReasonCapacityUnknown, Kind: DeclineKindFault}, true
	case errors.Is(err, executor.ErrPoolAtCapacity):
		return BusyDecline{Reason: BusyReasonAtCapacity, Kind: DeclineKindBusy}, true
	case errors.Is(err, executor.ErrUsageLimited):
		return BusyDecline{Reason: BusyReasonUsageLimit, Kind: DeclineKindBusy}, true
	case errors.Is(err, executor.ErrLowDisk):
		d := BusyDecline{Reason: BusyReasonLowDisk, Kind: DeclineKindFault}
		var lf *executor.LowFreeSpaceError
		if errors.As(err, &lf) {
			d.Detail = BoundedDetail(lf.Error())
		}
		return d, true
	case errors.Is(err, executor.ErrBusy):
		return BusyDecline{Reason: BusyReasonCommandBusy, Kind: DeclineKindBusy}, true
	case errors.Is(err, executor.ErrSessionInFlight):
		return BusyDecline{Reason: BusyReasonSessionInFlight, Kind: DeclineKindBusy}, true
	case errors.Is(err, executor.ErrPoolUnreadable):
		return BusyDecline{Reason: BusyReasonPoolUnreadable, Kind: DeclineKindFault}, true
	case errors.Is(err, executor.ErrFloxUnavailable):
		d := BusyDecline{Reason: BusyReasonFloxUnavailable, Kind: DeclineKindFault}
		var fe *executor.FloxUnavailableError
		if errors.As(err, &fe) {
			d.Detail = BoundedTailDetail(fe.Tail)
		}
		return d, true
	case errors.Is(err, executor.ErrLaunchFailed):
		d := BusyDecline{Reason: BusyReasonLaunchFailed, Kind: DeclineKindFault}
		var lf *executor.LaunchFailedError
		if errors.As(err, &lf) {
			d.Detail = BoundedTailDetail(lf.Tail)
		}
		return d, true
	default:
		return BusyDecline{}, false
	}
}

// WriteBusyReply writes the OPTIONAL reply body DEC-WIRE-1 / interfaces.md's
// "Coarse outcome, rich reply" allows a participant to accompany an exit-9
// busy decline with ("a reply body, where the participant supplies one,
// still carries which case applies") — reusing WriteReply, the SAME
// lowest-level body-writing helper WriteErrorReply and the success path
// both already use. The body is the decline branch of the handler.dispatch-reply
// schema: a required reason, the kind (busy | fault | neutral), and an OPTIONAL
// bounded, redacted detail, written only when non-empty. wireclient.Dispatch on
// the core side reads it OPPORTUNISTICALLY on exit 9 and tolerates an
// absent/empty body (DEC-WIRE-1: "no body required").
func WriteBusyReply(w io.Writer, d BusyDecline) {
	WriteReply(w, participant.DeclineReply{SchemaVersion: schemas.SchemaVersion, Reason: d.Reason, Kind: d.Kind, Detail: d.Detail})
}

// DeclineAndReply writes the dispatch_decline event-log record of d and then the
// decline's reply body: the one place every decline passes through (INV-CCH-35).
func DeclineAndReply(w io.Writer, log *eventlog.Writer, role roles.Role, itemID string, d BusyDecline, eventID, dispatchID string) {
	EmitDispatchDecline(log, role, itemID, d, eventID, dispatchID)
	WriteBusyReply(w, d)
}

// EmitDispatchDecline writes the dispatch_decline record: the role, the item's
// id, the reason, the kind (as decline_kind: the event log's own kind field names
// the record), the role's sessionEnv (non-secret by rule, so values
// are written as-is; empty for a command-backed role), the redacted evidence tail
// and the failure signature. Only a launch-failed decline has evidence (the
// redacted tail of the ccpool new error, bounded like the wire detail) and a
// signature (launch-failed); both are "" for every other reason. A decline of
// kind fault is logged at warn, the others at info. It never returns an error: a
// log that cannot be written must not change the decline.
func EmitDispatchDecline(log *eventlog.Writer, role roles.Role, itemID string, d BusyDecline, eventID, dispatchID string) {
	if log == nil {
		return
	}
	sessionEnv := make(map[string]string, len(role.SessionEnv))
	for k, v := range role.SessionEnv {
		sessionEnv[k] = v
	}
	evidence, signature := "", ""
	if d.Reason == BusyReasonLaunchFailed {
		evidence, signature = d.Detail, string(failsig.LaunchFailed)
	}
	if d.Reason == BusyReasonFloxUnavailable {
		// Evidence only: the failure signature set is closed (pg-failsig), and the
		// reason itself already names the cause.
		evidence = d.Detail
	}
	level := "info"
	if d.Kind == DeclineKindFault {
		level = "warn"
	}
	fields := map[string]any{
		"role": role.Name, "item_id": itemID, "reason": d.Reason, "decline_kind": d.Kind,
		"session_env": sessionEnv, "evidence": evidence, "failure_signature": signature,
	}
	executor.AddCorrelationIDs(fields, eventID, dispatchID)
	_ = log.Emit(level, executor.DispatchDeclineKind, "dispatch declined: "+d.Reason, fields)
}
