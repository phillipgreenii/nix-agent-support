package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cutover"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/engine"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/inputproc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/metrics"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/killshell"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sandboxdetect"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/setup"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/toolevents"
	"github.com/phillipgreenii/x/exitcode"
	"github.com/spf13/cobra"
)

// sandboxEnabledPtr converts the nullable sandbox_enabled column into an
// *int suitable for JSON encoding (nil → null, 0 → 0, 1 → 1).
func sandboxEnabledPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}

// sandboxEnabledKey returns a three-value key suitable for grouping in
// map[string]int aggregations: "on", "off", "unknown".
func sandboxEnabledKey(v sql.NullInt64) string {
	if !v.Valid {
		return "unknown"
	}
	if v.Int64 != 0 {
		return "on"
	}
	return "off"
}

// knownSubcommands lists the first-argument tokens that should route to the
// cobra CLI rather than to hook mode. Hook mode is the default when this
// binary is invoked with no arguments (as a Claude Code hook) or when the
// first argument is not a recognized CLI entry point.
var knownSubcommands = map[string]bool{
	"archive":              true,
	"baseline":             true,
	"compare":              true,
	"evaluate":             true,
	"label-propose":        true,
	"lint":                 true,
	"mark-excluded":        true,
	"replay":               true,
	"review-queue":         true,
	"report":               true,
	"set-correct-decision": true,
	"shapes":               true,
	"show":                 true,
	"spec-drift-check":     true,
	"specs":                true,
	"version":              true,
	"compare-tracker":      true,
	"corpus-rows":          true,
	"corpus-promote":       true,
	"completion":           true, // cobra builtin
	"help":                 true, // cobra builtin
	"-h":                   true,
	"--help":               true,
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "claude-extended-tool-approver",
		Short: "Claude Code extended tool approver — hook and evaluation CLI",
		Long: `claude-extended-tool-approver is a Claude Code PreToolUse hook that
evaluates tool invocations against a set of rules and logs decisions for
later analysis.

When invoked with no arguments, it runs in hook mode: reading a Claude Code
hook event from stdin and writing a decision to stdout.

When invoked with a subcommand, it acts as an evaluation CLI for querying
and analyzing the decision log.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newArchiveCmd())
	root.AddCommand(newBaselineCmd())
	root.AddCommand(newCompareCmd())
	root.AddCommand(newCompareTrackerCmd())
	root.AddCommand(newCorpusRowsCmd())
	root.AddCommand(newCorpusPromoteCmd())
	root.AddCommand(newEvaluateCmd())
	root.AddCommand(newLabelProposeCmd())
	root.AddCommand(newLintCmd())
	root.AddCommand(newMarkExcludedCmd())
	root.AddCommand(newReplayCmd())
	root.AddCommand(newReportCmd())
	root.AddCommand(newReviewQueueCmd())
	root.AddCommand(newSetCorrectDecisionCmd())
	root.AddCommand(newShapesCmd())
	root.AddCommand(newShowCmd())
	root.AddCommand(newSpecDriftCheckCmd())
	root.AddCommand(newSpecsCmd())
	root.AddCommand(newVersionCmd())
	return root
}

// Version is set at build time via -ldflags.
var Version = "dev"

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "claude-extended-tool-approver %s\n", Version)
			return err
		},
	}
}

// cliErrorExitCode maps a CLI-mode error to a process exit code: exitcode.Usage
// for a command-line mistake, exitcode.Error for anything else.
func cliErrorExitCode(err error) int {
	var ue usageError
	if errors.As(err, &ue) {
		return exitcode.Usage
	}
	return exitcode.Error
}

func main() {
	hookTimes = newPhaseTimes()
	// CLI mode: dispatch to cobra when the first argument looks like a
	// subcommand or a help flag. Otherwise fall through to hook mode.
	if len(os.Args) > 1 {
		if knownSubcommands[os.Args[1]] {
			if err := newRootCmd().Execute(); err != nil {
				var ee exitCodeError
				if errors.As(err, &ee) {
					os.Exit(ee.code)
				}
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				os.Exit(cliErrorExitCode(err))
			}
			return
		}
	}

	// Hook mode: panic recovery → abstain
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: panic: %v\n", r)
			fmt.Println("{}")
			os.Exit(0)
		}
	}()

	input, err := hookio.ParseInput(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: %v\n", err)
		fmt.Println("{}")
		os.Exit(0)
	}

	switch input.HookEventName {
	case "PreToolUse", "":
		handlePreToolUse(input)
		hookTimes.finish()
	case "PermissionRequest":
		handlePermissionRequest(input)
	case "PostToolUse":
		handlePostToolUse(input)
	case "PermissionDenied":
		handlePermissionDenied(input)
	case "PostToolUseFailure":
		handlePostToolUseFailure(input)
	case "SessionEnd":
		handleSessionEnd(input)
	default:
		fmt.Println("{}")
	}
}

// projectDirForDetect returns the directory used to resolve Claude Code
// settings for sandbox detection. CLAUDE_PROJECT_DIR is set by the harness
// when invoking hooks; the hook's CWD is the fallback.
func projectDirForDetect(input *hookio.HookInput) string {
	if d := os.Getenv("CLAUDE_PROJECT_DIR"); d != "" {
		return d
	}
	return input.CWD
}

// unattendedFromEnv reports whether the launching session flagged itself as an
// autonomous worker (hookio.AutonomousEnvVar=1, injected by `ccpool new
// --autonomous` and inherited by every hook process the session spawns).
func unattendedFromEnv() bool {
	return os.Getenv(hookio.AutonomousEnvVar) == "1"
}

// The six handlePreToolUse/handlePermissionRequest/handlePostToolUse/
// handlePermissionDenied/handleSessionEnd/handlePostToolUseFailure hook
// handlers below are THE RECORDER (pg2-cbihz's audit of every
// asklog.NewStore call site in this package): each one inserts or updates
// rows (RecordPreToolDecision, RecordRuleErrors, RecordPermissionRequest,
// ResolveApproved, RegisterBackgroundShellFromPost, RecordPermissionDenied,
// ResolveUnresolvedAll, RecordPostToolUseFailure), and handlePreToolUse
// additionally needs a read-write store to double as the killshell rule's
// shell-ownership store. All six therefore genuinely need, and keep, the
// read-write asklog.NewStore — unlike the read-only CLI subcommands
// (evaluate, show, report, baseline, compare), which now use
// asklog.NewReadOnlyStore.
func handlePreToolUse(input *hookio.HookInput) {
	// Decide attended or unattended once, up front, so the deadline timer (which
	// runs on its own goroutine) reads a fixed answer and never the input being
	// evaluated. The engine reads the same value below.
	input.Unattended = unattendedFromEnv()
	gate := startPreVerdictDeadline(input.IsUnattended())
	defer gate.disarm()

	// Open the ask-log store first so it can double as the killshell rule's
	// shell-ownership store. If it fails to open, fall back to a storeless engine
	// (killshell then fails secure → Ask).
	sandboxOn := sandboxdetect.Detect(projectDirForDetect(input))
	dbPath := asklog.DefaultDBPath()
	var store *asklog.Store
	openCause := ""
	// The open is bounded: a slow or locked database must cost the verdict at
	// most askLogOpenBudget (a storeless engine is the existing fallback), never
	// the whole hook timeout. The decision is then spooled, not dropped.
	if s, err := asklog.OpenWithinBusy(dbPath, askLogOpenBudget, askLogWriteBudget); err == nil {
		store = s
		defer func() { _ = store.Close() }()
		store.SetSandboxEnabled(sandboxOn)
	} else {
		openCause = "open: " + err.Error()
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog open: %v\n", err)
	}

	// An autonomous worker has no human to answer a permission dialog, so the engine
	// turns any Ask into a deny with instructions (hookio.NeverAskWhenUnattended). The
	// permission-mode half of that decision rides in the payload; this is the
	// environment half, read here — the process's one entry point — so the engine
	// itself never touches the environment and offline replay stays deterministic.
	// The same signal decides whether the path evaluator gets the unattended-only
	// roots (pg2-b1lir W3): an attended session never sees them.
	var shells killshell.ShellStore
	if store != nil {
		shells = store
	}
	var eng *engine.Engine
	if input.IsUnattended() {
		eng = setup.NewEngineForCWDLiveUnattended(input.CWD, shells)
	} else {
		eng = setup.NewEngineForCWDLive(input.CWD, shells)
	}
	engineVerdict, result := eng.EvaluateHookBoth(input)

	// updatedInput rewrites the Bash command through ceta's ORDERED
	// input-processor chain (internal/inputproc) — but ONLY on Approve/Ask,
	// never on NoOpinion (Abstain). This gating is DELIBERATE, not an
	// oversight, and MUST NOT be widened to include Abstain without
	// re-measuring: Claude Code matches its settings/--allowedTools allowlist
	// against the REWRITTEN command, so rewriting an abstained (allowlisted)
	// command can turn a silent auto-run into an interactive prompt. Measured
	// 2026-09-16 (run set hooktest-D round2, bead tc-7m85u item 3): an
	// `export X=1;` / `X=1 <cmd>` prefix on an otherwise-allowlisted command
	// needed `Bash(export:*)` to still auto-run — R2/R4 were denied where R3
	// (the Approve/Ask path) was allowed for the identical rewrite. See ADR
	// 0070.
	var updatedInput map[string]interface{}
	if (result.Decision == hookio.Approve || result.Decision == hookio.Ask) &&
		inputproc.Configured() && input.ToolName == "Bash" {
		if cmd, err := input.BashCommand(); err == nil {
			payload := inputproc.Payload{
				SessionID: input.SessionID,
				AgentID:   input.AgentID,
				AgentType: input.AgentType,
				CWD:       input.CWD,
			}
			if rewritten, changed := inputproc.Process(cmd, payload); changed {
				// pg2-jwilh: Claude Code's worktree-isolation guard judges the
				// REWRITTEN command and refuses e.g. `rtk git commit` in an
				// isolated session. Drop such a rewrite (the original runs, only
				// uncompacted) when cwd is a linked worktree. See ADR 0070.
				if inputproc.DropRewriteForIsolation(input.CWD, rewritten) {
					fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: input processor rewrite dropped (linked worktree; Claude Code worktree-isolation guard would refuse): %s\n", rewritten)
				} else {
					updatedInput = map[string]interface{}{
						"command": rewritten,
					}
				}
			}
		}
	}

	output := hookio.FormatOutput(result, updatedInput)
	if !gate.beginVerdict() {
		// The deadline already answered this call and ends the process; no
		// verdict follows it.
		return
	}
	_, _ = os.Stdout.Write(output)
	fmt.Fprintln(os.Stdout)
	hookTimes.mark(phaseVerdictWritten)

	// The verdict is out: bound everything after it. The watchdog ends the
	// process postVerdictWatchdog after the verdict, spooling the decision row
	// first, so a stalled event write, row write or store close cannot hold the
	// process past the hook timeout.
	stopWatchdog := startPostVerdictWatchdog(dbPath, openCause, input, result, sandboxOn)
	defer stopWatchdog()

	// ceta.* events for the tracker (shadow mode: CETA still writes its own
	// database below). Best effort, after stdout: a failure here can neither
	// change the verdict nor block the call.
	recordToolEvents(input, engineVerdict, result, sandboxOn)
	hookTimes.mark(phaseEvents)

	// Cut-over (internal/cutover): the tracker records the decision, so CETA's
	// own database write, rule_errors flush and spool drain stop. The store was
	// opened above only as the killshell rule's shell-ownership store.
	if cutover.Enabled() {
		hookTimes.mark(phaseRow)
		hookTimes.mark(phaseDrain)
		return
	}
	logPreToolDecision(store, dbPath, openCause, input, result, sandboxOn)
}

// preVerdictDeadline is how long after entry to main the hook waits for a
// verdict before answering for itself. A variable so tests can shrink it.
var preVerdictDeadline = 2000 * time.Millisecond

// deadlineExit ends the process on the deadline path (status 0, like every other
// hook answer). deadlineOut is where the deadline's decision is written. Variables
// so tests can observe both.
var (
	deadlineExit               = os.Exit
	deadlineOut      io.Writer = os.Stdout
	deadlineMarkerTo io.Writer = os.Stderr
)

// deadlineMarker is the stderr line that shows the deadline code ran.
const deadlineMarker = "claude-extended-tool-approver: pre-verdict deadline fired"

// verdictGate arbitrates between the deadline timer and the verdict write: whichever
// takes the gate first wins. A verdict write that began before the deadline completes
// and no deny follows it; a deadline answer that began first is never followed by a
// verdict.
type verdictGate struct {
	mu    sync.Mutex
	taken bool
	timer *time.Timer
}

// startPreVerdictDeadline arms the deadline, measured from process start. When it
// fires with no verdict write begun, an unattended session gets a deny whose reason
// says the approver ran out of time and the call may be issued once more; an
// attended session gets no opinion ("{}"), as a missing verdict would give. Either
// way the process then ends.
func startPreVerdictDeadline(unattended bool) *verdictGate {
	g := &verdictGate{}
	wait := preVerdictDeadline - time.Since(hookTimes.t0)
	if wait < 0 {
		wait = 0
	}
	g.timer = time.AfterFunc(wait, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.taken {
			return
		}
		g.taken = true
		fmt.Fprintf(deadlineMarkerTo, "%s after %v (unattended=%t)\n", deadlineMarker, preVerdictDeadline, unattended)
		result := hookio.RuleResult{Decision: hookio.NoOpinion}
		if unattended {
			result = hookio.RuleResult{Decision: hookio.Reject, Reason: hookio.PreVerdictDeadlineReason()}
		}
		_, _ = deadlineOut.Write(hookio.FormatOutput(result, nil))
		_, _ = fmt.Fprintln(deadlineOut)
		deadlineExit(0)
	})
	return g
}

// beginVerdict reports whether the caller may write the verdict. It returns false
// when the deadline has already answered.
func (g *verdictGate) beginVerdict() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.taken {
		return false
	}
	g.taken = true
	g.timer.Stop()
	return true
}

func (g *verdictGate) disarm() { g.timer.Stop() }

// postVerdictWatchdog is how long after the verdict is written the process
// is ended whatever it is still doing. A variable so tests can shrink it.
var postVerdictWatchdog = 1000 * time.Millisecond

// watchdogExit ends the process on the watchdog path with the same status the
// normal path ends with (0), so the verdict already written is read as it is
// today. A variable so tests can observe it instead of exiting.
var watchdogExit = os.Exit

// watchdogMarker is the stderr line that shows the watchdog code ran.
const watchdogMarker = "claude-extended-tool-approver: post-verdict watchdog fired"

// startPostVerdictWatchdog arms the watchdog and returns a function that
// disarms it. On firing it spools the decision row (unless the cut-over has the
// tracker record it) and exits. The spooled row may duplicate one the normal
// path commits at the same moment; a drain skips a (session, tool use) pair
// already in the table.
func startPostVerdictWatchdog(dbPath, openCause string, input *hookio.HookInput, result hookio.RuleResult, sandboxOn bool) func() {
	t := time.AfterFunc(postVerdictWatchdog, func() {
		fmt.Fprintf(os.Stderr, "%s after %v\n", watchdogMarker, postVerdictWatchdog)
		if !cutover.Enabled() {
			cause := "watchdog"
			if openCause != "" {
				cause += ": " + openCause
			}
			if err := asklog.AppendToSpool(dbPath, input, result, &sandboxOn, cause); err != nil {
				fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog spool FAILED, row lost: %v\n", err)
			}
		}
		watchdogExit(0)
	})
	return func() { t.Stop() }
}

// drainSpool replays spooled decision rows. It runs in the handlers that carry
// no verdict (PostToolUse, SessionEnd), bounded by the write budget.
func drainSpool(store *asklog.Store) {
	dbPath := asklog.DefaultDBPath()
	err := asklog.RunWithinCtx(askLogWriteBudget, func(ctx context.Context) error {
		_, err := store.DrainSpool(ctx, dbPath, askLogDrainMax)
		return err
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog spool drain: %v\n", err)
	}
}

// Time budgets for the ask-log, chosen so the worst case (open budget + engine
// + write budget) stays well inside the 5 s hook timeout. Variables so tests
// can shrink them.
var (
	askLogOpenBudget  = 1500 * time.Millisecond
	askLogWriteBudget = 1500 * time.Millisecond
	askLogDrainMax    = 20
)

// logPreToolDecision persists the verdict AFTER it has been written to stdout.
// It never changes the verdict and never takes longer than askLogWriteBudget:
// when the store is absent, the write fails, or the write is too slow, the
// decision is appended to the spool beside the database (asklog.AppendToSpool)
// and replayed by a later hook, so a slow database delays a row, not loses it.
func logPreToolDecision(store *asklog.Store, dbPath, openCause string, input *hookio.HookInput, result hookio.RuleResult, sandboxOn bool) {
	cause := openCause
	if store != nil {
		err := asklog.RunWithinCtx(askLogWriteBudget, func(ctx context.Context) error {
			if err := asklog.RecordPreToolDecisionCtx(ctx, store, input, result); err != nil {
				return err
			}
			// FLUSH the per-rule GENUINE-failure window (ADR 0043). The engine counted
			// into metrics.DefaultRuleErrors while deciding; this is the only point where
			// those counts can outlive the process (one process per tool call). A failure
			// to persist it is reported only; it is not part of the verdict row.
			if err := asklog.RecordRuleErrors(ctx, store, input, metrics.DefaultRuleErrors.Snapshot()); err != nil {
				fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog rule_errors: %v\n", err)
			}
			hookTimes.mark(phaseRow)
			// The spool is replayed by the PostToolUse and SessionEnd handlers,
			// which carry no verdict, never on this path.
			hookTimes.mark(phaseDrain)
			return nil
		})
		if err == nil {
			return
		}
		cause = "write: " + err.Error()
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
	}
	if cause == "" {
		cause = "no store"
	}
	if err := asklog.AppendToSpool(dbPath, input, result, &sandboxOn, cause); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog spool FAILED, row lost: %v\n", err)
		hookTimes.mark(phaseRow)
		hookTimes.mark(phaseDrain)
		return
	}
	hookTimes.mark(phaseRow)
	hookTimes.mark(phaseDrain)
	fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog row spooled (%s); %d waiting\n", cause, asklog.SpoolLen(dbPath))
}

func handlePermissionRequest(input *hookio.HookInput) {
	if cutover.Enabled() {
		// The tracker records this event; CETA writes nothing (internal/cutover).
		fmt.Println("{}")
		return
	}
	store, err := asklog.NewStore(asklog.DefaultDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog open: %v\n", err)
		fmt.Println("{}")
		return
	}
	defer func() { _ = store.Close() }()
	store.SetSandboxEnabled(sandboxdetect.Detect(projectDirForDetect(input)))

	var suggestions string
	if input.PermissionSuggestions != nil {
		suggestions = string(input.PermissionSuggestions)
	}

	if err := asklog.RecordPermissionRequest(store, input, suggestions); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
	}
	fmt.Println("{}")
}

func handlePostToolUse(input *hookio.HookInput) {
	store, err := asklog.NewStore(asklog.DefaultDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog open: %v\n", err)
		fmt.Println("{}")
		return
	}
	defer func() { _ = store.Close() }()

	// With the cut-over on the tracker records outcomes; only the background-
	// shell registration below stays (the killshell rule's ownership check).
	if !cutover.Enabled() {
		if err := asklog.ResolveApproved(store, input, ""); err != nil {
			fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
		}
	}
	// Track agent-spawned background shells (Bash run_in_background) so the
	// killshell rule can later verify ownership (hook-support parity). No-op for
	// any non-background / non-Bash event.
	if err := asklog.RegisterBackgroundShellFromPost(store, input); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
	}
	drainSpool(store)
	fmt.Println("{}")
}

func handlePermissionDenied(input *hookio.HookInput) {
	if cutover.Enabled() {
		// The tracker records this event; CETA writes nothing (internal/cutover).
		fmt.Println("{}")
		return
	}
	store, err := asklog.NewStore(asklog.DefaultDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog open: %v\n", err)
		fmt.Println("{}")
		return
	}
	defer func() { _ = store.Close() }()
	store.SetSandboxEnabled(sandboxdetect.Detect(projectDirForDetect(input)))

	if err := asklog.RecordPermissionDenied(store, input); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
	}
	fmt.Println("{}")
}

// handlePostToolUseFailure records a PostToolUseFailure event: the tool call
// was approved and ran, but the run itself failed. It is an observe-contract
// handler like handlePostToolUse/handlePermissionDenied/handleSessionEnd —
// it never influences the outcome, only records it, so it prints "{}"
// unconditionally.
func handlePostToolUseFailure(input *hookio.HookInput) {
	if cutover.Enabled() {
		// The tracker records this event; CETA writes nothing (internal/cutover).
		fmt.Println("{}")
		return
	}
	store, err := asklog.NewStore(asklog.DefaultDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog open: %v\n", err)
		fmt.Println("{}")
		return
	}
	defer func() { _ = store.Close() }()

	if err := asklog.RecordPostToolUseFailure(store, input); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
	}
	fmt.Println("{}")
}

func handleSessionEnd(input *hookio.HookInput) {
	if cutover.Enabled() {
		// The tracker records this event; CETA writes nothing (internal/cutover).
		fmt.Println("{}")
		return
	}
	store, err := asklog.NewStore(asklog.DefaultDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog open: %v\n", err)
		fmt.Println("{}")
		return
	}
	defer func() { _ = store.Close() }()

	if err := asklog.ResolveUnresolvedAll(store, input.SessionID); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: asklog: %v\n", err)
	}
	drainSpool(store)
	fmt.Println("{}")
}

// recordToolEvents appends this call's ceta.* events (see internal/toolevents).
// It is best effort: any failure, even a panic, is reported on stderr and
// otherwise ignored.
func recordToolEvents(input *hookio.HookInput, verdict, delivered hookio.RuleResult, sandboxOn bool) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: tool events: panic: %v\n", r)
		}
	}()
	evs := toolevents.PreToolUseEvents(input, verdict, delivered, sandboxOn, metrics.DefaultRuleErrors.Snapshot())
	// The verdict event carries every phase time known when it is written
	// (start and verdict_written); later phases cannot be in it.
	evs[0].Data[timingEventDataKey] = hookTimes.snapshot()
	if err := toolevents.Append(evs...); err != nil {
		fmt.Fprintf(os.Stderr, "claude-extended-tool-approver: tool events: %v\n", err)
	}
}
