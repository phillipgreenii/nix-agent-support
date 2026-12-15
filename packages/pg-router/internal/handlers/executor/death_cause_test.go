package executor

import (
	"errors"
	"testing"

	"github.com/phillipgreenii/pg-failsig"
)

func TestFormatExitCause(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  failsig.Signature
		ex   failsig.ExitFacts
		want string
	}{
		{"never observed", failsig.Unknown, failsig.ExitFacts{}, "signature=unknown close_reason=none last_row=not-observed"},
		{"row absent", failsig.SessionGone, failsig.ExitFacts{Observed: true}, "signature=session-gone close_reason=none last_row=absent"},
		{"errored row with reason", failsig.SessionErrored, failsig.ExitFacts{Observed: true, Present: true, State: "errored", Live: true, CloseReason: "operator"}, "signature=session-errored close_reason=operator last_row=errored/live=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatExitCause(tc.sig, tc.ex); got != tc.want {
				t.Errorf("formatExitCause = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSessionDiedErrorCarriesCauseAndStaysClassifiable(t *testing.T) {
	err := error(&sessionDied{beadID: "b-1", reason: "session exited before completing", cause: "signature=unknown close_reason=none last_row=absent"})
	want := "b-1: session exited before completing (signature=unknown close_reason=none last_row=absent)"
	if err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
	if !errors.Is(err, ErrSessionDied) {
		t.Error("the cause suffix must not change errors.Is(ErrSessionDied)")
	}
	if got := (&sessionDied{beadID: "b-1", reason: "r"}).Error(); got != "b-1: r" {
		t.Errorf("no cause: Error() = %q, want %q", got, "b-1: r")
	}
}
