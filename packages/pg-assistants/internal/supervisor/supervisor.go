package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/blocks"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/control"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/ladder"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/quota"
	"github.com/phillipgreenii/x/jsonllogger"
	"github.com/phillipgreenii/x/tmux"
)

// Tmux is the part of x/tmux's Client the supervisor uses.
type Tmux interface {
	NewSession(ctx context.Context, name, cwd string, env, argv []string) error
	State(ctx context.Context, name string) (tmux.SessionState, error)
	PanePID(ctx context.Context, name string) (int, error)
	PaneCurrentPath(ctx context.Context, name string) (string, error)
	Dead(ctx context.Context, name string, tailLines int) (tmux.DeadInfo, error) // the daemon reads 40 lines
	List(ctx context.Context) ([]string, error)
	Kill(ctx context.Context, name string) error
}

// Control is the part of control's Client the supervisor uses.
type Control interface {
	Usage(ctx context.Context, pid int, now time.Time) (control.Usage, error)
	Submit(ctx context.Context, pid int, text string) error
	Interrupt(ctx context.Context, pid int) error
	Stop(ctx context.Context, pid int, escalate time.Duration) error
	Signal(ctx context.Context, pid int) error
}

// Trust reads and writes Claude's folder trust for an assistant's directory.
type Trust interface {
	IsTrusted(cwd string) (bool, error)
	Ensure(cwd string) error
}

// Deps are the supervisor's collaborators.
type Deps struct {
	Tmux    Tmux
	Control Control
	Trust   Trust
	Blocks  *blocks.Tracker // seeded by the caller from the previous status.json
	// Quota reads an assistant's consumption for its [assistant.quota] meter;
	// nil (or an assistant without a quota) means no quota meter.
	Quota quota.Source
	// Transcript reads a session's transcript for idle detection; nil means
	// no idle detection.
	Transcript Transcript
	Status     *StatusBoard
	Events     *slog.Logger // a jsonllogger logger built with EventLogOptions
	// Go starts a named loop: lifecycle.Group.Go in production. A loop
	// returns nil when its context ends; an error would begin shutdown.
	Go    func(name string, fn func(ctx context.Context) error)
	NewID func() string                          // a fresh UUID v4, the new session's id
	Stat  func(path string) (os.FileInfo, error) // os.Stat in production
	// Location is the zone a message prints its deadline in: the process's
	// local zone in production (set only by the daemon's command). The package
	// never reads the process zone itself, so a test passes a fixed zone; nil
	// means UTC.
	Location *time.Location
}

// Call budgets (ADR 0134): every tmux call tmuxTimeout; usage, submit,
// interrupt and stop --signal control.CallTimeout; a graceful stop
// grace.kill plus control.StopMargin. Each call gets its own context with
// that deadline, and the clients put the same value on their cmdrun.Call.
const (
	tmuxTimeout = 10 * time.Second
	// quotaTimeout bounds one recorder read for a quota meter.
	quotaTimeout = 20 * time.Second
	// tickMargin is added to a loop's supervision interval and grace.kill to
	// bound one whole pass, which may hold a graceful stop.
	tickMargin = 30 * time.Second
	// heartbeatEvery is how often the status file is written whatever the
	// loops do, so a loop blocked in a graceful stop does not make it stale.
	heartbeatEvery = 15 * time.Second
	// deadTailLines is how much of a dead pane's output is kept.
	deadTailLines = 40
	// slowReadAfter is the duration over which a successful usage read is
	// logged once as usage_slow.
	slowReadAfter = 5 * time.Second
	// stalledMargin is the margin the loop_silent event adds to a row's
	// supervision interval and grace.kill: a healthy pass is published at its
	// end, and the file is written up to one heartbeat later.
	stalledMargin = 60 * time.Second
	// sampleEvery is how often context_sample repeats while a session's
	// context is at or above its nudge point.
	sampleEvery = 15 * time.Minute
)

// usageFailingAt are the durations of continuous usage failure at which
// usage_failing is logged again.
var usageFailingAt = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// passBudget bounds one supervision pass: the interval, the longest graceful
// stop (grace.kill) and tickMargin. The orphan loop uses the global interval.
func passBudget(interval, graceKill time.Duration) time.Duration {
	return interval + graceKill + tickMargin
}

// The usage failure classes (status meter_error, usage_failed's class).
const (
	classNoControl = "no_control"
	classNoProcess = "no_process"
	classBusy      = "busy"
	classTimeout   = "timeout"
	classOther     = "other"
)

// usageClass is the failure class of a usage error.
func usageClass(err error) string {
	switch {
	case errors.Is(err, control.ErrNoControl):
		return classNoControl
	case errors.Is(err, control.ErrNoProcess):
		return classNoProcess
	case errors.Is(err, control.ErrBusy):
		return classBusy
	case errors.Is(err, context.DeadlineExceeded):
		return classTimeout
	}
	return classOther
}

// The status hints.
const (
	permissionPromptHint = "did not exit after the nudge (a permission prompt?)"
	nudgeUndeliveredHint = "nudge not delivered"
)

func noContextHint(id string) string {
	return "no context reading yet (model id not accepted? first message unanswered?): pg-assistants attach " + id
}

func controlModHint(id string) string {
	return "control mod not answering (shell startup waiting? trust dialog? plugin disabled?): pg-assistants attach " + id
}

// The status wait reasons: why a not-running, enabled assistant was not
// started on its last pass. waitScheduled: no start tick was due (the status
// wait_until is the next one).
const (
	waitScheduled  = "scheduled"
	waitBackoff    = "backoff"
	waitBlockHold  = "block_hold"
	waitMissingCwd = "missing_cwd"
	waitOrphanCwd  = "orphan_cwd" // an orphan session's pane shares the assistant's directory; WaitUntil is the bound of the hold
)

// The daemon's own events. The ladder actions log under their
// ladder.Action names (nudge, interrupt, kill, force_kill, graceful_stop);
// x/lifecycle logs the loop and shutdown events.
const (
	evStart             = "start"
	evStartFailed       = "start_failed"
	evStartStalled      = "start_stalled"
	evAdopt             = "adopt"
	evExited            = "exited"
	evUsageFailed       = "usage_failed"
	evQuotaFailed       = "quota_failed"
	evWindowMismatch    = "window_mismatch"
	evActionFailed      = "action_failed"
	evConfigProblem     = "config_problem"
	evOrphan            = "orphan"
	evOrphanCwdHold     = "orphan_cwd_hold"
	evOrphanCwdExpired  = "orphan_cwd_hold_expired"
	evLoopPanic         = "loop_panic"
	evStatusWriteFailed = "status_write_failed"
	evHintRaised        = "hint_raised"
	evUsageFailing      = "usage_failing"
	evUsageRecovered    = "usage_recovered"
	evUsageSlow         = "usage_slow"
	evContextSample     = "context_sample"
	evSuperviseOverrun  = "supervise_overrun"
	evLoopSilent        = "loop_silent"
	evForceKill         = "force_kill"

	evLadderStateWriteFailed = "ladder_state_write_failed"
	evLadderRestored         = "ladder_restored"
	evLadderReset            = "ladder_reset"
	evMessageResend          = "message_resend"
	evMessageDropped         = "message_dropped"
	evMessageUndelivered     = "message_undelivered"
)

// EventLogOptions are the jsonllogger options for the events log: each line
// is {ts, level, event, service, assistant, session_id, pid, ...}, the event
// name being slog's message.
func EventLogOptions() []jsonllogger.Option {
	return []jsonllogger.Option{
		jsonllogger.WithService("pg-assistants"),
		jsonllogger.WithKeyRenames(map[string]string{slog.TimeKey: "ts", slog.MessageKey: "event"}),
	}
}

// supervisor is the state Run's loops share. Everything a loop writes here is
// mutex-guarded memory; no lock is held across I/O.
type supervisor struct {
	cfg   config.Config
	d     Deps
	grace ladder.Grace
	flush chan struct{} // end-of-tick requests to the heartbeat; a send never blocks

	// valid holds the ids of the assistants with a loop, problem those of the
	// assistants with config problems. Both are written before any loop
	// starts and only read after.
	valid, problem map[string]bool

	// every is each valid assistant's supervision interval; written before any
	// loop starts and only read after.
	every   map[string]time.Duration
	started time.Time // when Run began: a silent row with no pass yet counts from it

	loopsTotal    atomic.Int64 // supervision passes completed by every loop
	overrunsTotal atomic.Int64
	lastOverrun   atomic.Int64 // unix nanoseconds of the latest overrun; 0 for none

	mu      sync.Mutex
	orphans map[string]bool // sessions with an orphan loop running

	listErr string          // the session list error last logged; owned by the sweep loop
	silent  map[string]bool // rows reported as loop_silent; owned by the heartbeat
}

// Run supervises cfg's assistants. It starts, through d.Go, one loop per
// assistant without Problems ("assistant:<id>"; its first pass at once, then
// every supervision interval, min(supervision.interval, a.Tick); a start is
// attempted only on the assistant's own tick), the orphan sweep ("orphans",
// every supervision interval; each session no valid assistant supervises gets
// "orphan:<name>") and the heartbeat ("heartbeat", which writes the status
// file every 15 s and at the end of every pass). An assistant with Problems
// gets no loop: its status shows the config error, and a session of it is
// handled as an orphan. Run returns nil once ctx is done; the caller's run
// group waits for the loops. Nothing here touches a tmux session on
// shutdown: every in-flight call is cancelled and the sessions keep running.
//
// The loops are isolated from each other (ADR 0134): each makes its own
// assistant's tmux and pg-claude-control calls, each call bounded by its own
// timeout, and no loop waits on another.
func Run(ctx context.Context, cfg config.Config, d Deps) error {
	s := &supervisor{
		cfg:     cfg,
		d:       d,
		grace:   ladder.Grace{Interrupt: cfg.Grace.Interrupt, Kill: cfg.Grace.Kill},
		flush:   make(chan struct{}, 1),
		valid:   map[string]bool{},
		problem: map[string]bool{},
		orphans: map[string]bool{},
		every:   map[string]time.Duration{},
		silent:  map[string]bool{},
		started: time.Now(),
	}
	s.d.Status.UpdateDaemon(func(ds *DaemonStatus) { ds.SuperviseIntervalS = s.superviseInterval().Seconds() })
	var loops []*assistantLoop
	for _, a := range cfg.Assistants {
		if len(a.Problems) > 0 {
			s.problem[a.ID] = true
			s.configError(ctx, a)
			continue
		}
		s.valid[a.ID] = true
		s.every[a.ID] = a.SuperviseEvery(cfg.Supervision)
		loops = append(loops, &assistantLoop{s: s, a: a, interval: s.every[a.ID]})
	}
	for _, l := range loops {
		name := "assistant:" + l.a.ID
		d.Go(name, s.guard(name, l.a.ID, l.panicked, l.run))
	}
	d.Go("orphans", s.guard("orphans", "", nil, s.sweep))
	d.Go("heartbeat", s.guard("heartbeat", "", nil, s.heartbeat))
	<-ctx.Done()
	return nil
}

// configError records an assistant that will not run: each problem as a
// config_problem event, and all of them as its status's config error.
func (s *supervisor) configError(ctx context.Context, a config.Assistant) {
	msgs := make([]string, len(a.Problems))
	for i, p := range a.Problems {
		msgs[i] = p.Error()
		s.event(ctx, slog.LevelWarn, evConfigProblem, "assistant", a.ID, "field", p.Field, "error", p.Msg)
	}
	s.d.Status.Set(AssistantStatus{ID: a.ID, Enabled: a.Enabled, ConfigError: strings.Join(msgs, "; ")})
}

func (s *supervisor) event(ctx context.Context, level slog.Level, name string, args ...any) {
	s.d.Events.Log(ctx, level, name, args...)
}

// superviseInterval is the global [supervision] interval (the orphan loops'
// cadence), the default when the config does not hold one.
func (s *supervisor) superviseInterval() time.Duration {
	if s.cfg.Supervision.Interval > 0 {
		return s.cfg.Supervision.Interval
	}
	return config.DefaultSuperviseInterval
}

// quotaInterval is the [supervision] quota_interval, the default when unset.
func (s *supervisor) quotaInterval() time.Duration {
	if s.cfg.Supervision.QuotaInterval > 0 {
		return s.cfg.Supervision.QuotaInterval
	}
	return config.DefaultQuotaInterval
}

// guard turns body into a named loop for Deps.Go. A panic in body is
// recovered, logged as loop_panic with its stack, reported to onPanic, and
// body runs again after the restart backoff, which doubles on each panic from
// restart.backoff_initial up to restart.backoff_max and starts over once body
// ran restart.min_uptime without one. The loop returns nil when body returns
// or ctx ends.
func (s *supervisor) guard(name, assistant string, onPanic func(msg string), body func(context.Context)) func(context.Context) error {
	return func(ctx context.Context) error {
		var wait time.Duration
		for {
			began := time.Now()
			p, stack := recovered(ctx, body)
			if p == nil {
				return nil
			}
			if time.Since(began) >= s.cfg.Restart.MinUptime {
				wait = 0
			}
			wait = s.backoff(wait)
			msg := fmt.Sprintf("panic: %v", p)
			args := []any{"loop", name, "error", msg, "stack", stack, "restart_in_s", wait.Seconds()}
			if assistant != "" {
				args = append(args, "assistant", assistant)
			}
			s.event(ctx, slog.LevelError, evLoopPanic, args...)
			if onPanic != nil {
				onPanic(fmt.Sprintf("%s (loop restarts in %s)", msg, wait))
			}
			if !sleep(ctx, wait) {
				return nil
			}
		}
	}
}

// recovered runs body and returns what it panicked with, and the stack.
func recovered(ctx context.Context, body func(context.Context)) (p any, stack string) {
	defer func() {
		if r := recover(); r != nil {
			p, stack = r, string(debug.Stack())
		}
	}()
	body(ctx)
	return nil, ""
}

// sleep waits d, or until ctx ends, which it reports as false.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// backoff is the restart backoff after one more crash, given the previous
// one (0 for none): restart.backoff_initial, then double, never above
// restart.backoff_max.
func (s *supervisor) backoff(prev time.Duration) time.Duration {
	r := s.cfg.Restart
	return min(max(2*prev, r.BackoffInitial), r.BackoffMax)
}

// heartbeat writes the status file every heartbeatEvery and whenever a loop
// asks at the end of its tick. It is the only caller of Status.Flush, so no
// loop ever waits on the file. A write failure is logged when it starts and
// whenever its message changes.
func (s *supervisor) heartbeat(ctx context.Context) {
	t := time.NewTicker(heartbeatEvery)
	defer t.Stop()
	var failing string
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.flush:
		}
		err := s.d.Status.Flush(time.Now())
		switch {
		case err == nil:
			failing = ""
		case err.Error() != failing:
			failing = err.Error()
			s.event(ctx, slog.LevelError, evStatusWriteFailed, "error", failing)
		}
		s.checkSilent(ctx, time.Now())
	}
}

// checkSilent logs loop_silent once per episode for each assistant row whose
// last pass began more than B ago, B being its supervision interval plus
// grace.kill plus stalledMargin (a row with no pass yet counts from the
// daemon's start). The row recovering ends the episode. Only the heartbeat
// calls it, which is why a loop that is stuck can still be reported.
func (s *supervisor) checkSilent(ctx context.Context, now time.Time) {
	for id, every := range s.every {
		st, ok := s.d.Status.Get(id)
		if !ok {
			continue
		}
		last := st.LastTick
		if last.IsZero() {
			last = s.started
		}
		bound := every + s.grace.Kill + stalledMargin
		age := now.Sub(last)
		switch {
		case age <= bound:
			delete(s.silent, id)
		case !s.silent[id]:
			s.silent[id] = true
			s.event(ctx, slog.LevelWarn, evLoopSilent, "assistant", id, "silent_for_s", age.Seconds(), "bound_s", bound.Seconds())
		}
	}
}

// requestFlush asks the heartbeat to write the status file, without waiting.
func (s *supervisor) requestFlush() {
	select {
	case s.flush <- struct{}{}:
	default: // a write is already asked for
	}
}

// tickTime is the time a loop uses for a tick it runs at now: the scheduled
// tick (start plus a whole number of ticks) when now is within a small slack
// of it, else now. A tick runs a little after its scheduled time, by an
// amount that varies, so raw readings that should be whole ticks apart (a
// 5 minute grace, a 1 minute backoff) would compare a tick late about half
// the time. The result is now shifted by that small difference, so it keeps
// now's wall clock, which block reset times are compared with.
func tickTime(start, now time.Time, tick time.Duration) time.Time {
	slack := min(time.Second, tick/4)
	n := int64((now.Sub(start) + tick/2) / tick)
	off := start.Add(time.Duration(n) * tick).Sub(now)
	if off > -slack && off < slack {
		return now.Add(off)
	}
	return now
}

// ticker runs tick at once and then every d until ctx ends or tick reports
// it is done, passing each tick's time (tickTime).
func ticker(ctx context.Context, d time.Duration, tick func(now time.Time) (done bool)) {
	if d <= 0 {
		d = config.DefaultTick // config never allows it; time.NewTicker would panic
	}
	start := time.Now()
	t := time.NewTicker(d)
	defer t.Stop()
	now := start
	for {
		if tick(now) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now = tickTime(start, time.Now(), d)
		}
	}
}

// bounded runs f with a context bounded by d, or not at all once ctx has ended.
func bounded(ctx context.Context, d time.Duration, f func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return f(cctx)
}

// ending reports whether a tick's ctx was cancelled, which happens only when
// the daemon shuts down: then nothing more is done, logged or counted. (A
// tick or call that runs out of time ends with DeadlineExceeded instead.)
func ending(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// target is the session an action is for.
type target struct {
	name      string // the tmux session name
	pid       int    // the pane pid; 0 while it is not known
	sessionID string
}

// attrs are the event keys naming t.
func (t target) attrs() []any {
	args := []any{"assistant", t.name}
	if t.sessionID != "" {
		args = append(args, "session_id", t.sessionID)
	}
	if t.pid != 0 {
		args = append(args, "pid", t.pid)
	}
	return args
}

var errNoPID = errors.New("the pane pid is not known")

// act performs a ladder action on t and logs it: under the action's own name
// when it worked, as action_failed naming it when it did not. Either way the
// ladder has moved on. A stop or signal for a process that no longer exists
// worked (the session is already going). During shutdown nothing is logged.
func (s *supervisor) act(ctx context.Context, t target, act ladder.Action, reason string, x actCtx) error {
	if act == ladder.ActNone {
		return nil
	}
	gone, err := s.perform(ctx, t, act, reason, x)
	if ending(ctx) || x.resend {
		return err
	}
	args := append(t.attrs(), "reason", reason)
	args = append(args, x.attrs(act, err == nil)...)
	if err != nil {
		s.event(ctx, slog.LevelWarn, evActionFailed, append(args, "action", act.String(), "error", err.Error())...)
		return err
	}
	if gone {
		args = append(args, "already_gone", true)
	}
	s.event(ctx, slog.LevelInfo, act.String(), args...)
	return nil
}

// actCtx is what an action's event and message carry beyond the target: the
// ladder state before and after the step that chose it, and the extra
// attributes the caller computed (the meter's figures, over_limit_for_s, the
// force-kill repeat count).
type actCtx struct {
	prev, next ladder.State
	extra      []any

	// resend marks the repeat of an owed message: act then logs nothing (the
	// caller logs message_resend) and returns the call's error. interrupted
	// says the Interrupt call already succeeded, so only the stop text is
	// submitted; onInterrupted runs after an Interrupt call that succeeded and
	// before the stop text is submitted.
	resend        bool
	interrupted   bool
	onInterrupted func()
}

// messageKind is the kind of message an action hands the session.
func messageKind(a ladder.Action) string {
	switch a {
	case ladder.ActNudge:
		return "nudge"
	case ladder.ActInterrupt:
		return "stop"
	}
	return "none"
}

// skippedNames is the rungs a meter climb skipped, by name: never nil, so the
// event always carries the array. Only a climb on the meter ladder skips; the
// exit ladder, a stalled start and the disabled ladder never do.
func skippedNames(prev, next ladder.State, a ladder.Action) []string {
	out := []string{}
	if next.Kind != ladder.KindMeter {
		return out
	}
	switch a {
	case ladder.ActNudge, ladder.ActInterrupt, ladder.ActKill:
		for _, r := range ladder.Skipped(prev.Rung, next.Rung) {
			out = append(out, r.String())
		}
	}
	return out
}

// attrs are the event keys every action event carries: the rungs it moved
// between, the skipped rungs, whether its message went out, the message's
// kind and the ladder.
func (x actCtx) attrs(a ladder.Action, ok bool) []any {
	kind := messageKind(a)
	args := []any{
		"from_rung", x.prev.Rung.String(), "to_rung", x.next.Rung.String(),
		"skipped_rungs", skippedNames(x.prev, x.next, a),
		"message_sent", ok && kind != "none", "message_kind", kind,
		"ladder_kind", x.next.Kind.String(),
	}
	return append(args, x.extra...)
}

// perform makes the calls of one ladder action. gone reports a stop or
// signal that found the process already gone. The nudge's message promises the
// stop by the rung's At plus grace.interrupt, the interrupt's by its At plus
// grace.kill.
func (s *supervisor) perform(ctx context.Context, t target, act ladder.Action, reason string, x actCtx) (gone bool, err error) {
	if act == ladder.ActForceKill {
		return false, s.kill(ctx, t.name)
	}
	if t.pid == 0 {
		return false, errNoPID
	}
	c := s.d.Control
	switch act {
	case ladder.ActNudge:
		text := NudgeText(reason, x.next.At.Add(s.grace.Interrupt), s.d.Location)
		return false, bounded(ctx, control.CallTimeout, func(ctx context.Context) error { return c.Submit(ctx, t.pid, text) })
	case ladder.ActInterrupt:
		text := StopText(reason, x.next.At.Add(s.grace.Kill), s.d.Location)
		// interrupt --reply returns once the turn is aborted, so the submit
		// cannot reach the mod while the abort is still in progress; after a
		// failed interrupt it is not sent. A resend after a successful
		// interrupt submits only the stop text, and repeats both calls only
		// when the mod is not accepting input (ErrBusy).
		if !x.interrupted {
			return false, s.interruptThenStopText(ctx, t, text, x)
		}
		err := s.stopTextCall(ctx, t, text)
		if errors.Is(err, control.ErrBusy) {
			return false, s.interruptThenStopText(ctx, t, text, x)
		}
		if err != nil {
			return false, fmt.Errorf("submit after the interrupt: %w", err)
		}
		return false, nil
	case ladder.ActKill:
		err = bounded(ctx, control.CallTimeout, func(ctx context.Context) error { return c.Signal(ctx, t.pid) })
	case ladder.ActGracefulStop:
		escalate := s.cfg.Grace.Kill
		err = bounded(ctx, escalate+control.StopMargin, func(ctx context.Context) error { return c.Stop(ctx, t.pid, escalate) })
	default:
		return false, fmt.Errorf("unknown action %v", act)
	}
	if errors.Is(err, control.ErrNoProcess) {
		return true, nil
	}
	return false, err
}

// interruptThenStopText aborts the turn and then submits the stop text,
// telling the caller (onInterrupted) once the interrupt has succeeded.
func (s *supervisor) interruptThenStopText(ctx context.Context, t target, text string, x actCtx) error {
	if err := s.interruptCall(ctx, t); err != nil {
		return fmt.Errorf("interrupt: %w", err)
	}
	if x.onInterrupted != nil {
		x.onInterrupted()
	}
	if err := s.stopTextCall(ctx, t, text); err != nil {
		return fmt.Errorf("submit after the interrupt: %w", err)
	}
	return nil
}

func (s *supervisor) interruptCall(ctx context.Context, t target) error {
	return bounded(ctx, control.CallTimeout, func(ctx context.Context) error { return s.d.Control.Interrupt(ctx, t.pid) })
}

func (s *supervisor) stopTextCall(ctx context.Context, t target, text string) error {
	return bounded(ctx, control.CallTimeout, func(ctx context.Context) error { return s.d.Control.Submit(ctx, t.pid, text) })
}

func (s *supervisor) kill(ctx context.Context, name string) error {
	return bounded(ctx, tmuxTimeout, func(ctx context.Context) error { return s.d.Tmux.Kill(ctx, name) })
}

func (s *supervisor) state(ctx context.Context, name string) (st tmux.SessionState, err error) {
	err = bounded(ctx, tmuxTimeout, func(ctx context.Context) error {
		st, err = s.d.Tmux.State(ctx, name)
		return err
	})
	return st, err
}

func (s *supervisor) panePID(ctx context.Context, name string) (pid int, err error) {
	err = bounded(ctx, tmuxTimeout, func(ctx context.Context) error {
		pid, err = s.d.Tmux.PanePID(ctx, name)
		return err
	})
	return pid, err
}

func (s *supervisor) dead(ctx context.Context, name string) (d tmux.DeadInfo, err error) {
	err = bounded(ctx, tmuxTimeout, func(ctx context.Context) error {
		d, err = s.d.Tmux.Dead(ctx, name, deadTailLines)
		return err
	})
	return d, err
}

// assistantLoop supervises one assistant. Only its own goroutine touches it.
type assistantLoop struct {
	s        *supervisor
	a        config.Assistant
	interval time.Duration // S: this assistant's supervision interval

	sess      *session      // nil while no session is known
	backoff   time.Duration // the last crash backoff; 0 once reset
	notBefore time.Time     // no start before this: the crash backoff
	lastExit  *LastExit
	lastError string // the latest failure; cleared by a usage answer
	reason    string // the latest non-empty ladder reason; cleared by a new session
	cwdErr    string // the cwd error last logged, so it is logged once until it changes
	// The orphan-cwd hold: orphanSince is the first pass that saw an orphan
	// pane in this assistant's directory (zero when none does), holdEnded that
	// the bound passed and the start went ahead, orphanErr the failed cwd read
	// last logged.
	orphanSince time.Time
	holdEnded   bool
	orphanErr   string
	ladderErr   string // the ladder file error last logged (ladder_state_write_failed), until a write or removal succeeds
	lastTick    time.Time

	// Start ticks are the grid startGrid + n * a.Tick, startGrid being the
	// first pass. A due one is consumed on every pass (nextStart moves to the
	// first grid point after now), whether or not a session runs; the start
	// check runs only on a pass that also finds no session.
	startGrid, nextStart time.Time

	// The quota meter is read every quota_interval after a pass's step, and the
	// last reading is reused until twice that has passed since a success.
	quotaMeter             *ladder.Meter
	lastQuotaAt, quotaOKAt time.Time
	quotaErr               string // the quota error last logged

	tickCount   int64
	lastTickDur time.Duration
	overrunning bool // the last pass overran its interval (supervise_overrun is once per episode)

	// Per pass.
	wait      string
	waitUntil time.Time
	failed    bool // a failure was recorded this pass
}

// session is one known session of the assistant.
type session struct {
	target
	startedAt time.Time // the start, or the adoption
	aliveAt   time.Time // when it was last seen alive; zero: never
	ladder    ladder.State

	// adoptPending is true from the adoption of a session this daemon did not
	// start until its pane pid has been read.
	adoptPending bool
	pidErr       string // the latest pane pid error

	answered    bool      // a usage call has succeeded
	usageErr    string    // the latest usage error
	errClass    string    // the latest usage error's class, while failing
	loggedClass string    // the class last logged as usage_failed
	failures    int       // consecutive usage failures
	failSince   time.Time // the first failure of the streak
	failingNext int       // how many usageFailingAt thresholds have been logged
	slowLogged  bool      // usage_slow was logged for the current episode
	readDur     time.Duration
	readsTotal  int64
	failsTotal  int64
	readMax     maxWindow

	noControlSince time.Time // first of the consecutive failures saying the mod is not there; zero for none
	noContextSince time.Time // first of the consecutive answers without a context token count; zero for none
	idleSince      time.Time // when the transcript last changed, while the session is idle; else zero
	windowWarned   bool
	stalled        bool // the start stalled: its end counts as a crash
	exitSeen       bool // an exit request was seen while it ran
	exitAt         time.Time

	rungAt      time.Time // when the current rung's action fired
	skipped     []string  // the rungs the session's climbs skipped
	cause       string    // what moved the ladder last: the end's ended_by when no one asked for it
	forceRepeat int
	hintsRaised map[string]bool
	prevID      string // the session id before the latest usage answer changed it

	// The persisted ladder (ladderstate.go). owedReason is the text the owed
	// message is built from and interrupted says the Interrupt call already
	// succeeded; both are in the file. owedAttempts counts the failed attempts
	// to hand the owed message over (memory only), undelivered says
	// message_undelivered was logged, and owedSince is when the rung fired.
	// written is what the file last held, fileWritten whether it exists and
	// fileStale that a write failed or waits for the pane pid.
	owedReason     string
	interrupted    bool
	owedAttempts   int
	owedSince      time.Time
	undelivered    bool
	written        ladderKey
	fileWritten    bool
	fileStale      bool
	ladderRestored bool // the adopted session's ladder came from the file
	ladderResets   int

	contextTokens   int64
	contextFraction float64
	contextAt       time.Time
	overSince       time.Time // when the context first sat at or over the limit; zero while under it
	sampleBand      int       // the highest tenth of context_sample already logged
	lastSampleAt    time.Time
}

// maxWindow keeps the largest value of each of the last 60 minutes.
type maxWindow struct{ minute, ms [60]int64 }

func (m *maxWindow) add(now time.Time, ms int64) {
	cur := now.Unix() / 60
	i := int(cur % 60)
	if m.minute[i] != cur {
		m.minute[i], m.ms[i] = cur, 0
	}
	m.ms[i] = max(m.ms[i], ms)
}

func (m *maxWindow) largest(now time.Time) int64 {
	cur := now.Unix() / 60
	var out int64
	for i := range m.minute {
		if m.minute[i] > cur-60 && m.minute[i] <= cur {
			out = max(out, m.ms[i])
		}
	}
	return out
}

func (l *assistantLoop) run(ctx context.Context) {
	ticker(ctx, l.interval, func(now time.Time) bool {
		l.tick(ctx, now)
		return false
	})
}

// panicked records a panic of the loop in the assistant's status.
func (l *assistantLoop) panicked(msg string) {
	l.lastError = msg
	l.s.d.Status.Set(l.status(l.lastTick))
	l.s.requestFlush()
}

func (l *assistantLoop) fail(what string, err error) {
	l.lastError = what + ": " + err.Error()
	l.failed = true
}

// tick is one supervision pass (ADR 0134), under a deadline that leaves room
// for a graceful stop. The status is updated at its end.
func (l *assistantLoop) tick(loopCtx context.Context, now time.Time) {
	began := time.Now()
	ctx, cancel := context.WithTimeout(loopCtx, passBudget(l.interval, l.s.cfg.Grace.Kill))
	defer cancel()
	l.wait, l.waitUntil, l.failed = "", time.Time{}, false
	startDue := l.consumeStartTick(now)
	l.reconcile(ctx, now, startDue)
	l.raiseHints(ctx, now)
	l.endPass(loopCtx, time.Since(began))
	l.publish(now)
}

// consumeStartTick reports whether a start tick is due at now and, when it
// is, moves nextStart to the first grid point strictly after now, so missed
// ticks coalesce into this one check and nextStart is never in the past.
func (l *assistantLoop) consumeStartTick(now time.Time) bool {
	tick := l.a.Tick
	if tick <= 0 {
		tick = config.DefaultTick
	}
	if l.startGrid.IsZero() {
		l.startGrid = now
	}
	if now.Before(l.nextStart) {
		return false
	}
	n := max(now.Sub(l.startGrid)/tick+1, 1)
	l.nextStart = l.startGrid.Add(n * tick)
	return true
}

// endPass counts the pass and reports an overrun (a pass longer than the
// interval) once per episode.
func (l *assistantLoop) endPass(loopCtx context.Context, took time.Duration) {
	l.tickCount++
	l.lastTickDur = took
	l.s.loopsTotal.Add(1)
	switch {
	case took <= l.interval:
		l.overrunning = false
	case !l.overrunning && !ending(loopCtx):
		l.overrunning = true
		l.s.overrunsTotal.Add(1)
		l.s.lastOverrun.Store(time.Now().UnixNano())
		l.s.event(loopCtx, slog.LevelWarn, evSuperviseOverrun, "assistant", l.a.ID, "took_s", took.Seconds(), "interval_s", l.interval.Seconds())
	}
}

func (l *assistantLoop) reconcile(ctx context.Context, now time.Time, startDue bool) {
	st, err := l.s.state(ctx, l.a.ID)
	if err != nil {
		if !ending(ctx) {
			l.fail("tmux state", err)
		}
		return
	}
	switch {
	case st.Exists && !st.Dead:
		l.running(ctx, now)
		return
	case st.Exists:
		if !l.reap(ctx, now) {
			return
		}
	case l.sess != nil:
		l.ended(ctx, now, nil) // gone without a dead pane: killed
	}
	if !ending(ctx) {
		l.removeLadder(ctx) // no session: one cleanup rule for every pass that finds none
		l.notRunning(ctx, now, startDue)
	}
}

// running supervises a live session (4.5 of the plan): adopt it if it is not
// known, read the exit request, apply the exit settle gate, and take the
// ladder's ONE step of the pass, with the meters only when no exit is asked,
// the assistant is enabled and the rung is below the kill.
func (l *assistantLoop) running(ctx context.Context, now time.Time) {
	if l.sess == nil {
		l.sess = &session{target: target{name: l.a.ID}, startedAt: now, adoptPending: true}
		l.reason = ""
	}
	s := l.sess
	s.aliveAt = now
	if s.pid == 0 {
		l.readPID(ctx)
	}
	if ending(ctx) {
		return
	}
	req := l.exitRequested(now)
	if s.adoptPending {
		if s.pid == 0 {
			l.pidless(ctx, now, req)
			return
		}
		s.adoptPending = false
		restored, why := l.restoreLadder(ctx, now)
		args := append(s.attrs(), "ladder_restored", restored)
		if !restored {
			args = append(args, "ladder_restore_reason", why)
		}
		l.s.event(ctx, slog.LevelInfo, evAdopt, args...)
		if restored {
			l.s.event(ctx, slog.LevelInfo, evLadderRestored, append(s.attrs(),
				"restored_rung", s.ladder.Rung.String(), "restored_kind", s.ladder.Kind.String(), "owed_message", s.ladder.Owed)...)
		}
	}
	// The exit ladder ignores the meters, a disabled assistant's ladder never
	// reads them and a session at the kill rung is only killed again, so none
	// of these waits on a usage call.
	if req || s.ladder.Kind == ladder.KindExit || !l.a.Enabled || s.ladder.Rung >= ladder.RungKill {
		if req && s.ladder.Kind != ladder.KindExit && l.settleHolds(now) {
			return
		}
		acted := l.step(ctx, now, req, nil, 0)
		if !acted && s.ladder.Rung < ladder.RungKill && !ending(ctx) {
			l.usage(ctx, now) // observation read: it feeds the block tracker and the displayed reading
		}
		return
	}
	meters := l.usage(ctx, now)
	if ending(ctx) || l.stalled(ctx, now) {
		return
	}
	var idle time.Duration
	s.idleSince = time.Time{}
	if s.answered {
		idle = l.idle(now)
	}
	if m := l.cachedQuota(now); m != nil {
		meters = append(meters, *m)
	}
	meters = append(meters, l.s.d.Blocks.Meters(now)...)
	l.step(ctx, now, false, meters, idle)
	if !ending(ctx) {
		l.refreshQuota(ctx, now)
	}
}

// step is the action phase of a pass (4.5 of the plan): at most one action.
// An exit ladder at its kill rung with the graceful stop owed re-issues it
// while fewer than two attempts have failed and the rung is younger than
// grace.kill; otherwise Step is called once. A new action supersedes an owed
// rung (message_dropped), is written to the ladder file with sent=false before
// it runs and with sent=true once its call has succeeded; when Step takes no
// action and a rung is owed, that rung's message is sent again, with the same
// text and At. It reports whether Step took an action: a resend is not one (it
// leaves the observation read of a non-meter ladder in place).
func (l *assistantLoop) step(ctx context.Context, now time.Time, req bool, meters []ladder.Meter, idle time.Duration) bool {
	s := l.sess
	l.writeLadder(ctx, now) // a write that failed, or waited for the pane pid, is tried again
	if l.graceReissue(now) {
		l.resend(ctx, now)
		return true // the kill rung: no observation read follows
	}
	prev := s.ladder
	in := ladder.Input{Now: now, Enabled: l.a.Enabled, ExitRequested: req, Meters: meters, Idle: idle}
	next, act, reason := ladder.Step(prev, in, l.s.grace)
	if reason != "" {
		l.reason = reason
	}
	if next.Rung != prev.Rung {
		s.rungAt = next.At
	}
	if act == ladder.ActNone {
		s.ladder = next
		if next.Owed {
			l.resend(ctx, now)
		}
		return false
	}
	// A repeated force kill is idempotent: it is not a new owed message, and it
	// writes the file at its first fire only.
	repeat := act == ladder.ActForceKill && prev.Rung == ladder.RungForceKill
	if !repeat {
		if prev.Owed && next.Rung != prev.Rung {
			l.s.event(ctx, slog.LevelInfo, evMessageDropped, append(s.attrs(),
				"superseded_rung", prev.Rung.String(), "to_rung", next.Rung.String(), "attempts", s.owedAttempts)...)
		}
		next.Owed = true
		s.owedReason, s.interrupted, s.owedAttempts, s.undelivered, s.owedSince = reason, false, 0, false, next.At
	}
	s.ladder = next
	x := actCtx{prev: prev, next: next, extra: l.actionExtras(now, act, prev, reason), onInterrupted: l.interruptedHook(ctx, now)}
	s.skipped = append(s.skipped, skippedNames(prev, next, act)...)
	if c := endCause(next, reason); c != "" {
		s.cause = c
	}
	if !repeat {
		l.writeLadder(ctx, now) // the message is owed from here on, whatever happens to this process
	}
	if act == ladder.ActGracefulStop {
		l.publish(now) // the stop may block for grace.kill: show its rung meanwhile
	}
	err := l.s.act(ctx, s.target, act, reason, x)
	l.delivered(ctx, now, act, err)
	if err != nil && !ending(ctx) {
		l.fail(act.String(), err)
	}
	return true
}

// actionExtras are the attributes an action event carries beyond the rungs:
// how long the context has sat over its limit, the context figures when a
// context reading set the target, and the count of a repeated force kill.
func (l *assistantLoop) actionExtras(now time.Time, act ladder.Action, prev ladder.State, reason string) []any {
	s := l.sess
	args := []any{"over_limit_for_s", l.overLimitFor(now).Seconds()}
	if strings.HasPrefix(reason, "context at") && !s.contextAt.IsZero() {
		args = append(args, "fraction", s.contextFraction, "context_tokens", s.contextTokens, "limit_tokens", l.a.Context.Limit)
	}
	if act == ladder.ActForceKill && prev.Rung == ladder.RungForceKill {
		s.forceRepeat++
		args = append(args, "repeat", s.forceRepeat)
	}
	return args
}

// overLimitFor is how long the session's context has sat at or over its limit.
func (l *assistantLoop) overLimitFor(now time.Time) time.Duration {
	if l.sess == nil || l.sess.overSince.IsZero() {
		return 0
	}
	return now.Sub(l.sess.overSince)
}

// endCause is what a ladder step that acted says about why the session is
// going, for the end's ended_by; "" for a time step, which keeps the cause of
// the step before it.
func endCause(next ladder.State, reason string) string {
	switch {
	case next.Kind == ladder.KindExit:
		return "exit_requested"
	case next.Kind == ladder.KindDisabled:
		return "disabled"
	case strings.HasPrefix(reason, "context at"):
		return "context"
	case strings.HasPrefix(reason, "quota at"):
		return "quota"
	case strings.HasPrefix(reason, "idle for"):
		return "idle"
	case strings.HasPrefix(reason, "five_hour at"), strings.HasPrefix(reason, "seven_day at"):
		return "block"
	}
	return ""
}

// pidless is the pass of an adopted session whose pane pid cannot be read:
// only the exit-request check runs (no remote call, no ladder step). An exit
// request on it is acted on with tmux kill-session once the settle gate's time
// rule has passed (no session id means no transcript), and the wait is bounded
// by restart.start_timeout, after which the stall path kills it the same way.
func (l *assistantLoop) pidless(ctx context.Context, now time.Time, req bool) {
	s := l.sess
	switch {
	case req && now.Sub(s.exitAt) >= l.interval:
		l.forceKillTmux(ctx, now, "exit requested: pane pid unreadable")
	case now.Sub(s.startedAt) >= l.s.cfg.Restart.StartTimeout:
		l.stallWithoutPID(ctx, now)
	}
}

// forceKillTmux ends the session through tmux kill-session, which needs no pid.
func (l *assistantLoop) forceKillTmux(ctx context.Context, now time.Time, reason string) {
	s := l.sess
	from := s.ladder.Rung
	s.ladder = ladder.State{Kind: ladder.KindExit, Rung: ladder.RungKill, At: now}
	err := l.s.kill(ctx, l.a.ID)
	if ending(ctx) {
		return
	}
	args := append(s.attrs(), "reason", reason, "from_rung", from.String(), "to_rung", ladder.RungForceKill.String(),
		"skipped_rungs", []string{}, "message_sent", false, "message_kind", "none", "ladder_kind", ladder.KindExit.String())
	if err != nil {
		l.s.event(ctx, slog.LevelWarn, evActionFailed, append(args, "action", evForceKill, "error", err.Error())...)
		l.fail("tmux kill", err)
		return
	}
	l.s.event(ctx, slog.LevelInfo, evForceKill, args...)
}

// stallWithoutPID is the stall path of an adopted session whose pane pid never
// became readable: start_stalled once, and tmux kill-session each pass until
// the session is gone. Its end counts as a crash.
func (l *assistantLoop) stallWithoutPID(ctx context.Context, now time.Time) {
	s, timeout := l.sess, l.s.cfg.Restart.StartTimeout
	if !s.stalled {
		s.stalled = true
		s.ladder = ladder.ToKill(s.ladder, now)
		l.reason = "start stalled"
		l.s.event(ctx, slog.LevelWarn, evStartStalled, append(s.attrs(), "error", s.pidErr, "start_timeout_s", timeout.Seconds())...)
	}
	if err := l.s.kill(ctx, l.a.ID); err != nil && !ending(ctx) {
		l.fail("tmux kill", err)
	}
	l.fail("start stalled", fmt.Errorf("the pane pid was not readable within %s of the adoption (last error: %s)", timeout, s.pidErr))
}

// settleHolds is the exit settle gate (4.8): an exit request is held while the
// transcript says the turn is still running and the request has been on file
// under one supervision interval, counted from the time the file records. With
// no transcript reader the interval alone decides.
func (l *assistantLoop) settleHolds(now time.Time) bool {
	s := l.sess
	if now.Sub(s.exitAt) >= l.interval {
		return false
	}
	return !l.turnEnded()
}

// turnEnded reports whether the session's transcript says its turn has ended.
func (l *assistantLoop) turnEnded() bool {
	s := l.sess
	if l.s.d.Transcript == nil || s.sessionID == "" {
		return false
	}
	ts, err := l.s.d.Transcript.State(l.a.Cwd, s.sessionID)
	return err == nil && ts.TurnEnded
}

// idle reads the session's transcript and returns how long it has sat idle: its
// turn has ended and its last message is older than idle_after (by
// default the larger of twice the assistant's tick and the supervision
// interval). Zero means not idle, including when the transcript cannot be read
// (a new session has none yet). A tool call or subagent still running leaves
// the last message a tool call, so it is never idle however long it takes.
func (l *assistantLoop) idle(now time.Time) time.Duration {
	s := l.sess
	s.idleSince = time.Time{}
	if l.s.d.Transcript == nil || s.sessionID == "" {
		return 0
	}
	ts, err := l.s.d.Transcript.State(l.a.Cwd, s.sessionID)
	if err != nil || !ts.TurnEnded {
		return 0
	}
	d := now.Sub(ts.ModTime)
	if d < l.a.IdleAfterOrDefault(l.s.cfg.Supervision) {
		return 0
	}
	s.idleSince = ts.ModTime
	return d
}

func (l *assistantLoop) readPID(ctx context.Context) {
	pid, err := l.s.panePID(ctx, l.a.ID)
	if err != nil {
		if !ending(ctx) {
			l.sess.pidErr = err.Error()
			l.fail("tmux pane pid", err)
		}
		return
	}
	l.sess.pid, l.sess.pidErr = pid, ""
}

// exitRequested reads the assistant's exit request, which stays on file until
// the session is seen gone. On the first sighting it records exitAt: the time
// the file holds, clamped to the sighting, or the sighting when the content
// does not parse; the settle gate counts from it, so a daemon restart does not
// restart the wait.
func (l *assistantLoop) exitRequested(now time.Time) bool {
	s := l.sess
	ok, err := HasExitRequest(l.s.cfg.Paths.StateDir, l.a.ID)
	if err != nil {
		l.fail("exit request", err)
		return false
	}
	if !ok {
		return false
	}
	s.exitSeen = true
	if s.exitAt.IsZero() {
		s.exitAt = now
		if at, have, _ := ExitRequestTime(l.s.cfg.Paths.StateDir, l.a.ID); have && at.Before(now) {
			s.exitAt = at
		}
	}
	return true
}

// usage reads the session's usage report, feeds the account blocks to the
// tracker and returns the context meter (none when the call failed: the
// ladder then runs on the block meters and the time steps alone). It records
// the read's duration, its failure class and streak, and logs usage_failed
// once per class change, usage_failing at 5 m, 30 m and 2 h of continuous
// failure, usage_recovered and usage_slow once per episode.
func (l *assistantLoop) usage(ctx context.Context, now time.Time) []ladder.Meter {
	s := l.sess
	if s.pid == 0 {
		return nil
	}
	var u control.Usage
	began := time.Now()
	err := bounded(ctx, control.CallTimeout, func(ctx context.Context) (err error) {
		u, err = l.s.d.Control.Usage(ctx, s.pid, now)
		return err
	})
	took := time.Since(began)
	if err != nil {
		if ending(ctx) {
			return nil
		}
		l.usageFailed(ctx, now, err)
		return nil
	}
	s.readsTotal++
	s.readDur = took
	s.readMax.add(now, took.Milliseconds())
	if took > slowReadAfter {
		if !s.slowLogged {
			s.slowLogged = true
			l.s.event(ctx, slog.LevelWarn, evUsageSlow, append(s.attrs(), "took_ms", took.Milliseconds())...)
		}
	} else {
		s.slowLogged = false
	}
	if s.failures > 0 {
		l.s.event(ctx, slog.LevelInfo, evUsageRecovered, append(s.attrs(), "failed_for_s", now.Sub(s.failSince).Seconds(), "failures", s.failures)...)
	}
	s.answered, s.noControlSince = true, time.Time{}
	s.usageErr, s.errClass, s.loggedClass, s.failures, s.failSince, s.failingNext = "", "", "", 0, time.Time{}, 0
	if !l.failed {
		l.lastError = ""
	}
	if u.SessionID != "" {
		s.prevID = s.sessionID
		s.sessionID = u.SessionID // current even after /clear changed it
		l.checkSessionID(ctx, now, s.prevID, u.SessionID)
	}
	l.s.d.Blocks.Observe(u.Limits)
	if u.Window != 0 && u.Window != l.a.Context.Window && !s.windowWarned {
		s.windowWarned = true
		l.s.event(ctx, slog.LevelWarn, evWindowMismatch,
			append(s.attrs(), "window", u.Window, "configured_window", l.a.Context.Window)...)
	}
	if !u.HaveContext {
		if s.noContextSince.IsZero() {
			s.noContextSince = now
		}
		return nil
	}
	s.noContextSince = time.Time{}
	if l.a.Context.Limit <= 0 {
		return nil
	}
	s.contextTokens, s.contextAt = u.ContextTokens, now
	s.contextFraction = float64(u.ContextTokens) / float64(l.a.Context.Limit)
	switch {
	case u.ContextTokens >= l.a.Context.Limit && s.overSince.IsZero():
		s.overSince = now
	case u.ContextTokens < l.a.Context.Limit:
		s.overSince = time.Time{}
	}
	l.sampleContext(ctx, now)
	return []ladder.Meter{{
		Name: "context", Fraction: s.contextFraction, Points: l.a.Context.Points,
		Detail: fmt.Sprintf("%d of %d tokens", u.ContextTokens, l.a.Context.Limit),
	}}
}

// usageFailed records one failed usage read.
func (l *assistantLoop) usageFailed(ctx context.Context, now time.Time, err error) {
	s := l.sess
	class := usageClass(err)
	s.usageErr, s.errClass = err.Error(), class
	s.failures++
	s.failsTotal++
	if s.failSince.IsZero() {
		s.failSince = now
	}
	if notAnswering(err) {
		if s.noControlSince.IsZero() {
			s.noControlSince = now
		}
	} else {
		s.noControlSince = time.Time{}
	}
	failedFor := now.Sub(s.failSince).Seconds()
	if class != s.loggedClass {
		s.loggedClass = class
		l.s.event(ctx, slog.LevelWarn, evUsageFailed,
			append(s.attrs(), "error", s.usageErr, "class", class, "failures", s.failures, "failed_for_s", failedFor)...)
	}
	for s.failingNext < len(usageFailingAt) && now.Sub(s.failSince) >= usageFailingAt[s.failingNext] {
		s.failingNext++
		l.s.event(ctx, slog.LevelWarn, evUsageFailing,
			append(s.attrs(), "class", class, "failures", s.failures, "failed_for_s", failedFor)...)
	}
	l.fail("usage", err)
}

// sampleContext logs context_sample when the fraction enters a new tenth
// upward, and every sampleEvery while it is at or above the nudge point.
func (l *assistantLoop) sampleContext(ctx context.Context, now time.Time) {
	s := l.sess
	band := int(s.contextFraction * 10)
	switch {
	case band > s.sampleBand:
		s.sampleBand = band
	case s.contextFraction >= l.a.Context.Nudge && now.Sub(s.lastSampleAt) >= sampleEvery:
	default:
		return
	}
	s.lastSampleAt = now
	l.s.event(ctx, slog.LevelInfo, evContextSample, append(s.attrs(),
		"context_tokens", s.contextTokens, "limit_tokens", l.a.Context.Limit, "fraction", s.contextFraction,
		"rung", s.ladder.Rung.String(), "age_s", now.Sub(s.startedAt).Seconds())...)
}

// cachedQuota is the last quota meter, unless twice quota_interval has passed
// since the last successful read: a figure that old is dropped, so a hung
// recorder does not leave a stale fraction on display.
func (l *assistantLoop) cachedQuota(now time.Time) *ladder.Meter {
	if l.quotaMeter != nil && now.Sub(l.quotaOKAt) >= 2*l.s.quotaInterval() {
		l.quotaMeter = nil
	}
	return l.quotaMeter
}

// refreshQuota reads the assistant's quota consumption from the recorder when
// quota_interval has passed since the last attempt, bounded at quotaTimeout,
// so a hung recorder costs its time at most once per interval. A failed read
// leaves the cached meter and is logged once until its message changes.
func (l *assistantLoop) refreshQuota(ctx context.Context, now time.Time) {
	q := l.a.Quota
	if q == nil || l.s.d.Quota == nil {
		return
	}
	if !l.lastQuotaAt.IsZero() && now.Sub(l.lastQuotaAt) < l.s.quotaInterval() {
		return
	}
	l.lastQuotaAt = now
	var r quota.Reading
	err := bounded(ctx, quotaTimeout, func(ctx context.Context) (err error) {
		r, err = quota.Read(ctx, l.s.d.Quota, l.a.Cwd, *q, now)
		return err
	})
	if err != nil {
		if !ending(ctx) && err.Error() != l.quotaErr {
			l.quotaErr = err.Error()
			l.s.event(ctx, slog.LevelWarn, evQuotaFailed, append(l.sess.attrs(), "error", l.quotaErr)...)
		}
		return
	}
	l.quotaErr = ""
	m := r.Meter
	l.quotaMeter, l.quotaOKAt = &m, now
}

// notAnswering reports a usage failure that says the control mod is not
// there to answer, which the control-mod hint counts.
func notAnswering(err error) bool {
	return errors.Is(err, control.ErrNoControl) || errors.Is(err, control.ErrNoProcess) || errors.Is(err, control.ErrBusy)
}

// stalled handles a start that never came up: an enabled session that has
// not answered a usage call within restart.start_timeout of its start (or
// adoption) gets start_stalled and the kill path (a signal now, tmux
// kill-session on the next pass, as the kill rung does), and its end counts
// as a crash. It reports whether it fired; a fired stall ends the pass
// without a ladder step.
func (l *assistantLoop) stalled(ctx context.Context, now time.Time) bool {
	s, timeout := l.sess, l.s.cfg.Restart.StartTimeout
	if !l.a.Enabled || s.answered || s.stalled || now.Sub(s.startedAt) < timeout {
		return false
	}
	s.stalled = true
	prev := s.ladder
	s.ladder = ladder.ToKill(s.ladder, now)
	last := s.usageErr
	if last == "" {
		last = errNoPID.Error()
	}
	l.s.event(ctx, slog.LevelWarn, evStartStalled, append(s.attrs(), "error", last, "start_timeout_s", timeout.Seconds())...)
	reason := "start stalled"
	l.reason = reason
	err := l.s.act(ctx, s.target, ladder.ActKill, reason, actCtx{prev: prev, next: s.ladder})
	if ending(ctx) {
		return true
	}
	if err != nil {
		l.fail("kill", err)
	}
	l.fail("start stalled", fmt.Errorf("no answer from the control mod within %s of the start (last usage error: %s)", timeout, last))
	return true
}

// hints are the status hints of the session at now. The control-mod and
// no-context hints appear once their condition has held for restart.start_timeout
// (a shorter bound would flap `status --check` on a slow start).
func (l *assistantLoop) hints(now time.Time) []string {
	s := l.sess
	if s == nil {
		return nil
	}
	timeout := l.s.cfg.Restart.StartTimeout
	var hints []string
	if !s.noControlSince.IsZero() && now.Sub(s.noControlSince) >= timeout {
		hints = append(hints, controlModHint(l.a.ID))
	}
	if !s.noContextSince.IsZero() && now.Sub(s.noContextSince) >= timeout {
		hints = append(hints, noContextHint(l.a.ID))
	}
	if s.ladder.NudgeUndelivered {
		hints = append(hints, nudgeUndeliveredHint)
	} else if s.ladder.NudgeIgnored {
		hints = append(hints, permissionPromptHint)
	}
	return hints
}

// raiseHints logs hint_raised once per hint per session.
func (l *assistantLoop) raiseHints(ctx context.Context, now time.Time) {
	if ending(ctx) {
		return
	}
	for _, h := range l.hints(now) {
		s := l.sess
		if s.hintsRaised[h] {
			continue
		}
		if s.hintsRaised == nil {
			s.hintsRaised = map[string]bool{}
		}
		s.hintsRaised[h] = true
		l.s.event(ctx, slog.LevelWarn, evHintRaised, append(s.attrs(), "text", h)...)
	}
}

// reap handles a dead pane: record how it ended, then kill the session so the
// name is free. It reports whether the session is gone.
func (l *assistantLoop) reap(ctx context.Context, now time.Time) bool {
	info, derr := l.s.dead(ctx, l.a.ID)
	if ending(ctx) {
		return false
	}
	if derr != nil {
		l.fail("tmux dead pane", derr)
	} else if err := WriteLastExit(l.s.cfg.Paths.StateDir, l.a.ID, info, uptime(l.sess), now); err != nil {
		l.fail("last exit", err)
	}
	if err := l.s.kill(ctx, l.a.ID); err != nil {
		if !ending(ctx) {
			l.fail("tmux kill", err)
		}
		return false
	}
	var d *tmux.DeadInfo
	if derr == nil {
		d = &info
	}
	l.ended(ctx, now, d)
	return true
}

// uptime is how long s was seen alive: its last sighting minus its start, 0
// for a session never seen alive (or none).
func uptime(s *session) time.Duration {
	if s == nil || s.aliveAt.IsZero() {
		return 0
	}
	return s.aliveAt.Sub(s.startedAt)
}

// ended accounts for a session that is gone, dead pane d (nil when it
// vanished or could not be read). A requested exit clears the request and
// leaves the backoff alone, so the next session starts at once; any other
// end under restart.min_uptime, or of a stalled start, grows the backoff,
// and a longer one resets it.
func (l *assistantLoop) ended(ctx context.Context, now time.Time, d *tmux.DeadInfo) {
	s := l.sess
	l.sess = nil
	l.removeLadder(ctx)
	up := uptime(s)
	requested := s != nil && s.exitSeen
	if !requested {
		ok, err := HasExitRequest(l.s.cfg.Paths.StateDir, l.a.ID)
		if err != nil {
			l.fail("exit request", err)
		}
		requested = ok // a request made just before the session ended
	}
	t := target{name: l.a.ID}
	if s != nil {
		t = s.target
	}
	by := endedBy(s, d, requested)
	args := append(t.attrs(), "uptime_s", up.Seconds(), "exit_requested", requested, "ended_by", by)
	var skipped []string
	if s != nil {
		skipped = slices.Clone(s.skipped)
		args = append(args, "last_ladder_kind", s.ladder.Kind.String(), "last_rung", s.ladder.Rung.String(),
			"last_context_fraction", s.contextFraction, "last_context_tokens", s.contextTokens,
			"over_limit_for_s", now.Sub(coalesce(s.overSince, now)).Seconds())
	}
	if skipped == nil {
		skipped = []string{}
	}
	args = append(args, "skipped_rungs", skipped)
	switch {
	case d != nil:
		args = append(args, "status", d.Status, "signal", d.Signal)
		l.lastExit = &LastExit{Status: d.Status, Signal: d.Signal, UptimeS: up.Seconds(), At: now, EndedBy: by, Reason: l.reason, SkippedRungs: skipped}
	case s != nil: // the pane vanished: no status to report, but how it ended is known
		l.lastExit = &LastExit{UptimeS: up.Seconds(), At: now, EndedBy: by, Reason: l.reason, SkippedRungs: skipped}
	}
	l.s.event(ctx, slog.LevelInfo, evExited, args...)
	switch {
	case requested:
		if err := ClearExitRequest(l.s.cfg.Paths.StateDir, l.a.ID); err != nil {
			l.fail("exit request", err)
		}
	case s == nil:
		// A dead pane found before any session was known (left by an earlier
		// daemon): its uptime is unknown, so the backoff stays as it is.
	case s.stalled || up < l.s.cfg.Restart.MinUptime:
		l.backoff = l.s.backoff(l.backoff)
		l.notBefore = now.Add(l.backoff)
	default:
		l.backoff = 0
	}
}

// endedBy is why a session ended, for the exited event and the last exit: the
// exit request when there was one, a stalled start, the ladder's cause when a
// ladder step had acted, else a dead pane (crashed) or a pane that vanished
// (killed).
func endedBy(s *session, d *tmux.DeadInfo, requested bool) string {
	switch {
	case requested:
		return "exit_requested"
	case s != nil && s.stalled:
		return "stalled"
	case s != nil && s.cause != "" && s.ladder.Rung > ladder.RungNone:
		return s.cause
	case d != nil:
		return "crashed"
	}
	return "killed"
}

// coalesce is t, or def when t is the zero time.
func coalesce(t, def time.Time) time.Time {
	if t.IsZero() {
		return def
	}
	return t
}

// notRunning starts an enabled assistant when this pass is a start tick,
// unless it is in its crash backoff, a block holds starts, or its directory is
// missing; the status says which. On any other pass it only says when the next
// start tick is (wait reason scheduled) and touches nothing else.
func (l *assistantLoop) notRunning(ctx context.Context, now time.Time, startDue bool) {
	if !l.a.Enabled {
		return
	}
	if !startDue {
		l.wait, l.waitUntil = waitScheduled, l.nextStart
		return
	}
	if now.Before(l.notBefore) {
		l.wait, l.waitUntil = waitBackoff, l.notBefore
		return
	}
	if held, until := l.s.d.Blocks.Hold(now); held {
		l.wait, l.waitUntil = waitBlockHold, until
		return
	}
	if !l.cwdExists(ctx) {
		l.wait = waitMissingCwd
		return
	}
	if held, until := l.orphanHold(ctx, now); held {
		l.wait, l.waitUntil = waitOrphanCwd, until
		return
	}
	l.start(ctx, now)
	if l.sess != nil {
		l.orphanSince, l.holdEnded = time.Time{}, false
	}
}

// orphanHold reports whether a start is held because an orphan session's pane
// runs in this assistant's directory (a renamed assistant's old session, which
// the orphan loop is still stopping), and until when. The hold is bounded by
// the orphan's disabled ladder: grace.interrupt + grace.kill + one supervision
// interval from the first pass that saw the shared directory; after that the
// start goes ahead, once warned. A failed read of the sessions or their
// directories holds nothing and is logged once until its message changes.
func (l *assistantLoop) orphanHold(ctx context.Context, now time.Time) (held bool, until time.Time) {
	names, err := l.orphansInCwd(ctx)
	if err != nil {
		if msg := err.Error(); msg != l.orphanErr && !ending(ctx) {
			l.orphanErr = msg
			l.s.event(ctx, slog.LevelWarn, evActionFailed, "assistant", l.a.ID, "action", "orphan_cwd", "error", msg)
		}
		return false, time.Time{}
	}
	l.orphanErr = ""
	if len(names) == 0 {
		l.orphanSince, l.holdEnded = time.Time{}, false
		return false, time.Time{}
	}
	if l.orphanSince.IsZero() {
		l.orphanSince = now
		l.s.event(ctx, slog.LevelInfo, evOrphanCwdHold, "assistant", l.a.ID, "orphan", names[0], "cwd", l.a.Cwd)
	}
	until = l.orphanSince.Add(l.s.cfg.Grace.Interrupt + l.s.cfg.Grace.Kill + l.interval)
	if now.Before(until) {
		return true, until
	}
	if !l.holdEnded {
		l.holdEnded = true
		l.s.event(ctx, slog.LevelWarn, evOrphanCwdExpired, "assistant", l.a.ID, "orphan", names[0], "cwd", l.a.Cwd)
	}
	return false, time.Time{}
}

// orphansInCwd lists the orphan sessions whose pane directory is this
// assistant's, after path cleaning and symlink resolution.
func (l *assistantLoop) orphansInCwd(ctx context.Context) ([]string, error) {
	s := l.s
	var names []string
	if err := bounded(ctx, tmuxTimeout, func(ctx context.Context) (err error) {
		names, err = s.d.Tmux.List(ctx)
		return err
	}); err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	want := resolvePath(l.a.Cwd)
	var found []string
	for _, name := range names {
		if s.valid[name] {
			continue
		}
		var path string
		if err := bounded(ctx, tmuxTimeout, func(ctx context.Context) (err error) {
			path, err = s.d.Tmux.PaneCurrentPath(ctx, name)
			return err
		}); err != nil {
			return nil, fmt.Errorf("pane path of %s: %w", name, err)
		}
		if path != "" && resolvePath(path) == want {
			found = append(found, name)
		}
	}
	return found, nil
}

// resolvePath is p cleaned and with symlinks resolved, or only cleaned when
// it cannot be resolved.
func resolvePath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// cwdExists checks the assistant's directory before a start: tmux would
// silently start a missing one in $HOME. A missing directory is logged as
// start_failed once until its error changes, and checked again every tick
// without growing the backoff.
func (l *assistantLoop) cwdExists(ctx context.Context) bool {
	fi, err := l.s.d.Stat(l.a.Cwd)
	if err == nil && !fi.IsDir() {
		err = fmt.Errorf("%s is not a directory", l.a.Cwd)
	}
	if err == nil {
		l.cwdErr = ""
		return true
	}
	l.fail("cwd", err)
	if msg := err.Error(); msg != l.cwdErr {
		l.cwdErr = msg
		l.s.event(ctx, slog.LevelWarn, evStartFailed, "assistant", l.a.ID, "step", "cwd", "error", msg)
	}
	return false
}

// start launches a new session: trust the directory if it is not, clear any
// leftover exit request, then tmux new-session.
func (l *assistantLoop) start(ctx context.Context, now time.Time) {
	a, p := l.a, l.s.cfg.Paths
	// x/claudetrust resolves the directory to the key Claude looks up.
	key := a.Cwd
	if ok, err := l.s.d.Trust.IsTrusted(key); err != nil || !ok {
		if err := l.s.d.Trust.Ensure(key); err != nil {
			l.startFailed(ctx, now, "trust", err)
			return
		}
	}
	if err := ClearExitRequest(p.StateDir, a.ID); err != nil {
		l.startFailed(ctx, now, "exit request", err)
		return
	}
	id := l.s.d.NewID()
	err := bounded(ctx, tmuxTimeout, func(ctx context.Context) error {
		return l.s.d.Tmux.NewSession(ctx, a.ID, a.Cwd, LaunchEnv(a, p.StateDir, l.s.cfg.BlankEnv), LaunchArgv(p, a, id))
	})
	if err != nil {
		if !ending(ctx) {
			l.startFailed(ctx, now, "new-session", err)
		}
		return
	}
	l.sess = &session{target: target{name: a.ID, sessionID: id}, startedAt: now}
	l.reason = ""
	l.readPID(ctx)
	l.s.event(ctx, slog.LevelInfo, evStart, l.sess.attrs()...)
}

// startFailed records a start that failed after its checks passed; it counts
// as a crash.
func (l *assistantLoop) startFailed(ctx context.Context, now time.Time, step string, err error) {
	l.backoff = l.s.backoff(l.backoff)
	l.notBefore = now.Add(l.backoff)
	l.wait, l.waitUntil = waitBackoff, l.notBefore
	l.fail("start ("+step+")", err)
	l.s.event(ctx, slog.LevelWarn, evStartFailed, "assistant", l.a.ID, "step", step, "error", err.Error(),
		"backoff_s", l.backoff.Seconds())
}

// publish puts the assistant's status and the block readings on the board
// and asks the heartbeat to write the file.
func (l *assistantLoop) publish(now time.Time) {
	l.lastTick = now
	l.s.d.Status.Set(l.status(now))
	l.s.d.Status.SetBlocks(l.s.d.Blocks.Snapshot(now))
	l.s.d.Status.UpdateDaemon(func(d *DaemonStatus) {
		d.LoopsTotal, d.OverrunsTotal = l.s.loopsTotal.Load(), l.s.overrunsTotal.Load()
		if ns := l.s.lastOverrun.Load(); ns != 0 {
			d.LastOverrunAt = time.Unix(0, ns)
		}
	})
	l.s.requestFlush()
}

func (l *assistantLoop) status(now time.Time) AssistantStatus {
	st := AssistantStatus{
		ID: l.a.ID, Enabled: l.a.Enabled, Reason: l.reason,
		WaitUntil: l.waitUntil, WaitReason: l.wait,
		LastError: l.lastError, LastExit: l.lastExit, LastTick: now,
		ContextLimit: l.a.Context.Limit, SuperviseIntervalS: l.interval.Seconds(),
		TickCount: l.tickCount, LastTickDurationMS: l.lastTickDur.Milliseconds(),
	}
	s := l.sess
	if s == nil {
		return st
	}
	st.Running, st.PID, st.SessionID, st.StartedAt = true, s.pid, s.sessionID, s.startedAt
	st.Ready = s.answered
	st.ContextTokens, st.ContextFraction, st.ContextAt = s.contextTokens, s.contextFraction, s.contextAt
	if m := l.quotaMeter; m != nil {
		st.QuotaFraction, st.QuotaDetail = m.Fraction, m.Detail
	}
	st.IdleSince = s.idleSince
	st.Ladder, st.Rung = kindName(s.ladder.Kind), rungName(s.ladder.Rung)
	st.RungAt, st.ExitRequestedAt = s.rungAt, s.exitAt
	st.SkippedRungs = s.skipped // copied by the board
	st.MeterReadMS, st.MeterFailures = s.readDur.Milliseconds(), s.failures
	if s.failures > 0 {
		st.MeterError = s.errClass
	}
	st.MeterReadsTotal, st.MeterFailuresTotal = s.readsTotal, s.failsTotal
	st.MeterReadMSMax1h = s.readMax.largest(now)
	st.Hint = strings.Join(l.hints(now), "; ")
	st.LadderRestored, st.LadderResets = s.ladderRestored, s.ladderResets
	if s.ladder.Owed {
		st.OwedRung, st.OwedAttempts, st.OwedSince = s.ladder.Rung.String(), s.owedAttempts, s.owedSince
	}
	return st
}

// kindName and rungName are the status file's ladder and rung: empty before
// the ladder has a kind or a rung.
func kindName(k ladder.Kind) string {
	if k == ladder.KindNone {
		return ""
	}
	return k.String()
}

func rungName(r ladder.Rung) string {
	if r == ladder.RungNone {
		return ""
	}
	return r.String()
}
