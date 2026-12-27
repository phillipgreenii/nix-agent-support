// Package session is ccpool's lifecycle logic over small ports (tmux, trust,
// store, wait). Ensure routes an external_id -> a live, ready session,
// launching, resuming, or pruning as needed (ADR 0015). It tracks observed
// session FACTS, never a work judgment, and never touches exec/tmux/sql directly.
package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/phillipgreenii/ccpool/internal/eventlog"
	"github.com/phillipgreenii/ccpool/internal/launch"
	"github.com/phillipgreenii/ccpool/internal/notify"
	"github.com/phillipgreenii/ccpool/internal/store"
	"github.com/phillipgreenii/ccpool/internal/telemetry"
	"github.com/phillipgreenii/ccpool/internal/tmux"
	"github.com/phillipgreenii/ccpool/internal/wait"
)

// Package-level indirections onto the telemetry package's global Record*
// functions (design D6/pg2-qye99). telemetry's own instruments are a lazy,
// process-wide singleton bound to whichever MeterProvider was live on the
// FIRST Record* call in this test binary (see internal/telemetry/metrics.go)
// — the sibling metrics-catalog packet's own concern, not something this
// package's tests can reset or read back per-case. Tests in this package
// substitute these vars with a spy to observe exactly which reason/outcome
// this package's OWN call-site logic chose, then restore the real function.
var (
	recordCancel                    = telemetry.RecordCancel
	seedCounters                    = telemetry.SeedCounters
	recordReapClosure               = telemetry.RecordReapClosure
	recordReapPhantomPruned         = telemetry.RecordReapPhantomPruned
	recordSessionsPreservedForHuman = telemetry.RecordSessionsPreservedForHuman
	recordLaunchOutcomeFn           = telemetry.RecordLaunchOutcome
	recordSessionStates             = telemetry.RecordSessionStates
	recordSessionRecords            = telemetry.RecordSessionRecords
	recordSessionBackgroundAgents   = telemetry.RecordSessionBackgroundAgents
	recordSessionInfo               = telemetry.RecordSessionInfo
	recordSessionClosed             = telemetry.RecordSessionClosed
	recordSessionOutputTokens       = telemetry.RecordSessionOutputTokens
)

// metricAttrs returns the attribute set for a per-session metric record: the
// pool (derived from the existing Deps.PoolPath, never from the CCPOOL_POOL
// environment: reap-all drives many Services in one process) plus the
// session's marked labels filtered through Deps.MetricLabelAllowlist (see
// telemetry.MetricAttrs for the cardinality guard). Labels are resolved fresh
// on every call, per session. A caller about to delete the session MUST call
// this BEFORE the delete: Store.Delete also removes the session's metadata,
// after which no labels resolve.
func (s *Service) metricAttrs(externalID string) []attribute.KeyValue {
	return telemetry.MetricAttrs(s.d.PoolPath, s.d.MetricLabelAllowlist, telemetry.SessionAttrs(externalID))
}

// poolMetricAttrs is the attribute set for a pool-wide snapshot record that
// aggregates many sessions (ccpool_session_states): pool only, no labels.
func (s *Service) poolMetricAttrs() []attribute.KeyValue {
	return telemetry.MetricAttrs(s.d.PoolPath, nil, nil)
}

// sessionLogArgs returns the slog key/value args carrying externalID and its
// current telemetry.SessionAttrs (design D11) — the two fixed fields every
// D6 per-session narration call must carry. Callers append any extra fields
// of their own choosing alongside these.
func sessionLogArgs(externalID string) []any {
	attrs := telemetry.SessionAttrs(externalID)
	args := make([]any, 0, 2+len(attrs)*2)
	args = append(args, "external_id", externalID)
	for _, a := range attrs {
		args = append(args, string(a.Key), a.Value.AsInterface())
	}
	return args
}

// ErrNoPluginDir means Deps.PluginDir is empty. launch.go's BuildNew/BuildResume
// ALWAYS append `--plugin-dir <PluginDir>` (see its package doc: "without it
// hooks don't load, the store goes stale, and the waiter hangs"); an empty value
// makes that `--plugin-dir ""`, which never registers the ccpool-plugin's
// SessionStart hook (`ccpool hook start`) — the ONLY thing that transitions a row
// from `starting` to `ready`. Without this fail-fast check the caller gets no
// signal at all: tmux and the launched claude process start and stay alive
// (`state=starting live=true`), any OTHER globally-enabled plugin's own hooks
// (e.g. a `bd prime` SessionStart hook) still fire normally, but the row can
// never advance past `starting` — so every dispatch silently eats the full Wait
// timeout (default 10m) before failing with the opaque "did not reach ready
// before timeout" error (tc-24qs: this reproduced on every attempt because the
// consuming deployment enabled `programs.pg-router` without also enabling
// `programs.ccpool`, so `claude.plugin_dir` was never rendered into
// config.toml — a misconfiguration this check turns into an immediate,
// diagnosable error instead of a 10-minute hang).
var ErrCwdMissing = errors.New("ccpool: launch cwd does not exist or is not a directory")

var ErrNoPluginDir = errors.New("ccpool: no plugin dir configured (claude.plugin_dir is empty) — the ccpool-plugin SessionStart hook would never register, so the session could never reach ready; set claude.plugin_dir in config.toml (nix: enable phillipgreenii.programs.ccpool alongside any consumer that launches ccpool sessions)")

type Tmux interface {
	HasSession(name string) bool
	// ListPanes reads every session's liveness and live cwd in one tmux launch
	// (see tmux.Client.ListPanes). Used only by the list-shaped scans (capacity,
	// the reap scan); a per-row decision under a lock still calls HasSession.
	ListPanes() (map[string]tmux.PaneInfo, error)
	NewSession(name, cwd string, env map[string]string, argv []string) error
	SendKeys(name string, keys ...string) error
	Paste(name, body string) error
	KillSession(name string) error
	CapturePane(name string) (string, error)
}
type (
	Truster interface{ EnsureTrusted(cwd string) error }
	Store   interface {
		GetByExternalID(ctx context.Context, externalID string) (store.Session, bool, error)
		Insert(ctx context.Context, s store.Session) error
		Transition(ctx context.Context, externalID string, to store.State, claudeSessionID, transcriptPath string) (store.State, error)
		Delete(ctx context.Context, externalID string) error
		RunsFor(ctx context.Context, externalID string) ([]store.Run, error)
		ClaimRunEmission(ctx context.Context, runID int64) (bool, error)
		// RecordRunOutputTokens snapshots the transcript total onto a run and returns the run's own contribution (see store.Store.RecordRunOutputTokens).
		RecordRunOutputTokens(ctx context.Context, runID, total int64) (int64, error)
		RunsPendingEmission(ctx context.Context) ([]store.PendingEmission, error)
		List(ctx context.Context) ([]store.Session, error)
		// SetMeta upserts caller-supplied session metadata (single autocommit UPSERT).
		SetMeta(ctx context.Context, externalID, key, value string) error
		// SetCloseReason stamps close_reason/closed_at (ADR 0072, Decision 4).
		SetCloseReason(ctx context.Context, externalID, reason string) error
		// Run lifecycle (session_runs). FinalizeRun is the ONE method that ends a run.
		OpenRun(ctx context.Context, externalID string) (int64, error)
		OpenRunFor(ctx context.Context, externalID string) (store.Run, bool, error)
		SetRunPendingReason(ctx context.Context, externalID, reason string) error
		FinalizeRun(ctx context.Context, runID int64, reason, source string, endedAt int64) (bool, error)
	}
)

// Locker serializes operations on one external_id: a single writer per
// conversation, so a resume cannot race a send (two writers to one transcript
// corrupts it). A nil Locker on Deps means "no locking" (used by unit tests
// with fakes).
type Locker interface {
	Lock(name string) (unlock func(), err error)
}
type Waiter interface {
	Wait(ctx context.Context, externalID string, since int64) (wait.Outcome, error)
}

// Transcript reads reply text / awaiting-input state from a transcript file.
type Transcript interface {
	LastAssistantText(path string) (string, error)
	IsAwaitingInput(path string) (bool, error)
	// FirstMessageActivity reports the timestamp of the most recent real message
	// event in the transcript and whether one exists. ok=false means the
	// transcript has no user/assistant message yet (the model has not started a
	// turn). Backed by claude-transcript.LastMessageActivity. A missing/half-
	// written transcript yields (zero, false) — tolerated, never an error.
	FirstMessageActivity(path string) (time.Time, bool)
	// OutputTokens reports the total output_tokens the model produced in the
	// transcript, counted once per distinct assistant message. Backed by
	// claude-transcript.OutputTokens. Used at run end to attribute a finished
	// session's tokens to its pool.
	OutputTokens(path string) (int64, error)
}

// Mode selects send behavior when (and how) to deliver.
type Mode int

const (
	ModeRefuseIfBusy Mode = iota // default: error if the session isn't idle
	ModeNoWait                   // deliver and return immediately
	ModeQueue                    // skip idle check; deliver into Claude's native queue; implies no-wait
	ModeInterrupt                // cancel the current turn, then deliver
)

// Result is the outcome of a Send.
type Result struct {
	State    store.State
	Reply    string
	TimedOut bool

	// sentGen is the row generation stamped when a fire-and-forget prompt was
	// delivered; a later generation means a hook fired since.
	sentGen int64
	// sentAt is the instant before that delivery; the disk-evidence fallback of
	// the ingest confirmation looks for a turn written at or after it.
	sentAt time.Time
}

// LaunchWaiter is an optional Waiter extension: WaitLaunch is Wait for a launch
// or resume, which may also end the wait at once with an error when the launched
// process has died, and on a timeout fills wait.Outcome.Detail. launchAndWait
// uses it when the Waiter provides it. Plain Wait stays the turn wait (send),
// where a missing session has a different meaning.
type LaunchWaiter interface {
	WaitLaunch(ctx context.Context, externalID string, since int64) (wait.Outcome, error)
}

// waitFunc adapts a func to Waiter (used in tests and the default wiring).
type waitFunc func(ctx context.Context, externalID string, since int64) (wait.Outcome, error)

func (f waitFunc) Wait(ctx context.Context, externalID string, since int64) (wait.Outcome, error) {
	return f(ctx, externalID, since)
}

// defaultPruneGrace is the fresh-session race guard: a row still in `starting`
// younger than this is NOT pruned even when no transcript exists yet (the
// SessionStart hook may not have written one). Wired into Deps.PruneGrace.
const defaultPruneGrace = 30 * time.Second

// claudeChildMarkers are the env vars Claude Code uses to flag a CHILD/nested
// session. When CLAUDE_CODE_CHILD_SESSION is set, Claude does NOT persist the
// conversation transcript .jsonl (it treats itself as nested), which breaks
// resume-by-claude_session_id and `ccpool result` (pg2-lki6). A ccpool process
// launched from inside a Claude session (an agent driving ccpool, or `go test`
// running the contract suite) inherits these, and the tmux server passes them
// through to the pane. launchAndWait neutralizes each by emitting it as an EMPTY
// `-e VAR=` override (verified live: empty value is treated as "not a child"), so
// every managed session starts as a fresh top-level claude. The whole family is
// blanked — not just CHILD_SESSION — so a managed session never appears to be a
// continuation of the launching claude.
var claudeChildMarkers = []string{
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDECODE",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_EXECPATH",
}

// ErrNoControl is what a Control returns when the Claude cannot be reached by
// control (no control mod, not a running Claude): the service then falls back to
// the tmux terminal it holds. Any other error is a real failure.
var ErrNoControl = errors.New("claude is not reachable by control")

// ErrSessionStayed is what a Control returns from Stop when the exit was
// delivered but the Claude process stayed running (it answered with its
// "stop the scheduled tasks and exit, or stay" prompt). A close then continues
// to the force kill instead of failing; any other Stop error still fails it.
var ErrSessionStayed = errors.New("claude stayed running after exit was delivered")

// Control sends requests to a running Claude through pg-claude-control (docket
// pg2-v77tsx). Control does not depend on the recorder. tmux stays the holder of
// a worker's terminal: launch, liveness, pane stability and the final kill.
type Control interface {
	Submit(ctx context.Context, claudeSessionID, text string) error
	Interrupt(ctx context.Context, claudeSessionID string) error
	Run(ctx context.Context, claudeSessionID, command string) error
	Stop(ctx context.Context, claudeSessionID string) error
}

type Deps struct {
	Tmux       Tmux
	Trust      Truster
	Store      Store
	Wait       Waiter
	Transcript Transcript
	Lock       Locker
	Notify     notify.Notifier  // optional (nil = no-op); fires the timeout-fallback edge
	NotifyOn   []string         // states that trigger a notification
	Events     *eventlog.Logger // optional (nil = no-op); records ordered input actions
	// Exister probes whether a Claude session is resumable on disk by stat-ing the
	// row's hook-recorded transcript path (ADR 0015). A nil Exister means "never
	// resumable" (tests inject a fake; the cmd layer wires NewFSSessionExister).
	Exister SessionExister
	// DirExists, when set, reports whether a launch cwd is an existing
	// directory. A launch whose cwd is missing fails fast: tmux silently starts
	// the pane in $HOME when its -c directory does not exist, so claude would
	// stop at the folder-trust prompt for $HOME (never pre-trusted) and burn
	// the whole wait. nil = no check (tests); the cmd layer wires the real stat.
	DirExists func(dir string) bool
	// BackgroundAgents, when set, reports whether the session behind a transcript
	// path is waiting on a running background agent (its last turn ended with one
	// pending and its subagent transcript is recent). Reap counts the live rows
	// for which it holds into ccpool_session_background_agents. nil = never.
	BackgroundAgents func(transcriptPath string) bool
	// Control, when set, carries sends, interrupts, slash commands and stops. nil
	// (or ErrNoControl from it) falls back to tmux key delivery.
	Control   Control
	Socket    string
	Prefix    string
	PoolPath  string // canonical pool dir; injected as CCPOOL_POOL into sessions; "" = default mode; its basename is every metric record's pool attribute
	PluginDir string
	ClaudeBin string
	NewUUID   func() string
	Now       func() time.Time
	// Signal delivers a signal to a process group (nil = the real kill(2)); Procs
	// lists marked processes for the orphan sweep (nil = no sweep); KillGrace is
	// the SIGTERM-to-SIGKILL wait at close (zero = 15 s).
	Signal    Signaler
	Procs     ProcLister
	KillGrace time.Duration
	Sleep     func(time.Duration) // injected delay for the cancel Escape burst (nil = no-op, for tests)
	// PruneGrace guards the fresh-session race; zero falls back to defaultPruneGrace.
	PruneGrace time.Duration
	// MetricLabelAllowlist is the cardinality guard for session labels on
	// METRICS: the dotted label keys (for example "pgrouter.role") that may
	// appear as metric attributes next to pool. Every other label is dropped
	// from metrics (logs still carry all of them). nil or empty fails closed:
	// pool only. Wired from config [telemetry] metric_label_allowlist.
	MetricLabelAllowlist []string
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d: d} }

type Handle struct {
	ExternalID      string
	ClaudeSessionID string
	Name            string
	TmuxSession     string
	State           store.State
}

// EnsureOpts carries the per-call launch extras threaded into a launched or
// resumed session. The zero value is a valid "no extras" launch, so callers
// that only need resume-or-reuse (e.g. reply) can pass EnsureOpts{}.
type EnsureOpts struct {
	// Env is caller-supplied environment injected into the session at launch
	// (e.g. BEADS_ACTOR/BEADS_DIR/WORKSPACE_ROOT for pool workers). It is merged
	// with ccpool's own correlation markers at launch time; see launchAndWait for
	// the merge policy (ccpool's markers are authoritative on conflict).
	Env map[string]string

	// Name is the optional display label persisted on a brand-new row and passed
	// as claude's --name (ADR 0015). Empty leaves the row's name null.
	Name string

	// PermissionMode and Effort are claude launch flags passed through to
	// launch.BuildNew/BuildResume (see launch.Spec). Workers dispatched
	// non-interactively need a bypassing PermissionMode (bypassPermissions),
	// else claude stalls on the first tool-permission prompt.
	PermissionMode launch.PermissionMode
	Effort         string
	// AllowedTools is forwarded verbatim to launch.Spec.AllowedTools (claude
	// --allowed-tools). Empty omits the flag. Set by pg-router to constrain a
	// dontAsk worker to an allowlist.
	AllowedTools string

	// Autonomous, when true, injects CCPOOL_AUTONOMOUS=1 into the session env so
	// the `ccpool hook ask` PreToolUse hook BLOCKS AskUserQuestion (emits a deny)
	// instead of only recording the needs_input edge. Set by pg-router for human-less
	// workers; unset for attended sessions (which keep pg2-7a5b detection).
	Autonomous bool

	// Meta is caller-supplied session metadata upserted as part of this dispatch
	// (e.g. pg-router's pgrouter.bead/role/pool and its supervision lease), written
	// as soon as the row is in its launching state and BEFORE the launch wait, so a
	// session still starting (or one whose launch fails or times out) already
	// carries it (pg2-7139f). Addressed by external_id and
	// tied to the Claude session lifecycle: preserved across reuse-live/resume,
	// cleared when a phantom row is pruned (reuse => new). Empty/nil is a no-op.
	Meta map[string]string
}

// tmuxSafe maps the characters tmux treats as target separators ('.' and ':',
// the session.window.pane delimiters) to '_'. tmux silently rewrites them on
// `new-session` and cannot resolve them on `has-session`, so an external_id that
// carries one (e.g. a sub-bead id "zr-fy5j5.1") would create a session under a
// name we could neither find nor kill. Sanitizing here makes create/has-session/
// kill all address the single name tmux actually stores.
func tmuxSafe(s string) string {
	return strings.NewReplacer(".", "_", ":", "_").Replace(s)
}

// TmuxName is the canonical tmux session name for an external_id: prefix + id,
// sanitized so it round-trips through tmux. Every site that addresses a session
// (create, has-session, kill, attach, doctor) MUST go through this so they agree
// on one name. Exported because cmd/ccpool builds the same name outside this
// package; this is the single source of truth for the convention.
//
// Mapping only '.'/':' is collision-free for bd's ID alphabet: bead ids use
// '-' and '.' but never '_', so two distinct external_ids cannot fold onto one
// name (and the per-attempt timestamp stamp further disambiguates same-bead ids).
func TmuxName(prefix, externalID string) string {
	return tmuxSafe(prefix + externalID)
}

// Ensure returns a live, ready handle for externalID, launching/resuming/pruning
// as needed (ADR 0015). tmux session name = tmuxName(Prefix, externalID).
func (s *Service) Ensure(ctx context.Context, externalID, cwd, model string, opts EnsureOpts) (Handle, error) {
	var h Handle
	err := s.withLock(externalID, func() error {
		var e error
		h, e = s.ensureLocked(ctx, externalID, cwd, model, opts)
		return e
	})
	return h, err
}

// applyMeta upserts each (key,value) of meta onto externalID. Empty meta is a no-op.
// A write error is returned: the dispatch metadata is part of the creation contract,
// and SetMeta is a single autocommit UPSERT on the DB the row was just written to.
//
// ensureLocked calls it as soon as the row is in its launching state and BEFORE
// the launch wait (launchAndWait), not after the session reaches ready: a caller
// that stamps a supervision lease through --meta (the pg-router-ccpool-handler
// supervision lease) needs a session that is still starting, or whose launch fails or
// times out, to carry that lease and its dispatch tags (bead pg2-7139f). It runs
// AFTER the path-4 phantom-row prune, whose store.Delete cascade already cleared
// any prior session's metadata, so a fresh Claude session under a reused
// external_id keeps only this dispatch's metadata (reuse => new), while
// reuse-live/resume preserve prior keys and upsert on top.
func (s *Service) applyMeta(ctx context.Context, externalID string, meta map[string]string) error {
	for k, v := range meta {
		if err := s.d.Store.SetMeta(ctx, externalID, k, v); err != nil {
			return fmt.Errorf("set dispatch metadata %q: %w", k, err)
		}
	}
	return nil
}

// ensureLocked decision order (ADR 0015):
//  1. tmux session for externalID is alive → reuse (no relaunch).
//  2. canonicalize cwd (EvalSymlinks) + pre-trust it.
//  3. row exists AND Claude session exists on disk → resume by claude_session_id.
//  4. row exists AND Claude session GONE → prune the row, then fall to (5);
//     guarded against the fresh-session race (don't prune a young `starting` row).
//  5. no row → brand-new: generate claude_session_id, Insert(Starting), launch.
func (s *Service) ensureLocked(ctx context.Context, externalID, cwd, model string, opts EnsureOpts) (Handle, error) {
	tmuxName := TmuxName(s.d.Prefix, externalID)
	row, exists, err := s.d.Store.GetByExternalID(ctx, externalID)
	if err != nil {
		return Handle{}, err
	}

	// 1. Already live → reuse. This route never reaches launchAndWait or a
	// preflight-failure return below, so its outcome (trivially success — the
	// branch only ever returns a nil error) is recorded HERE, at its own
	// immediate return (design D6 round-1 semantic post-check finding).
	if s.d.Tmux.HasSession(tmuxName) {
		if err := s.applyMeta(ctx, externalID, opts.Meta); err != nil {
			return Handle{}, err
		}
		s.recordLaunchOutcome(externalID, "reuse_live", "success")
		return Handle{
			ExternalID: externalID, ClaudeSessionID: row.ClaudeSessionID, Name: row.Name,
			TmuxSession: tmuxName, State: row.State,
		}, nil
	}

	// Every path below this point launches or resumes a claude session (steps
	// 3-5), which always funnels through launchAndWait's own PluginDir guard.
	// Fail fast HERE too — before Insert/Transition mutate the row, before
	// EnsureTrusted touches the filesystem — so a misconfigured
	// PluginDir (tc-24qs) never leaves a phantom `starting` row behind; the
	// caller gets ErrNoPluginDir immediately instead of a row it must clean up
	// after a 10-minute timeout.
	if s.d.PluginDir == "" {
		s.recordLaunchOutcome(externalID, "preflight", "error")
		return Handle{}, ErrNoPluginDir
	}

	// 2. Canonicalize the cwd so the trust key matches what Claude records (it
	// resolves symlinks, e.g. macOS /tmp -> /private/tmp). Best-effort.
	if resolved, rerr := filepath.EvalSymlinks(cwd); rerr == nil {
		cwd = resolved
	}
	// A missing cwd would make tmux fall back to $HOME and park claude on the
	// folder-trust prompt for $HOME; refuse before any row or tmux session.
	if s.d.DirExists != nil && !s.d.DirExists(cwd) {
		s.recordLaunchOutcome(externalID, "preflight", "error")
		return Handle{}, fmt.Errorf("%w: %q", ErrCwdMissing, cwd)
	}
	if err := s.d.Trust.EnsureTrusted(cwd); err != nil {
		s.recordLaunchOutcome(externalID, "preflight", "error")
		return Handle{}, fmt.Errorf("pre-trust %q: %w", cwd, err)
	}
	// ccpool writes NO settings file at launch: an unattended launch keeps
	// unclassified .mcp.json servers from prompting through the deployment's
	// --strict-mcp-config (docs/adr/0052-ccpool-mcp-consent-canonical-decisions-consultation.md).

	if exists {
		// 3. Resume IFF the Claude session still exists on disk (a fact, not a state).
		resumable, rerr := s.resumable(row)
		if rerr != nil {
			// The row is kept: an outage never reads as "the session is gone".
			return Handle{}, fmt.Errorf("check resumable for existing session %q: %w; "+
				"the existing session was left untouched. Start a new session under a new id, "+
				"or delete this one with `ccpool close %s --purge` and launch again", externalID, rerr, externalID)
		}
		if resumable {
			// Flip to `starting` BEFORE launch so `list` doesn't show the stale prior
			// outcome during the launch window, and snapshot THAT generation as the
			// wait baseline.
			if err := s.startRun(ctx, row); err != nil {
				return Handle{}, err
			}
			if _, err := s.d.Store.Transition(ctx, externalID, store.Starting, "", ""); err != nil {
				return Handle{}, fmt.Errorf("mark resuming: %w", err)
			}
			if err := s.applyMeta(ctx, externalID, opts.Meta); err != nil {
				return Handle{}, err
			}
			since, err := s.currentGeneration(ctx, externalID)
			if err != nil {
				return Handle{}, err
			}
			argv := launch.BuildResume(launch.Spec{
				ClaudeBin: s.d.ClaudeBin, ClaudeSessionID: row.ClaudeSessionID, PluginDir: s.d.PluginDir,
				Model:          orDefault(model, row.Model),
				PermissionMode: opts.PermissionMode, Effort: opts.Effort, AllowedTools: opts.AllowedTools,
			})
			return s.launchAndWait(ctx, externalID, tmuxName, row.ClaudeSessionID, row.Name, row.CWD, since, argv, opts.Env, opts.Autonomous, "resume")
		}
		// 4. Claude session is GONE. Prune the phantom row UNLESS it is a fresh
		// `starting` row that hasn't had a chance to write a transcript yet.
		if !s.isFreshStarting(row) {
			if err := s.deleteSessionLocked(ctx, externalID); err != nil {
				return Handle{}, fmt.Errorf("prune phantom row %q: %w", externalID, err)
			}
			exists = false
		}
	}

	if exists {
		// A fresh `starting` row whose Claude session isn't on disk yet: keep the
		// row, resume-launch by its csid (the SessionStart hook should land shortly).
		if err := s.startRun(ctx, row); err != nil {
			return Handle{}, err
		}
		if _, err := s.d.Store.Transition(ctx, externalID, store.Starting, "", ""); err != nil {
			return Handle{}, fmt.Errorf("mark resuming: %w", err)
		}
		if err := s.applyMeta(ctx, externalID, opts.Meta); err != nil {
			return Handle{}, err
		}
		since, err := s.currentGeneration(ctx, externalID)
		if err != nil {
			return Handle{}, err
		}
		argv := launch.BuildResume(launch.Spec{
			ClaudeBin: s.d.ClaudeBin, ClaudeSessionID: row.ClaudeSessionID, PluginDir: s.d.PluginDir,
			Model:          orDefault(model, row.Model),
			PermissionMode: opts.PermissionMode, Effort: opts.Effort, AllowedTools: opts.AllowedTools,
		})
		return s.launchAndWait(ctx, externalID, tmuxName, row.ClaudeSessionID, row.Name, row.CWD, since, argv, opts.Env, opts.Autonomous, "resume_fresh_starting")
	}

	// 5. Brand new.
	csid := s.d.NewUUID()
	if err := s.d.Store.Insert(ctx, store.Session{
		ExternalID: externalID, ClaudeSessionID: csid, Name: opts.Name, CWD: cwd, State: store.Starting,
		TmuxSession: tmuxName, Model: model,
	}); err != nil {
		return Handle{}, fmt.Errorf("insert row: %w", err)
	}
	if err := s.applyMeta(ctx, externalID, opts.Meta); err != nil {
		return Handle{}, err
	}
	if err := s.startRun(ctx, store.Session{ExternalID: externalID}); err != nil {
		return Handle{}, err
	}
	since, err := s.currentGeneration(ctx, externalID)
	if err != nil {
		return Handle{}, err
	}
	argv := launch.BuildNew(launch.Spec{
		ClaudeBin: s.d.ClaudeBin, ClaudeSessionID: csid, Name: opts.Name, PluginDir: s.d.PluginDir, Model: model,
		PermissionMode: opts.PermissionMode, Effort: opts.Effort, AllowedTools: opts.AllowedTools,
	})
	return s.launchAndWait(ctx, externalID, tmuxName, csid, opts.Name, cwd, since, argv, opts.Env, opts.Autonomous, "brand_new")
}

// startRun opens a new session_runs row for a launch or resume. It first ends
// any stale open run of the session (a session never has two open runs) through
// the shared FinalizeRun: the pending end_reason if present, else `exited`,
// end_source=reaper, ended_at = the row's last_activity_at (read BEFORE the
// Starting transition bumps it). Callers hold the per-external_id launch lock.
func (s *Service) startRun(ctx context.Context, row store.Session) error {
	if err := s.endOpenRun(ctx, row.ExternalID, "exited", store.RunEndReaper, row.LastActivityAt); err != nil {
		return fmt.Errorf("end stale run: %w", err)
	}
	if _, err := s.d.Store.OpenRun(ctx, row.ExternalID); err != nil {
		return fmt.Errorf("open run: %w", err)
	}
	return nil
}

// endOpenRun finalizes externalID's open run, if any, through the one shared
// FinalizeRun. A run someone else already ended is a no-op.
func (s *Service) endOpenRun(ctx context.Context, externalID, reason, source string, endedAt int64) error {
	run, ok, err := s.d.Store.OpenRunFor(ctx, externalID)
	if err != nil || !ok {
		return err
	}
	_, err = s.d.Store.FinalizeRun(ctx, run.ID, reason, source, endedAt)
	return err
}

// resumable reports whether the row's Claude session still exists on disk at its
// HOOK-RECORDED transcript path (the resume precondition, ADR 0015). The transcript
// path is authoritative (Claude reported it via the hook); ccpool no longer
// reconstructs the path from the cwd. Nil Exister or an empty recorded path →
// false. Resume itself still launches `--resume <row.ClaudeSessionID>`.
//
// The error: an Exister that is
// a CheckedExister (the recorder-backed one) fails with "the recorder is not available" instead
// of answering false, so a recorder outage never reads as "the session is gone".
func (s *Service) resumable(row store.Session) (bool, error) {
	if row.TranscriptPath == "" || s.d.Exister == nil {
		return false, nil
	}
	if ce, ok := s.d.Exister.(CheckedExister); ok {
		return ce.ExistsChecked(row.TranscriptPath)
	}
	return s.d.Exister.Exists(row.TranscriptPath), nil
}

// originalsProbeTTL is how long a "present" answer (a local stat or the recorder's)
// is reused by the reap sweep for the same transcript path (INV-POOL-11). A
// transcript that existed does not come back from the dead, and a row that is
// not resumable is deleted in the same pass, so only positives are stored.
const originalsProbeTTL = 24 * time.Hour

// errProbeUnavailable marks a reap-time resumability probe that could not
// answer (recorder offline, timed out, or skipped because an earlier probe in
// the same pass already failed). It is never a verdict on the row: the caller
// keeps the row and does not report a per-row failure.
var errProbeUnavailable = errors.New("originals probe unavailable")

// probeGate is one reap pass's availability decision for the recorder-backed
// originals probe: the first failed probe trips it, every later unresolved row
// is kept without another request, and the pass logs a single WARN.
type probeGate struct {
	down    bool
	skipped int   // rows left unresolved, including the one that tripped the gate
	cause   error // the first failure
}

// originalsCache is the optional Store extension that persists the last
// "present" answer across sweeps (each sweep is its own process).
type originalsCache interface {
	OriginalsConfirmedAt(ctx context.Context, externalID, transcriptPath string) (int64, bool, error)
	SetOriginalsConfirmed(ctx context.Context, externalID, transcriptPath string, at int64) error
}

// resumableForReap is resumable for the reap sweep, cheapest answer first:
//
//  1. a local stat of the row's own transcript path: a file that exists is
//     resumable, with no recorder request (a positive-only shortcut; a missing
//     file proves nothing about a path the recorder may know differently);
//  2. the cross-sweep memory of positive answers (originalsProbeTTL);
//  3. the recorder, once per pass until it fails: the first error trips gate and
//     every later row returns errProbeUnavailable without a request.
//
// A positive answer is stored; a negative one never is. Every call is made under
// the row's per-external_id lock, so the answer used for a delete is read there.
// Unlike a stat, the recorder may answer "not resumable" for a transcript on disk
// it has not ingested yet; the stat-first order now keeps such a row.
func (s *Service) resumableForReap(ctx context.Context, row store.Session, now time.Time, gate *probeGate) (bool, error) {
	oc, hasCache := s.d.Store.(originalsCache)
	if row.TranscriptPath == "" {
		return s.resumable(row)
	}
	remember := func() {
		if !hasCache {
			return
		}
		if serr := oc.SetOriginalsConfirmed(ctx, row.ExternalID, row.TranscriptPath, now.Unix()); serr != nil {
			slog.Debug("ccpool: could not remember originals probe", "err", serr)
		}
	}
	if NewFSSessionExister().Exists(row.TranscriptPath) {
		remember()
		return true, nil
	}
	if hasCache {
		if at, found, err := oc.OriginalsConfirmedAt(ctx, row.ExternalID, row.TranscriptPath); err == nil && found {
			if age := now.Sub(time.Unix(at, 0)); age >= 0 && age < originalsProbeTTL {
				return true, nil
			}
		}
	}
	if gate != nil && gate.down {
		gate.skipped++
		return false, errProbeUnavailable
	}
	res, err := s.resumable(row)
	if err != nil {
		if gate != nil {
			gate.down, gate.cause = true, err
			gate.skipped++
		}
		return false, fmt.Errorf("%w: %v", errProbeUnavailable, err)
	}
	if res {
		remember()
	}
	return res, nil
}

// isFreshStarting guards the fresh-session race: a row still in `starting`
// younger than the prune grace must NOT be pruned even when no transcript exists
// yet (the SessionStart hook may not have written one).
func (s *Service) isFreshStarting(row store.Session) bool {
	if row.State != store.Starting {
		return false
	}
	grace := s.d.PruneGrace
	if grace <= 0 {
		grace = defaultPruneGrace
	}
	return s.now().Sub(time.Unix(row.CreatedAt, 0)) < grace
}

// now reads the injected clock (defaults to time.Now when unwired, for tests
// that only exercise paths not gated on time).
func (s *Service) now() time.Time {
	if s.d.Now != nil {
		return s.d.Now()
	}
	return time.Now()
}

// currentGeneration reads the row's current generation (the wait baseline).
func (s *Service) currentGeneration(ctx context.Context, externalID string) (int64, error) {
	row, ok, err := s.d.Store.GetByExternalID(ctx, externalID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("row %q vanished before launch", externalID)
	}
	return row.Generation, nil
}

// launchAndWait starts the tmux session (in cwd) and blocks until generation > since.
// extraEnv (caller-supplied) is injected first; ccpool's own correlation markers
// are written last so they are authoritative — hooks key the store row off
// CCPOOL_EXTERNAL_ID, so a caller must never be able to clobber it.
// autonomous injects CCPOOL_AUTONOMOUS=1 when true so the hook ask path emits a
// blocking deny for human-less sessions (pg2-2f9d).
//
// route is one of resume|resume_fresh_starting|brand_new (ensureLocked's other
// two routes, reuse_live and preflight, never reach this function — see their
// own recordLaunchOutcome calls in ensureLocked). It fires ccpool_launch_
// outcome_total once the outcome actually resolves — success, timeout, or a
// tmux/wait error — never at branch selection (design D6 round-1 semantic
// post-check finding).
func (s *Service) launchAndWait(ctx context.Context, externalID, tmuxName, csid, name, cwd string, since int64, argv []string, extraEnv map[string]string, autonomous bool, route string) (Handle, error) {
	env := make(map[string]string, len(extraEnv)+len(claudeChildMarkers)+4)
	maps.Copy(env, extraEnv)
	env["CCPOOL_EXTERNAL_ID"] = externalID
	// Read-only git calls from hooks and plugins inside a session must never
	// take index.lock; set after the caller env so it cannot be overridden.
	env["GIT_OPTIONAL_LOCKS"] = "0"
	if s.d.PoolPath != "" {
		env["CCPOOL_POOL"] = s.d.PoolPath
	}
	if autonomous {
		env["CCPOOL_AUTONOMOUS"] = "1"
	}
	// Blank the Claude child-session markers (authoritatively, after the caller
	// env) so the launched claude persists its transcript (pg2-lki6).
	for _, k := range claudeChildMarkers {
		env[k] = ""
	}
	if err := s.d.Tmux.NewSession(tmuxName, cwd, env, argv); err != nil {
		s.recordLaunchOutcome(externalID, route, "error")
		return Handle{}, fmt.Errorf("tmux new-session: %w", err)
	}
	waitFn := s.d.Wait.Wait
	if lw, ok := s.d.Wait.(LaunchWaiter); ok {
		waitFn = lw.WaitLaunch // fail fast when the launched process dies
	}
	out, err := waitFn(ctx, externalID, since)
	if err != nil {
		s.recordLaunchOutcome(externalID, route, "error")
		return Handle{}, fmt.Errorf("wait ready: %w", err)
	}
	h := Handle{ExternalID: externalID, ClaudeSessionID: csid, Name: name, TmuxSession: tmuxName, State: out.State}
	if out.TimedOut {
		s.recordLaunchOutcome(externalID, route, "timeout")
		msg := fmt.Sprintf("session %q did not reach ready before timeout (state=%s)", externalID, out.State)
		if out.Detail != "" {
			msg += "\n" + out.Detail
		}
		return h, errors.New(msg)
	}
	s.recordLaunchOutcome(externalID, route, "success")
	return h, nil
}

// recordLaunchOutcome fires ccpool_launch_outcome_total and its paired
// narration log (design D6/D11). success narrates at Info; timeout/error at
// Warn.
func (s *Service) recordLaunchOutcome(externalID, route, outcome string) {
	recordLaunchOutcomeFn(route, outcome, s.metricAttrs(externalID))
	args := append([]any{"route", route, "outcome", outcome}, sessionLogArgs(externalID)...)
	if outcome == "success" {
		slog.Info("ccpool: launch outcome", args...)
		return
	}
	slog.Warn("ccpool: launch outcome", args...)
}

// fireNotify edge-triggers the configured notifier for a transition that the
// hook does NOT see — the AskUserQuestion timeout fallback in resolveOutcome,
// which fires no Notification hook at all. No-op when no notifier is wired or
// the edge/membership test fails.
func (s *Service) fireNotify(ctx context.Context, externalID string, prior, to store.State) {
	if s.d.Notify == nil || !notify.ShouldNotify(s.d.NotifyOn, string(prior), string(to)) {
		return
	}
	csid, cwd := "", ""
	if row, ok, _ := s.d.Store.GetByExternalID(ctx, externalID); ok {
		csid, cwd = row.ClaudeSessionID, row.CWD
	}
	_ = s.d.Notify.Notify(notify.Event{Name: externalID, UUID: csid, State: string(to), CWD: cwd})
}

func orDefault(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// sleep is the injected delay; nil (tests) is a no-op so fakes need no wiring.
func (s *Service) sleep(d time.Duration) {
	if s.d.Sleep != nil {
		s.d.Sleep(d)
	}
}

// withLock runs fn while holding the per-external_id lock. A nil Locker (tests)
// is a no-op so existing fakes need no Lock wiring.
func (s *Service) withLock(externalID string, fn func() error) error {
	if s.d.Lock == nil {
		return fn()
	}
	unlock, err := s.d.Lock.Lock(externalID)
	if err != nil {
		return fmt.Errorf("lock %q: %w", externalID, err)
	}
	defer unlock()
	return fn()
}
