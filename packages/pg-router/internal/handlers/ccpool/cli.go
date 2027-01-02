package ccpool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/x/cmdrun"
)

// ErrCancelUnconfirmed is returned by Cancel when `ccpool cancel` exits 24
// (the interrupt could not be confirmed — the turn may still be running).
var ErrCancelUnconfirmed = errors.New("ccpool cancel unconfirmed")

// ErrCallTimeout is matched (errors.Is) by the error of a ccpool call the
// per-call timeout killed, so a caller can count timeouts without parsing text.
var ErrCallTimeout = errors.New("ccpool call timed out")

// ErrCallerDeadline is matched (errors.Is) by the error of a ccpool call cut
// short because the caller's own context ended (its deadline expired or it was
// cancelled) before the per-call timeout. It is not a ccpool hang, so callers
// must not count it as ErrCallTimeout.
var ErrCallerDeadline = errors.New("ccpool call cut by caller context")

// errPerCallTimeout is the cause of the per-call deadline, read back with
// context.Cause to tell it from a deadline inherited from the parent context.
var errPerCallTimeout = errors.New("per-call timeout")

// callTimeoutError keeps the original error text and adds ErrCallTimeout.
type callTimeoutError struct{ err error }

func (e *callTimeoutError) Error() string        { return e.err.Error() }
func (e *callTimeoutError) Unwrap() error        { return e.err }
func (e *callTimeoutError) Is(target error) bool { return target == ErrCallTimeout }

// exitCoder is satisfied by *exec.ExitError (and test fakes).
type exitCoder interface{ ExitCode() int }

// Per-call timeouts backstop ctx cancellation: even if the orchestrator never
// cancels, a wedged ccpool must not hang the pool forever (pg2-yy42).
const (
	// quickCallTimeout bounds the fast calls (list/reply/cancel/close/meta set).
	quickCallTimeout = 60 * time.Second
	// confirmCallSlack is the headroom added on top of a `--confirm-ingest`
	// window to bound the `ccpool reply` call that carries it, so the call
	// timeout always exceeds the confirm window. The call also does a cold
	// resume, a pre-delivery feed Mark and a post-window probe Mark (each
	// recorder query can take its own 30s deadline under load), so the slack
	// covers those plus delivery, letting a slow recorder end the call as exit
	// 9 (ingest unknown) instead of the handler killing it at the old 30s
	// margin.
	confirmCallSlack = 150 * time.Second
	// EnsureTimeout bounds `ccpool new`, which blocks until the session reaches
	// ready. ccpool's own wait default is 10m, so this sits comfortably above it
	// to avoid killing a legitimately-slow launch while still bounding a wedge.
	// Exported because the supervision lease's initial value must cover it
	// (DispatchMeta, INV-CCH-18).
	EnsureTimeout = 12 * time.Minute
)

// CLIRunner is the Phase-1 Runner: it shells out to the `ccpool` binary on PATH.
// run is injectable for tests (zero real processes), exactly like ccpool's
// tmux.Client. The launch-flag fields come from config and are emitted on
// `ccpool new` per the agreed contract (ccpool N2 — see pg2-7mnq.3).
type CLIRunner struct {
	Effort         string
	Model          string
	PermissionMode string // claude --permission-mode; emitted on `ccpool new` when non-empty
	AllowedTools   string // claude --allowed-tools allowlist; emitted on `ccpool new` when non-empty
	// ConfirmIngest is the post-delivery ingestion-guard window forwarded as
	// `ccpool reply --confirm-ingest` on the worker's initial fire-and-forget nudge
	// (ModeNoWait). >0 makes ccpool exit 25 when the model never starts a turn (a
	// dropped nudge); 0 keeps the old fire-and-forget behavior (pg2-yukh #1).
	ConfirmIngest time.Duration
	Autonomous    bool   // emits --autonomous on `ccpool new` when true (block AskUserQuestion)
	bin           string // ccpool binary name/path (resolved on PATH by execCmd)
	// PoolDir (bead pg2-mr0sl), when non-empty, overrides CCPOOL_POOL for
	// every `ccpool` subprocess call THIS runner makes — see
	// NewCLIRunnerForPool's own doc comment for the full rationale. "" (the
	// zero value, set by the plain NewCLIRunner constructor) makes no
	// override: the subprocess inherits this process's own environment
	// unchanged, exactly as before this bead. Exported (unlike `bin`) so a
	// caller holding a *CLIRunner (e.g. buildDeps' own test) can confirm
	// which pool it is scoped to.
	PoolDir string
	// DefaultPool (bead pg2-wqi3e), when true, REMOVES CCPOOL_POOL from the
	// environment of every `ccpool` subprocess call this runner makes, so ccpool
	// resolves its shared default (XDG) pool whatever pool this process itself
	// was launched against (pg-router core exports CCPOOL_POOL for the whole
	// handler process tree). Mutually exclusive with PoolDir (PoolDir wins).
	DefaultPool bool
	// Exec runs the ccpool process (nil = cmdrun.Exec). Tests inject a
	// cmdruntest.Fake here instead of putting a ccpool stub on PATH.
	Exec cmdrun.Runner
	// run executes `bin args...` under ctx and returns stdout and stderr in
	// SEPARATE buffers (so stderr noise can never corrupt `list --json` —
	// pg2-x6ef) plus the run error.
	run func(ctx context.Context, args []string) (stdout, stderr []byte, err error)
}

func NewCLIRunner(cfg config.Config) *CLIRunner {
	return newCLIRunner(cfg, "")
}

// NewCLIRunnerForPool builds a CLIRunner scoped to a specific ccpool pool
// directory (bead pg2-mr0sl): every subprocess call this runner makes
// (Capacity/Ensure/Send/Cancel/Close/List) overrides CCPOOL_POOL to poolDir,
// regardless of what this process's own inherited environment sets — so a
// single handler process can dispatch one role against its own dedicated
// pool while another role dispatched by the SAME process (or the same
// process's core-set CCPOOL_POOL, home/programs/pg-router's own
// daemon.handlerCcpoolPool/periodicDrain.handlerCcpoolPool) uses a different
// one. An empty poolDir behaves exactly like NewCLIRunner (no override).
func NewCLIRunnerForPool(cfg config.Config, poolDir string) *CLIRunner {
	return newCLIRunner(cfg, poolDir)
}

// NewCLIRunnerDefaultPool builds a CLIRunner scoped to ccpool's shared default
// (XDG) pool regardless of an inherited CCPOOL_POOL (bead pg2-wqi3e): every
// subprocess call runs with CCPOOL_POOL removed from its environment.
func NewCLIRunnerDefaultPool(cfg config.Config) *CLIRunner {
	c := newCLIRunner(cfg, "")
	c.DefaultPool = true
	return c
}

func newCLIRunner(cfg config.Config, poolDir string) *CLIRunner {
	c := &CLIRunner{Effort: cfg.Effort, Model: cfg.Model, PermissionMode: cfg.PermissionMode, AllowedTools: cfg.AllowedTools, ConfirmIngest: cfg.ConfirmIngest, Autonomous: cfg.Autonomous, bin: config.CCPoolCommand, PoolDir: poolDir}
	c.run = func(ctx context.Context, args []string) ([]byte, []byte, error) {
		return execCmdIn(ctx, c.Exec, c.bin, c.PoolDir, c.DefaultPool, args)
	}
	return c
}

// execCmd runs `bin args...` through x/cmdrun, capturing stdout and stderr
// separately (pg2-x6ef), so a cancelled or expired ctx actually
// kills the child rather than hanging the orchestrator/watchdog (pg2-yy42).
// poolDir, when non-empty, overrides CCPOOL_POOL in the child's environment
// (bead pg2-mr0sl) — cmd.Env is left nil (inherit os.Environ() unchanged,
// the pre-existing behavior) when poolDir is "".
func execCmd(ctx context.Context, bin, poolDir string, args []string) (stdout, stderr []byte, err error) {
	return execCmdIn(ctx, nil, bin, poolDir, false, args)
}

// execCmdIn is execCmd plus defaultPool (bead pg2-wqi3e): when true and poolDir
// is "", CCPOOL_POOL is stripped from the child's environment so ccpool uses
// its default pool.
func execCmdIn(ctx context.Context, run cmdrun.Runner, bin, poolDir string, defaultPool bool, args []string) (stdout, stderr []byte, err error) {
	call := cmdrun.Call{Name: bin, Args: args, Timeout: execBackstop}
	switch {
	case poolDir != "":
		call.Env = append(os.Environ(), "CCPOOL_POOL="+poolDir)
		call.EnvMode = cmdrun.EnvExact
	case defaultPool:
		call.EnvMode = cmdrun.EnvExact
		call.Env = []string{} // an empty env, not "inherit"
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "CCPOOL_POOL=") {
				call.Env = append(call.Env, kv)
			}
		}
	}
	if run == nil {
		run = cmdrun.Exec
	}
	res := run(ctx, call)
	switch {
	case res.StartErr != nil:
		err = res.StartErr
	case res.CtxErr != nil:
		err = res.CtxErr
	case res.Signal != "" || res.Code != 0:
		err = &cmdExitError{Code: res.Code, Signal: res.Signal}
	}
	return res.Stdout, res.Stderr, err
}

// execBackstop bounds one ccpool child when its caller's context has no
// deadline; every real call is bounded tighter by ccpool's per-call timeout.
const execBackstop = 2 * EnsureTimeout

// cmdExitError is the error a ccpool child that ran but did not succeed
// produces (the exit-status error exitCoder reads).
type cmdExitError struct {
	Code   int
	Signal string
}

func (e *cmdExitError) ExitCode() int { return e.Code }

func (e *cmdExitError) Error() string {
	if e.Signal != "" {
		return "signal: " + e.Signal
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

// ccpool runs a ccpool subcommand under a per-call timeout and returns stdout
// only; on failure the wrapped error carries the (trimmed) stderr for context.
func (c *CLIRunner) ccpool(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	tctx, cancel := context.WithTimeoutCause(ctx, timeout, errPerCallTimeout)
	defer cancel()
	stdout, stderr, err := c.run(tctx, args)
	if err == nil {
		return stdout, nil
	}
	// A wedged ccpool that blew the per-call timeout is the common operator
	// failure; name the timeout rather than leak a bare "context deadline
	// exceeded". Only the per-call deadline counts: a call cut by the caller's
	// own context is reported as such, not as a ccpool hang.
	if perr := ctx.Err(); perr != nil {
		return stdout, fmt.Errorf("ccpool %s cut short by the caller's context (%v) before the %s per-call timeout: %w",
			argSummary(args), perr, timeout, errors.Join(ErrCallerDeadline, perr))
	}
	if errors.Is(context.Cause(tctx), errPerCallTimeout) {
		return stdout, fmt.Errorf("ccpool %s timed out after %s: %w", argSummary(args), timeout, &callTimeoutError{err})
	}
	if se := bytes.TrimSpace(stderr); len(se) > 0 {
		return stdout, fmt.Errorf("ccpool %s: %w (%s)", argSummary(args), err, se)
	}
	return stdout, fmt.Errorf("ccpool %s: %w", argSummary(args), err)
}

// argSummary renders ccpool args for an error message, eliding long positionals
// (e.g. the full reply prompt, which is the entire skill markdown) so the real
// diagnostic isn't buried under thousands of characters. The value after --cwd
// is never elided.
func argSummary(args []string) string {
	const maxArg = 48
	parts := make([]string, len(args))
	for i, a := range args {
		// The --cwd value is a path, never a prompt: keep it whole so a failure
		// names the directory (a pool slot path is longer than maxArg).
		if len(a) > maxArg && (i == 0 || args[i-1] != "--cwd") {
			parts[i] = fmt.Sprintf("<%d bytes>", len(a))
		} else {
			parts[i] = a
		}
	}
	return strings.Join(parts, " ")
}

// Ensure: ccpool new <external_id> --cwd <cwd> [--name <name>] --env K=V… --meta K=V…
// --permission-mode <mode> [--allowed-tools <list>] --effort <effort> [--model <model>].
// The session is addressed by external_id; name is an optional display label
// (omitted when empty). env and meta keys are sorted for deterministic argv. meta is
// stamped atomically as part of `ccpool new` (no separate `ccpool meta set` call).
func (c *CLIRunner) Ensure(ctx context.Context, externalID, name, cwd string, env, meta map[string]string) error {
	args := []string{"new", externalID, "--cwd", cwd}
	if name != "" {
		args = append(args, "--name", name)
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--env", k+"="+env[k])
	}
	mkeys := make([]string, 0, len(meta))
	for k := range meta {
		mkeys = append(mkeys, k)
	}
	sort.Strings(mkeys)
	for _, k := range mkeys {
		args = append(args, "--meta", k+"="+meta[k])
	}
	// Flag pgrouter.role/pgrouter.pool as ccpool session labels in this SAME
	// invocation (D8.1's "same invocation that already writes the metadata"),
	// when this call's own meta actually carries them. pgrouter.bead is
	// deliberately NOT labeled — its value space is effectively unbounded
	// (D9's cardinality guard).
	if _, ok := meta[MetaKeyRole]; ok {
		args = append(args, "--label", MetaKeyRole)
	}
	if _, ok := meta[MetaKeyPool]; ok {
		args = append(args, "--label", MetaKeyPool)
	}
	// The correlation ids are labels too, so the recorder can index a session
	// by the event and dispatch that launched it.
	if _, ok := meta[MetaKeyDispatchID]; ok {
		args = append(args, "--label", MetaKeyDispatchID)
	}
	if _, ok := meta[MetaKeyEventID]; ok {
		args = append(args, "--label", MetaKeyEventID)
	}
	if c.PermissionMode != "" {
		args = append(args, "--permission-mode", c.PermissionMode)
	}
	if c.AllowedTools != "" {
		args = append(args, "--allowed-tools", c.AllowedTools)
	}
	if c.Effort != "" {
		args = append(args, "--effort", c.Effort)
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	if c.Autonomous {
		args = append(args, "--autonomous")
	}
	_, err := c.ccpool(ctx, EnsureTimeout, args...)
	return err
}

// Send: ccpool reply <external_id> <prompt> <mode-flag> [--confirm-ingest dur].
func (c *CLIRunner) Send(ctx context.Context, externalID, prompt string, mode SendMode) error {
	flag := "--no-wait"
	switch mode {
	case ModeInterrupt:
		flag = "--interrupt"
	case ModeQueue:
		flag = "--queue-message"
	}
	args := []string{"reply", externalID, prompt, flag}
	// Confirm ingestion only for the worker's initial fire-and-forget nudge
	// (no-wait); a queued budget message is intentionally fire-and-forget with no
	// confirmation (the model is already mid-turn by then). (pg2-yukh #1)
	if c.ConfirmIngest > 0 && mode == ModeNoWait {
		args = append(args, "--confirm-ingest", c.ConfirmIngest.String())
	}
	// ccpool reply refuses a prompt starting with "/" (a slash command or skill)
	// unless --command is given; pass it exactly for such prompts.
	if isSlashPrompt(prompt) {
		args = append(args, "--command")
	}
	_, err := c.ccpool(ctx, replyTimeout(c.ConfirmIngest, mode), args...)
	if err != nil {
		// Surface a confirmed dropped nudge (exit 25) as ErrPromptNotIngested so the
		// executor can fail-fast and hand the bead back (mirror Cancel's code-6 wrap).
		var ec exitCoder
		if errors.As(err, &ec) && ec.ExitCode() == ExitPromptNotIngested {
			return fmt.Errorf("%w: %s", ErrPromptNotIngested, externalID)
		}
		// Exit 26: the recorder could not say whether the prompt was ingested.
		if errors.As(err, &ec) && ec.ExitCode() == ExitIngestUnknown {
			return fmt.Errorf("%w: %s", ErrIngestUnknown, externalID)
		}
		return err
	}
	return nil
}

// isSlashPrompt reports whether the first non-blank character of prompt is "/".
func isSlashPrompt(prompt string) bool {
	return strings.HasPrefix(strings.TrimSpace(prompt), "/")
}

func (c *CLIRunner) Cancel(ctx context.Context, externalID string) error {
	_, err := c.ccpool(ctx, quickCallTimeout, "cancel", externalID)
	if err != nil {
		var ec exitCoder
		if errors.As(err, &ec) && ec.ExitCode() == ExitCancelUnconfirmed {
			return fmt.Errorf("%w: %s", ErrCancelUnconfirmed, externalID)
		}
		return err
	}
	return nil
}

// Close: ccpool close <external_id> [--purge] --reason handler. Every close
// this module initiates is stamped "handler" (ADR 0072) so it is
// distinguishable later from an idle_ttl/cap_eviction/operator close; ccpool
// discards the reason on purge (the row is deleted), but the flag is passed
// regardless since a non-purge close still needs it stamped.
func (c *CLIRunner) Close(ctx context.Context, externalID string, purge bool) error {
	args := []string{"close", externalID}
	if purge {
		args = append(args, "--purge")
	}
	args = append(args, "--reason", "handler")
	_, err := c.ccpool(ctx, quickCallTimeout, args...)
	return err
}

// Capacity: ccpool capacity --json, decoded into the Capacity struct
// (field-for-field identical to ccpool's own session.Capacity JSON shape).
func (c *CLIRunner) Capacity(ctx context.Context) (Capacity, error) {
	out, err := c.ccpool(ctx, quickCallTimeout, "capacity", "--json")
	if err != nil {
		return Capacity{}, err
	}
	var capacity Capacity
	if err := json.Unmarshal(out, &capacity); err != nil {
		return Capacity{}, fmt.Errorf("ccpool capacity --json decode: %w", err)
	}
	return capacity, nil
}

// EmitCapacity runs `ccpool capacity --emit-metrics`, which makes ccpool itself
// push the ccpool_pool_capacity OTLP gauge (pool attribute = basename of the
// pool's resolved root, resolved by ccpool from the CCPOOL_POOL this runner
// sets). Opt-in: the admission-gate path uses Capacity (no flag), so it never
// emits. Nothing is decoded; only success/failure matters.
func (c *CLIRunner) EmitCapacity(ctx context.Context) error {
	_, err := c.ccpool(ctx, quickCallTimeout, "capacity", "--emit-metrics")
	return err
}

// EmitCapacityPools runs ONE `ccpool capacity --emit-metrics --pool-dir D...`
// covering every dir, so ccpool reaches the fact recorder once per run rather
// than once per pool. The runner's own pool scope is irrelevant: each --pool-dir
// names its pool explicitly. A pool that fails is reported by ccpool on stderr
// and does not stop the others; the call errors iff any pool failed.
func (c *CLIRunner) EmitCapacityPools(ctx context.Context, dirs []string) error {
	args := []string{"capacity", "--emit-metrics"}
	for _, d := range dirs {
		args = append(args, "--pool-dir", d)
	}
	_, err := c.ccpool(ctx, quickCallTimeout, args...)
	return err
}

// EmitGauge runs `ccpool emit-gauge --name N --value V [--label k=v]...`, the
// generic gauge emitter (bead pg2-fx5x0l.8): ccpool exports the point over OTLP
// from the OTEL_* env this process inherited, and exits 0 silently when none is
// set. Labels are sorted for a deterministic argv.
func (c *CLIRunner) EmitGauge(ctx context.Context, name string, value float64, labels map[string]string) error {
	args := []string{"emit-gauge", "--name", name, "--value", strconv.FormatFloat(value, 'g', -1, 64)}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+labels[k])
	}
	_, err := c.ccpool(ctx, quickCallTimeout, args...)
	return err
}

// GaugePoint is one point of a batched EmitGauges call.
type GaugePoint struct {
	Name   string            `json:"name"`
	Value  float64           `json:"value"`
	Labels map[string]string `json:"labels,omitempty"`
}

// EmitGauges runs ONE `ccpool emit-gauge --point JSON...` for every point, so a
// whole janitor run pays one process start, one exporter dial and one flush
// instead of one per gauge. Points keep their order. No points is a no-op.
func (c *CLIRunner) EmitGauges(ctx context.Context, points []GaugePoint) error {
	if len(points) == 0 {
		return nil
	}
	args := []string{"emit-gauge"}
	for _, p := range points {
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		args = append(args, "--point", string(b))
	}
	_, err := c.ccpool(ctx, quickCallTimeout, args...)
	return err
}

// Version runs `ccpool version` and returns the trimmed bare version.
func (c *CLIRunner) Version(ctx context.Context) (string, error) {
	out, err := c.ccpool(ctx, quickCallTimeout, "version")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// List: ccpool list --all --json.
func (c *CLIRunner) List(ctx context.Context) ([]Session, error) {
	return c.list(ctx, "list", "--all", "--json")
}

// ListLight: ccpool list --all --json --no-facets. The same rows and order as
// List, with cwd equal to the launch dir and the git facets null, and without the
// per-row pane-path and git lookups. For callers that read only state, live and
// transcript_path (the wait poll). An older ccpool that does not know the flag
// rejects it at flag parsing; that comes back wrapped in ErrNoFacetsUnsupported
// so the caller can fall back to List.
func (c *CLIRunner) ListLight(ctx context.Context) ([]Session, error) {
	s, err := c.list(ctx, "list", "--all", "--json", "--no-facets")
	if err != nil && strings.Contains(err.Error(), noFacetsRejection) {
		return nil, fmt.Errorf("%w: %w", ErrNoFacetsUnsupported, err)
	}
	return s, err
}

// noFacetsRejection is what Go's flag package prints for an unknown flag.
const noFacetsRejection = "flag provided but not defined: -no-facets"

func (c *CLIRunner) list(ctx context.Context, args ...string) ([]Session, error) {
	out, err := c.ccpool(ctx, quickCallTimeout, args...)
	if err != nil {
		return nil, err
	}
	var sessions []Session
	if err := json.Unmarshal(out, &sessions); err != nil {
		return nil, fmt.Errorf("ccpool list --json decode: %w", err)
	}
	return sessions, nil
}

// SetMeta: ccpool meta set <external_id> <key> <value>. An unconditional upsert
// of one session-metadata key under this runner's pool (no --label, so nothing
// flows into telemetry). Used for the supervision-lease refresh (INV-CCH-18).
func (c *CLIRunner) SetMeta(ctx context.Context, externalID, key, value string) error {
	_, err := c.ccpool(ctx, quickCallTimeout, "meta", "set", externalID, key, value)
	return err
}

// GetMeta: ccpool meta list <external_id> --json, the session's whole metadata
// map (MetaReader). Used by the lease refresh to read the lease generation.
func (c *CLIRunner) GetMeta(ctx context.Context, externalID string) (map[string]string, error) {
	out, err := c.ccpool(ctx, quickCallTimeout, "meta", "list", externalID, "--json")
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(out, &m); err != nil {
		return nil, fmt.Errorf("ccpool meta list --json decode: %w", err)
	}
	return m, nil
}

// replyTimeout is the per-call bound for `ccpool reply`. A reply carrying
// `--confirm-ingest <window>` (ModeNoWait with a positive window) blocks up to
// the window, so its bound is window + confirmCallSlack; with the 90s default
// the fixed quickCallTimeout (60s) killed the call before the confirm could
// resolve (pg2-iznqf3). Every other reply keeps quickCallTimeout.
func replyTimeout(confirm time.Duration, mode SendMode) time.Duration {
	if confirm > 0 && mode == ModeNoWait && confirm+confirmCallSlack > quickCallTimeout {
		return confirm + confirmCallSlack
	}
	return quickCallTimeout
}
