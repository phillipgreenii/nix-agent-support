package participant_test

import (
	"reflect"
	"testing"

	"github.com/phillipgreenii/pg-router/api/participant"
)

// A report with calls and no actions round-trips through EncodeOutcome and
// FromOutcome as zero actions plus the calls, and is NOT a verbatim-verb report.
func TestOutcomeRoundTrip_CallsWithoutActions(t *testing.T) {
	in := participant.Report{
		Calls:       []participant.Call{{Site: "pr-sweep.announce", Callee: "pg-router", Reason: "not_found", N: 3}},
		CallRejects: 2,
	}
	got := participant.FromOutcome(participant.EncodeOutcome(in), []participant.Ref{{Type: "bead", ID: "b1"}})
	if len(got.Actions) != 0 {
		t.Fatalf("Actions = %v, want none (not a verbatim verb)", got.Actions)
	}
	if !reflect.DeepEqual(got.Calls, in.Calls) || got.CallRejects != 2 {
		t.Fatalf("got calls=%v rejects=%d", got.Calls, got.CallRejects)
	}
}

func TestOutcomeRoundTrip_ActionsAndCalls(t *testing.T) {
	in := participant.Report{
		Actions: []participant.Action{{Verb: "closed", Refs: []participant.Ref{{Type: "bead", ID: "b1"}}}},
		Calls:   []participant.Call{{Site: "s", Callee: "c", Reason: "ok", N: 1}},
	}
	got := participant.FromOutcome(participant.EncodeOutcome(in), nil)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, want %+v", got, in)
	}
}

// Negative: an actions-only outcome carries no calls key and decodes as before; a plain
// token is still a verbatim verb.
func TestOutcome_ActionsOnlyUnchanged(t *testing.T) {
	enc := participant.EncodeOutcome(participant.Report{Actions: []participant.Action{{Verb: "closed"}}})
	if enc != `{"actions":[{"refs":[],"verb":"closed"}]}` {
		t.Errorf("EncodeOutcome = %s", enc)
	}
	got := participant.FromOutcome(enc, []participant.Ref{{Type: "bead", ID: "b1"}})
	if got.Calls != nil || got.CallRejects != 0 || len(got.Actions) != 1 {
		t.Errorf("got %+v", got)
	}
	tok := participant.FromOutcome("delivered", []participant.Ref{{Type: "bead", ID: "b1"}})
	if len(tok.Actions) != 1 || tok.Actions[0].Verb != "delivered" {
		t.Errorf("plain token = %+v", tok)
	}
}

func TestCallReasonLabel(t *testing.T) {
	for _, r := range participant.CallReasons {
		if participant.CallReasonLabel(r) != r {
			t.Errorf("%s must be kept", r)
		}
	}
	if participant.CallReasonLabel("nope") != "other" || participant.CallReasonLabel("") != "other" {
		t.Error("unknown reasons must become other")
	}
}
