package drain

import "errors"

// ErrLeaseLost: pg-gwm reported the bead's lease lost and pb could not recover
// it (no preserved branch, or the preserved branch does not contain the work).
var ErrLeaseLost = errors.New("pg-gwm lease lost and not recoverable")

// Refusal is the machine-readable summary of a refused isolate or release call.
// Reason is one of conflict, max-reached, lease-lost, git-timeout, dirty, other;
// Next names the caller's next action: stuck, release-open, reisolate,
// save-work, retry, none.
type Refusal struct {
	Reason string `json:"reason"`
	Next   string `json:"next"`
}

// Refuse maps the error of Isolate or Release to its Refusal. Exit codes are
// not part of the mapping (they are never renumbered).
func Refuse(err error) Refusal {
	switch {
	case errors.Is(err, ErrConflict):
		return Refusal{"conflict", "stuck"}
	case errors.Is(err, ErrGwmMaxReached):
		return Refusal{"max-reached", "release-open"}
	case errors.Is(err, ErrLeaseLost):
		return Refusal{"lease-lost", "reisolate"}
	case errors.Is(err, ErrGitTimeout):
		return Refusal{"git-timeout", "retry"}
	case errors.Is(err, ErrReleaseDirty):
		return Refusal{"dirty", "save-work"}
	}
	return Refusal{"other", "none"}
}
