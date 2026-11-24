package scriptout

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestReasonOf(t *testing.T) {
	if got := ReasonOf(WrapError(ErrNotFound, "x")); got != "" {
		t.Errorf("plain error reason = %q, want empty", got)
	}
	err := fmt.Errorf("outer: %w", WrapErrorReason(ErrUnavailable, "m", ReasonMigrating))
	if got := ReasonOf(err); got != ReasonMigrating {
		t.Errorf("reason = %q, want %q", got, ReasonMigrating)
	}
	if !isUnavailable(err) {
		t.Error("a reasoned error must still match its sentinel")
	}
}

func isUnavailable(err error) bool { return CodeForError(err) == "unavailable" }

func TestErrorResponse_CarriesReason(t *testing.T) {
	r := ErrorResponse(WrapErrorReason(ErrInvalidArgument, "cursor_expired: gone", ReasonCursorExpired))
	if r.Error.Reason != ReasonCursorExpired || r.Error.Code != "invalid_argument" {
		t.Errorf("error = %+v", r.Error)
	}
	if r := ErrorResponse(WrapError(ErrNotFound, "x")); r.Error.Reason != "" {
		t.Errorf("reason without a producer = %q", r.Error.Reason)
	}
}

func TestWriteErrorResponse_WritesReason(t *testing.T) {
	var buf bytes.Buffer
	writeErrorResponse(&buf, 1, WrapErrorReason(ErrUnavailable, "migrating: x", ReasonMigrating))
	var resp Response
	if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Reason != ReasonMigrating {
		t.Errorf("response = %s", buf.String())
	}
}
