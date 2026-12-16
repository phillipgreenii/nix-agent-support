package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/ccpool/internal/pane"
	"github.com/phillipgreenii/ccpool/internal/store"
)

// ErrCancelUnconfirmed means the Escape burst did not visibly interrupt the
// turn. cancelLocked leaves the row `working` and returns this so callers fail
// safely (the CLI exits non-zero; send --interrupt aborts) rather than racing a
// possibly-live turn.
var ErrCancelUnconfirmed = errors.New("cancel could not be confirmed (turn may still be running)")

const (
	// Escape burst, pinned empirically (not derived): a SINGLE Escape missed 1 of 7
	// live cancels, so the burst spans the thinking->streaming window instead of
	// betting on one keystroke. See cancelLocked for the measurement.
	escapeBurst   = 3                      // number of Escapes per cancel
	escapeSpacing = 200 * time.Millisecond // gap between Escapes

	// Pane-stability confirmation tunables (pg2-33gl fix). cancelLocked confirms a
	// cancel landed when cancelStableRun consecutive CapturePane reads are
	// byte-identical (the turn stopped animating), giving up after cancelMaxSamples
	// total reads. The stability window (cancelStableRun-1)*cancelStableInterval =
	// 1.2s exceeds the ~1s thinking-counter tick, so a LIVE turn (whose counter
	// ticks ≥1/s and whose glyph animates, or whose prose appends) can never
	// accumulate K identical reads; a stopped/rewound/idle pane is static and does.
	cancelStableInterval = 400 * time.Millisecond // gap between captures (I)
	cancelStableRun      = 4                      // identical consecutive reads to confirm (K)
	cancelMaxSamples     = 16                     // total captures before giving up (N) ≈ 6s budget
)

// confirmStable polls the pane until it is STATIC — cancelStableRun consecutive
// CapturePane reads are byte-identical — meaning the turn stopped animating, and
// the latest pane carries no live counter. It is render-independent: it does NOT
// look for "Interrupted", "⏺", "Thought for Ns", or any affordance string, so it
// works in BOTH the thinking-rewind path and the streaming-interrupt path (whose
// panes RETAIN those markers as static text) and is immune to a stale "Interrupted"
// line. Count-bounded (cancelMaxSamples), NOT clock-bounded: the loop never reads
// the clock, so it is deterministic under the frozen-Now / no-op-sleep test fakes.
func (s *Service) confirmStable(tmuxName string) (bool, error) {
	prev, err := s.d.Tmux.CapturePane(tmuxName)
	if err != nil {
		return false, fmt.Errorf("verify cancel: %w", err)
	}
	run := 1 // one sample so far
	for i := 1; i < cancelMaxSamples; i++ {
		s.sleep(cancelStableInterval) // nil-safe no-op in tests
		cur, err := s.d.Tmux.CapturePane(tmuxName)
		if err != nil {
			return false, fmt.Errorf("verify cancel: %w", err)
		}
		if cur == prev {
			run++
		} else {
			run = 1
			prev = cur
		}
		if run >= cancelStableRun && !pane.ReLiveCounter.MatchString(cur) {
			return true, nil
		}
	}
	return false, nil
}

// Cancel interrupts the current turn (Escape) and resets the session to ready.
// No Stop hook fires on a user interrupt (verified against Claude Code 2.1.170),
// so Cancel resets state itself rather than waiting for a Stop that never comes.
// It also clears the input buffer, into which the interrupt restores the
// cancelled prompt.
func (s *Service) Cancel(ctx context.Context, externalID string) error {
	return s.withLock(externalID, func() error { return s.cancelLocked(ctx, externalID) })
}

func (s *Service) cancelLocked(ctx context.Context, externalID string) error {
	tmuxName := TmuxName(s.d.Prefix, externalID)
	if !s.d.Tmux.HasSession(tmuxName) {
		return fmt.Errorf("session %q is not live", externalID)
	}
	// Nothing to interrupt if already idle (standalone cancel on a ready/idle
	// session); just normalize to ready without bursting/verifying. This is
	// one of Cancel's TWO success returns (design D6 round-1 semantic
	// post-check finding) — both count as outcome=success.
	if row, ok, err := s.d.Store.GetByExternalID(ctx, externalID); err == nil && ok &&
		(row.State == store.Ready || row.State == store.Idle) {
		_, err := s.d.Store.Transition(ctx, externalID, store.Ready, "", "")
		if err == nil {
			s.recordCancelOutcome(externalID, "success")
		}
		return err
	}
	if s.d.Control != nil {
		if row, ok, _ := s.d.Store.GetByExternalID(ctx, externalID); ok && row.ClaudeSessionID != "" {
			err := s.d.Control.Interrupt(ctx, row.ClaudeSessionID)
			if err != nil && !errors.Is(err, ErrNoControl) {
				return fmt.Errorf("interrupt: %w", err)
			}
			if err == nil {
				_ = s.d.Events.Input(s.d.Now(), externalID, "control-interrupt", "")
				return s.finishCancel(ctx, externalID, tmuxName)
			}
		}
	}
	// Brute-force a burst of Escapes spanning the thinking->streaming window; a
	// single Escape missed 1/7 in live verification (2026-06-11, real Claude on an
	// isolated socket; the miss landed in the thinking->streaming transition).
	for i := 0; i < escapeBurst; i++ {
		if i > 0 {
			s.sleep(escapeSpacing)
		}
		if err := s.d.Tmux.SendKeys(tmuxName, "Escape"); err != nil {
			return fmt.Errorf("send Escape: %w", err)
		}
	}
	// Record the Escape burst as ONE ordered input action (detail = the count).
	_ = s.d.Events.Input(s.d.Now(), externalID, "escape-burst", strconv.Itoa(escapeBurst))
	if err := s.clearInput(tmuxName); err != nil {
		return err
	}
	return s.finishCancel(ctx, externalID, tmuxName)
}

// finishCancel confirms the turn actually stopped and settles the row.
func (s *Service) finishCancel(ctx context.Context, externalID, tmuxName string) error {
	// Confirm the turn actually stopped by polling until the pane goes STATIC
	// (pane-stability), instead of grepping for an "Interrupted" marker that the
	// thinking-rewind path never prints and that stale scrollback false-matches.
	// Do NOT falsely report idle on a miss.
	confirmed, err := s.confirmStable(tmuxName)
	if err != nil {
		return err
	}
	if !confirmed {
		s.recordCancelOutcome(externalID, "unconfirmed")
		return ErrCancelUnconfirmed // row left as-is (working); caller fails safely
	}
	_, err = s.d.Store.Transition(ctx, externalID, store.Ready, "", "")
	if err == nil {
		s.recordCancelOutcome(externalID, "success")
	}
	return err
}

// recordCancelOutcome fires ccpool_cancel_total and its paired narration log
// (design D6/D11). Covers only Cancel's two success returns (the already-
// idle/ready short-circuit and the confirmed-cancel path) and
// ErrCancelUnconfirmed — cancelLocked's other, generic technical-failure
// returns (no live pane, Escape delivery, pane-capture errors) are not
// outcome states this metric tracks (design binding decision, round-1
// finding: "only ErrCancelUnconfirmed is the non-success outcome").
func (s *Service) recordCancelOutcome(externalID, outcome string) {
	recordCancel(outcome, s.metricAttrs(externalID))
	args := append([]any{"outcome", outcome}, sessionLogArgs(externalID)...)
	if outcome == "success" {
		slog.Info("ccpool: cancel outcome", args...)
		return
	}
	slog.Warn("ccpool: cancel outcome", args...)
}

// closeWithReason ends the local REPL and records WHY (ADR 0072, Decision 4).
// The reason is stamped BEFORE the tmux teardown so any observer that sees the
// session gone can already read it (the handler polls `ccpool list` every 10 s
// and must never see live=false with an empty reason for a close ccpool made).
// State is not touched (ADR 0015). If teardown then fails, the row carries a
// reason for a session tmux still reports live; the next close attempt
// re-stamps and retries. --purge skips the stamp entirely (it deletes the row
// immediately, so there is nothing to read a reason off of).
func (s *Service) closeWithReason(ctx context.Context, externalID, reason string, purge bool) error {
	return s.withLock(externalID, func() error {
		return s.closeLocked(ctx, externalID, reason, purge)
	})
}

// closeLocked is closeWithReason's body. The caller MUST hold the per-external_id
// lock (withLock): a caller that has to re-read the row under that same lock
// before deciding to close (closeStaleDeadNeedsInput) cannot re-enter
// closeWithReason, which would take the lock a second time.
func (s *Service) closeLocked(ctx context.Context, externalID, reason string, purge bool) error {
	if !purge {
		if err := s.d.Store.SetCloseReason(ctx, externalID, reason); err != nil {
			return err
		}
	}
	// Pending end_reason on the open run, BEFORE /exit (also for --purge, which
	// skips the close_reason stamp): the SessionEnd hook then finds a reason and
	// keeps it ("purge wins"), so a ccpool-initiated close is never recorded as
	// a natural `exited`.
	if err := s.d.Store.SetRunPendingReason(ctx, externalID, reason); err != nil {
		return err
	}
	tmuxName := TmuxName(s.d.Prefix, externalID)
	killed := false
	// The pane pid must be read while the session exists; the group is ended
	// after tmux teardown, which only HUPs it and so cannot end a claude that
	// ignores /exit and SIGHUP.
	pgid := 0
	if s.d.Tmux.HasSession(tmuxName) {
		pgid = s.panePGID(tmuxName)
		// deliverCommand clears the input line itself, so no separate clear here.
		// A session that stayed after /exit is not a failed close: the exit was
		// delivered, so fall through to waitGone and the force kill.
		if err := s.deliverCommand(ctx, externalID, tmuxName, "/exit"); err != nil && !errors.Is(err, ErrSessionStayed) {
			return err
		}
		if !s.waitGone(tmuxName, 3*time.Second) {
			if err := s.d.Tmux.KillSession(tmuxName); err != nil {
				return fmt.Errorf("force kill: %w", err)
			}
			killed = true
		}
	}
	// HasSession is false for a session that still EXISTS with a dead pane
	// (remain-on-exit keeps it, and background children can keep its ptys
	// alive). Skipping the kill there leaks the tmux session while the close
	// reports success, so tear down whatever remains; KillSession is a no-op
	// when the session is already gone.
	if !killed {
		if err := s.d.Tmux.KillSession(tmuxName); err != nil {
			return fmt.Errorf("force kill: %w", err)
		}
	}
	if pgid > 0 {
		how, err := s.endGroup(pgid)
		if err != nil {
			return fmt.Errorf("end pane process group: %w", err)
		}
		slog.Info("ccpool: closed pane process group", "pgid", pgid, "end", how, "reason", reason)
		if !purge {
			if err := s.d.Store.SetMeta(ctx, externalID, MetaCloseEnd, how); err != nil {
				return err
			}
		}
	}
	// Teardown succeeded: end the run (a no-op if the hook already won).
	if err := s.endOpenRun(ctx, externalID, reason, store.RunEndClose, s.now().Unix()); err != nil {
		return err
	}
	if purge {
		// Resolve the narration args BEFORE the delete: Store.Delete also
		// removes the session's metadata, so labels resolved afterwards would
		// always be empty.
		args := append([]any{"reason", reason}, sessionLogArgs(externalID)...)
		if err := s.deleteSessionLocked(ctx, externalID); err != nil {
			return err
		}
		slog.Info("ccpool: purged session", args...)
		return nil
	}
	// Non-purge close: emit the run(s) that ended (by this close or by the
	// hook) once teardown succeeded, still inside the lock. The flag makes a
	// retry after a deliverCommand error, or the next sweep, a no-op.
	// No fabricated state.
	return s.emitEndedRuns(ctx, externalID, s.metricAttrs(externalID))
}

// Close is the operator/CLI entry point: closeWithReason with reason
// "operator". The row is NOT mutated (beyond the close-reason stamp) on a
// non-purge close — ccpool no longer fabricates a settled state (ADR 0015);
// the row keeps its last OBSERVED state and is pruned later, once the Claude
// session is gone from disk. --purge additionally deletes the store row
// immediately.
func (s *Service) Close(ctx context.Context, externalID string, purge bool) error {
	return s.closeWithReason(ctx, externalID, "operator", purge)
}

// CloseReason is Close with an explicit reason (`ccpool close --reason`, or a
// programmatic caller such as Reap's cap-eviction path).
func (s *Service) CloseReason(ctx context.Context, externalID, reason string, purge bool) error {
	return s.closeWithReason(ctx, externalID, reason, purge)
}

// deliverCommand sends a raw slash-command (e.g. /exit) — NOT space-guarded,
// unlike a message: clear input, paste the command, submit.
func (s *Service) deliverCommand(ctx context.Context, externalID, tmuxName, cmd string) error {
	if s.d.Control != nil {
		if row, ok, _ := s.d.Store.GetByExternalID(ctx, externalID); ok && row.ClaudeSessionID != "" {
			var err error
			if cmd == "/exit" {
				err = s.d.Control.Stop(ctx, row.ClaudeSessionID)
			} else {
				err = s.d.Control.Run(ctx, row.ClaudeSessionID, strings.TrimPrefix(cmd, "/"))
			}
			if err == nil {
				return nil
			}
			if !errors.Is(err, ErrNoControl) {
				return err
			}
		}
	}
	if err := s.clearInput(tmuxName); err != nil {
		return err
	}
	if err := s.d.Tmux.Paste(tmuxName, cmd); err != nil {
		return err
	}
	return s.d.Tmux.SendKeys(tmuxName, "Enter")
}

// waitGone polls liveness until the session disappears or the budget elapses.
// The budget is counted in injected sleeps (s.sleep, a no-op in tests) rather
// than wall-clock time, so a test whose fake session never exits does not wait
// out the real budget.
func (s *Service) waitGone(tmuxName string, budget time.Duration) bool {
	const poll = 100 * time.Millisecond
	for waited := time.Duration(0); waited < budget; waited += poll {
		if !s.d.Tmux.HasSession(tmuxName) {
			return true
		}
		s.sleep(poll)
	}
	return !s.d.Tmux.HasSession(tmuxName)
}
