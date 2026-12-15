// runner.go: the bd-CLI exec seam. Re-homed from
// the retired PR tool's pkg/beads/runner.go's Runner/CLIRunner (NewCLIRunner) —
// the concrete precedent this packet's bead cites for a bd-CLI-wrapper
// carry-over — with no behavior change: still shell out to `bd`, still
// return stdout plus a wrapped error (with a trimmed stderr tail) on
// failure. This backend's own bd.go/backend.go build on top of it
// rather than importing the retired PR tool, which packages/pg-connector's go.mod
// does not depend on at all (layout_convention_test.go).
//
// Workspace resolution is NOT part of that carry-over and was revisited by
// bead pg2-1q9c0 (design review finding A9): the original binding decision
// here was to resolve bd's workspace the same way a human `bd` invocation
// would (cwd auto-discovery), reasoning that "bd itself already owns that
// discovery logic." That is wrong for a backend exec'd by the pg-connector
// umbrella: the umbrella inherits the CALLER's cwd (an ambient property of
// whoever/wherever invoked pg-connector), not a human deliberately sitting
// in a chosen repo, and this workspace's own recorded bd hazard is exactly
// that bd resolves to whichever tracker the cwd happens to land in. A
// caller running pg-connector from inside a different repo's cwd would
// silently create/mutate an issue in THAT repo's tracker while believing
// it addressed this one, with nothing in the response to reveal it. See
// ResolveWorkspaceDir below for the corrected binding decision.
package internal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/budget"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/eventlog"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdrun"
)

// Runner shells out to `bd`. Production code uses CLIRunner; tests inject a
// fake runner that returns canned output without spawning a process —
// mirrors the retired PR tool's pkg/beads.Runner's identical seam.
type Runner interface {
	// Run invokes `bd args...` and returns stdout. On failure, the returned
	// error wraps the underlying exec error and includes a trimmed stderr
	// tail so callers can surface useful messages. Unlike a typical Go exec
	// wrapper, Run's stdout return value is meaningful EVEN when err != nil:
	// bd's own `--json` flag writes a well-formed JSON error envelope to
	// stdout on many failure paths (not_found chief among them) while also
	// exiting non-zero, so a caller that only checked err would discard a
	// structured error body it could otherwise classify.
	//
	// Run resolves an explicit bd workspace directory before ever invoking
	// `bd` (see ResolveWorkspaceDir) and passes it via bd's own `-C` flag —
	// the workspace bd resolves to is never left to the exec'd process's
	// ambient/inherited cwd. If no workspace can be resolved, Run returns
	// ErrWorkspaceNotConfigured without spawning `bd` at all.
	Run(ctx context.Context, args ...string) (stdout string, err error)

	// Workspace reports the same directory Run would pass via `-C` for its
	// next call (or the same resolution error Run would itself return) —
	// without invoking bd. Backend uses this to echo the tracker a
	// successful call actually hit back into schema.Issue.Tracker [bead:
	// pg2-1q9c0, AC2].
	Workspace() (dir string, err error)
}

// EnvWorkspaceDir is the env var this backend checks first when resolving
// bd's workspace directory — a dedicated, backend-scoped override in the
// same env-var-driven-config style as pg-connector's own $PG_PR_CONFIG
// (cmd/pg-connector/registry.go). It is the second source: the binary's
// --beads-dir DIR flag (cmd/pg-connector-issue-beads/args.go) beats it, so
// one binary registered twice as {name, command} instances serves one
// tracker each (bead pg2-91y12, ADR 0062 amendment); this var stays the
// fallback for a single plain-string registration.
const EnvWorkspaceDir = "PG_CONNECTOR_ISSUE_BEADS_DIR"

// EnvActor is the env var naming this backend's own bd actor identity (bead
// pg2-lhi3b). When set (else bd's own $BEADS_ACTOR), every bd invocation this
// backend makes carries `--actor <value>`, so its writes are attributed to the
// agent/daemon that launched it rather than to git user.name (the operator).
// The launching daemon or session MUST export it with a per-process identity
// (e.g. its session id); this package deliberately has no default.
const EnvActor = "PG_CONNECTOR_ISSUE_BEADS_ACTOR"

// envBeadsActor is bd's OWN actor env var, honored as the second source.
const envBeadsActor = "BEADS_ACTOR"

// envBeadsDir is bd's OWN native workspace override — confirmed present in
// the real bd v1.2.2 binary ("BEADS_DIR is set: %s" / "BEADS_DIR takes
// precedence over contributor routing", read directly from its embedded
// strings, not assumed) — checked second so an operator who has already
// pinned bd globally via $BEADS_DIR does not also have to configure this
// backend separately.
const envBeadsDir = "BEADS_DIR"

// envBDJSONEnvelope is the flag this backend's own bd.go/decodeBDEnvelope
// strictly requires: unlike the sibling bd-shelling clients in this repo
// (packages/pg-router-handlers/internal/beads and
// the retired PR tool's pkg/beads, both deliberately tolerant of the legacy bare
// array/object shape too), decodeBDEnvelope here has NO bare-shape
// fallback — a bare `bd --json` response fails to unmarshal into its
// {"data":...} envelope struct outright. Bead pg2-8o2cg: this backend is
// exec'd several process layers under a ZR LaunchAgent
// (com.phillipg.pg-router-daemon -> pg-router -> pg-router-source-pg-connector
// -> pg-connector -> this binary), whose environment never carries
// BD_JSON_ENVELOPE=1 (that var is exported only via home-manager's
// interactive-shell hm-session-vars.sh — see home/programs/beads's own
// "Stopgap until BD_JSON_ENVELOPE becomes the bd default" comment) — so
// relying on the ambient/inherited environment for it is the confirmed,
// reproduced root cause. Pin it explicitly instead, mirroring
// packages/pb/internal/bd.bdEnv()'s identical "pin the envelope rather
// than rely on ambient" rationale for the exact same flag.
const envBDJSONEnvelope = "BD_JSON_ENVELOPE=1"

// withBDJSONEnvelope returns base with envBDJSONEnvelope set exactly
// once: any pre-existing BD_JSON_ENVELOPE=... entry is dropped first, not
// merely appended after, so the exec'd bd process can never see two
// conflicting entries whose effective value would otherwise depend on
// getenv's own first-match-wins scan order.
func withBDJSONEnvelope(base []string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(kv, "BD_JSON_ENVELOPE=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, envBDJSONEnvelope)
}

// ErrWorkspaceNotConfigured is returned when neither EnvWorkspaceDir nor
// bd's own $BEADS_DIR is set. Refusing outright here — rather than falling
// back to the exec'd process's inherited cwd, the actual defect bead
// pg2-1q9c0 (design finding A9) reports — is deliberate: a caller whose
// cwd happens to land in an unrelated tracker must get a clear,
// classifiable error (surfaced by Backend as scriptout.ErrUnavailable),
// not a wrong-bead mutation with no sign anything went wrong.
var ErrWorkspaceNotConfigured = errors.New(
	"issue-beads: bd workspace not configured; set $" + EnvWorkspaceDir +
		" (or bd's own $" + envBeadsDir + ") to an absolute path so this backend's effective tracker does not depend on the caller's cwd (or pass --beads-dir)",
)

// ResolveWorkspaceDir resolves the directory every bd invocation is pinned
// to via `-C`, using getenv (production passes os.Getenv; tests inject a
// fixed lookup so resolution never depends on this process's real
// environment). EnvWorkspaceDir wins when both are set.
func ResolveWorkspaceDir(getenv func(string) string) (string, error) {
	if dir := strings.TrimSpace(getenv(EnvWorkspaceDir)); dir != "" {
		return dir, nil
	}
	if dir := strings.TrimSpace(getenv(envBeadsDir)); dir != "" {
		return dir, nil
	}
	return "", ErrWorkspaceNotConfigured
}

// ErrActorNotConfigured is returned, without spawning `bd`, when an invocation
// would CLAIM a bead (`--claim`, `--status in_progress`, or a non-empty
// `--assignee`) and no actor identity is configured. bd then resolves the
// actor as git user.name, i.e. the operator, and a claim in the operator's
// name that is never released strands the bead (pg2-w2jlm / pg2-lhi3b).
// Non-claiming writes and reads are unaffected and run without an actor.
var ErrActorNotConfigured = errors.New(
	"issue-beads: refusing to claim a bead without an actor; set $" + EnvActor +
		" (or bd's own $" + envBeadsActor + ") to this agent's identity so the claim is not recorded in the operator's name",
)

// isClaim reports whether args (up to the "--" terminator, after which
// everything is a literal positional) claim a bead: `--claim`,
// `--status in_progress`, or a non-empty `--assignee`. An empty assignee is a
// release, not a claim. A `list` invocation is a read and is never a claim,
// whatever filters it carries (`list --status in_progress` selects beads, it
// does not claim one).
func isClaim(args []string) bool {
	if len(args) > 0 && args[0] == "list" {
		return false
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		switch {
		case a == "--":
			return false
		case a == "--claim":
			return true
		case (a == "--status" || a == "-s") && next == "in_progress":
			return true
		case a == "--status=in_progress":
			return true
		case a == "--assignee" && next != "":
			return true
		case strings.HasPrefix(a, "--assignee=") && a != "--assignee=":
			return true
		}
	}
	return false
}

// hasActorArg reports whether args (up to the "--" terminator) already carry
// an explicit --actor.
func hasActorArg(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--actor" || strings.HasPrefix(a, "--actor=") {
			return true
		}
	}
	return false
}

// CLIRunner is the default Runner. It invokes the `bd` binary from PATH.
type CLIRunner struct {
	// Dir pins the directory Run passes to bd via `-C` (and also sets as
	// the child process's cwd, belt-and-suspenders). Optional — tests set
	// this directly to a disposable per-test workspace; when empty (the
	// production default, via NewCLIRunner), Run/Workspace resolve it
	// themselves via ResolveWorkspaceDir on every call rather than
	// defaulting to the inherited cwd.
	Dir string
	// Env overrides the env block for the exec'd `bd` process. If nil (the
	// production default via NewCLIRunner), command() below uses the
	// process env with BD_JSON_ENVELOPE=1 pinned on top (see
	// withBDJSONEnvelope; bead pg2-8o2cg) rather than the ambient
	// environment verbatim — a bare nil Env would otherwise leave whether
	// this backend's own bd calls parse at all up to whatever launchd/cron/
	// shell context happened to exec this process. Tests set this
	// explicitly to point a disposable per-test bd workspace without
	// leaking BEADS_DIR/WORKSPACE_ROOT from the outer environment; an
	// explicit Env is used exactly as given, with no envelope injection.
	Env []string
	// Getenv resolves EnvWorkspaceDir/BEADS_DIR when Dir is unset. Optional
	// — nil means os.Getenv. This is deliberately separate from Env (which
	// only affects the exec'd bd child's environment): Getenv controls what
	// THIS Runner reads to pick a workspace, independent of what it later
	// hands the child.
	Getenv func(string) string
	// Actor pins this runner's bd actor identity, overriding EnvActor /
	// $BEADS_ACTOR. Optional; tests and embedders set it directly.
	Actor string
	// Budget, when non-nil, caps this backend's own bd load (design 4.4): Run
	// takes a slot and a per-minute window entry before every bd execution,
	// hands the slot's file to the bd child, and reports budget.ErrDenied
	// (wrapped) when the budget denies the call after its bounded wait. Nil
	// means no budget, the behavior of every existing test.
	Budget *budget.Budget
}

// bdWriteVerbs are the bd verbs this backend runs that change a tracker; they
// may use the slots reserved for writes.
var bdWriteVerbs = map[string]bool{"create": true, "update": true, "close": true, "comment": true}

// isWriteVerb reports whether args (as Run received them, before withActor
// adds its --actor prefix) start a write: its first non-flag word is a write
// verb.
func isWriteVerb(args []string) bool {
	var words []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		words = append(words, a)
		if len(words) == 2 {
			break
		}
	}
	if len(words) == 0 {
		return false
	}
	// `bd dep add` and `bd dep remove` change a tracker; `bd dep list` does not.
	if words[0] == "dep" {
		return len(words) == 2 && (words[1] == "add" || words[1] == "remove") && !hasHelpFlag(args)
	}
	return bdWriteVerbs[words[0]]
}

// hasHelpFlag reports whether args ask for bd's help text, which writes nothing.
func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

// NewCLIRunner returns a CLIRunner using the process env. Dir is left
// unset so every call resolves the workspace explicitly via
// ResolveWorkspaceDir rather than inheriting whatever cwd this process
// happens to have been exec'd into.
func NewCLIRunner() *CLIRunner { return &CLIRunner{} }

// resolveDir returns r.Dir if set, else resolves it via
// ResolveWorkspaceDir using r.Getenv (os.Getenv when nil).
func (r *CLIRunner) resolveDir() (string, error) {
	if r.Dir != "" {
		return r.Dir, nil
	}
	getenv := r.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	return ResolveWorkspaceDir(getenv)
}

// resolveActor returns r.Actor, else $PG_CONNECTOR_ISSUE_BEADS_ACTOR, else
// $BEADS_ACTOR ("" when none is set), read via r.Getenv (os.Getenv when nil).
func (r *CLIRunner) resolveActor() string {
	if r.Actor != "" {
		return r.Actor
	}
	getenv := r.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if a := strings.TrimSpace(getenv(EnvActor)); a != "" {
		return a
	}
	return strings.TrimSpace(getenv(envBeadsActor))
}

// withActor returns the argv Run hands to bd: args prefixed with `--actor
// <actor>` when an identity is configured and the call names none of its own.
// It returns ErrActorNotConfigured when args claim a bead and no identity is
// available from the call or the configuration.
func (r *CLIRunner) withActor(args []string) ([]string, error) {
	if hasActorArg(args) {
		return args, nil
	}
	if actor := r.resolveActor(); actor != "" {
		return append([]string{"--actor", actor}, args...), nil
	}
	if isClaim(args) {
		return nil, ErrActorNotConfigured
	}
	return args, nil
}

// Workspace implements Runner.Workspace.
func (r *CLIRunner) Workspace() (string, error) {
	return r.resolveDir()
}

// call builds the cmdrun.Call Run below executes, split out (mirroring the
// sibling backends' own Call choke points) so a test can assert on Env,
// Timeout and the process group directly without spawning a real bd process.
// The call is bounded and runs bd in its own process group
// (scriptout.BoundChild); its environment is exact: r.Env as given, or the
// process env with BD_JSON_ENVELOPE=1 pinned on top.
func (r *CLIRunner) call(dir string, args []string) cmdrun.Call {
	env := r.Env
	if env == nil {
		// Do not leave Env unset: the child would inherit whatever ambient
		// environment this backend's own process happens to have (a
		// LaunchAgent's, in the reported case), which never carries
		// BD_JSON_ENVELOPE=1. Pin it explicitly on top of the real env.
		env = withBDJSONEnvelope(os.Environ())
	}
	return scriptout.BoundChild(cmdrun.Call{
		Name:    "bd",
		Args:    append([]string{"-C", dir}, args...),
		Dir:     dir,
		Env:     env,
		EnvMode: cmdrun.EnvExact,
		Timeout: scriptout.ChildTimeout,
	})
}

// Run shells out to `bd`, explicitly pinned via `-C` to a resolved
// workspace directory (see resolveDir) rather than the exec'd process's
// ambient cwd.
func (r *CLIRunner) Run(ctx context.Context, args ...string) (string, error) {
	dir, err := r.resolveDir()
	if err != nil {
		return "", err
	}
	write := isWriteVerb(args)
	args, err = r.withActor(args)
	if err != nil {
		return "", err
	}
	var slot *budget.Slot
	if r.Budget != nil {
		acquireStart := time.Now()
		slot, err = r.Budget.Acquire(ctx, write)
		if err != nil {
			// A denied call waited the whole bound; its event carries that
			// wait and budget_denied, and no bd_calls (bd never ran).
			eventlog.RecordBudget(ctx, time.Since(acquireStart), errors.Is(err, budget.ErrDenied), false)
			return "", err
		}
		eventlog.RecordBudget(ctx, slot.Waited(), false, slot.FailedOpen())
		defer slot.Release()
	}
	fullArgs := append([]string{"-C", dir}, args...)
	if slot != nil {
		// bd inherits the slot's descriptor (no ExtraFiles on cmdrun.Call),
		// so the slot stays held until bd exits even if this process is
		// killed first. A failure leaves the slot releasable only by this
		// process, which is a degraded budget, not a reason to refuse bd.
		_ = slot.Inheritable()
	}
	start := time.Now()
	res := cmdrun.Exec(ctx, r.call(dir, args))
	err = scriptout.ResultErr(res)
	elapsed := time.Since(start)
	// Recorded on the in-flight call's event (a no-op without one), whether
	// bd succeeded or not: a killed call's slowest bd command is exactly
	// what the 2026-10-06 SIGKILL cluster could not be attributed to
	// [bead pg2-5dyz2].
	eventlog.RecordBDCall(ctx, append([]string{"bd"}, fullArgs...), elapsed)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The call's deadline killed this bd execution (a bd that merely
		// exited non-zero within the deadline does not count).
		eventlog.RecordBDTimeout(ctx)
	}
	if err != nil {
		if res.StartErr == nil {
			// Capped [bead pg2-332z8 #26]: see scriptout.TruncateForFold.
			// The elapsed time rides along so a kill at the call's deadline
			// reads "(after 25.001s): signal: killed" instead of a bare
			// "signal: killed" [bead pg2-5dyz2].
			return string(res.Stdout), fmt.Errorf("bd %s (after %s): %w: %s",
				strings.Join(fullArgs, " "), elapsed.Round(time.Millisecond), err, scriptout.TruncateForFold(res.Stderr))
		}
		return string(res.Stdout), fmt.Errorf("bd %s (after %s): %w (is bd on PATH?)",
			strings.Join(fullArgs, " "), elapsed.Round(time.Millisecond), err)
	}
	return string(res.Stdout), nil
}
