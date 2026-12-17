package executor

import (
	"slices"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/complete"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// resultVerb derives the ONE verb that says how a successfully completed
// session-backed dispatch left its bead, from what the handler observed: the
// completion kind, the bead's read at the end (end, nil when none was read) and
// its labels at the start of the wait (startLabels). No agent prompt is
// involved. releasedOpen is true when the completion was a release back to open
// or deferred (a worker's hand-back, whatever role mode counts it).
//
// Precedence: closed; handed-to-human (human or attention newly present);
// escalated (escalated newly present, or a triage role that left the bead
// escalated); handed-back (released, or a triager that took escalated off);
// else no-op.
func resultVerb(c roles.Completion, kind complete.Kind, releasedOpen bool, startLabels []string, end *complete.Observation) participant.Verb {
	if kind == complete.Closed {
		return participant.Closed
	}
	if end == nil {
		return participant.NoOp
	}
	newly := func(l string) bool {
		return slices.Contains(end.Labels, l) && !slices.Contains(startLabels, l)
	}
	if newly(beads.LabelHuman) || newly(beads.LabelAttention) {
		return participant.HandedToHuman
	}
	triage := c == roles.CloseOrTriage || c == roles.CloseOrSplitTriage
	if newly(beads.LabelEscalated) || (triage && slices.Contains(end.Labels, beads.LabelEscalated)) {
		return participant.Escalated
	}
	if releasedOpen || (c == roles.CloseOrTriage && slices.Contains(startLabels, beads.LabelEscalated) &&
		!slices.Contains(end.Labels, beads.LabelEscalated)) {
		return participant.HandedBack
	}
	return participant.NoOp
}
