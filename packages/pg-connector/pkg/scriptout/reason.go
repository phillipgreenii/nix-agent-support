package scriptout

import (
	"errors"
	"fmt"
)

// Error reasons: the additive error.reason sub-codes. A producer that sets one
// keeps writing the legacy message prefix (the reason followed by a colon) for
// the one-release fallback window. The same values are published to consumers
// by the client package.
const (
	// ReasonMigrating marks the unavailable answer given while the store
	// migrates.
	ReasonMigrating = "migrating"
	// ReasonCursorExpired marks the invalid_argument answer to a cursor whose
	// position is no longer served.
	ReasonCursorExpired = "cursor_expired"
)

type reasonedError struct {
	err    error
	reason string
}

func (e *reasonedError) Error() string  { return e.err.Error() }
func (e *reasonedError) Unwrap() error  { return e.err }
func (e *reasonedError) Reason() string { return e.reason }

// WrapErrorReason is WrapError for an error that also carries a wire
// error.reason; ReasonOf reads it back. An empty reason is plain WrapError.
func WrapErrorReason(sentinel error, message, reason string) error {
	err := fmt.Errorf("%w: %s", sentinel, message)
	if reason == "" {
		return err
	}
	return &reasonedError{err: err, reason: reason}
}

// ReasonOf returns the error.reason err carries: the Reason() string of the
// first error in its chain that has one, or "" when there is none.
func ReasonOf(err error) string {
	var r interface{ Reason() string }
	if errors.As(err, &r) {
		return r.Reason()
	}
	return ""
}
