package drain

import (
	"errors"
	"fmt"
	"testing"
)

func TestRefuse_mapsEachRefusalKind(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want Refusal
	}{
		{"conflict", fmt.Errorf("x: %w", ErrConflict), Refusal{"conflict", "stuck"}},
		{"max-reached", fmt.Errorf("x: %w", ErrGwmMaxReached), Refusal{"max-reached", "release-open"}},
		{"lease-lost", fmt.Errorf("x: %w", ErrLeaseLost), Refusal{"lease-lost", "reisolate"}},
		{"git timeout", fmt.Errorf("x: %w", ErrGitTimeout), Refusal{"git-timeout", "retry"}},
		{"dirty", fmt.Errorf("x: %w", ErrReleaseDirty), Refusal{"dirty", "save-work"}},
		{"other", errors.New("boom"), Refusal{"other", "none"}},
		{"gwm refused is other", fmt.Errorf("x: %w", ErrGwmRefused), Refusal{"other", "none"}},
	} {
		if got := Refuse(c.err); got != c.want {
			t.Errorf("%s: Refuse = %+v, want %+v", c.name, got, c.want)
		}
	}
}
