package scriptout

import (
	"errors"
	"fmt"

	"github.com/phillipgreenii/x/exitcode"
)

// The Err* sentinels are the Go-side mapping of the wire protocol's closed
// error-code taxonomy — originally six (not_found, unauthenticated,
// unavailable, unknown_op, version_mismatch, invalid_argument), now seven
// with ErrQueryNotRecognized (below). A handler wraps one of these via
// WrapError so callers use errors.Is rather than substring-matching, the
// same pattern vcs.ErrAuthInvalid already establishes in the retired PR tool.
//
// ErrInvalidArgument was added (bead pg2-r9iok) to close a real gap: without
// it, a caller-input-validation failure (an empty required field, a
// malformed id) had nowhere to route except ErrUnavailable, whose own doc
// comment below defines it as "this backend cannot currently be used" —
// actively misleading for a problem that is the CALLER's fault, not the
// backend's health. The design's original wire-code set was already scoped
// as "at least" five, leaving room for exactly this addition — INV-ERR-1
// now records the resulting closed six-value taxonomy. It does not touch
// pg-connector's own CLI exit-code scheme (INV-EXIT-1): a targeted op still exits
// 1 for invalid_argument, the same as every other non-not_found code — only
// the wire body's error.code (and the Go sentinel a caller can errors.Is
// against) gains the extra precision.
//
// ExitCodeForError/ExitCodeForCode (bead pg2-7vgn5) are the separate,
// lower-layer widening: the backend PROCESS's own exit code (serve.go's
// writeErrorResponse) now also carries this same six-way classification,
// rather than a plain 1 for every failure. See ExitCodeForError's own doc
// comment for why this is layered on top of — not a replacement for — the
// wire body's error.code.
//
// ErrQueryNotRecognized was added by bead pg2-2j5ac.28.1,
// extending the taxonomy to a seventh member: a backend's own
// config.queries block does not define the query name a caller's "list"
// (or any future named-query op) named. It answers a question INV-ERR-2's
// three-way split does not: the caller's request is well-formed and the
// backend is healthy, but the NAME itself is not one this backend's own
// config recognizes — distinct from not_found (which answers "does a
// specific ENTITY exist," never "is this NAME even defined") and from
// invalid_argument (a malformed request shape, not an unrecognized
// caller-facing name). The umbrella's own "list" fan-out treats a backend
// answering it as "not applicable to this backend" (skip, report
// disabled, exclude from degraded accounting) unless EVERY registered
// backend of the type answers it, in which case the umbrella itself fails
// the call with invalid_argument (cmd/pg-connector's own fan-out, not this
// package).
var (
	ErrNotFound           = errors.New("scriptout: not found")
	ErrUnauthenticated    = errors.New("scriptout: unauthenticated")
	ErrUnavailable        = errors.New("scriptout: unavailable")
	ErrUnknownOp          = errors.New("scriptout: unknown op")
	ErrVersionMismatch    = errors.New("scriptout: version mismatch")
	ErrInvalidArgument    = errors.New("scriptout: invalid argument")
	ErrQueryNotRecognized = errors.New("scriptout: query not recognized")
)

// codeToSentinel maps every wire code in the closed taxonomy to its Go
// sentinel. Both codeForError and sentinelForCode derive from this single
// table so the two directions of the mapping can never drift apart.
var codeToSentinel = map[string]error{
	"not_found":            ErrNotFound,
	"unauthenticated":      ErrUnauthenticated,
	"unavailable":          ErrUnavailable,
	"unknown_op":           ErrUnknownOp,
	"version_mismatch":     ErrVersionMismatch,
	"invalid_argument":     ErrInvalidArgument,
	"query_not_recognized": ErrQueryNotRecognized,
}

// WrapError wraps message with sentinel (via fmt.Errorf("%w: %s", ...)) so
// errors.Is(err, sentinel) holds. sentinel should be one of the seven Err*
// values above.
func WrapError(sentinel error, message string) error {
	return fmt.Errorf("%w: %s", sentinel, message)
}

// codeForError maps a Go error to its wire code by walking the seven known
// sentinels with errors.Is. An error matching none of them (a handler
// returned a plain, unwrapped error) falls back to "unavailable" — a
// freedom-boundary choice: it is the taxonomy's closest fit for "something
// went wrong and this backend cannot currently be used," which keeps every
// wire response's error.code within the closed seven-value set even when a
// handler forgot to wrap its error. A handler that means "the caller's
// input was bad" MUST wrap ErrInvalidArgument explicitly — that meaning is
// never inferred from an unwrapped error.
func codeForError(err error) string {
	for _, code := range []string{"not_found", "unauthenticated", "unavailable", "unknown_op", "version_mismatch", "invalid_argument", "query_not_recognized"} {
		if errors.Is(err, codeToSentinel[code]) {
			return code
		}
	}
	return "unavailable"
}

// CodeForError is the exported form of codeForError: the wire-taxonomy
// code for err, using the same classification a backend's own error
// response uses. cmd/pg-connector records it as a ledger key's
// last_error.code (bead pg2-ll4dw.1) so a recorded failure names the same
// closed-set code a wire consumer would have seen.
func CodeForError(err error) string { return codeForError(err) }

// sentinelForCode maps a wire code back to its Go sentinel. An unrecognized
// code (should not happen against a well-behaved backend, since the
// taxonomy is closed) falls back to ErrUnavailable.
func sentinelForCode(code string) error {
	if s, ok := codeToSentinel[code]; ok {
		return s
	}
	return ErrUnavailable
}

// ErrorResponse builds a Response carrying a wire-taxonomy error envelope
// derived from err, using the exact same codeForError classification
// writeErrorResponse (serve.go) applies when a Tier-2 backend's own handler
// fails. It exists so cmd/pg-connector can report a Tier-1 CLI-level
// failure it detects itself before ever dispatching to a backend — missing
// config, no backend registered, an ambiguous multi-backend registration,
// or a non-executable backend binary — through the SAME JSON envelope
// shape a backend-reported failure already uses on stdout, rather than
// falling back to a bare prose message on stderr with an empty stdout
// [bug pg2-njx27]. SchemaVersion is left at its zero value: a Tier-1
// failure happens before any backend (and therefore any per-capability
// schema) was ever reached, so there is no schema version to report.
func ErrorResponse(err error) *Response {
	return &Response{
		ProtocolVersion: ProtocolVersion,
		Error: &Error{
			Code:    codeForError(err),
			Message: err.Error(),
			Reason:  ReasonOf(err),
		},
	}
}

// ExitUnknownOp is the backend-process exit code of the unknown_op wire code.
// No shared x/exitcode value means "this backend does not implement that op",
// so it takes the first app-specific code (exitcode.AppMin).
const ExitUnknownOp = exitcode.AppMin

// exitCodeForCode maps each wire-taxonomy code to the backend process's own
// exit code, drawn from the workspace's shared exit codes (x/exitcode; the
// inventory is x/docs/exit-codes.md). The wire error names are unchanged;
// only the process exit differs:
//
//	not_found            NotFound 4
//	unauthenticated      Denied 8
//	unavailable          Unavailable 3
//	unknown_op           ExitUnknownOp 20 (app-specific)
//	version_mismatch     Conflict 11
//	invalid_argument     Usage 2
//	query_not_recognized Usage 2 (the request named a query the backend does
//	                     not know, a request-shape problem like invalid_argument)
//
// No value is 1: exit 1 stays the generic failure with no branchable meaning.
var exitCodeForCode = map[string]int{
	"not_found":            exitcode.NotFound,
	"unauthenticated":      exitcode.Denied,
	"unavailable":          exitcode.Unavailable,
	"unknown_op":           ExitUnknownOp,
	"version_mismatch":     exitcode.Conflict,
	"invalid_argument":     exitcode.Usage,
	"query_not_recognized": exitcode.Usage,
}

// ExitCodeForError returns the backend-process-level exit code
// writeErrorResponse (serve.go) uses for err: the code from exitCodeForCode
// matching err's wire-taxonomy classification, computed through the exact
// same codeForError walk the JSON error body's Code field uses — so a
// response's process exit code and its wire error.code can never disagree.
// codeForError is total (every error, wrapped or not, resolves to one of
// the seven known codes via its own "unavailable" fallback), so this lookup
// always succeeds.
//
// This is what widens scriptout's backend-process exit code past the
// historical plain 0/1 to satisfy this workspace's code-file-standards
// exit-code convention (bead pg2-7vgn5): a caller that wants to branch on
// the failure category without parsing stdout JSON now can. Nothing
// requires a caller to do so — pkg/scriptout's own exec.go deliberately
// continues to treat only the JSON body as the contract (see its package
// doc comment) — this only widens what the exit code ITSELF is capable of
// expressing.
//
// A wire-level failure with no classifiable error at all (serve.go's own
// response-write failure, where there is no err to classify) does not go
// through this function and stays at the generic exit 1.
func ExitCodeForError(err error) int {
	return ExitCodeForCode(codeForError(err))
}

// ExitCodeForCode returns the backend-process exit code for a bare wire
// taxonomy code string (one of codeToSentinel's seven keys) — the same
// mapping ExitCodeForError uses, exported so a caller holding only the
// JSON error body's Code field (e.g. pkg/scriptout/conformance, checking a
// live backend's reply with no Go error value to classify) can compute the
// expected exit code without one. An unrecognized code (should not happen
// against a well-behaved backend) returns 0 — the zero value, distinguishable
// from every real assignment (non-zero) a well-formed error response can produce.
func ExitCodeForCode(code string) int {
	return exitCodeForCode[code]
}
