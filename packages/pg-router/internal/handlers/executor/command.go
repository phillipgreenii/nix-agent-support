package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/phillipgreenii/pg-failsig"
	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/prompt"
	"github.com/phillipgreenii/pg-router/internal/handlers/query"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
	"github.com/phillipgreenii/pg-router/internal/handlers/sessionlock"
	"github.com/phillipgreenii/pg-router/procenv"
)

// ErrBusy is the sentinel a command role's exit code 9 maps to (Task 2.3,
// pg2-84o3m.22): commandRun.run classifies an *exec.ExitError with
// ExitCode()==9 and wraps it into the error returned through
// Executor.Dispatch, so errors.Is on that error resolves to this sentinel
// through the existing %w chain — no production interface change.
// internal/wire's BusyDeclineFor maps it to the
// wire's pre-accept busy decline (participant.ExitBusy, reason command-busy,
// bead pg2-358u3) and the core's roleListener.Offer turns that into
// eventqueue.DeclineBusy: a graceful "not right now" PRE-ACCEPT decline
// (INV-CONC-1), never a delivery failure. The returned error carries no
// stderr tail (that suffix is for failures only).
var ErrBusy = errors.New("executor: command exited busy (exit code 9)")

// busyExitCode is the command role's operator-facing "I am busy, retry me"
// signal (perf-F2 in the review digest independently proposes the core reply
// exit 9 on its OWN accept semaphore — the same code, the same meaning).
const busyExitCode = 9

type commandExecutor struct{}

func (commandExecutor) Dispatch(ctx context.Context, d DispatchContext, deps Deps) (participant.Report, error) {
	r := &commandRun{deps: deps}
	out, err := r.run(ctx, d)
	if err != nil {
		return participant.Report{}, err
	}
	return resultFromStdout(out), nil
}

// resultFromStdout is the command role's action-report contract (bead
// pg2-4ye8pn). A command that decided and wrote work MAY report it by making
// the LAST non-empty line of its stdout one single-line JSON object
// {"actions":[{"verb":"<verb>","refs":[{"type":"bead","id":"<id>"}]}]}. Those
// verbs and refs become Result.Actions, which the handler JSON-encodes into the
// reply outcome the router relays to its log row (participant.FromOutcome); an
// action with no refs is logged against the dispatched item. Any other stdout
// (plain text, no trailing JSON, JSON without an "actions" array, an empty
// verb) reports no actions, exactly as before, so a role that prints nothing
// special is unchanged. The core never branches on a verb.
func resultFromStdout(out []byte) participant.Report {
	lines := strings.Split(strings.TrimRight(string(out), " \t\r\n"), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if !strings.HasPrefix(last, "{") {
		return participant.Report{}
	}
	var wire struct {
		Actions []struct {
			Verb string `json:"verb"`
			Refs []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"refs"`
		} `json:"actions"`
		Calls json.RawMessage `json:"calls"`
	}
	if json.Unmarshal([]byte(last), &wire) != nil {
		return participant.Report{}
	}
	var res participant.Report
	res.Calls, res.CallRejects = parseCalls(wire.Calls)
	for _, a := range wire.Actions {
		if a.Verb == "" {
			continue
		}
		act := participant.Action{Verb: participant.Verb(a.Verb)}
		for _, ref := range a.Refs {
			act.Refs = append(act.Refs, participant.Ref{Type: ref.Type, ID: ref.ID})
		}
		res.Actions = append(res.Actions, act)
	}
	return res
}

// parseCalls reads the optional "calls" array of the action-report object
// (DEC-OBS-16) into validated participant.Calls plus the number of entries it
// dropped. Entries with the same (site, callee, reason) are summed. An entry is
// dropped and counted when it is not an object, lacks a site, callee or reason,
// has a site or callee outside the label patterns, or has an n that is not an
// integer of at least 1. An unknown reason becomes "other". Past
// participant.MaxCallPairs distinct (site, callee) pairs, further new pairs are
// reported under site and callee "overflow". A calls value that is not an array
// counts as one rejected entry.
func parseCalls(raw json.RawMessage) ([]participant.Call, int) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, 0
	}
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil, 1
	}
	type key struct{ site, callee, reason string }
	var (
		calls   []participant.Call
		index   = map[key]int{}
		pairs   = map[[2]string]bool{}
		rejects int
	)
	for _, e := range entries {
		var c struct {
			Site   string      `json:"site"`
			Callee string      `json:"callee"`
			Reason string      `json:"reason"`
			N      json.Number `json:"n"`
		}
		if json.Unmarshal(e, &c) != nil || c.Reason == "" ||
			!participant.ValidCallSite(c.Site) || !participant.ValidCallCallee(c.Callee) {
			rejects++
			continue
		}
		n, err := c.N.Int64()
		if err != nil || n < 1 {
			rejects++
			continue
		}
		site, callee := c.Site, c.Callee
		pair := [2]string{site, callee}
		if !pairs[pair] {
			if len(pairs) >= participant.MaxCallPairs {
				site, callee = participant.CallOverflow, participant.CallOverflow
			} else {
				pairs[pair] = true
			}
		}
		k := key{site, callee, participant.CallReasonLabel(c.Reason)}
		if i, ok := index[k]; ok {
			calls[i].N += n
			continue
		}
		index[k] = len(calls)
		calls = append(calls, participant.Call{Site: k.site, Callee: k.callee, Reason: k.reason, N: n})
	}
	return calls, rejects
}

type commandRun struct{ deps Deps }

// baseEnvExtras are the participant markers a strict base env keeps, by exact
// name (design section 4): run-role and the handler's own launch set them.
var baseEnvExtras = []string{"BEADS_ACTOR", "BEADS_DIR", "WORKSPACE_ROOT", "PG_ROUTER_TEST_MODE"}

// commandPayloadEnv builds the environment a command role's payload starts
// with: procenv.BaseEnv over the handler's environment (the minimal base env
// plus baseEnvExtras where set) plus the three PG_ROUTER_* item-context
// entries, and baseNames is the sorted list of the variable names in env. The
// handler's ambient environment never reaches the payload.
func commandPayloadEnv(r roles.Role, it item.Item, eventID, dispatchID string) (env []string, baseNames []string) {
	itemCtx := itemContextEnv(r.Name, it, eventID, dispatchID)
	keys := make([]string, 0, len(itemCtx))
	for k := range itemCtx {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var itemEnv []string
	for _, k := range keys {
		itemEnv = append(itemEnv, k+"="+itemCtx[k])
	}
	env = append(procenv.BaseEnv(os.Environ(), baseEnvExtras), itemEnv...)
	baseNames = make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		baseNames = append(baseNames, name)
	}
	sort.Strings(baseNames)
	return env, baseNames
}

// run dispatches a command role: render its argv, run it once in its own
// process group with the payload env, success iff exit 0. No ccpool/watchdog.
// (No built-in command role exists; this path is exercised by explicit config.)
func (r *commandRun) run(ctx context.Context, d DispatchContext) ([]byte, error) {
	argv, err := r.renderArgv(d.Role.Command.Argv, d)
	if err != nil {
		return nil, fmt.Errorf("command role %q: render argv: %w", d.Role.Name, err)
	}
	// env is the payload env, baseNames the base env's variable names;
	// dispatch_start records the argv and the names,
	// never an env value.
	env, baseNames := commandPayloadEnv(d.Role, d.Item, d.EventID, d.DispatchID)
	// dispatch_start is per ACCEPTED dispatch and is written BEFORE the payload
	// starts, so a payload that hangs or is killed still has its record (ruling
	// 33). A busy exit 9 is only known after the command ran: it is a decline, and
	// leaves dispatch_start followed by the cmd layer's dispatch_decline.
	// The per-(role, event) lock is taken before dispatch_start: a redelivery that
	// finds an earlier run of the same event alive is a decline, not a dispatch
	// (INV-CMA-11).
	lock, lockErr := r.lockEvent(d)
	if lockErr != nil {
		return nil, lockErr
	}
	// Release, not Unlock: the payload group holds an inherited copy of the lock
	// descriptor, which must keep the lock if the group outlives this call.
	defer lock.Release()
	r.emitCommandStart(d, argv, baseNames)
	out, err := r.runPayload(ctx, argv, env, lock)
	if err == nil {
		emitDispatchEnd(r.deps.Log, d, "", OutcomeCompleted)
		return out, nil
	}
	if code, _, ok := query.ExitDetail(err); ok && code == busyExitCode {
		return nil, fmt.Errorf("command role %q item %s: %w: %w", d.Role.Name, d.Item.ID, ErrBusy, err)
	}
	// Exactly one outcome record follows dispatch_start (the decline above has the
	// cmd layer's own): a cancelled context is dispatch_end "interrupted", every
	// other failure the dispatch_result failure record of INV-CCH-9.
	if ctx.Err() != nil {
		emitDispatchEnd(r.deps.Log, d, "", OutcomeInterrupted)
	} else {
		emitDispatchFailed(r.deps.Log, d, "", "", commandFailureText(err))
	}
	return nil, fmt.Errorf("command role %q item %s: %w%s", d.Role.Name, d.Item.ID, err, stderrSuffix(err))
}

// commandFailureText is the text a failed command payload is classified from
// (INV-CCH-9): the stderr the command wrote, else the error that stopped it.
func commandFailureText(err error) string {
	if _, stderr, ok := query.ExitDetail(err); ok && len(stderr) > 0 {
		return string(stderr)
	}
	return err.Error()
}

// eventLockKey is the lock key of one (role, event id) pair: a fixed-width hash,
// so no pair can collide through the lock file name's character mapping.
func eventLockKey(role, eventID string) string {
	sum := sha256.Sum256([]byte(role + "\x00" + eventID))
	return "command--" + hex.EncodeToString(sum[:16])
}

// lockEvent takes the Idempotent Consumer lock of this dispatch's (role, event):
// a non-blocking exclusive flock under Deps.LockDir, held for the payload's
// lifetime. A redelivery of an event whose earlier run is still alive (a payload
// the core abandoned when it stopped the adapter) finds it held and is declined
// as busy, ErrBusy, the same decline as a payload that exits 9. No LockDir or no
// event id (unit tests) means no lock. A lock that cannot be taken for any other
// reason fails the dispatch rather than risking a double run.
func (r *commandRun) lockEvent(d DispatchContext) (*sessionlock.Lock, error) {
	if r.deps.LockDir == "" || d.EventID == "" {
		return nil, nil
	}
	l, err := sessionlock.TryLock(r.deps.LockDir, eventLockKey(d.Role.Name, d.EventID))
	if errors.Is(err, sessionlock.ErrHeld) {
		return nil, fmt.Errorf("command role %q item %s: event %s already has a live run: %w", d.Role.Name, d.Item.ID, d.EventID, ErrBusy)
	}
	if err != nil {
		return nil, fmt.Errorf("command role %q item %s: event lock: %w", d.Role.Name, d.Item.ID, err)
	}
	return l, nil
}

// runPayload runs argv with env through the commander. A Commander that can
// take an environment (query.EnvCommander, the default OSCommander) runs it with
// exactly env, in its own process group; any other Commander (a test double)
// runs through Run.
func (r *commandRun) runPayload(ctx context.Context, argv, env []string, lock *sessionlock.Lock) ([]byte, error) {
	c := r.deps.commander()
	if fc, ok := c.(query.FileCommander); ok && lock.File() != nil {
		return fc.RunEnvFiles(ctx, argv, env, []*os.File{lock.File()})
	}
	if ec, ok := c.(query.EnvCommander); ok {
		return ec.RunEnv(ctx, argv, env)
	}
	return c.Run(ctx, argv)
}

// renderArgv interpolates each argv element through the prompt template engine, so a
// command role can reference {{.BeadID}} etc. An element with no template actions
// renders to itself.
func (r *commandRun) renderArgv(argv []string, d DispatchContext) ([]string, error) {
	pctx := prompt.Context{Item: d.Item, SelfLogin: r.deps.Cfg.SelfLogin, RepoRoot: r.deps.Cfg.RepoRoot}
	out := make([]string, 0, len(argv))
	for _, a := range argv {
		t, err := prompt.Parse("argv", a)
		if err != nil {
			return nil, err
		}
		s, err := prompt.Render(t, pctx)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// commandStderrTailMax bounds how many bytes of a failed command role's
// stderr reach the returned error (and so the dispatch WARN line and the
// dispatch_result event). exec.Cmd.Output already caps what it retains in
// memory (first and last 16 KiB), so this is the second, log-facing bound.
const commandStderrTailMax = 2048

// stderrSuffix renders the ": stderr tail: ..." suffix for a failed command
// role's error, or "" when err carries no captured stderr. It reads only the
// *exec.ExitError's own Stderr (populated by Output() because the Commander
// leaves cmd.Stderr nil), so a SUCCESSFUL run's stderr is never read, and
// stdout and the exit code are untouched. The tail is the LAST
// commandStderrTailMax bytes (the failure reason is conventionally written
// last), redacted with failsig.Redact before cutting, then collapsed to a
// single line.
func stderrSuffix(err error) string {
	_, stderr, ok := query.ExitDetail(err)
	if !ok {
		return ""
	}
	tail := stderrTail(stderr)
	if tail == "" {
		return ""
	}
	// The pg-wrap flox marker is what classifies the failure as flox-unavailable,
	// and the activation failure is written early (before the payload's own
	// output), so a long stderr can cut it out of the last-bytes tail. Keep the
	// marker line ahead of the tail whenever stderr carried it.
	if !strings.Contains(tail, FloxMarker) {
		if line := floxMarkerLine(stderr); line != "" {
			return ": stderr tail: " + line + " | " + tail
		}
	}
	return ": stderr tail: " + tail
}

// floxMarkerLine returns the first stderr line carrying FloxMarker, redacted and
// bounded like the tail, or "" when stderr has none.
func floxMarkerLine(stderr []byte) string {
	for _, l := range strings.Split(string(stderr), "\n") {
		if strings.Contains(l, FloxMarker) {
			return stderrTail([]byte(l))
		}
	}
	return ""
}

func stderrTail(stderr []byte) string {
	if len(stderr) == 0 {
		return ""
	}
	// Cut BEFORE redacting would risk splitting a credential in half, so
	// redact first; the redacted text is then cut to the byte bound.
	text := failsig.Redact(string(stderr))
	truncated := false
	if len(text) > commandStderrTailMax {
		text = text[len(text)-commandStderrTailMax:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
		truncated = true
	}
	lines := make([]string, 0, 8)
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(strings.Map(dropControl, l)); l != "" {
			lines = append(lines, l)
		}
	}
	out := strings.Join(lines, " | ")
	if out == "" {
		return ""
	}
	// Joining widens each newline to " | ", so re-apply the bound to the final text.
	if len(out) > commandStderrTailMax {
		out = out[len(out)-commandStderrTailMax:]
		for len(out) > 0 && !utf8.RuneStart(out[0]) {
			out = out[1:]
		}
		truncated = true
	}
	if truncated {
		out = "..." + out
	}
	return out
}

// dropControl removes control characters (ANSI escapes' ESC, CR, NUL, ...) so
// the tail stays a single printable line; tabs become spaces.
func dropControl(r rune) rune {
	switch {
	case r == '\t':
		return ' '
	case r < 0x20 || r == 0x7f:
		return -1
	}
	return r
}
