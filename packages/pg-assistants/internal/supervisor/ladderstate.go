package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"syscall"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/ladder"
)

// A ladder file is <state dir>/ladders/<id>.json: the ladder of the
// assistant's live session while it is above rung none, so a restarted daemon
// neither repeats nor loses a rung's message (4.6 of the plan). It is written
// before an action with sent=false and rewritten with sent=true once the call
// that hands the message to the control mod has succeeded.

// ladderFileVersion is the format version of a ladder file.
const ladderFileVersion = 1

// ladderFile is the content of a ladder file. Sent has no omitempty and a
// missing field reads as false (owed): a duplicate is better than a loss.
type ladderFile struct {
	Version          int       `json:"version"`
	ID               string    `json:"id"`
	SessionID        string    `json:"session_id"`
	PID              int       `json:"pid"`
	Kind             string    `json:"kind"`
	Rung             string    `json:"rung"`
	At               time.Time `json:"at"`
	Reason           string    `json:"reason"`
	Sent             bool      `json:"sent"`
	Interrupted      bool      `json:"interrupted"`
	NudgeIgnored     bool      `json:"nudge_ignored"`
	NudgeUndelivered bool      `json:"nudge_undelivered"`
	WrittenAt        time.Time `json:"written_at"`
}

// errNoLadderFile is the error readLadderFile returns when there is no file.
var errNoLadderFile = errors.New("no ladder file")

func ladderPath(stateDir, id string) (string, error) {
	path, err := stateFile(stateDir, "ladders", id, ".json")
	if err != nil {
		return "", fmt.Errorf("ladder file: %w", err)
	}
	return path, nil
}

// writeLadderFile writes f atomically (mode 0600, directory 0700).
func writeLadderFile(stateDir string, f ladderFile) error {
	path, err := ladderPath(stateDir, f.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("ladder file %s: %w", path, err)
	}
	if err := writeFileAtomic(path, append(data, '\n')); err != nil {
		return fmt.Errorf("ladder file %s: %w", path, err)
	}
	return nil
}

// readLadderFile reads and validates id's ladder file. A missing file is
// errNoLadderFile; a file that is not valid (JSON, version 1, the right id, a
// known kind and rung above none, a non-zero at) or cannot be read is another
// error.
func readLadderFile(stateDir, id string) (ladderFile, error) {
	path, err := ladderPath(stateDir, id)
	if err != nil {
		return ladderFile{}, err
	}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ladderFile{}, errNoLadderFile
	case err != nil:
		return ladderFile{}, fmt.Errorf("ladder file: %w", err)
	}
	var f ladderFile
	if err := json.Unmarshal(data, &f); err != nil {
		return ladderFile{}, fmt.Errorf("ladder file %s: %w", path, err)
	}
	if err := f.validate(id); err != nil {
		return ladderFile{}, fmt.Errorf("ladder file %s: %w", path, err)
	}
	return f, nil
}

func (f ladderFile) validate(id string) error {
	switch {
	case f.Version != ladderFileVersion:
		return fmt.Errorf("version %d, want %d", f.Version, ladderFileVersion)
	case f.ID != id:
		return fmt.Errorf("id %q, want %q", f.ID, id)
	}
	if _, ok := parseKind(f.Kind); !ok {
		return fmt.Errorf("unknown kind %q", f.Kind)
	}
	if _, ok := parseRung(f.Rung); !ok {
		return fmt.Errorf("unknown rung %q", f.Rung)
	}
	if f.At.IsZero() {
		return errors.New("at is not set")
	}
	return nil
}

// removeLadderFile deletes id's ladder file; nil when there is none.
func removeLadderFile(stateDir, id string) error {
	path, err := ladderPath(stateDir, id)
	if err != nil {
		return err
	}
	// ENOTDIR: something that is not a directory holds the ladders name, so
	// there is no file to remove.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return fmt.Errorf("ladder file: %w", err)
	}
	return nil
}

// parseKind is the ladder kind a file names: meter, disabled or exit.
func parseKind(name string) (ladder.Kind, bool) {
	for _, k := range []ladder.Kind{ladder.KindMeter, ladder.KindDisabled, ladder.KindExit} {
		if k.String() == name {
			return k, true
		}
	}
	return ladder.KindNone, false
}

// parseRung is the rung a file names: nudge, interrupt, kill or force-kill.
func parseRung(name string) (ladder.Rung, bool) {
	for _, r := range []ladder.Rung{ladder.RungNudge, ladder.RungInterrupt, ladder.RungKill, ladder.RungForceKill} {
		if r.String() == name {
			return r, true
		}
	}
	return ladder.RungNone, false
}

// state is the ladder state the file holds, its At clamped to now (a clock
// step back). Call it only on a file readLadderFile returned.
func (f ladderFile) state(now time.Time) ladder.State {
	kind, _ := parseKind(f.Kind)
	rung, _ := parseRung(f.Rung)
	at := f.At
	if at.After(now) {
		at = now
	}
	return ladder.State{
		Kind: kind, Rung: rung, At: at, Owed: !f.Sent,
		NudgeIgnored: f.NudgeIgnored, NudgeUndelivered: f.NudgeUndelivered,
	}
}

// ladderKey is what decides whether the file is written again: the rung, the
// kind, whether the message went out and whether the interrupt succeeded.
type ladderKey struct {
	kind        ladder.Kind
	rung        ladder.Rung
	sent        bool
	interrupted bool
}

// Ladder restore outcomes, the adopt event's ladder_restore_reason.
const (
	restoreNoFile      = "no_file"
	restorePIDMismatch = "pid_mismatch"
	restoreUnreadable  = "unreadable"
)

// restoreLadder runs once, when an adopted session's pane pid has been read:
// a valid ladder file whose pid equals the pane pid restores the ladder, the
// session id and the flags; otherwise the ladder is fresh, and a file that does
// not match or cannot be read is removed. It returns whether it restored and,
// when not, why.
func (l *assistantLoop) restoreLadder(ctx context.Context, now time.Time) (restored bool, reason string) {
	s := l.sess
	dir := l.s.cfg.Paths.StateDir
	f, err := readLadderFile(dir, l.a.ID)
	switch {
	case errors.Is(err, errNoLadderFile):
		return false, restoreNoFile
	case err != nil:
		l.removeLadder(ctx)
		return false, restoreUnreadable
	case f.PID != s.pid:
		l.removeLadder(ctx)
		return false, restorePIDMismatch
	}
	s.ladder = f.state(now)
	s.sessionID = f.SessionID
	s.interrupted = f.Interrupted
	s.owedReason = f.Reason
	s.rungAt = s.ladder.At
	s.ladderRestored = true
	s.written, s.fileWritten = ladderKey{s.ladder.Kind, s.ladder.Rung, f.Sent, f.Interrupted}, true
	l.reason = f.Reason
	if c := endCause(s.ladder, f.Reason); c != "" {
		s.cause = c
	}
	if s.ladder.Owed {
		// The restored rung counts as attempt 1 already made.
		s.owedAttempts, s.owedSince = 1, s.ladder.At
	}
	return true, ""
}

// writeLadder writes the ladder file from the session's state when the rung,
// the kind, sent or interrupted has changed since the last write (or a write
// failed), never while the pane pid is unknown and never at rung none. A
// failure never stops the pass: it is logged once per distinct error and the
// write is tried again on every following pass.
func (l *assistantLoop) writeLadder(ctx context.Context, now time.Time) {
	s := l.sess
	if s == nil || s.ladder.Rung == ladder.RungNone {
		return
	}
	if s.pid == 0 {
		s.fileStale = true
		return
	}
	key := ladderKey{s.ladder.Kind, s.ladder.Rung, !s.ladder.Owed, s.interrupted}
	if s.fileWritten && !s.fileStale && key == s.written {
		return
	}
	err := writeLadderFile(l.s.cfg.Paths.StateDir, ladderFile{
		Version: ladderFileVersion, ID: l.a.ID, SessionID: s.sessionID, PID: s.pid,
		Kind: s.ladder.Kind.String(), Rung: s.ladder.Rung.String(), At: s.ladder.At, Reason: s.owedReason,
		Sent: key.sent, Interrupted: s.interrupted,
		NudgeIgnored: s.ladder.NudgeIgnored, NudgeUndelivered: s.ladder.NudgeUndelivered, WrittenAt: now,
	})
	if err != nil {
		s.fileStale = true
		l.ladderFileFailed(ctx, err)
		return
	}
	s.written, s.fileWritten, s.fileStale = key, true, false
	l.ladderErr = ""
}

// removeLadder deletes the assistant's ladder file (the one cleanup rule: a
// pass that finds no session, ended() and a reset use it).
func (l *assistantLoop) removeLadder(ctx context.Context) {
	if s := l.sess; s != nil {
		s.fileWritten, s.fileStale = false, false
	}
	if err := removeLadderFile(l.s.cfg.Paths.StateDir, l.a.ID); err != nil {
		l.ladderFileFailed(ctx, err)
		return
	}
	l.ladderErr = ""
}

// ladderFileFailed logs ladder_state_write_failed once per distinct error.
func (l *assistantLoop) ladderFileFailed(ctx context.Context, err error) {
	if ending(ctx) || err.Error() == l.ladderErr {
		return
	}
	l.ladderErr = err.Error()
	l.s.event(ctx, slog.LevelWarn, evLadderStateWriteFailed, "assistant", l.a.ID, "error", l.ladderErr)
}

// owedAction is the action that re-sends rung st's message: the same kind of
// action the rung fired with. The force kill is not resent (Step repeats it on
// every pass), and a rung without a message has none.
func owedAction(st ladder.State) ladder.Action {
	switch st.Rung {
	case ladder.RungNudge:
		return ladder.ActNudge
	case ladder.RungInterrupt:
		return ladder.ActInterrupt
	case ladder.RungKill:
		if st.Kind == ladder.KindExit {
			return ladder.ActGracefulStop
		}
		return ladder.ActKill
	}
	return ladder.ActNone
}

// graceReissue reports whether the exit ladder's owed graceful stop is
// re-issued this pass instead of letting Step force-kill: fewer than two
// attempts have failed and the kill rung is younger than grace.kill.
func (l *assistantLoop) graceReissue(now time.Time) bool {
	s := l.sess
	st := s.ladder
	return st.Kind == ladder.KindExit && st.Rung == ladder.RungKill && st.Owed &&
		s.owedAttempts < 2 && now.Sub(st.At) < l.s.grace.Kill
}

// resend makes one attempt per pass to hand the owed rung's message over: the
// same text (built from the stored reason and the unchanged At), the same kind
// of action, and, once the interrupt itself has succeeded, only the stop text.
func (l *assistantLoop) resend(ctx context.Context, now time.Time) {
	s := l.sess
	st := s.ladder
	act := owedAction(st)
	if act == ladder.ActNone || ending(ctx) {
		return
	}
	attempt := s.owedAttempts + 1
	if act == ladder.ActGracefulStop {
		l.publish(now) // the stop may block for grace.kill: show its rung meanwhile
	}
	x := actCtx{prev: st, next: st, resend: true, interrupted: s.interrupted, onInterrupted: l.interruptedHook(ctx, now)}
	err := l.s.act(ctx, s.target, act, s.owedReason, x)
	if ending(ctx) && err != nil {
		return
	}
	if err == nil || attempt <= 4 || (attempt > 5 && attempt%5 == 0) {
		args := append(s.attrs(), "action", act.String(), "attempt", attempt, "rung", st.Rung.String(), "ok", err == nil)
		if err != nil {
			args = append(args, "error", err.Error())
		}
		l.s.event(ctx, slog.LevelInfo, evMessageResend, args...)
	}
	l.delivered(ctx, now, act, err)
	if err != nil {
		l.fail(act.String(), err)
	}
}

// interruptedHook is the callback perform runs after the Interrupt call
// succeeded and before the stop text is submitted: it records interrupted=true
// in the file, so a resend never repeats a successful interrupt.
func (l *assistantLoop) interruptedHook(ctx context.Context, now time.Time) func() {
	return func() {
		l.sess.interrupted = true
		l.writeLadder(ctx, now)
	}
}

// delivered accounts for the result of one attempt to hand the owed message
// over: on success the in-memory owed flag clears (it is authoritative, so a
// failed write never causes a resend loop) and the file is rewritten with
// sent=true; on failure the attempt count grows and the fifth consecutive
// failed attempt logs message_undelivered once, which degrades the row until a
// send succeeds, a higher rung supersedes it or the session ends.
func (l *assistantLoop) delivered(ctx context.Context, now time.Time, act ladder.Action, err error) {
	s := l.sess
	if !s.ladder.Owed {
		return
	}
	if err == nil {
		s.ladder.Owed = false
		s.owedAttempts, s.undelivered = 0, false
		l.writeLadder(ctx, now)
		return
	}
	if ending(ctx) {
		return
	}
	s.owedAttempts++
	if s.owedAttempts >= 5 && !s.undelivered && act != ladder.ActForceKill {
		s.undelivered = true
		l.s.event(ctx, slog.LevelWarn, evMessageUndelivered, append(s.attrs(),
			"action", act.String(), "rung", s.ladder.Rung.String(), "attempts", s.owedAttempts)...)
	}
}

// checkSessionID resets the ladder when a usage answer carries a session id
// different from the previous non-empty one and the ladder is not the exit
// ladder (a /clear started a new conversation; the file is removed and an owed
// message is dropped). The first id learned is not a reset, and neither is a
// fall in the context fraction. ladder_reset is logged, and ladder_resets
// counted, only when the prior rung was above none.
func (l *assistantLoop) checkSessionID(ctx context.Context, now time.Time, prev, id string) {
	s := l.sess
	if id == "" || prev == "" || prev == id || s.ladder.Kind == ladder.KindExit {
		return
	}
	old := s.ladder
	s.ladder = ladder.State{}
	s.skipped, s.cause, s.rungAt, s.forceRepeat = nil, "", time.Time{}, 0
	s.interrupted, s.undelivered, s.owedAttempts, s.owedReason, s.owedSince = false, false, 0, "", time.Time{}
	l.reason = ""
	if old.Rung == ladder.RungNone {
		return
	}
	l.removeLadder(ctx)
	s.ladderResets++
	l.s.event(ctx, slog.LevelInfo, evLadderReset, append(s.attrs(), "from_session_id", prev, "to_session_id", id,
		"prior_rung", old.Rung.String(), "prior_kind", old.Kind.String(), "owed_dropped", old.Owed)...)
}
