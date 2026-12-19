package participant

import (
	"encoding/json"
	"regexp"
	"time"
)

// Verb is one action a dispatch took. The vocabulary is closed and
// code-produced (not operator input); the core stores it without branching on a
// value.
type Verb string

const (
	Created       Verb = "created"
	Closed        Verb = "closed"
	HandedBack    Verb = "handed-back"
	Unclaimed     Verb = "unclaimed"
	Escalated     Verb = "escalated"     // a support-request was filed or handed up for the bead (a stop label on the bead in degraded mode)
	Indeterminate Verb = "indeterminate" // a snapshot read failed
	// Skipped is a moot precheck outcome accepted and completed without work.
	Skipped Verb = "skipped"
	// HandedToHuman: the bead ended carrying human or attention and did not
	// when the dispatch began.
	HandedToHuman Verb = "handed-to-human"
	// NoOp: a session-backed dispatch ended with no observable change to its bead.
	NoOp Verb = "no-op"
)

// Ref names one thing an action touched.
type Ref struct {
	Type string // "bead" today; expandable
	ID   string
}

// Action is one verb with the refs it applied to.
type Action struct {
	Verb Verb
	Refs []Ref
}

// Call is one batch of side-effect calls a command payload reports in the
// "calls" array of its last stdout line (DEC-OBS-16): N calls from Site to
// Callee that all ended with Reason. Site names the call site in the payload,
// Callee the tool or service it called, Reason is one of the closed CallReasons
// (or CallReasonOther for anything else).
type Call struct {
	Site   string
	Callee string
	Reason string
	N      int64
}

const (
	// MaxCallPairs bounds the distinct (site, callee) pairs one role keeps its own
	// label values for; the rest report as CallOverflow (DEC-OBS-16).
	MaxCallPairs = 16
	// CallOverflow is the site AND callee label of a call past the pair bound.
	CallOverflow = "overflow"
	// CallReasonOther is the reason label of a reason outside CallReasons.
	CallReasonOther = "other"
)

// CallReasons is the closed reason set a calls entry may carry: the seven
// results of x's cmdrun.Reason plus "refused" (the callee ran but the result was
// degraded or rejected).
var CallReasons = []string{"ok", "not_found", "start_failed", "timeout", "cancelled", "signal", "exit_nonzero", "refused"}

var (
	callSiteRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,47}$`)
	callCalleeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,47}$`)
)

// ValidCallSite reports whether s is an acceptable site label (DEC-OBS-16).
func ValidCallSite(s string) bool { return callSiteRe.MatchString(s) }

// ValidCallCallee reports whether s is an acceptable callee label (DEC-OBS-16).
func ValidCallCallee(s string) bool { return callCalleeRe.MatchString(s) }

// CallReasonLabel returns reason when it is in CallReasons, else CallReasonOther.
func CallReasonLabel(reason string) string {
	for _, r := range CallReasons {
		if r == reason {
			return reason
		}
	}
	return CallReasonOther
}

// Report is the structured, high-level summary of what one dispatch did (closed
// bead X, created beads Y and Z, ...), the participant's reply to the core. Its
// Actions travel in the dispatch reply's opaque outcome string, encoded by
// Fields and decoded by FromOutcome.
type Report struct {
	Actions []Action
	// Calls are the side-effect calls the payload reported (DEC-OBS-16), already
	// validated; CallRejects counts the reported entries dropped as malformed.
	// Both travel in the outcome string next to the actions, and the core counts
	// them on pg_router_role_side_effect_calls_total and the rejects counter.
	Calls       []Call
	CallRejects int
	// StartedAt is when the work this report covers began, set ONLY by a dispatch
	// that ADOPTED a session an earlier offer launched: the adopted session's
	// launch time. Zero otherwise. It is written as the reply's optional
	// startedAt, not into the outcome string.
	StartedAt time.Time
	// Session and Supervisors are set ONLY by a dispatch that completed a lease
	// takeover of an existing session: the session's external id and the
	// supervisor count the takeover returned (at least 1). They are written as
	// the reply's optional session and supervisors, not into the outcome string.
	Session     string
	Supervisors int
}

// Fields renders the report's actions for an event-log record's flat fields
// map: a slice of {verb, refs:[{type,id}]} objects under the "actions" key.
func (r Report) Fields() map[string]any {
	acts := make([]map[string]any, 0, len(r.Actions))
	for _, a := range r.Actions {
		refs := make([]map[string]any, 0, len(a.Refs))
		for _, ref := range a.Refs {
			refs = append(refs, map[string]any{"type": ref.Type, "id": ref.ID})
		}
		acts = append(acts, map[string]any{"verb": string(a.Verb), "refs": refs})
	}
	out := map[string]any{"actions": acts}
	if len(r.Calls) > 0 {
		calls := make([]map[string]any, 0, len(r.Calls))
		for _, c := range r.Calls {
			calls = append(calls, map[string]any{"site": c.Site, "callee": c.Callee, "reason": c.Reason, "n": c.N})
		}
		out["calls"] = calls
	}
	if r.CallRejects > 0 {
		out["call_rejects"] = r.CallRejects
	}
	return out
}

// EncodeOutcome renders the report's actions as the opaque outcome string of a
// dispatch reply.
func EncodeOutcome(r Report) string {
	b, _ := json.Marshal(r.Fields())
	return string(b)
}

// FromOutcome builds the Report recorded for one dispatch from a handler's
// opaque outcome string. Two shapes are understood:
//
//   - A JSON object with an "actions" array, exactly what EncodeOutcome writes.
//     Each entry becomes an Action with the handler's verb and refs (an entry
//     carrying no refs falls back to defaultRefs), and an empty array yields a
//     Report with NO actions.
//   - A JSON object with a "calls" array (and an "actions" array or none), the
//     side-effect calls of DEC-OBS-16 that EncodeOutcome writes next to the
//     actions. With no "actions" it is a structured report of zero actions plus
//     the calls, NOT a verbatim verb.
//   - Any other string (a plain token such as "delivered" or "closed") is stored
//     verbatim as the single verb, with defaultRefs.
func FromOutcome(outcome string, defaultRefs []Ref) Report {
	var wire struct {
		Actions *[]struct {
			Verb string `json:"verb"`
			Refs []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"refs"`
		} `json:"actions"`
		Calls []struct {
			Site   string `json:"site"`
			Callee string `json:"callee"`
			Reason string `json:"reason"`
			N      int64  `json:"n"`
		} `json:"calls"`
		CallRejects int `json:"call_rejects"`
	}
	if err := json.Unmarshal([]byte(outcome), &wire); err != nil || (wire.Actions == nil && wire.Calls == nil && wire.CallRejects == 0) {
		return Report{Actions: []Action{{Verb: Verb(outcome), Refs: defaultRefs}}}
	}
	var calls []Call
	for _, c := range wire.Calls {
		calls = append(calls, Call{Site: c.Site, Callee: c.Callee, Reason: c.Reason, N: c.N})
	}
	if wire.Actions == nil {
		return Report{Calls: calls, CallRejects: wire.CallRejects}
	}
	acts := make([]Action, 0, len(*wire.Actions))
	for _, a := range *wire.Actions {
		refs := defaultRefs
		if len(a.Refs) > 0 {
			refs = make([]Ref, 0, len(a.Refs))
			for _, r := range a.Refs {
				refs = append(refs, Ref{Type: r.Type, ID: r.ID})
			}
		}
		acts = append(acts, Action{Verb: Verb(a.Verb), Refs: refs})
	}
	return Report{Actions: acts, Calls: calls, CallRejects: wire.CallRejects}
}
