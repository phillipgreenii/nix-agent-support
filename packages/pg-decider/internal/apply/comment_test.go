package apply

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-decider/internal/action"
	"github.com/phillipgreenii/pg-decider/internal/exitcode"
)

// recoveryActions is the all.closed action list of an auto-timeout close: the
// anchor close, the recovery comment and the marker update, the last two
// requiring every earlier action of the rule.
func recoveryActions() []action.Action {
	anchor := "wb-1"
	return []action.Action{
		{Op: action.OpComment, Kind: "anchor", Target: &anchor, Rule: "all.closed", Fields: action.Fields{Body: "recovery text"}},
		{
			Op: action.OpUpdate, Kind: "anchor", Target: &anchor, Rule: "all.closed", RequiresPrior: true,
			Fields: action.Fields{Metadata: map[string]string{"auto_closed_event_id": "CE_1"}},
		},
		{Op: action.OpClose, Kind: "anchor", Target: &anchor, Rule: "all.closed", Fields: action.Fields{Description: "PR closed"}},
	}
}

func runRecovery(t *testing.T, d *double) Result {
	t.Helper()
	return Run(context.Background(), Input{
		Type: "pr", ID: prID, View: prView(), Env: testEnv(d, nil), Actions: recoveryActions(),
	})
}

func TestCommentOpWritesOneTrackerComment(t *testing.T) {
	d := newDouble(t)
	r := runRecovery(t, d)
	if want := []Outcome{OutcomeApplied, OutcomeApplied, OutcomeApplied}; !reflect.DeepEqual(outcomes(r), want) {
		t.Fatalf("outcomes = %v, want %v", outcomes(r), want)
	}
	var comments []string
	for _, l := range d.lines() {
		if strings.HasPrefix(l, "pg-connector issue comment") {
			comments = append(comments, l)
		}
	}
	if want := []string{"pg-connector issue comment wb-1 --body recovery text"}; !reflect.DeepEqual(comments, want) {
		t.Fatalf("comment calls = %q, want %q", comments, want)
	}
	if r.ExitCode != 0 {
		t.Errorf("exit = %d, want 0", r.ExitCode)
	}
}

// A comment that fails after the close leaves the marker unwritten, so the next
// run (which sees no marker) writes the comment again, and nothing was
// duplicated by this one.
func TestFailedRecoveryCommentSkipsTheMarker(t *testing.T) {
	d := newDouble(t, respRule{Match: "issue comment", Exit: 1, Stderr: "tracker down"})
	r := runRecovery(t, d)
	if want := []Outcome{OutcomeFailed, OutcomeSkippedDependency, OutcomeApplied}; !reflect.DeepEqual(outcomes(r), want) {
		t.Fatalf("outcomes = %v, want %v", outcomes(r), want)
	}
	for _, l := range d.lines() {
		if strings.Contains(l, "auto_closed_event_id") {
			t.Errorf("the marker was written after a failed comment: %s", l)
		}
	}
	if r.ExitCode != exitcode.Partial {
		t.Errorf("exit = %d, want %d", r.ExitCode, exitcode.Partial)
	}
}

// A failed close leaves the note unaffected: the comment and the marker are
// written once, so the next run (which sees the marker) writes no duplicate.
func TestFailedCloseDoesNotBlockTheRecoveryNote(t *testing.T) {
	d := newDouble(t, respRule{Match: "issue close", Exit: 1, Stderr: "tracker down"})
	r := runRecovery(t, d)
	if want := []Outcome{OutcomeApplied, OutcomeApplied, OutcomeFailed}; !reflect.DeepEqual(outcomes(r), want) {
		t.Fatalf("outcomes = %v, want %v", outcomes(r), want)
	}
	var comments, markers int
	for _, l := range d.lines() {
		if strings.HasPrefix(l, "pg-connector issue comment") {
			comments++
		}
		if strings.Contains(l, "auto_closed_event_id") {
			markers++
		}
	}
	if comments != 1 || markers != 1 {
		t.Errorf("comments = %d, markers = %d, want 1 and 1", comments, markers)
	}
}

func TestCommentOpNeedsATargetAndABody(t *testing.T) {
	d := newDouble(t)
	empty := ""
	anchor := "wb-1"
	r := Run(context.Background(), Input{
		Type: "pr", ID: prID, View: prView(), Env: testEnv(d, nil),
		Actions: []action.Action{
			{Op: action.OpComment, Rule: "r", Fields: action.Fields{Body: "x"}},
			{Op: action.OpComment, Rule: "r2", Target: &empty, Fields: action.Fields{Body: "x"}},
			{Op: action.OpComment, Rule: "r3", Target: &anchor},
		},
	})
	if want := []Outcome{OutcomeFailed, OutcomeFailed, OutcomeFailed}; !reflect.DeepEqual(outcomes(r), want) {
		t.Fatalf("outcomes = %v, want %v", outcomes(r), want)
	}
	if len(d.lines()) != 0 {
		t.Errorf("nothing may be written, got %q", d.lines())
	}
}
