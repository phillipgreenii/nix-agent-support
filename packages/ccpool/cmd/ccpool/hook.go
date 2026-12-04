package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/config"
	"github.com/phillipgreenii/ccpool/internal/diaglog"
	"github.com/phillipgreenii/ccpool/internal/notify"
	"github.com/phillipgreenii/ccpool/internal/store"
)

type hookPayload struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`
	// ToolName/ToolInput are populated for the PreToolUse `ask` event
	// (tool_name=="AskUserQuestion"); empty/absent for the other hook events.
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	// NotificationType is populated for the Notification `notify` event --
	// hooks.json's matcher restricts it to "permission_prompt" or "idle_prompt"
	// (verified against the installed Claude Code binary's own hookInput
	// construction, 2026-09-21); empty/absent for the other hook events.
	NotificationType string `json:"notification_type"`
	// Reason is populated for the SessionEnd `end` event: clear | resume | logout
	// | prompt_input_exit | other.
	Reason string `json:"reason"`
	// Error and ErrorDetails are populated for the StopFailure `fail` event: the
	// error class (authentication_failed, rate_limit, ...) and its message.
	Error        string `json:"error"`
	ErrorDetails string `json:"error_details"`
}

// errorReason joins the StopFailure error class and detail into the reason
// stored on the row and shown by `ccpool state`; "" when the payload has none.
func (p hookPayload) errorReason() string {
	switch {
	case p.Error != "" && p.ErrorDetails != "":
		return p.Error + ": " + p.ErrorDetails
	case p.Error != "":
		return p.Error
	}
	return p.ErrorDetails
}

// askToolInput is the AskUserQuestion tool_input shape (claude 2.1.177): a list of
// questions, each carrying the prompt text we surface as the pending question.
type askToolInput struct {
	Questions []struct {
		Question    string `json:"question"`
		Header      string `json:"header"`
		MultiSelect bool   `json:"multiSelect"`
		Options     []struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"options"`
	} `json:"questions"`
}

// eventState maps the hook subcommand to the observed session FACT it records
// (ADR 0015): start→ready, stop→idle (Claude Stop = turn ended), fail→errored
// (Claude StopFailure = API error), notify→needs_input for a genuine
// permission_prompt (an idle_prompt notify is a no-op, handled before this map
// is consulted -- pg2-8p1om). None is a work judgment.
var eventState = map[string]store.State{
	"start":  store.Ready,
	"stop":   store.Idle,
	"fail":   store.Errored,
	"notify": store.NeedsInput,
}

// runHook is the CLI entrypoint. It NEVER returns nonzero on a logic failure —
// a wedged hook must not block Claude. It logs and exits 0. This never-fail
// policy is ccpool's hook contract; the sites below cite it by name.
func runHook(args []string) int {
	// Resolve the log dir independently of config.toml so logging survives a
	// config-load failure — the hook must never lose its diagnostic, because a
	// silent hang is this daemonless tool's dominant failure mode.
	stateDir := config.StateDirPath()
	if len(args) < 1 {
		logHook(stateDir, "hook: missing event arg")
		return 0
	}
	event := args[0]
	cfg, err := config.Load()
	if err != nil {
		logHook(stateDir, fmt.Sprintf("hook %s: config load: %v", event, err))
		return 0
	}
	// Wire the append-only event log so hook-driven transitions are recorded in
	// order (nil-safe — a failed Open is non-fatal, mirroring the never-fail
	// policy below).
	el := openEventLog(cfg)
	st, err := store.Open(cfg.DBPath, clock.Real{}, store.WithEventLog(el))
	if err != nil {
		logHook(stateDir, fmt.Sprintf("hook %s: store open: %v", event, err))
		return 0
	}
	// The StopFailure retry path narrates per session (retry policy exhausted).
	setSessionLabeler(st)
	defer func() { _ = st.Close() }()

	n := notify.FromConfig(cfg.Notify.Adapter, cfg.Notify.Command)
	// Build the transient-retry actuator (StopFailure in-place retry). It is
	// best-effort: a nil actuator (or any retry-path error) falls back to today's
	// `errored` transition (never-fail policy, see runHook).
	ra := &retryActuator{
		cfg:    cfg.Retry,
		store:  st,
		nudger: newTmuxNudger(cfg.Tmux.Socket),
		now:    time.Now,
		sleep:  time.Sleep,
		// Every retry metric record carries this pool and the allowlisted labels.
		poolRoot:       cfg.PoolRoot,
		labelAllowlist: cfg.Telemetry.MetricLabelAllowlist,
	}
	autonomous := os.Getenv("CCPOOL_AUTONOMOUS") == "1"
	if err := handleHookN(event, os.Stdin, st, os.Getenv("CCPOOL_EXTERNAL_ID"), n, cfg.Notify.On, ra, autonomous, os.Stdout); err != nil {
		logHook(stateDir, fmt.Sprintf("hook %s: %v", event, err))
	}
	return 0
}

// handleHook is the production entrypoint (no notifier wired = None, attended mode).
// Kept so existing tests calling handleHook still compile. envExternalID is the
// launch-injected CCPOOL_EXTERNAL_ID fallback (ADR 0015).
func handleHook(event string, stdin io.Reader, st *store.Store, envExternalID string) error {
	return handleHookN(event, stdin, st, envExternalID, notify.None{}, nil, nil, false, io.Discard)
}

// handleHookN parses the payload, resolves the row by claude_session_id (else the
// launch-env external_id), transitions, and fires the notifier on an EDGE into an
// On state — never on every tick. The edge is computed HERE, not in the
// store-polling waiter: the hook observes EVERY transition, whereas the waiter
// samples and can miss two transitions that collapse between polls, so a
// transient needs_input would otherwise go unannounced. autonomous and denyOut
// are forwarded to handleAskHook; for non-ask events they are unused.
func handleHookN(event string, stdin io.Reader, st *store.Store, envExternalID string, n notify.Notifier, on []string, ra *retryActuator, autonomous bool, denyOut io.Writer) error {
	// The `ask` event (PreToolUse/AskUserQuestion) is NOT a plain eventState entry —
	// it must additionally parse the question text — so it is handled separately.
	if event == "ask" {
		return handleAskHook(stdin, st, envExternalID, n, on, autonomous, denyOut)
	}
	if event == "end" {
		return handleEndHook(stdin, st, envExternalID)
	}
	to, ok := eventState[event]
	if !ok {
		return fmt.Errorf("unknown hook event %q", event)
	}
	var p hookPayload
	if err := json.NewDecoder(stdin).Decode(&p); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	// idle_prompt is Claude Code's benign "still sitting at the prompt" ping -- it
	// fires for ANY idling session regardless of whether anything is actually
	// pending, unlike permission_prompt (a genuine block). It must be a no-op, not
	// a needs_input transition (pg2-8p1om). hooks.json's matcher already restricts
	// the notify event to exactly these two subtypes, so skipping idle_prompt here
	// is equivalent to allow-listing permission_prompt, but degrades safely (falls
	// back to today's unconditional transition) if that invariant ever drifts.
	if event == "notify" && p.NotificationType == "idle_prompt" {
		return nil
	}
	ctx := context.Background()
	externalID, ok, err := resolveExternalID(ctx, st, p.SessionID, envExternalID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if event == "start" {
		if err := st.Upsert(ctx, externalID, p.SessionID, ""); err != nil {
			return fmt.Errorf("upsert %q: %w", externalID, err)
		}
		// Autonomous mode: prime the model up front, not just at the moment it
		// tries AskUserQuestion. The `ask` hook's deny below only fires on that
		// ONE tool call; nothing stops the model from asking the same question in
		// free-text PROSE at the end of a turn instead, which claude-transcript's
		// IsAwaitingInput heuristic then (correctly) detects as needs_input — a
		// session that genuinely waits, with no denial to unstick it (observed
		// live, 2026-09-21: pg-router-feedback-zr-50s7h.1 sat 3 days on exactly
		// this). Injecting this note at SessionStart closes that gap for the one
		// hook event that fires before any tool call exists to intercept.
		if autonomous {
			writeStartContextJSON(denyOut)
		}
	}
	// StopFailure (`fail`) transient-retry: before recording `errored`, try to
	// resume the SAME Claude session in place when the error is transient and
	// budget remains. On a successful retry the row stays out of `errored`
	// (maybeRetry returns it to `working`); the hook is done. Any retry-path
	// error or a non-retry decision falls through to today's `errored`
	// transition (never-fail policy, see runHook).
	if event == "fail" && ra != nil {
		if retried := tryRetryOnFail(ctx, ra, st, externalID, p.TranscriptPath); retried {
			return nil
		}
	}
	errReason := ""
	if event == "fail" {
		errReason = p.errorReason()
	}
	prior, err := st.TransitionWithError(ctx, externalID, to, p.SessionID, p.TranscriptPath, errReason)
	if err != nil {
		return fmt.Errorf("transition %q: %w", externalID, err)
	}
	// A `notify` needs_input edge (permission_prompt/idle_prompt) is NOT an
	// AskUserQuestion, so clear any stale AskUserQuestion text the row may still
	// carry from a prior turn — only the `ask` path sets a question, and Transition
	// preserves it on the way INTO NeedsInput. Best-effort (never-fail).
	if event == "notify" {
		_ = st.SetPendingQuestion(ctx, externalID, "")
	}
	// On a completed turn (Stop → Done), lazily stamp the transcript anchor onto
	// the oldest pending fire-and-forget turn for this session so `ccpool result`
	// can resolve its reply (pg2-12ko). FIFO-pop is the v1 correlation assumption:
	// it breaks if an interactive (blocking) reply's Stop interleaves with a
	// pending fire-and-forget turn, or if a turn ends needs_input rather than Done.
	// Documented known limitation, not a v1 requirement (see ResolveOldestPendingTurn).
	// Best-effort: a turns-resolve error MUST NOT fail the hook nor suppress the
	// notifier below (never-fail policy, see runHook) — ignore it; the transition
	// (the hook's primary job) already landed.
	if event == "stop" {
		_, _, _ = st.ResolveOldestPendingTurn(ctx, externalID, p.TranscriptPath)
		// A successful turn ended: reset the transient-retry budget so a later,
		// unrelated transient error gets a fresh attempt count rather than
		// inheriting an old one: the budget counts attempts per FAILURE STREAK, and
		// a completed turn ends the streak.
		// Best-effort — a reset failure must not fail the hook (never-fail).
		_ = st.ResetRetry(ctx, externalID)
	}
	if notify.ShouldNotify(on, string(prior), string(to)) {
		_ = n.Notify(notify.Event{Name: externalID, UUID: p.SessionID, State: string(to), CWD: p.CWD})
	}
	return nil
}

// handleAskHook handles the PreToolUse/AskUserQuestion `ask` event: it records the
// deterministic needs_input edge the instant the model invokes the tool (claude
// 2.1.177), persists the question text, and fires the notifier on the edge.
//
// Attended mode (autonomous=false, env CCPOOL_AUTONOMOUS unset): NON-BLOCKING —
// the caller exits 0 and the picker still renders for a human to attend
// (pg2-7a5b, pg2-r0zz). denyOut is ignored.
//
// Autonomous mode (autonomous=true, env CCPOOL_AUTONOMOUS=1): ADDITIONALLY emits a
// blocking PreToolUse deny JSON to denyOut (typically os.Stdout) so the tool
// never executes and no picker stalls the human-less worker. The needs_input
// record above is harmless — the picker never appears. (pg2-2f9d, D2 design.)
func handleAskHook(stdin io.Reader, st *store.Store, envExternalID string, n notify.Notifier, on []string, autonomous bool, denyOut io.Writer) error {
	var p hookPayload
	if err := json.NewDecoder(stdin).Decode(&p); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	// Defensive: the hooks.json matcher already restricts this to AskUserQuestion,
	// but guard a broader/misconfigured wiring so we never record needs_input for a
	// different tool. An empty tool_name (e.g. a minimal test payload) is tolerated.
	if p.ToolName != "" && p.ToolName != "AskUserQuestion" {
		return nil
	}
	ctx := context.Background()
	externalID, ok, err := resolveExternalID(ctx, st, p.SessionID, envExternalID)
	if err != nil {
		return err
	}
	if !ok {
		// Even with no resolvable row, an autonomous session must still be UNBLOCKED:
		// emit the deny so the picker never stalls a human-less worker.
		if autonomous {
			writeAskDenyJSON(denyOut)
		}
		return nil
	}
	// Record the deterministic needs_input edge. Transition leaves pending_question
	// untouched on the way INTO NeedsInput, so the SetPendingQuestion below survives.
	prior, err := st.Transition(ctx, externalID, store.NeedsInput, p.SessionID, p.TranscriptPath)
	if err != nil {
		return fmt.Errorf("transition %q: %w", externalID, err)
	}
	if err := st.SetPendingQuestion(ctx, externalID, askQuestionText(p.ToolInput)); err != nil {
		return fmt.Errorf("set pending question %q: %w", externalID, err)
	}
	// Fire the notifier on the working→needs_input edge, exactly like the existing
	// needs_input path.
	if notify.ShouldNotify(on, string(prior), string(store.NeedsInput)) {
		_ = n.Notify(notify.Event{Name: externalID, UUID: p.SessionID, State: string(store.NeedsInput), CWD: p.CWD})
	}
	// Autonomous mode: the blocking deny SUPERSEDES the non-blocking detection for
	// this session (the record above is harmless — the picker never blocks because
	// the tool never executes). Attended sessions skip this and keep today's
	// non-blocking behavior (pg2-7a5b).
	if autonomous {
		writeAskDenyJSON(denyOut)
	}
	return nil
}

// autonomousGuidance is the shared "what to do instead of asking" text, used by
// BOTH the ask-hook deny (below) and the SessionStart additionalContext (see
// writeStartContextJSON) — defined once so the two surfaces cannot drift apart.
// It MUST tell the model the channel is intentionally closed (autonomous mode)
// and what to do instead — a BARE denial/note can read as "user went away" and
// make the model give up (D2 caveat). It MUST say to file a bead labeled human,
// never merely "record with bd comment": a comment on the bead already being
// worked is exactly as invisible to a later human sweep as a hung tmux pane —
// nothing queries for it (observed live, 2026-09-21: pg-router-feedback-
// zr-50s7h.1 sat 3 days needs_input on a prose question with no bead at all —
// the old wording, "record with bd comment", would not have surfaced it
// either).
const autonomousGuidance = "Autonomous mode: there is no human watching this session. Do NOT ask a question and wait for a reply — not via AskUserQuestion, and not by ending a turn on an open question in prose either. Proceed with your best judgment. If a decision genuinely needs a human, file it as its own bead labeled `human` describing exactly what's undecided, then continue or close/hand back your own bead normally."

// askDenyReason is the autonomous-mode denial fed back to the model when it
// invokes AskUserQuestion. Pairs with pg-router's prompt-forbid lever.
const askDenyReason = autonomousGuidance

// writeAskDenyJSON emits the PreToolUse structured-deny payload (claude hooks
// spec: code.claude.com/docs/en/hooks.md). Printed to stdout with exit 0, it
// makes claude skip the tool, show no picker, and feed the reason back to the
// model so it continues the turn. Best-effort: an encode error must not fail the
// hook (never-fail policy, see runHook).
func writeAskDenyJSON(w io.Writer) {
	type hookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	}
	payload := struct {
		HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
	}{HookSpecificOutput: hookSpecificOutput{
		HookEventName:            "PreToolUse",
		PermissionDecision:       "deny",
		PermissionDecisionReason: askDenyReason,
	}}
	_ = json.NewEncoder(w).Encode(payload)
}

// writeStartContextJSON emits the SessionStart structured-output payload (claude
// hooks spec: code.claude.com/docs/en/hooks.md) carrying autonomousGuidance as
// additionalContext, so an autonomous session is primed with the "don't ask,
// file a human bead instead" instruction from its very first turn — before any
// tool call exists for writeAskDenyJSON's PreToolUse deny to intercept. Printed
// to stdout with exit 0, exactly like writeAskDenyJSON. Best-effort: an encode
// error must not fail the hook (never-fail policy, see runHook).
func writeStartContextJSON(w io.Writer) {
	type hookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	}
	payload := struct {
		HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
	}{HookSpecificOutput: hookSpecificOutput{
		HookEventName:     "SessionStart",
		AdditionalContext: autonomousGuidance,
	}}
	_ = json.NewEncoder(w).Encode(payload)
}

// askQuestionText extracts the human-facing question text from an AskUserQuestion
// tool_input. It uses questions[0].question; when there are multiple questions it
// joins their text with "; ". A malformed/empty input yields "" (best-effort —
// the never-fail policy means a parse miss must not block the picker).
func askQuestionText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var in askToolInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return ""
	}
	parts := make([]string, 0, len(in.Questions))
	for _, q := range in.Questions {
		if q.Question != "" {
			parts = append(parts, q.Question)
		}
	}
	return strings.Join(parts, "; ")
}

// handleEndHook is the SessionEnd hook: it ends the session's open run as a
// natural exit. It takes NO ccpool lock and writes only the local store (no OTLP).
// The shared FinalizeRun keeps a pending end_reason (a ccpool-initiated close,
// including --purge, wrote it BEFORE /exit) and otherwise records `exited`;
// end_source is `hook` and ended_at the hook's own timestamp either way. A
// SessionEnd of reason clear|resume is a Claude-level session change, not the end
// of the tmux process, so it MUST NOT end the run as exited. A row with no open
// run (legacy, or already ended) is a no-op.
func handleEndHook(stdin io.Reader, st *store.Store, envExternalID string) error {
	var p hookPayload
	if err := json.NewDecoder(stdin).Decode(&p); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	if p.Reason == "clear" || p.Reason == "resume" {
		return nil
	}
	ctx := context.Background()
	externalID, ok, err := resolveExternalID(ctx, st, p.SessionID, envExternalID)
	if err != nil || !ok {
		return err
	}
	run, ok, err := st.OpenRunFor(ctx, externalID)
	if err != nil || !ok {
		return err
	}
	_, err = st.FinalizeRun(ctx, run.ID, "exited", store.RunEndHook, st.Now().Unix())
	return err
}

// resolveExternalID finds the row's external_id by claude_session_id==session_id,
// else falls back to the launch-env CCPOOL_EXTERNAL_ID (ADR 0015). Returns
// ok=false (not an error) when neither resolves.
func resolveExternalID(ctx context.Context, st *store.Store, sessionID, envExternalID string) (string, bool, error) {
	if sessionID != "" {
		if s, ok, err := st.GetByClaudeSessionID(ctx, sessionID); err != nil {
			return "", false, err
		} else if ok {
			return s.ExternalID, true, nil
		}
	}
	if envExternalID != "" {
		return envExternalID, true, nil
	}
	return "", false, nil
}

// logHook appends one structured JSONL diagnostic line to
// <state-dir>/diagnostics.jsonl. Every logHook call records a hook FAILURE, so
// the level is always "error". Best-effort: an Open/write error is swallowed (a
// wedged hook must never block Claude — never-fail policy, see runHook),
// mirroring the prior hook.log behavior. The lowercase time/level/msg schema is
// what the otelcol
// filelog receiver parses (see internal/diaglog).
func logHook(stateDir, msg string) {
	lg, err := diaglog.Open(filepath.Join(stateDir, "diagnostics.jsonl"))
	if err != nil {
		return
	}
	_ = lg.Log(time.Now(), "error", msg)
}
