package beads

import "fmt"

// StopCause is the cause of a code-written stop: why handler code, with no
// agent involved, stopped work on a bead. It is the `stop_cause` metadata value
// of the support-request the stop files (INV-CCH-46).
type StopCause string

// The eight causes. The values are wire values: they are the request's
// stop_cause and the cause field of every event-log record.
const (
	CauseBudgetStop        StopCause = "budget-stop"
	CauseSessionDied       StopCause = "session-died"
	CauseSessionTimeout    StopCause = "session-timeout"
	CauseNeedsInputStall   StopCause = "needs-input-stall"
	CauseUnclaimedEnd      StopCause = "unclaimed-end"
	CausePoolEviction      StopCause = "pool-eviction"
	CauseSplitUnsplittable StopCause = "split-unsplittable"
	CauseSplitFailed       StopCause = "split-failed"
)

// Rung is the escalation rung a request starts on. The values are the rung
// names of the support-request helper and the rung field of the event log.
type Rung string

const (
	// RungEscalated is the triager's rung: the request carries the label
	// `escalated` and no other rung label.
	RungEscalated Rung = "escalated"
	// RungHuman is the operator's rung: the request carries `human` and
	// `attention`, the handler's hand-off to the operator.
	RungHuman Rung = "human"
)

// Labels is the labels a request on the rung carries in its create call.
func (g Rung) Labels() []string {
	switch g {
	case RungEscalated:
		return []string{LabelEscalated}
	case RungHuman:
		return []string{LabelHuman, LabelAttention}
	}
	return nil
}

// The request kinds the handler files (two of the helper's three).
const (
	KindQuestion = "question"
	KindFault    = "fault"
)

// Metadata keys and values a filed request carries. The edge is the only link
// between the request and the work bead: no key names the blocked bead.
const (
	MetaKind        = "kind"
	MetaFiledBy     = "filed_by"
	MetaStopCause   = "stop_cause"
	MetaStopSession = "stop_session"
	MetaResolution  = "resolution"
	MetaResponder   = "responder"

	// FiledByHandler is the single filed_by value of a handler-filed request.
	FiledByHandler = "pg-router-handler"
	// ResolutionWithdrawn is the resolution of a request that answered nothing.
	ResolutionWithdrawn = "withdrawn"
	// ResponderAgent is the responder written beside a handler-written resolution.
	ResponderAgent = "agent"
	// RequestType is the bead type of a support-request.
	RequestType = "support-request"
)

type rungEntry struct {
	kind string
	// nonTriage and triage are the starting rungs for a role that is not, and
	// one that is, a triage role.
	nonTriage, triage Rung
}

// rungTable is THE rung table (INV-CCH-46): one entry per cause, keyed by the
// cause and, inside the entry, by whether the role is a triage role. A later
// ruling is a one-line change here. A triage role's stop starts on the operator
// rung whatever the cause, so a stop never routes back to the triager that
// stopped. The split causes start on the operator rung for every role.
var rungTable = map[StopCause]rungEntry{
	CauseBudgetStop:        {KindFault, RungEscalated, RungHuman},
	CauseSessionDied:       {KindFault, RungEscalated, RungHuman},
	CauseSessionTimeout:    {KindFault, RungEscalated, RungHuman},
	CauseNeedsInputStall:   {KindFault, RungEscalated, RungHuman},
	CauseUnclaimedEnd:      {KindFault, RungEscalated, RungHuman},
	CausePoolEviction:      {KindFault, RungEscalated, RungHuman},
	CauseSplitUnsplittable: {KindQuestion, RungHuman, RungHuman},
	CauseSplitFailed:       {KindFault, RungHuman, RungHuman},
}

// Causes lists the eight causes in the order of the case table.
func Causes() []StopCause {
	return []StopCause{
		CauseBudgetStop, CauseSessionDied, CauseSessionTimeout, CauseNeedsInputStall,
		CauseUnclaimedEnd, CausePoolEviction, CauseSplitUnsplittable, CauseSplitFailed,
	}
}

// Valid reports whether c is one of the eight causes.
func (c StopCause) Valid() bool { _, ok := rungTable[c]; return ok }

// StartingRung is the rung a request for cause starts on when no earlier
// response exists. triageRole is whether the dispatched role is a triage role
// (the code's isTriageRole). An unknown cause starts on the operator rung.
func StartingRung(c StopCause, triageRole bool) Rung {
	e, ok := rungTable[c]
	if !ok || triageRole {
		return RungHuman
	}
	return e.nonTriage
}

// KindFor is the request kind of cause: `question` for split-unsplittable,
// `fault` for every other cause.
func KindFor(c StopCause) string {
	if e, ok := rungTable[c]; ok {
		return e.kind
	}
	return KindFault
}

// closingSentence is the fixed sentence per cause that says what closing the
// request leads to.
func closingSentence(c StopCause) (string, error) {
	if !c.Valid() {
		return "", fmt.Errorf("unknown stop cause %q", c)
	}
	return "Closing this request returns the stopped bead to the work queue and a new session starts on it.", nil
}

// defaultAsk is the one-line ask of a cause, used when the case supplies none.
var defaultAsk = map[StopCause]string{
	CauseBudgetStop:        "Work on the bead was halted by a budget limit; decide whether it continues, is split or is changed.",
	CauseSessionDied:       "The session working the bead died before finishing; check the work left behind and let the bead resume.",
	CauseSessionTimeout:    "The session did not complete within the wait bound; decide whether it is still working or has to be stopped.",
	CauseNeedsInputStall:   "Two consecutive sessions stalled waiting for input on the bead; find what they needed and unblock the bead.",
	CauseUnclaimedEnd:      "Two consecutive sessions ended without claiming the bead; find why and let the bead be worked.",
	CausePoolEviction:      "The pool closed the session working the bead more than once; check the pool and let the bead resume.",
	CauseSplitUnsplittable: "The bead cannot be split by the split triager; choose how to proceed.",
	CauseSplitFailed:       "A split of the bead failed after creating children; repair the children and edges and let the bead resume.",
}

// DefaultAsk is the one-line ask the primitive uses (as the request's title)
// when the case supplies none.
func DefaultAsk(c StopCause) string { return defaultAsk[c] }
