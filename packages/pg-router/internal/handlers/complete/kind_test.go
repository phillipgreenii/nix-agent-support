package complete

import (
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

func TestSignalKind(t *testing.T) {
	cases := []struct {
		name        string
		completion  roles.Completion
		status      string
		seenClaimed bool
		assignee    string
		ended       bool
		want        Kind
	}{
		{"close-only closed", roles.CloseOnly, "closed", false, "", false, Closed},
		{"close-only open is not done", roles.CloseOnly, "open", true, "", false, NotDone},
		{"handback closed", roles.CloseOrHandback, "closed", true, "", false, Closed},
		{"handback open after claim is a hand-back", roles.CloseOrHandback, "open", true, "", false, HandedBack},
		{"handback open before claim is not done", roles.CloseOrHandback, "open", false, "", false, NotDone},
		{"handback in_progress is not done", roles.CloseOrHandback, "in_progress", true, "w", false, NotDone},
		{"release ended and unassigned open is a hand-back", roles.CloseOrRelease, "open", true, "", true, HandedBack},
		{"release deferred is a hand-back", roles.CloseOrRelease, "deferred", false, "", true, HandedBack},
		{"release not ended is not done", roles.CloseOrRelease, "open", true, "", false, NotDone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SignalKind(tc.completion, tc.status, tc.seenClaimed, tc.assignee, tc.ended); got != tc.want {
				t.Errorf("SignalKind = %v, want %v", got, tc.want)
			}
			if got, want := DoneSignal(tc.completion, tc.status, tc.seenClaimed, tc.assignee, tc.ended), tc.want != NotDone; got != want {
				t.Errorf("DoneSignal = %v, want %v (it must agree with SignalKind)", got, want)
			}
		})
	}
}

func TestTrackerDoneKind(t *testing.T) {
	var tr Tracker
	obs := Observation{Status: "in_progress", Assignee: "w"}
	if k := tr.DoneKind(roles.CloseOrHandback, obs, true, false); k != NotDone {
		t.Fatalf("in_progress: %v", k)
	}
	tr.Observe(roles.CloseOrHandback, obs, "w")
	if k := tr.DoneKind(roles.CloseOrHandback, Observation{Status: "open"}, true, false); k != HandedBack {
		t.Errorf("released after claim: %v, want HandedBack", k)
	}
	if k := tr.DoneKind(roles.CloseOrHandback, Observation{Status: "closed"}, true, false); k != Closed {
		t.Errorf("closed: %v, want Closed", k)
	}
	// A triage outcome that is neither a close nor a hand-back.
	var tt Tracker
	if k := tt.DoneKind(roles.CloseOrTriage, Observation{Status: "in_progress", Labels: []string{EscalatedLabel}}, true, false); k != NotDone {
		t.Errorf("triage still escalated: %v, want NotDone", k)
	}
	if k := tt.DoneKind(roles.CloseOrTriage, Observation{Status: "open", Labels: []string{EscalatedLabel}, Blocked: true}, true, false); k != Other {
		t.Errorf("triage blocked: %v, want Other", k)
	}
	// A failed read of a bead never completed.
	if k := (&Tracker{}).DoneKind(roles.CloseOrHandback, Observation{}, false, false); k != NotDone {
		t.Errorf("unreadable: %v, want NotDone", k)
	}
}
