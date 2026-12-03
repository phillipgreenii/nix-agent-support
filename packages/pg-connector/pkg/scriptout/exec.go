// exec.go: caller-side helpers for invoking script-out backend binaries.
//
// The exec-style backend is a binary on $PATH (or an absolute path). For
// each call we:
//
//  1. Marshal op+args to JSON wrapped in {"op": ..., "args": ...}.
//  2. exec.Cmd the binary, attach stdin/stdout pipes.
//  3. Write the request to stdin and close it.
//  4. Wait for the binary, capture stdout, decode the response.
//  5. If the response's error is set, surface it as a sentinel-wrapped Go error.
//  6. If neither error nor result is set, the envelope is a protocol
//     violation (not a success) — a deliberate no-payload success MUST
//     send "result":null explicitly, never omit result.
//  7. Otherwise return the decoded envelope so the caller can further
//     unmarshal Result into its own typed shape via Decode.
//
// Stderr is captured and folded into the error message if the binary
// produced any. The backend process's own exit code is not consulted
// independently — the stdout JSON is the contract. This matches (in shape,
// not capability-specific typing) the retired PR tool's existing
// pkg/plugin/scriptout/exec.go invoke() helper, implementing the same
// one-shot exec-per-call round trip.
package scriptout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
)

// runInvoke marshals req, execs binary with it on stdin, and returns the
// raw stdout bytes (or an error folding in stderr/exit status). Shared by
// Invoke and InvokeCapabilities.
//
// The Call carries a Timeout of execTimeoutFor (DefaultExecTimeout unless the
// op or its config says otherwise), WaitDelay DefaultWaitDelay, OwnProcGroup
// and TermGrace DefaultTermGrace: a hung backend binary — or one whose own
// grandchild holds its stdout pipe open — is ended, as a whole process group
// (SIGTERM, then SIGKILL after the grace), and reaped within a bounded time
// rather than hanging this call forever, and a cancelled caller ctx ends the
// group the same way [bead #13]. (pg-connector's own
// fan-outs used to dispatch serially, so a hung backend also delayed every
// backend queued behind it; they now run their calls in parallel, so it
// costs only its own deadline, bead pg2-55k6y, INV-FANOUT-1.)
// Folded stderr is capped via TruncateForFold, so a runaway or unexpectedly
// verbose backend binary cannot inflate the returned error without bound
// [bead #26].
func runInvoke(ctx context.Context, run cmdrun.Runner, t Target, req Request) ([]byte, error) {
	if len(t.Command) == 0 || t.Command[0] == "" {
		return nil, errors.New("scriptout: empty backend binary name")
	}
	binary := t.Name
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("scriptout: marshal request: %w", err)
	}

	timeout := execTimeoutFor(req.Op, req.Config)
	start := time.Now()
	//cmdrun:config pg-connector-registry registry-declared backend commands are supplied by the connector config, not by code
	r := run(ctx, cmdrun.Call{
		Name:         t.Command[0],
		Args:         t.Command[1:],
		Stdin:        payload,
		Timeout:      timeout,
		WaitDelay:    DefaultWaitDelay,
		OwnProcGroup: true,
		TermGrace:    DefaultTermGrace,
	})
	runErr := ResultErr(r)
	elapsed := time.Since(start)

	out := r.Stdout
	if len(out) == 0 {
		if runErr != nil {
			// Name the call and how long it ran: a bare "signal: killed" is
			// exactly what the umbrella's own deadline kill used to leave
			// the caller with, indistinguishable between ops and between a
			// 35s stall and an instant crash [bead pg2-5dyz2].
			detail := callDetail(r, req, timeout, elapsed)
			if len(r.Stderr) > 0 {
				return nil, fmt.Errorf("scriptout: %s: %s: %w (stderr: %s)",
					binary, detail, runErr, TruncateForFold(r.Stderr))
			}
			return nil, fmt.Errorf("scriptout: %s: %s: %w", binary, detail, runErr)
		}
		return nil, fmt.Errorf("scriptout: %s: no response on stdout", binary)
	}
	return out, nil
}

// ResultErr (exported for the backends' own runners) renders a failed Result as the error cmd.Run used to return:
// the start error itself, "signal: killed" for a child ended by a signal or
// by its context, or "exit status N". It is nil for a child that exited 0
// with its context intact.
func ResultErr(r cmdrun.Result) error {
	switch {
	case r.StartErr != nil:
		return r.StartErr
	case r.CtxErr != nil, r.TimedOut, r.Signal == "killed":
		return errors.New("signal: killed")
	case r.Signal != "":
		return errors.New("signal: terminated by a signal")
	case r.Code != 0:
		return &ExitStatusError{Code: r.Code}
	}
	return nil
}

// ExitStatusError is the error ResultErr returns for a child that exited
// non-zero ("exit status N"), so a caller can read the code with errors.As.
type ExitStatusError struct{ Code int }

func (e *ExitStatusError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// callDetail describes a failed backend exec for its error message: the op,
// how long the exec ran, and — when the call's context ended it — whether the
// umbrella's deadline expired (with the limit and a summary of the request's
// args, the only "argv" the backend process itself has) or the caller
// canceled [bead pg2-5dyz2].
func callDetail(r cmdrun.Result, req Request, timeout, elapsed time.Duration) string {
	detail := fmt.Sprintf("op=%s elapsed=%s", req.Op, elapsed.Round(time.Millisecond))
	switch {
	case r.TimedOut || errors.Is(r.CtxErr, context.DeadlineExceeded):
		detail += fmt.Sprintf(" (umbrella deadline %s exceeded; backend killed) args=%s",
			timeout, SummarizeArgs(req.Args))
	case errors.Is(r.CtxErr, context.Canceled):
		detail += " (canceled by caller) args=" + SummarizeArgs(req.Args)
	}
	return detail
}

// Invoke runs binary with a request for op+args on stdin, decodes the
// response envelope, and returns it. On a wire-level error response, the
// returned error wraps the matching Err* sentinel via errors.Is so callers
// don't need to substring-match. Opaque to which capability is being
// called — matches the shape of the retired PR tool's existing invoke() helper.
//
// WARNING: Invoke execs the BARE binary name and knows nothing of a
// registered instance's argv. The umbrella (cmd/pg-connector) MUST NOT call
// it: go through Registry.Invoke (InvokeTarget) so a {name, command}
// registration runs with its command arguments. A source-scan test
// (TestUmbrellaNeverCallsBareScriptoutWrappers) enforces this.
//
// config is copied verbatim onto the outgoing Request's own Config member
// (bead pg2-2j5ac.28.1, design: "the umbrella copies a registered
// backend's backends.<binary> config block VERBATIM into every request to
// that backend") — nil for a backend with no registered config block,
// which every existing caller built before this parameter existed passes
// unchanged, so this widening is source-compatible in spirit (every call
// site was updated to pass its own resolved config; none silently changed
// meaning by omission).
func Invoke(ctx context.Context, binary, op string, args any, config json.RawMessage) (*Response, error) {
	return InvokeTarget(ctx, Target{Name: binary, Command: []string{binary}}, op, args, config)
}

// Target identifies one backend process. Name is the registry identity (it
// labels errors and is what the umbrella keys sources, config, cache and
// ledger on); Command is the argv: Command[0] the binary, Command[1:] its
// arguments. A plain-string registration is Target{Name: n, Command: {n}}
// (bead pg2-91y12, ADR 0062 amendment).
type Target struct {
	Name    string
	Command []string
}

// InvokeTarget is Invoke for a registered instance: it execs t.Command[0]
// with t.Command[1:] as arguments (nothing appended; the JSON request still
// goes on stdin) and labels every error with t.Name.
func InvokeTarget(ctx context.Context, t Target, op string, args any, config json.RawMessage) (*Response, error) {
	return ExecInvoker{}.Invoke(ctx, t, op, args, config)
}

// Invoker runs one op against one registered backend target. The umbrella
// holds one and gets it from its composition root, so a verb can be driven
// in process by a test double instead of a spawned script. ExecInvoker is
// the production implementation (it is what InvokeTarget and
// InvokeCapabilitiesTarget use).
type Invoker interface {
	// Invoke runs op with args and config against t and returns the decoded
	// envelope, with the same error contract as InvokeTarget.
	Invoke(ctx context.Context, t Target, op string, args any, config json.RawMessage) (*Response, error)
	// InvokeCapabilities runs the capabilities op against t, with the same
	// contract as InvokeCapabilitiesTarget.
	InvokeCapabilities(ctx context.Context, t Target) (*CapabilitiesResponse, error)
}

// ExecInvoker is the Invoker that execs the backend binary. Run is the
// process-spawn seam: nil means cmdrun.Exec (own process group, SIGTERM
// grace before SIGKILL, per-call Timeout), so a cancelled or timed-out call
// ends the backend's whole process tree. A test may set Run to an in-process
// double; the value carries its runner, so nothing is shared between two
// invokers.
type ExecInvoker struct {
	Run cmdrun.Runner
}

func (e ExecInvoker) runner() cmdrun.Runner {
	if e.Run == nil {
		return cmdrun.Exec
	}
	return e.Run
}

// Invoke implements Invoker; see InvokeTarget.
func (e ExecInvoker) Invoke(ctx context.Context, t Target, op string, args any, config json.RawMessage) (*Response, error) {
	binary := t.Name
	var rawArgs json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("scriptout: marshal args for op %q: %w", op, err)
		}
		rawArgs = b
	}

	out, err := runInvoke(ctx, e.runner(), t, Request{Op: op, Args: rawArgs, Config: config})
	if err != nil {
		return nil, err
	}

	var resp Response
	if err := json.Unmarshal(out, &resp); err != nil {
		if len(out) > 0 {
			return nil, fmt.Errorf("scriptout: %s: invalid JSON response: %w (stdout=%q)", binary, err, TruncateForFold(out))
		}
		return nil, fmt.Errorf("scriptout: %s: invalid JSON response: %w", binary, err)
	}
	if resp.Error != nil {
		return &resp, WrapErrorReason(sentinelForCode(resp.Error.Code), fmt.Sprintf("%s: %s", binary, resp.Error.Message), resp.Error.Reason)
	}
	// A protocolVersion mismatch is checked before anything else on the
	// success path: the umbrella (this process) and binary are each built
	// from a separate, independently-versioned/deployed nix derivation
	// (INV-VER-1), so skew between them is the ordinary case, not an
	// edge case. Every well-formed response carries the wire envelope's
	// own protocolVersion; a binary built from a commit whose envelope
	// shape has since changed reports that here even though its Result
	// otherwise looks well-formed — trusting Result under a mismatched
	// envelope version would be trusting a shape this process cannot
	// actually verify.
	if resp.ProtocolVersion != ProtocolVersion {
		return nil, WrapError(ErrVersionMismatch, fmt.Sprintf(
			"%s: protocolVersion %d != %d", binary, resp.ProtocolVersion, ProtocolVersion,
		))
	}
	if len(resp.Result) == 0 {
		// Neither result nor error is set: the backend produced a
		// well-formed-looking envelope that answers nothing at all. This
		// is a protocol violation, not success — an explicit no-payload
		// success MUST send "result":null (a present-but-null field,
		// which decodes to a non-empty RawMessage), not omit result
		// entirely [bug A7]. Returning a nil *Response here matches this
		// package's existing convention (see the invalid-JSON branches
		// above): a nil resp is a CLI-level failure before any
		// well-formed wire response was produced.
		return nil, fmt.Errorf("scriptout: %s: protocol violation: response has neither result nor error", binary)
	}
	return &resp, nil
}

// capabilitiesWireShape is InvokeCapabilities' own unmarshal target: the
// bespoke CapabilitiesResponse fields plus an Error field, so a single
// decode can tell an error envelope apart from a real capabilities
// response. A backend that fails the capabilities op (unknown_op, or any
// handler error) still speaks the ordinary Response{Error: ...} envelope
// via serve.go's writeErrorResponse — CapabilitiesResponse's bespoke
// top-level shape is written only on success. Without this check, an
// error envelope has no "protocolVersion"/"schemaVersions"/"ops" fields
// CapabilitiesResponse recognizes, so it silently decoded as a
// zero-value success [bug A6].
type capabilitiesWireShape struct {
	CapabilitiesResponse
	Error *Error `json:"error,omitempty"`
}

// InvokeCapabilities runs the capabilities op against binary and decodes
// its bespoke CapabilitiesResponse shape (see CapabilitiesResponse) — the
// one op whose response Invoke's normal Response envelope cannot decode.
// It checks for an error envelope first (see capabilitiesWireShape) so a
// failed capabilities call surfaces as an error instead of a zero-value
// success [bug A6].
//
// WARNING: like Invoke, this execs the BARE binary name. The umbrella MUST use
// Registry.InvokeCapabilities (InvokeCapabilitiesTarget) instead; a bare
// probe of an instance fails and cacheEnabled then fails OPEN.
func InvokeCapabilities(ctx context.Context, binary string) (*CapabilitiesResponse, error) {
	return InvokeCapabilitiesTarget(ctx, Target{Name: binary, Command: []string{binary}})
}

// InvokeCapabilitiesTarget is InvokeCapabilities for a registered instance
// (see Target): the capability probe runs the same argv as every other op,
// so an instance whose flag selects its data source answers for that source.
func InvokeCapabilitiesTarget(ctx context.Context, t Target) (*CapabilitiesResponse, error) {
	return ExecInvoker{}.InvokeCapabilities(ctx, t)
}

// InvokeCapabilities implements Invoker; see InvokeCapabilitiesTarget.
func (e ExecInvoker) InvokeCapabilities(ctx context.Context, t Target) (*CapabilitiesResponse, error) {
	binary := t.Name
	out, err := runInvoke(ctx, e.runner(), t, Request{Op: OpCapabilities})
	if err != nil {
		return nil, err
	}
	var wire capabilitiesWireShape
	if err := json.Unmarshal(out, &wire); err != nil {
		return nil, fmt.Errorf("scriptout: %s: invalid capabilities response: %w (stdout=%q)", binary, err, TruncateForFold(out))
	}
	if wire.Error != nil {
		return nil, WrapErrorReason(sentinelForCode(wire.Error.Code), fmt.Sprintf("%s: %s", binary, wire.Error.Message), wire.Error.Reason)
	}
	resp := wire.CapabilitiesResponse
	// Same protocolVersion check Invoke applies to every other op's
	// success path (see its own comment) — capabilities is not exempt
	// just because its shape is bespoke. Per-capability schemaVersion
	// skew (the other half of INV-VER-1's mechanism) is deliberately NOT
	// checked here: this package is capability-agnostic by design (see
	// this file's package doc comment) and has no notion of which
	// schema-bearing capabilities exist or what their current versions
	// are — that comparison is cmd/pg-connector's job against resp's own
	// SchemaVersions map (see config_validate.go), the one caller that
	// actually knows both sides.
	if resp.ProtocolVersion != ProtocolVersion {
		return nil, WrapError(ErrVersionMismatch, fmt.Sprintf(
			"%s: protocolVersion %d != %d", binary, resp.ProtocolVersion, ProtocolVersion,
		))
	}
	return &resp, nil
}
