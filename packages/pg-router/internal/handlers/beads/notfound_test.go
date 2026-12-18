package beads

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsNotFound(t *testing.T) {
	nf := &ExitError{Code: 1, Stderr: "Issue zr-w not found\nHint: this ID may have never existed"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"bd not found", nf, true},
		{"wrapped", fmt.Errorf("show: %w", nf), true},
		{"other exit", &ExitError{Code: 1, Stderr: "database unreachable"}, false},
		{"plain error", errors.New("issue not found"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		if got := IsNotFound(tc.err); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}
