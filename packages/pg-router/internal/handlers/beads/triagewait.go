package beads

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The close-or-triage wait bookkeeping (INV-CCH-45). A triage dispatch must end
// with the bead in a state that guarantees it comes back; when it does not, the
// handler defers the bead and counts the wait. The counter and the time of the
// last settle are handler-written metadata only.
const (
	// MetaTriageWaits is the integer metadata key counting waits (a deferral to
	// a future time by the triager or by the end fallback; a block is not one).
	MetaTriageWaits = "pg_router_triage_waits"
	// MetaTriageLastAt is the RFC3339 time of the last dispatch launch or counted
	// settle: the clock an escalation watchdog can read to see the bead is being
	// worked.
	MetaTriageLastAt = "pg_router_triage_last_at"
	// MetaTriageRetries is the integer metadata key counting uncounted defers (a
	// send failure, or a death on a usage limit or API outage): the retry bound
	// that keeps a bead from being deferred forever without a launched dispatch
	// settling it.
	MetaTriageRetries = "pg_router_triage_retries"
	// MetaTriageCountedSession is the external id of the session whose end last
	// wrote a counter, so a second writer for the same session (the end fallback
	// and the orphan reconcile after a lease lapse) does not count it twice.
	MetaTriageCountedSession = "pg_router_triage_counted_session"
	// LabelStaleEscalation marks a bead the handler handed to the operator
	// because a retry bound ran out.
	LabelStaleEscalation = "stale-escalation"
)

// TriageWaits reads the wait counter from the issue's metadata: 0 when absent or
// unreadable. bd serializes an integer metadata value as a JSON number, but a
// value written as text is read too.
func TriageWaits(iss Issue) int { return metaInt(iss, MetaTriageWaits) }

// TriageRetries reads the retry counter from the issue's metadata: 0 when absent
// or unreadable.
func TriageRetries(iss Issue) int { return metaInt(iss, MetaTriageRetries) }

// TriageCountedSession reads the external id of the last counted session: "" when
// absent.
func TriageCountedSession(iss Issue) string {
	v, _ := iss.Metadata[MetaTriageCountedSession].(string)
	return strings.TrimSpace(v)
}

func metaInt(iss Issue, key string) int {
	switch v := iss.Metadata[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}

// StampTriageLastAt writes the watchdog clock (MetaTriageLastAt) without any
// guard; the caller logs a failure and carries on.
func StampTriageLastAt(ctx context.Context, r Runner, id string, now time.Time) error {
	if _, err := r.Run(ctx, "update", id, "--set-metadata", MetaTriageLastAt+"="+now.UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("stamp triage clock %s: %w", id, err)
	}
	return nil
}

// ResetTriageWaits sets the wait and retry counters back to 0 when either is not
// already 0 (the triage ended with the bead closed or de-escalated).
func ResetTriageWaits(ctx context.Context, r Runner, iss Issue) error {
	args := []string{"update", iss.ID}
	if TriageWaits(iss) != 0 {
		args = append(args, "--set-metadata", MetaTriageWaits+"=0")
	}
	if TriageRetries(iss) != 0 {
		args = append(args, "--set-metadata", MetaTriageRetries+"=0")
	}
	if len(args) == 2 {
		return nil
	}
	if _, err := r.Run(ctx, args...); err != nil {
		return fmt.Errorf("reset triage waits %s: %w", iss.ID, err)
	}
	return nil
}

// ResetTriageRetries sets the retry counter back to 0 when it is not already 0
// (a launched dispatch settled with something other than an uncounted defer, for
// example a block).
func ResetTriageRetries(ctx context.Context, r Runner, iss Issue) error {
	if TriageRetries(iss) == 0 {
		return nil
	}
	if _, err := r.Run(ctx, "update", iss.ID, "--set-metadata", MetaTriageRetries+"=0"); err != nil {
		return fmt.Errorf("reset triage retries %s: %w", iss.ID, err)
	}
	return nil
}

// WaitKind says which end the shared wait write is settling.
type WaitKind int

const (
	// WaitByHandler is the end fallback: the dispatch ended with the bead still
	// ready (or deferred to a past time), so the handler defers it.
	WaitByHandler WaitKind = iota
	// WaitByTriager is a triager's own deferral to a future time, which the
	// handler counts and clamps to the minimum wait.
	WaitByTriager
)

// WaitRequest is one settle of a close-or-triage dispatch's end.
type WaitRequest struct {
	Now  time.Time
	Kind WaitKind
	// EndKind names the end in the comment ("deadline", "session ended", ...).
	EndKind string
	// Counted is false for an exempt end (a usage limit or API outage): it
	// defers without counting or stamping the clock.
	Counted bool
	// Defer is the handler's deferral (WaitByHandler); WaitByTriager keeps the
	// triager's own time.
	Defer time.Duration
	// MinWait is the shortest deferral written; a shorter one is extended in the
	// same update.
	MinWait time.Duration
	// MaxWaits is the number of counted waits a bead may have; a counted wait
	// that would be one more hands the bead to the operator.
	MaxWaits int
	// MaxRetries is the number of uncounted defers a bead may accumulate; an
	// uncounted defer that would be one more hands the bead to the operator.
	MaxRetries int
	// Session is the external id of the session whose end is being settled. When
	// set, a bead whose counted-session metadata already names it is left alone
	// (the end was already counted), and every counter write records it. Empty
	// for a settle with no session (a send failure before any session).
	Session string
}

// WaitOutcome is what SettleTriageWait did.
type WaitOutcome int

const (
	// WaitSkipped: the bead is not in a state the handler may write (read
	// failed is an error; this is closed, held, not escalated, human-family
	// labelled, or already deferred): nothing was written.
	WaitSkipped WaitOutcome = iota
	// WaitDeferred: the bead was deferred and the comment written.
	WaitDeferred
	// WaitHandedOff: the counter was already at the limit; the bead was handed to
	// the operator.
	WaitHandedOff
	// WaitSuperseded: the guard no longer held (another writer moved the bead);
	// nothing was written.
	WaitSuperseded
)

// WaitResult reports the settle.
type WaitResult struct {
	Outcome WaitOutcome
	// Waits is the counter after the write.
	Waits int
	// Until is the deferral written (zero for a hand-off or no write).
	Until time.Time
	// Extended is true when the minimum wait lengthened the deferral.
	Extended bool
}

// SettleTriageWait is the one write sequence that gives a close-or-triage
// dispatch's bead a guaranteed-return state (INV-CCH-45), shared by the end
// fallback and the counting of a triager's own deferral.
//
//  1. Read the bead; proceed only if it is waitable (open, or deferred with a
//     past defer_until for WaitByHandler; open or deferred with a future
//     defer_until for WaitByTriager), unassigned, labelled escalated and carries
//     no human-family label.
//  2. ONE `bd update --status open --defer=<until> [--set-metadata waits=<n> --set-metadata
//     last_at=<now>] --if-status <observed> --if-assignee ”`, or, when the
//     counter is already at MaxWaits and the wait is counted, the hand-off
//     update (human + attention, escalated removed, defer cleared, counter
//     reset) under the same guards.
//  3. Only if the update succeeded, a comment saying what happened.
//
// A stale guard writes nothing and no comment (WaitSuperseded).
func SettleTriageWait(ctx context.Context, r Runner, id string, req WaitRequest) (WaitResult, error) {
	iss, err := ShowObj(ctx, r, id)
	if err != nil {
		return WaitResult{}, err
	}
	if !waitable(iss, req) {
		return WaitResult{Outcome: WaitSkipped}, nil
	}
	if req.Session != "" && TriageCountedSession(iss) == req.Session {
		return WaitResult{Outcome: WaitSkipped}, nil
	}
	cur, retries := TriageWaits(iss), TriageRetries(iss)
	guard := []string{"--if-status", iss.Status, "--if-assignee", ""}
	now := req.Now.UTC()
	sessionMeta := func(args []string) []string {
		if req.Session == "" {
			return args
		}
		return append(args, "--set-metadata", MetaTriageCountedSession+"="+req.Session)
	}
	overWaits := req.Counted && cur >= req.MaxWaits
	overRetries := !req.Counted && retries+1 > req.MaxRetries
	if overWaits || overRetries {
		args := []string{
			"update", id, "--add-label", LabelHuman, "--add-label", LabelAttention,
			"--remove-label", LabelEscalated, "--defer=", "--set-metadata", MetaTriageWaits + "=0",
			"--set-metadata", MetaTriageRetries + "=0",
		}
		if overRetries {
			args = append(args, "--add-label", LabelStaleEscalation)
		}
		args = sessionMeta(args)
		if iss.Status == StatusDeferred {
			args = append(args, "--status", "open")
		}
		if _, err := r.Run(ctx, append(args, guard...)...); err != nil {
			return staleOr(err, "hand-to-human after waits")
		}
		text := fmt.Sprintf("triage ended without a guaranteed-return state (%s); this bead has already waited %d times (limit %d), so it is handed to the operator",
			req.EndKind, cur, req.MaxWaits)
		if overRetries {
			text = fmt.Sprintf("triage ended without a guaranteed-return state (%s); this bead has already been deferred %d times without a dispatch settling it (limit %d), so it is handed to the operator",
				req.EndKind, retries, req.MaxRetries)
		}
		if err := Comment(ctx, r, id, text); err != nil {
			return WaitResult{Outcome: WaitHandedOff}, err
		}
		return WaitResult{Outcome: WaitHandedOff}, nil
	}
	until := now.Add(req.Defer)
	if req.Kind == WaitByTriager {
		if t, perr := time.Parse(time.RFC3339, iss.DeferUntil); perr == nil {
			until = t
		}
	}
	extended := false
	if floor := now.Add(req.MinWait); until.Before(floor) {
		until, extended = floor, true
	}
	n := cur
	args := []string{"update", id, "--status", "open", "--defer=" + until.UTC().Format(time.RFC3339)}
	if req.Counted {
		n = cur + 1
		args = append(args, "--set-metadata", MetaTriageWaits+"="+strconv.Itoa(n),
			"--set-metadata", MetaTriageLastAt+"="+now.Format(time.RFC3339))
		if retries != 0 {
			args = append(args, "--set-metadata", MetaTriageRetries+"=0")
		}
	} else {
		retries++
		args = append(args, "--set-metadata", MetaTriageRetries+"="+strconv.Itoa(retries))
	}
	args = sessionMeta(args)
	if _, err := r.Run(ctx, append(args, guard...)...); err != nil {
		return staleOr(err, "defer")
	}
	dur := until.Sub(now).Round(time.Minute)
	var text string
	count := fmt.Sprintf("wait %d of %d", n, req.MaxWaits)
	if !req.Counted {
		count = fmt.Sprintf("not counted, %d of %d waits used, retry %d of %d", n, req.MaxWaits, retries, req.MaxRetries)
	}
	if req.Kind == WaitByTriager {
		text = fmt.Sprintf("triage deferred the bead; it returns in %s (the handler extended it to the minimum wait: %t), %s", dur, extended, count)
	} else {
		text = fmt.Sprintf("triage ended without a guaranteed-return state (%s); deferred %s by the handler, %s", req.EndKind, dur, count)
	}
	if err := Comment(ctx, r, id, text); err != nil {
		return WaitResult{Outcome: WaitDeferred, Waits: n, Until: until, Extended: extended}, err
	}
	return WaitResult{Outcome: WaitDeferred, Waits: n, Until: until, Extended: extended}, nil
}

// StatusDeferred is bd's status for a bead parked until a date.
const StatusDeferred = "deferred"

func staleOr(err error, what string) (WaitResult, error) {
	if IsGuardStale(err) {
		return WaitResult{Outcome: WaitSuperseded}, nil
	}
	return WaitResult{}, fmt.Errorf("triage wait (%s): %w", what, err)
}

// waitable is SettleTriageWait's step-1 test.
func waitable(iss Issue, req WaitRequest) bool {
	if iss.Assignee != "" || !iss.HasLabel(LabelEscalated) {
		return false
	}
	for _, l := range HumanLabels {
		if iss.HasLabel(l) {
			return false
		}
	}
	future := iss.DeferredUntilAfter(req.Now)
	switch req.Kind {
	case WaitByTriager:
		return (iss.Status == "open" || iss.Status == StatusDeferred) && future
	default:
		return iss.Status == "open" || (iss.Status == StatusDeferred && !future)
	}
}
