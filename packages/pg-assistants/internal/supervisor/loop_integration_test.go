//go:build integration

package supervisor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/blocks"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/control"
	"github.com/phillipgreenii/x/jsonllogger/jsonlloggertest"
	"github.com/phillipgreenii/x/tmux"
)

// These tests run the real supervision loop (Run) in real time against a real
// tmux server on a private socket (newRealTmux), with a recording fake of
// pg-claude-control and folder trust. The state directory is a temporary one:
// never the real state directory, and never the live "-L pg-assistants" server.

// loopEvery is the supervision interval of these tests, short enough to see
// several passes in a second.
const loopEvery = 250 * time.Millisecond

// loopCall is one recorded call to the fake control.
type loopCall struct {
	at   time.Time
	op   string // usage, submit, interrupt, stop, signal
	pid  int
	text string
}

// loopControl is a fake pg-claude-control: it records every call and answers
// usage with the tokens the test sets. A stop ends the session on the real
// tmux server, as a graceful stop does.
type loopControl struct {
	tokens atomic.Int64
	onStop func(ctx context.Context) error

	mu    sync.Mutex
	calls []loopCall
}

func (c *loopControl) record(op string, pid int, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, loopCall{at: time.Now(), op: op, pid: pid, text: text})
}

func (c *loopControl) of(op string) []loopCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []loopCall
	for _, x := range c.calls {
		if x.op == op {
			out = append(out, x)
		}
	}
	return out
}

// acting is the ops of the calls that act on the session, in order.
func (c *loopControl) acting() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, x := range c.calls {
		if x.op != "usage" {
			out = append(out, x.op)
		}
	}
	return out
}

func (c *loopControl) Usage(_ context.Context, pid int, _ time.Time) (control.Usage, error) {
	c.record("usage", pid, "")
	return control.Usage{SessionID: "sess-example-a", HaveContext: true, ContextTokens: c.tokens.Load()}, nil
}

func (c *loopControl) Submit(_ context.Context, pid int, text string) error {
	c.record("submit", pid, text)
	return nil
}

func (c *loopControl) Interrupt(_ context.Context, pid int) error {
	c.record("interrupt", pid, "")
	return nil
}

func (c *loopControl) Stop(ctx context.Context, pid int, _ time.Duration) error {
	c.record("stop", pid, "")
	if c.onStop != nil {
		return c.onStop(ctx)
	}
	return nil
}

func (c *loopControl) Signal(_ context.Context, pid int) error {
	c.record("signal", pid, "")
	return nil
}

// loopTrust trusts every directory.
type loopTrust struct{}

func (loopTrust) IsTrusted(string) (bool, error) { return true, nil }
func (loopTrust) Ensure(string) error            { return nil }

// loopTmux is the real tmux client with the times of its State calls noted:
// the supervisor makes one per pass.
type loopTmux struct {
	tmux.Client
	mu     sync.Mutex
	states []time.Time
}

func (c *loopTmux) State(ctx context.Context, name string) (tmux.SessionState, error) {
	c.mu.Lock()
	c.states = append(c.states, time.Now())
	c.mu.Unlock()
	return c.Client.State(ctx, name)
}

func (c *loopTmux) stateTimes() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.states)
}

// loopRun is one running supervisor.
type loopRun struct {
	cancel context.CancelFunc
	runErr chan error
	wg     sync.WaitGroup
	events *jsonlloggertest.Buffer
	t      *testing.T
	once   sync.Once
}

// startLoop runs the supervisor on cfg until stop; every test stops it.
func startLoop(t *testing.T, cfg config.Config, tm Tmux, ctl Control) *loopRun {
	t.Helper()
	logger, buf := jsonlloggertest.New(t, EventLogOptions()...)
	status := NewStatusBoard(filepath.Join(cfg.Paths.StateDir, "status.json"), DaemonStatus{PID: 1, Version: "test"})
	ctx, cancel := context.WithCancel(t.Context())
	r := &loopRun{cancel: cancel, runErr: make(chan error, 1), events: buf, t: t}
	d := Deps{
		Tmux: tm, Control: ctl, Trust: loopTrust{}, Blocks: blocks.NewTracker(cfg.Blocks),
		Status: status, Events: logger,
		Go: func(_ string, fn func(context.Context) error) {
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				if err := fn(ctx); err != nil {
					t.Errorf("loop returned an error: %v", err)
				}
			}()
		},
		NewID:    func() string { return "uuid-1" },
		Stat:     os.Stat,
		Location: time.UTC,
	}
	go func() { r.runErr <- Run(ctx, cfg, d) }()
	t.Cleanup(r.stop)
	return r
}

// stop ends the supervisor; the tmux sessions keep running. It is safe to call
// more than once.
func (r *loopRun) stop() {
	r.once.Do(func() {
		r.cancel()
		if err := <-r.runErr; err != nil {
			r.t.Errorf("Run = %v, want nil", err)
		}
		r.wg.Wait()
	})
}

func (r *loopRun) eventsNamed(name string) []map[string]any {
	var out []map[string]any
	for _, rec := range r.events.Records(r.t) {
		if rec["event"] == name {
			out = append(out, rec)
		}
	}
	return out
}

// eventually waits up to timeout (real time) for cond.
func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", timeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// loopConfig is the config both tests run: one assistant "example-a" with a
// limit of 100000 tokens, whose directory does not exist, so that once its
// session ends the loop starts no new one (a missing directory is never
// launched into).
func loopConfig(t *testing.T, dir string) config.Config {
	t.Helper()
	cfg := config.Defaults()
	cfg.Paths = config.Paths{
		Tmux: "tmux", Claude: "/example/bin/claude", PgClaudeControl: "/example/bin/pg-claude-control",
		Shell: "/bin/sh", StateDir: filepath.Join(dir, "state"), ClaudeJSON: filepath.Join(dir, ".claude.json"),
	}
	cfg.Supervision = config.Supervision{Interval: loopEvery, QuotaInterval: time.Hour}
	// The nudge never goes on to an interrupt on its own within a test.
	cfg.Grace = config.Grace{Interrupt: time.Hour, Kill: 400 * time.Millisecond}
	cfg.Assistants = []config.Assistant{{
		ID: exampleA, Name: "Example A", Model: "claude-sonnet-5-5", Effort: "medium",
		Cwd: filepath.Join(dir, "no-such-dir"), Prompt: "Resume your duties.", Enabled: true, Tick: loopEvery,
		Context: config.Context{Limit: 100000, Window: 1000000, Points: contextPoints},
	}}
	return cfg
}

// startSession puts a long-running session named like the assistant on the
// private tmux server, as one a previous daemon started.
func startSession(t *testing.T, tm tmux.Client, dir string) int {
	t.Helper()
	if err := tm.NewSession(t.Context(), exampleA, dir, nil, []string{"sleep", "600"}); err != nil {
		t.Fatal(err)
	}
	pid, err := tm.PanePID(t.Context(), exampleA)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// sessionAlive reports whether the private server still has the session.
func sessionAlive(t *testing.T, tm tmux.Client) bool {
	t.Helper()
	st, err := tm.State(t.Context(), exampleA)
	if err != nil {
		// The last session's end makes the server exit, and has-session can
		// fail while it does ("no current target"): the session is gone.
		t.Logf("tmux state after the session's end: %v", err)
		return false
	}
	return st.Exists && !st.Dead
}

// TestLoopAdoptsAndSupervisesRealTmux runs the loop at a short real interval
// over a session it did not start: it adopts it and makes one state call per
// interval; a nudge is sent once; a restarted loop restores the ladder from its
// file by the pane pid and does not send the message again; an exit request is
// honoured within one interval.
func TestLoopAdoptsAndSupervisesRealTmux(t *testing.T) {
	tm, dir := newRealTmux(t)
	pid := startSession(t, tm, dir)
	cfg := loopConfig(t, dir)
	ctl := &loopControl{}
	ctl.tokens.Store(1000)
	wrapped := &loopTmux{Client: tm}

	run1 := startLoop(t, cfg, wrapped, ctl)

	// A state call per interval.
	eventually(t, 10*time.Second, "5 state calls", func() bool { return len(wrapped.stateTimes()) >= 5 })
	times := wrapped.stateTimes()
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < loopEvery/2 || gap > 3*loopEvery {
			t.Errorf("state calls %d and %d are %s apart, want about %s", i-1, i, gap, loopEvery)
		}
	}

	// The session is adopted, with no ladder to restore, and read by its pane pid.
	adopts := run1.eventsNamed("adopt")
	if len(adopts) != 1 || adopts[0]["ladder_restored"] != false || adopts[0]["pid"] != float64(pid) {
		t.Errorf("adopt events = %v, want one for pid %d with ladder_restored false", adopts, pid)
	}
	eventually(t, 5*time.Second, "a usage call", func() bool { return len(ctl.of("usage")) > 0 })
	for _, u := range ctl.of("usage") {
		if u.pid != pid {
			t.Errorf("usage for pid %d, want the pane pid %d", u.pid, pid)
		}
	}

	// The context reaches the nudge point: one nudge, and its ladder file says
	// it was handed over.
	ctl.tokens.Store(85000)
	eventually(t, 10*time.Second, "the nudge", func() bool { return len(ctl.of("submit")) == 1 })
	if got := ctl.of("submit")[0]; got.pid != pid || !strings.Contains(got.text, "Please finish your current step by") {
		t.Errorf("nudge = %+v, want the nudge text for pid %d", got, pid)
	}
	eventually(t, 5*time.Second, "the ladder file with sent=true", func() bool {
		f, err := readLadderFile(cfg.Paths.StateDir, exampleA)
		return err == nil && f.Rung == "nudge" && f.Sent && f.PID == pid
	})

	// The loop restarts; the session keeps running.
	run1.stop()
	if !sessionAlive(t, tm) {
		t.Fatal("the session did not survive the loop's stop")
	}
	run2 := startLoop(t, cfg, wrapped, ctl)
	eventually(t, 5*time.Second, "the restored ladder", func() bool { return len(run2.eventsNamed("ladder_restored")) == 1 })
	restored := run2.eventsNamed("ladder_restored")[0]
	if restored["restored_rung"] != "nudge" || restored["owed_message"] != false {
		t.Errorf("ladder_restored = %v, want the nudge rung with nothing owed", restored)
	}
	time.Sleep(4 * loopEvery) // several passes at the nudge point
	if got := len(ctl.of("submit")); got != 1 {
		t.Errorf("%d submits after the restart, want the one nudge only (no repeat message)", got)
	}
	if len(ctl.of("interrupt")) != 0 || len(run2.eventsNamed("message_resend")) != 0 {
		t.Errorf("interrupts = %v, message_resend = %v, want none", ctl.of("interrupt"), run2.eventsNamed("message_resend"))
	}

	// An exit request, already on file for one interval, is acted on at the
	// next pass: a graceful stop within one interval.
	ctl.onStop = func(ctx context.Context) error { return tm.Kill(ctx, exampleA) }
	if err := WriteExitRequest(cfg.Paths.StateDir, exampleA, time.Now().Add(-loopEvery)); err != nil {
		t.Fatal(err)
	}
	asked := time.Now()
	eventually(t, 5*time.Second, "the graceful stop", func() bool { return len(ctl.of("stop")) == 1 })
	if took := ctl.of("stop")[0].at.Sub(asked); took > loopEvery+time.Second {
		t.Errorf("the exit request was acted on after %s, want within one interval (%s)", took, loopEvery)
	}
	eventually(t, 5*time.Second, "the exit accounted for", func() bool { return len(run2.eventsNamed("exited")) == 1 })
	if ev := run2.eventsNamed("exited")[0]; ev["ended_by"] != "exit_requested" {
		t.Errorf("exited = %v, want ended_by exit_requested", ev)
	}
	if ok, err := HasExitRequest(cfg.Paths.StateDir, exampleA); err != nil || ok {
		t.Errorf("exit request on file = %v (%v), want it cleared once the session ended", ok, err)
	}
	run2.stop()
}

// TestLoopInterruptsFirstPastTheKillPointRealTmux is the interrupt-first case
// on a real tmux: a session whose first reading is already past the kill point
// is interrupted with its stop text (the nudge skipped), killed a pass later,
// and its tmux session removed after grace.kill. It stands in for the live
// step that needs a person present at an apply.
func TestLoopInterruptsFirstPastTheKillPointRealTmux(t *testing.T) {
	tm, dir := newRealTmux(t)
	pid := startSession(t, tm, dir)
	cfg := loopConfig(t, dir)
	ctl := &loopControl{}
	ctl.tokens.Store(120000) // 120% of the limit at the first reading

	run := startLoop(t, cfg, tm, ctl)

	eventually(t, 10*time.Second, "the interrupt and the kill", func() bool { return len(ctl.of("signal")) == 1 })
	if got := ctl.acting(); !slices.Equal(got, []string{"interrupt", "submit", "signal"}) {
		t.Errorf("acting calls = %v, want interrupt, the stop text, then the kill (no nudge)", got)
	}
	subs := ctl.of("submit")
	if len(subs) != 1 || !strings.Contains(subs[0].text, "Stop now") || subs[0].pid != pid {
		t.Errorf("submits = %+v, want only the stop text for pid %d", subs, pid)
	}
	// The interrupt call is stamped when it starts and the kill when its pass
	// begins, so under load the two can be closer than one interval; the order
	// of the acting calls above is what pins "a pass later".
	if intr, kill := ctl.of("interrupt")[0], ctl.of("signal")[0]; !kill.at.After(intr.at) {
		t.Errorf("the kill (%s) is not after the interrupt (%s)", kill.at, intr.at)
	}

	evs := run.eventsNamed("interrupt")
	if len(evs) != 1 || !slices.Equal(anyStrings(evs[0]["skipped_rungs"]), []string{"nudge"}) ||
		evs[0]["from_rung"] != "none" || evs[0]["to_rung"] != "interrupt" || evs[0]["message_sent"] != true {
		t.Errorf("interrupt events = %v, want one skipping the nudge, none to interrupt, message sent", evs)
	}
	if evs := run.eventsNamed("kill"); len(evs) != 1 || evs[0]["skipped_rungs"] == nil || len(anyStrings(evs[0]["skipped_rungs"])) != 0 {
		t.Errorf("kill events = %v, want one with an empty skipped_rungs array", evs)
	}

	// The session ignored the signal (the fake control does nothing), so after
	// grace.kill the loop removes it from the real tmux server.
	eventually(t, 10*time.Second, "the tmux session removed", func() bool { return !sessionAlive(t, tm) })
	eventually(t, 5*time.Second, "the end accounted for", func() bool { return len(run.eventsNamed("exited")) == 1 })
	if ev := run.eventsNamed("exited")[0]; !slices.Equal(anyStrings(ev["skipped_rungs"]), []string{"nudge"}) {
		t.Errorf("exited = %v, want skipped_rungs [nudge]", ev)
	}
	if fe := run.eventsNamed("force_kill"); len(fe) == 0 {
		t.Errorf("no force_kill event, want the tmux kill after grace.kill; events: %s", fmt.Sprint(run.eventsNamed("kill")))
	}
	run.stop()
}
