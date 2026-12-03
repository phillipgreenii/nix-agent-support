package cli

import (
	"errors"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// A backend that refuses a request as invalid_argument (a parameter value that
// fails the query's declared pattern) yields a degraded row carrying the
// machine-readable error code; every other failure leaves it empty.
func TestClassifyListSourceErrorCode(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		status   SourceStatus
		wantCode string
	}{
		{"invalid argument", scriptout.WrapError(scriptout.ErrInvalidArgument, `param "pr_number" value "1" does not match [0-9]{4,9}`), SourceDegraded, ErrorInvalidArgument},
		{"unavailable", scriptout.WrapError(scriptout.ErrUnavailable, "down"), SourceDegraded, ""},
		{"plain error", errors.New("boom"), SourceDegraded, ""},
		{"unknown op", scriptout.WrapError(scriptout.ErrUnknownOp, "x"), SourceDisabled, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyListSource("b", tc.err)
			if got.Status != tc.status || got.ErrorCode != tc.wantCode {
				t.Fatalf("got status %q code %q, want %q %q", got.Status, got.ErrorCode, tc.status, tc.wantCode)
			}
		})
	}
}
