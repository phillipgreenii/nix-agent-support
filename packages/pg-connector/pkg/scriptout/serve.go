package scriptout

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// OpHandler pairs an op's business logic with the schema version of the
// capability it belongs to. A DispatchTable a capability package builds is
// keyed by op name; ServeLoop uses the matched entry's SchemaVersion to
// populate the wire envelope's schemaVersion field — that classification
// lives with the capability (which owns its schema), never inside this
// capability-agnostic package.
type OpHandler struct {
	SchemaVersion int
	Handle        func(ctx context.Context, args json.RawMessage) (any, error)
}

// DispatchTable maps an op name to its handler. A Tier-2 backend binary's
// own capability package builds one (including, if it wants to answer
// them, entries for OpAuthStatus and OpCapabilities) and hands it to
// ServeLoop. pkg/scriptout itself never imports a per-capability package —
// it only ever sees whatever table it's handed.
type DispatchTable map[string]OpHandler

// dispatchEnv bundles stdin/stdout so tests can swap them out.
type dispatchEnv struct {
	in  io.Reader
	out io.Writer
}

// ServeLoop reads exactly one JSON request from stdin, dispatches it
// through table, and writes exactly one JSON response to stdout. It
// returns the process exit code main() should use: 0 on success, or on
// failure the taxonomy-specific code ExitCodeForError computes (see errors.go),
// falling back to the generic 1 only for a wire-level failure with no
// classifiable error at all (e.g. a failure to write the response itself)
// [bead pg2-7vgn5]. The JSON error body's Code field always carries the
// same classification — the exit code is an additional, parse-free signal,
// not a replacement for the JSON body as the primary source of truth.
func ServeLoop(table DispatchTable) int {
	return ServeOne(context.Background(), table, os.Stdin, os.Stdout)
}

// ServeOne is ServeLoop's logic against caller-supplied in/out instead of
// the real process's os.Stdin/os.Stdout — the same one-request/one-response
// round trip, exported so a caller (e.g. pkg/scriptout/conformance's
// in-process Backend double) can drive an in-process DispatchTable without
// redirecting real process stdio. ServeLoop itself is exactly
// ServeOne(ctx, table, os.Stdin, os.Stdout).
func ServeOne(ctx context.Context, table DispatchTable, in io.Reader, out io.Writer) int {
	return serveLoop(ctx, dispatchEnv{in: in, out: out}, table)
}

func serveLoop(ctx context.Context, env dispatchEnv, table DispatchTable) int {
	req, err := readRequest(env.in)
	if err != nil {
		return writeErrorResponse(env.out, 0, WrapError(ErrUnavailable, err.Error()))
	}

	entry, ok := table[req.Op]
	if !ok {
		return writeErrorResponse(env.out, 0, WrapError(ErrUnknownOp, fmt.Sprintf("unknown op %q", req.Op)))
	}

	// ctx carries a DefaultBackendTimeout deadline (via the swappable
	// backendTimeout var, or the config's own timeouts.<op>; exec.go applies
	// execTimeout the same way on the umbrella side) rather than the unbounded context.Background() this
	// used to pass. Every handler in this design threads ctx straight
	// through to its own gh/git/bd exec.CommandContext calls, so this one
	// deadline transitively bounds those children too — a hung `gh`, a
	// `bd` blocked on a wedged dolt server, or any other handler-side
	// stall now fails within a bounded time instead of hanging this
	// backend process (and, transitively, whichever umbrella fan-out is
	// waiting on it) forever [bead #13].
	//
	// The deadline is backendTimeout, which fires BEFORE the umbrella's
	// (longer) execTimeout (see BackendDeadlineMargin): the umbrella
	// SIGKILLs this process at its own, later deadline, so a backend that
	// shared the umbrella's 30s lost that race and never got to say what
	// timed out [bead pg2-5dyz2]. The margin sits on the umbrella's side so
	// this budget stays the full 30s [bead pg2-27z7j].
	start := time.Now()
	// A timeouts.<op> entry of the request's config block that is not a Go
	// duration inside [MinConfiguredTimeout, MaxConfiguredTimeout] is the
	// caller's invalid_argument, answered before the handler runs and naming
	// the key; the umbrella, which reads the same bytes, falls back to the
	// default deadline for that op so this answer arrives first [bead
	// pg2-apllc].
	if err := validateTimeoutConfig(req.Op, req.Config); err != nil {
		return writeErrorResponse(env.out, entry.SchemaVersion, err)
	}
	// limit is DefaultBackendTimeout, ListBackendTimeout for the list op
	// [bead pg2-4ae4q], ListActivityBackendTimeout for the list_activity op
	// [bead pg2-m4z5k], or the request config's own timeouts.list /
	// timeouts.show [bead pg2-apllc]; the umbrella adds BackendDeadlineMargin
	// to whichever applies (exec.go's execTimeoutFor).
	limit := backendTimeoutFor(req.Op, req.Config)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	// Every op handler transitively receives the request's own opaque
	// config block via ConfigFromContext, without widening OpHandler's own
	// signature (see config_context.go's doc comment) — set unconditionally
	// (even when req.Config is empty) so ConfigFromContext's nil-safe
	// zero-value behavior is exercised the same way regardless of whether
	// this particular request carried one.
	ctx = WithConfig(ctx, req.Config)

	result, err := entry.Handle(ctx, req.Args)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = deadlineError(req.Op, req.Args, time.Since(start), limit, err)
		}
		return writeErrorResponse(env.out, entry.SchemaVersion, err)
	}

	if req.Op == OpCapabilities {
		// Bespoke top-level shape: write the handler's own
		// CapabilitiesResponse directly, no result/error wrapper.
		if err := writeJSON(env.out, result); err != nil {
			return 1
		}
		return 0
	}

	// A []byte result (today, only ci get_logs's raw CI log bytes) gets a
	// dedicated single-pass encode instead of the generic
	// json.Marshal(result)+writeJSON(Response{...}) path below, which
	// would otherwise hold the log THREE times over at once: the raw bytes
	// the Provider already returned, a second full copy produced by
	// json.Marshal(result) (which base64-encodes a []byte per
	// encoding/json's own convention), and a THIRD copy produced by
	// writeJSON's json.Encoder.Encode(resp) re-marshaling the whole
	// envelope (appending a fresh copy of that base64 payload into its own
	// buffer before writing it out) [bead #26]. A CI log can be
	// arbitrarily large, so tripling its memory footprint is a real,
	// unbounded cost. writeBytesResult streams the base64 encoding
	// directly to env.out instead of building either intermediate copy.
	if raw, ok := result.([]byte); ok {
		if err := writeBytesResult(env.out, entry.SchemaVersion, raw); err != nil {
			return 1
		}
		return 0
	}

	raw, err := json.Marshal(result)
	if err != nil {
		return writeErrorResponse(env.out, entry.SchemaVersion, fmt.Errorf("scriptout: marshal result for op %q: %w", req.Op, err))
	}
	resp := Response{
		ProtocolVersion: ProtocolVersion,
		SchemaVersion:   entry.SchemaVersion,
		Result:          raw,
	}
	if err := writeJSON(env.out, resp); err != nil {
		return 1
	}
	return 0
}

// deadlineError replaces a handler's error with one that names what was
// running when the backend's own deadline expired: the op, a summary of its
// args, how long it ran and the limit, followed by the handler's own error
// (which, for a handler whose child gh/git/bd was killed by the deadline,
// is the otherwise-uninformative "signal: killed", but for a bd/gh wrapper
// already carries that child's argv). Classified unavailable, the same code
// an unwrapped error falls back to, so the wire code is unchanged
// [bead pg2-5dyz2].
func deadlineError(op string, args json.RawMessage, elapsed, limit time.Duration, inner error) error {
	return WrapError(ErrUnavailable, fmt.Sprintf(
		"deadline exceeded after %s (limit %s) in op=%s args=%s: %v",
		elapsed.Round(time.Millisecond), limit, op, SummarizeArgs(args), inner,
	))
}

// writeBytesResult writes the success envelope for a []byte result —
// byte-for-byte the same output json.NewEncoder(w).Encode(Response{...})
// would produce for the same protocolVersion/schemaVersion/raw (encoding/
// json base64-encodes a []byte field with base64.StdEncoding, the same
// encoder used here) — via a hand-written, single-pass write instead of
// building the full base64 string and then re-marshaling the whole
// envelope around it. See serveLoop's own comment above for why this
// avoids the ci-logs triple-buffering this bead's item #26 names.
func writeBytesResult(w io.Writer, schemaVersion int, raw []byte) error {
	bw := bufio.NewWriter(w)
	if _, err := fmt.Fprintf(bw, `{"protocolVersion":%d`, ProtocolVersion); err != nil {
		return err
	}
	if schemaVersion != 0 {
		if _, err := fmt.Fprintf(bw, `,"schemaVersion":%d`, schemaVersion); err != nil {
			return err
		}
	}
	if _, err := bw.WriteString(`,"result":"`); err != nil {
		return err
	}
	enc := base64.NewEncoder(base64.StdEncoding, bw)
	if _, err := enc.Write(raw); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if _, err := bw.WriteString("\"}\n"); err != nil {
		return err
	}
	return bw.Flush()
}

// readRequest reads exactly one JSON object from r.
func readRequest(r io.Reader) (*Request, error) {
	dec := json.NewDecoder(r)
	var req Request
	if err := dec.Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("scriptout: empty stdin (expected one JSON request)")
		}
		return nil, fmt.Errorf("scriptout: decode request: %w", err)
	}
	if req.Op == "" {
		return nil, errors.New("scriptout: request is missing required field \"op\"")
	}
	return &req, nil
}

// writeJSON encodes v to w as one JSON object, HTML-escaping disabled to
// match scriptout's existing convention.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// writeErrorResponse writes a Response carrying a wire-taxonomy error
// derived from err, and returns the matching backend-process exit code via
// ExitCodeForError (one per wire-taxonomy code — see errors.go;
// bead pg2-7vgn5). The returned exit code and the JSON body's error.code
// always agree, since both derive from the same codeForError
// classification.
func writeErrorResponse(w io.Writer, schemaVersion int, err error) int {
	_ = writeJSON(w, Response{
		ProtocolVersion: ProtocolVersion,
		SchemaVersion:   schemaVersion,
		Error: &Error{
			Code:    codeForError(err),
			Message: err.Error(),
			Reason:  ReasonOf(err),
		},
	})
	return ExitCodeForError(err)
}
