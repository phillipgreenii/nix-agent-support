package roles

import (
	"strings"
	"testing"
)

func TestFailureAction_values(t *testing.T) {
	for _, v := range []string{"unclaim", "escalate", "support-request"} {
		var a FailureAction
		if err := a.UnmarshalText([]byte(v)); err != nil || string(a) != v {
			t.Errorf("%q: got %q, %v", v, a, err)
		}
	}
	var a FailureAction
	if err := a.UnmarshalText([]byte("add-human")); err == nil || !strings.Contains(err.Error(), "support-request") {
		t.Errorf("add-human must be rejected with a message naming support-request, got %v", err)
	}
	if err := a.UnmarshalText([]byte("page-someone")); err == nil {
		t.Error("an unknown on_failure must be rejected")
	}
}

// support-request reads as the internal label-writing form; every other value
// reads as itself.
func TestFailureAction_Action(t *testing.T) {
	for in, want := range map[FailureAction]FailureAction{
		SupportRequest: AddHuman, AddHuman: AddHuman, Escalate: Escalate, Unclaim: Unclaim,
	} {
		if got := in.Action(); got != want {
			t.Errorf("%q.Action() = %q, want %q", in, got, want)
		}
	}
}
