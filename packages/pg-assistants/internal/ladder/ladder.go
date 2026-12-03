// Package ladder is the pure ladder engine. Given a session's ladder state,
// this tick's meter readings and the time, Step decides the one action to
// take now (nudge, interrupt, kill, force kill or a graceful stop) and the
// next state. It does no I/O and reads no clock: the caller passes the time
// in, so it needs no context.
//
// The rules:
//
//   - Each session has one ladder state. A rung fires once and the ladder only
//     moves up; a rung counts as fired even when its action fails, so the
//     caller advances the state whether or not the action succeeds.
//   - Priority: an exit request, then a disabled assistant (or an orphan
//     session), then the meters. A change of ladder keeps the rung and the time
//     it fired, so the next time step counts from then. Once an exit request is
//     seen the session stays on the exit ladder.
//   - Exit ladder: below the kill rung a graceful stop; at or past it, a force
//     kill on every call.
//   - Disabled ladder: a nudge on the first call, an interrupt grace.interrupt
//     after the nudge, a kill grace.kill after the interrupt, then a force kill
//     on every call. The meters play no part.
//   - Meter ladder: the target is the highest rung any meter reaches against
//     its own points, and a climb moves to the target while it is above the
//     current rung, with one clamp: a climb never lands on the kill unless the
//     interrupt has fired, so a kill target from none or the nudge fires the
//     interrupt. The allowed meter moves are none to nudge, none to interrupt
//     (the only skip, of the nudge; see Skipped), nudge to interrupt and
//     interrupt to kill. The disabled and orphan ladders target only the nudge
//     and so never skip. The exit ladder and ToKill are not climbs and skip
//     nothing. Because a meter may stop growing (context only grows during
//     a turn), the disabled ladder's time steps apply as well, with or without
//     meters; after a kill, a force kill on every call. A session that was never
//     nudged and has no meter at its nudge point is left alone.
//   - Idle (Input.Idle): a session whose turn ended and whose transcript has
//     been quiet past the idle threshold counts as a nudge-point reading on
//     the meter ladder, so it is nudged, then interrupted and killed by the
//     time steps. It never lifts a target above the nudge.
//   - An interrupt that fires once grace.interrupt has passed since the nudge
//     marks the state NudgeIgnored, which status shows as a hint (a session
//     that does not exit after a nudge may be waiting on a permission prompt);
//     when the nudge's message was still owed (State.Owed, kept by the caller:
//     the send never succeeded) it marks NudgeUndelivered instead, which status
//     shows as "nudge not delivered".
package ladder

import (
	"fmt"
	"math"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
)

// Kind is the ladder a session is on.
type Kind int

// The ladders. KindNone is the state before the first Step.
const (
	KindNone Kind = iota
	KindMeter
	KindDisabled
	KindExit
)

func (k Kind) String() string {
	switch k {
	case KindNone:
		return "none"
	case KindMeter:
		return "meter"
	case KindDisabled:
		return "disabled"
	case KindExit:
		return "exit"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Rung is the highest step a session's ladder has fired, in firing order.
type Rung int

// The rungs. RungForceKill is reached after a kill (or a graceful stop) when
// the session is still running.
const (
	RungNone Rung = iota
	RungNudge
	RungInterrupt
	RungKill
	RungForceKill
)

func (r Rung) String() string {
	switch r {
	case RungNone:
		return "none"
	case RungNudge:
		return "nudge"
	case RungInterrupt:
		return "interrupt"
	case RungKill:
		return "kill"
	case RungForceKill:
		return "force-kill"
	}
	return fmt.Sprintf("Rung(%d)", int(r))
}

// Action is what the caller does now.
type Action int

// The actions. Their names are the daemon's event names.
const (
	ActNone Action = iota
	ActNudge
	ActInterrupt
	ActKill
	ActForceKill
	ActGracefulStop
)

func (a Action) String() string {
	switch a {
	case ActNone:
		return "none"
	case ActNudge:
		return "nudge"
	case ActInterrupt:
		return "interrupt"
	case ActKill:
		return "kill"
	case ActForceKill:
		return "force_kill"
	case ActGracefulStop:
		return "graceful_stop"
	}
	return fmt.Sprintf("Action(%d)", int(a))
}

// State is one session's ladder state. The zero value is a session no rung
// has fired for.
type State struct {
	Kind Kind
	Rung Rung
	At   time.Time // when the current rung fired
	// NudgeIgnored is set when the interrupt fired once grace.interrupt had
	// passed since the nudge: the session did not exit after the nudge (on
	// the disabled ladder always, since its interrupt is a time step). It is
	// set whichever reason wins the step, so a meter reaching its interrupt
	// point on the same call as the time step does not hide it, and it stays
	// set for the rest of the session. Status shows it as a hint.
	NudgeIgnored bool
	// NudgeUndelivered is set instead of NudgeIgnored when the interrupt fired
	// while the nudge's message was still owed (its send never succeeded): the
	// session was not told, so its silence is no sign of a permission prompt.
	// Status shows "nudge not delivered".
	NudgeUndelivered bool
	// Owed is set and cleared by the supervisor, never by Step: the current
	// rung's message has not yet been handed to the session (4.6 of the plan).
	// Step only reads it, to tell NudgeIgnored from NudgeUndelivered.
	Owed bool
}

// Meter is one fraction with its own nudge, interrupt and kill points: the
// context fill (tokens over the assistant's limit) or an account block
// (percent used over 100).
type Meter struct {
	Name     string // "context", "five_hour", "seven_day"
	Fraction float64
	Points   config.Points
	Detail   string // e.g. "83000 of 200000 tokens"; empty for none
}

// Input is what one Step sees.
type Input struct {
	Now           time.Time
	Enabled       bool    // false also for an orphan
	Orphan        bool    // no valid config entry supervises the session; names it in reasons
	ExitRequested bool    // true while the request is on file
	Meters        []Meter // only the meters with a current reading
	// Idle, when non-zero, is how long the session has sat with its turn
	// ended and no transcript activity. On the meter ladder it sets a nudge
	// target of its own, so an idle session is nudged and the time steps then
	// interrupt and kill it like any other nudged session.
	Idle time.Duration
}

// Grace holds the time steps: Interrupt is the wait from a nudge to the
// interrupt, Kill the wait from the interrupt to the kill.
type Grace struct{ Interrupt, Kill time.Duration }

// Reason prefixes for the ladders whose reasons are not a meter's.
const (
	disabledReason = "disabled"
	orphanReason   = "not in config"
	exitReason     = "exit requested"
)

// Step returns the next state, the one action to take now (or ActNone), and a
// reason naming the meter that set the target, e.g. "context at 81% (162000
// of 200000 tokens)", or the ladder or time step that fired. The reason is
// empty for ActNone. The caller advances the state whether or not the action
// succeeds.
func Step(s State, in Input, g Grace) (State, Action, string) {
	switch {
	case s.Kind == KindExit || in.ExitRequested:
		s.Kind = KindExit
		if s.Rung < RungKill {
			return fire(s, RungKill, in.Now), ActGracefulStop, exitReason
		}
		return fire(s, RungForceKill, in.Now), ActForceKill, exitReason + ": " + stillRunning
	case !in.Enabled:
		s.Kind = KindDisabled
		// The disabled ladder nudges on the first call, whatever the meters say.
		reason := disabledReason
		if in.Orphan {
			reason = orphanReason
		}
		return climb(s, in.Now, g, RungNudge, reason, reason+": ")
	default:
		s.Kind = KindMeter
		target, why := target(in.Meters)
		if in.Idle > 0 && target < RungNudge {
			target, why = RungNudge, fmt.Sprintf("idle for %s with no transcript activity", in.Idle.Round(time.Second))
		}
		return climb(s, in.Now, g, target, why, "")
	}
}

const stillRunning = "still running after the stop"

// climb moves s to target (never straight to the kill: see the package
// comment), or along a time step, or to a
// force kill once the kill has fired. why is the reason for a step toward
// target; prefix starts the reason for every other step.
func climb(s State, now time.Time, g Grace, target Rung, why, prefix string) (State, Action, string) {
	// The interrupt's time step is due: checked before the state moves, so a
	// meter that wins the step below still records it.
	interruptDue := s.Rung == RungNudge && now.Sub(s.At) >= g.Interrupt
	if interruptDue {
		if s.Owed {
			s.NudgeUndelivered = true
		} else {
			s.NudgeIgnored = true
		}
	}
	switch {
	case s.Rung >= RungKill:
		return fire(s, RungForceKill, now), ActForceKill, prefix + stillRunning
	case target > s.Rung:
		next := target
		if next == RungKill && s.Rung < RungInterrupt {
			next = RungInterrupt
		}
		return fire(s, next, now), climbAction(next), why
	case interruptDue:
		return fire(s, RungInterrupt, now), ActInterrupt,
			fmt.Sprintf("%sno exit %s after the nudge", prefix, g.Interrupt)
	case s.Rung == RungInterrupt && now.Sub(s.At) >= g.Kill:
		return fire(s, RungKill, now), ActKill,
			fmt.Sprintf("%sno exit %s after the interrupt", prefix, g.Kill)
	}
	return s, ActNone, ""
}

// Skipped is the rungs a climb from prev to next passed over: the nudge for a
// move from none to the interrupt, empty otherwise. It never holds the
// interrupt, because a climb never lands on the kill from below the interrupt.
func Skipped(prev, next Rung) []Rung {
	if prev == RungNone && next == RungInterrupt {
		return []Rung{RungNudge}
	}
	return nil
}

// ToKill moves s to the kill rung at now without an action of its own: the
// caller sends the kill itself (a start that never answered). A session not
// on a ladder yet is put on the meter ladder; what the nudge did stays
// (NudgeIgnored and NudgeUndelivered), and the owed flag is dropped: the kill
// is neither owed nor persisted.
func ToKill(s State, now time.Time) State {
	if s.Kind == KindNone {
		s.Kind = KindMeter
	}
	return State{Kind: s.Kind, Rung: RungKill, At: now, NudgeIgnored: s.NudgeIgnored, NudgeUndelivered: s.NudgeUndelivered}
}

// climbAction is the action that fires rung r on the way up.
func climbAction(r Rung) Action {
	switch r {
	case RungNudge:
		return ActNudge
	case RungInterrupt:
		return ActInterrupt
	default:
		return ActKill
	}
}

// fire moves s to rung r. At changes only when the rung does, so a repeated
// force kill keeps the time the first one fired.
func fire(s State, r Rung, now time.Time) State {
	if r != s.Rung {
		s.Rung, s.At = r, now
	}
	return s
}

// target is the highest rung any meter reaches, with the reason naming the
// first meter that reaches it.
func target(meters []Meter) (Rung, string) {
	best, why := RungNone, ""
	for _, m := range meters {
		if r := m.rung(); r > best {
			best, why = r, m.reason()
		}
	}
	return best, why
}

// rung is the highest rung m reaches against its own points. A meter without
// points (Nudge not above 0, which config validation never lets through) sets
// no target, so a zero Points cannot kill a session.
func (m Meter) rung() Rung {
	p := m.Points
	switch {
	case !(p.Nudge > 0 && p.Interrupt > 0 && p.Kill > 0):
		return RungNone
	case math.IsNaN(m.Fraction) || math.IsInf(m.Fraction, 0):
		return RungNone
	case m.Fraction >= p.Kill:
		return RungKill
	case m.Fraction >= p.Interrupt:
		return RungInterrupt
	case m.Fraction >= p.Nudge:
		return RungNudge
	}
	return RungNone
}

// reason names m and its whole percent, rounded down so a fraction just below
// a point never reads as that point (the small epsilon absorbs float error,
// so 0.29 reads 29%, not 28%).
func (m Meter) reason() string {
	pct := int(math.Floor(m.Fraction*100 + 1e-9))
	if m.Detail == "" {
		return fmt.Sprintf("%s at %d%%", m.Name, pct)
	}
	return fmt.Sprintf("%s at %d%% (%s)", m.Name, pct, m.Detail)
}
