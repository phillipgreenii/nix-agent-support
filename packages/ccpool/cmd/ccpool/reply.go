package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/config"
	"github.com/phillipgreenii/ccpool/internal/session"
	"github.com/phillipgreenii/ccpool/internal/store"
	"github.com/phillipgreenii/x/exitcode"
)

func runReply(args []string) int {
	fs := flag.NewFlagSet("reply", flag.ExitOnError)
	noWait := fs.Bool("no-wait", false, "deliver and return immediately")
	queue := fs.Bool("queue-message", false, "deliver into Claude's native queue (fire-and-forget)")
	interrupt := fs.Bool("interrupt", false, "cancel the current turn, then deliver")
	command := fs.Bool("command", false, "the prompt is a slash command or skill (/plugin:skill args): deliver it as typed, without the leading-slash guard")
	confirmIngest := fs.Duration("confirm-ingest", 0, "after a fire-and-forget delivery, confirm the model started a turn within this window; exit 25 if not, exit 26 if the recorder could not say (0 = no check)")
	pos := parseInterspersed(fs, args) // flags may follow the positional external_id/prompt
	if len(pos) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ccpool reply <external_id> <prompt> [--no-wait] [--queue-message] [--interrupt] [--command] [--confirm-ingest dur]")
		return 2
	}
	externalID := pos[0]
	prompt := pos[1]
	// A prompt starting with "/" is a slash command to Claude, which drops the
	// space-guarded form silently (no turn, no transcript). Refuse before
	// anything is resolved or delivered rather than lose it; --command delivers
	// it verbatim.
	if !*command && startsWithSlash(prompt) {
		fmt.Fprintln(os.Stderr, "reply: the prompt starts with \"/\", which Claude treats as a slash command; pass --command to deliver a slash command or skill as typed (a plain message cannot start with \"/\")")
		return exitcode.Usage
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("reply: config load failed", "err", err)
		return 1
	}
	// Admission: a prompt is work, so a hit usage window refuses it up front,
	// before the session is resumed or anything is delivered.
	if code, refused := refuseOnUsageLimit("reply", cfg); refused {
		return code
	}
	// No recorder pre-gate: whether a session is recorded is the recorder's
	// concern. A fact read reply needs (resumability, delivery confirmation)
	// retries on its own and fails with a final error naming the recorder.
	el := openEventLog(cfg)
	st, err := store.Open(cfg.DBPath, clock.Real{}, store.WithEventLog(el))
	if err != nil {
		slog.Error("reply: store open failed", "err", err)
		return 1
	}
	setSessionLabeler(st)
	defer func() { _ = st.Close() }()

	svc := session.New(newSessionDeps(cfg, st, el))

	cwd := cfg.Claude.DefaultCwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	// Resume if cold, then send.
	if _, err := svc.Ensure(context.Background(), externalID, cwd, cfg.Claude.DefaultModel, session.EnsureOpts{}); err != nil {
		slog.Error("reply: ensure failed", "err", err)
		return 1
	}
	mode := session.ModeRefuseIfBusy
	switch {
	case *interrupt:
		mode = session.ModeInterrupt
	case *queue:
		mode = session.ModeQueue
	case *noWait:
		mode = session.ModeNoWait
	}
	send := svc.SendWithConfirm
	if *command {
		send = svc.SendCommandWithConfirm
	}
	res, err := send(context.Background(), externalID, prompt, mode, *confirmIngest)
	if err != nil {
		// This one call site covers both genuinely-unexpected failures AND the
		// named, dedicated-exit-code business outcomes replyExitCode maps below
		// (busy/cancel-unconfirmed/prompt-not-ingested) — those are part of the
		// CLI's own documented outcome vocabulary for callers, not operational
		// diagnostics, and the two are not safely separable at this call site
		// without restructuring error handling beyond this packet's scope. Left
		// on fmt.Fprintln rather than migrated to slog (D3).
		fmt.Fprintln(os.Stderr, "reply:", err)
		return replyExitCode(err)
	}
	// Fire-and-forget modes deliver and return immediately with no reply. Record a
	// pending turn keyed by a fresh turn-id and PRINT that id so the caller can
	// retrieve the reply later via `ccpool result <turn-id>` (pg2-12ko). The Stop
	// hook lazily stamps the transcript anchor onto this turn when it completes.
	if mode == session.ModeNoWait || mode == session.ModeQueue {
		turnID := uuid.NewString()
		if err := st.InsertTurn(context.Background(), store.Turn{TurnID: turnID, ExternalID: externalID, Prompt: prompt}); err != nil {
			slog.Error("reply: record pending turn failed", "err", err)
			return 1
		}
		fmt.Println(turnID)
		return 0
	}
	switch res.State {
	case store.Idle:
		fmt.Println(res.Reply)
		return 0
	case store.NeedsInput:
		fmt.Fprintln(os.Stderr, "needs input — attach with: ccpool attach", externalID)
		return exitNeedsInput
	case store.Errored:
		fmt.Fprintln(os.Stderr, "turn failed")
		return exitTurnFailed
	}
	if res.TimedOut {
		fmt.Fprintln(os.Stderr, "timed out")
		return exitcode.Timeout
	}
	return 0
}

// startsWithSlash reports whether the first non-blank character of prompt is "/".
func startsWithSlash(prompt string) bool {
	return strings.HasPrefix(strings.TrimLeft(prompt, " \t"), "/")
}

// replyExitCode maps a Send error to reply's CLI exit code (see exitcodes.go).
// ErrCancelUnconfirmed is the `--interrupt`-could-not-confirm case; sendLocked
// wraps it as "interrupt: %w", so errors.Is sees through the wrap. 1 stays the
// generic catch-all.
func replyExitCode(err error) int {
	switch {
	case errors.Is(err, session.ErrBusy):
		return exitSessionBusy
	case errors.Is(err, session.ErrCancelUnconfirmed):
		return exitCancelUnconfirmed
	case errors.Is(err, session.ErrPromptNotIngested):
		return exitPromptNotIngested
	case errors.Is(err, session.ErrIngestUnknown):
		return exitIngestUnknown
	default:
		return exitcode.Error
	}
}
