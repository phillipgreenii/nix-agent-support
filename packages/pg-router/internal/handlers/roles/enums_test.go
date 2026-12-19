package roles

import "testing"

func TestFailureAction_values(t *testing.T) {
	for _, v := range []string{"unclaim", "add-human", "escalate", "support-request"} {
		var a FailureAction
		if err := a.UnmarshalText([]byte(v)); err != nil || string(a) != v {
			t.Errorf("%q: got %q, %v", v, a, err)
		}
	}
	var a FailureAction
	if err := a.UnmarshalText([]byte("page-someone")); err == nil {
		t.Error("an unknown on_failure must be rejected")
	}
}

// support-request is a synonym of add-human until add-human is removed; every
// other value reads as itself.
func TestFailureAction_Action(t *testing.T) {
	for in, want := range map[FailureAction]FailureAction{
		SupportRequest: AddHuman, AddHuman: AddHuman, Escalate: Escalate, Unclaim: Unclaim,
	} {
		if got := in.Action(); got != want {
			t.Errorf("%q.Action() = %q, want %q", in, got, want)
		}
	}
}
