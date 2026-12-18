package supervisor

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
)

func TestOrphanSessionGetsDisabledLadder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.start()
		defer h.stop()

		ev := h.eventsFor("orphan", orphan)
		if len(ev) != 1 || ev[0]["note"] != "not in config" {
			t.Errorf("orphan events = %v, want one noting not in config", ev)
		}
		if got := h.snapshot().Orphans; !slices.Equal(got, []string{orphan}) {
			t.Errorf("status orphans = %q, want [%s]", got, orphan)
		}
		if sub := h.w.callsOf("submit", orphan); len(sub) != 1 || !strings.Contains(sub[0].text, "pg-assistants exit") {
			t.Errorf("orphan nudge = %+v, want one nudge naming pg-assistants exit", sub)
		}

		h.until(9 * time.Minute)
		wantActions(t, h, orphan, "submit@0s", "interrupt@5m0s", "submit@5m0s", "signal@7m0s", "kill@8m0s")
		if n := h.group.endedCount("orphan:" + orphan); n != 1 {
			t.Errorf("orphan loop returned %d times, want once the session is gone", n)
		}
		if got := h.snapshot().Orphans; len(got) != 0 {
			t.Errorf("status orphans after the kill = %q, want none", got)
		}
		if n := len(h.eventsFor("orphan", orphan)); n != 1 {
			t.Errorf("orphan events = %d, want 1 (logged once)", n)
		}
		wantBudgets(t, h)
	})
}

func TestProblemAssistantSessionGetsDisabledLadder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA, "example-bad")
		h.a("example-bad").Problems = []config.FieldError{{Field: "assistant[example-bad].effort", Msg: "must be one of low, medium, high, xhigh, max"}}
		h.w.addSession("example-bad")
		h.start()
		defer h.stop()

		if !slices.Contains(h.group.names(), "orphan:example-bad") {
			t.Errorf("loops = %q, want orphan:example-bad", h.group.names())
		}
		if ev := h.eventsFor("orphan", "example-bad"); len(ev) != 1 || ev[0]["note"] != "config error" {
			t.Errorf("orphan events = %v, want one noting the config error", ev)
		}
		wantActions(t, h, "example-bad", "submit@0s")
		if got := h.snapshot().Orphans; !slices.Equal(got, []string{"example-bad"}) {
			t.Errorf("status orphans = %q, want [example-bad]", got)
		}
		if st := h.statusOf("example-bad"); st.ConfigError == "" {
			t.Error("the assistant's status lost its config error")
		}
	})
}

func TestOrphanHonoursExitRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.requestExit(orphan)
		h.start()
		defer h.stop()
		h.until(time.Minute)
		// The stop leaves a dead pane, which the next tick removes.
		wantActions(t, h, orphan, "stop@0s", "kill@1m0s")
		if h.exitRequested(orphan) {
			t.Error("the orphan's exit request is still on file after the session ended")
		}
		if n := h.group.endedCount("orphan:" + orphan); n != 1 {
			t.Errorf("orphan loop returned %d times, want 1", n)
		}
	})
}

// An orphan has no cwd and no transcript, so its exit request is acted on at the
// first pass that sees it, even while a transcript reader would say the turn is
// still running.
func TestOrphanExitRequestHasNoSettleGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.transcript = &fakeTranscript{st: TranscriptState{TurnEnded: false}}
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.requestExit(orphan)
		h.start()
		defer h.stop()
		h.until(time.Minute)
		wantTimes(t, "stop", h.w.times("stop", orphan), []time.Duration{0})
	})
}

// An orphan loop runs on the supervision interval, reads no meters and makes
// no usage call.
func TestOrphanLoopRunsOnTheSupervisionInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.cfg.Supervision.Interval = 30 * time.Second
		h.a(exampleA).Tick = 30 * time.Second
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.start()
		defer h.stop()
		h.until(2 * time.Minute)
		wantTimes(t, "orphan state", h.w.times("state", orphan), []time.Duration{0, 30 * time.Second, time.Minute, 90 * time.Second, 2 * time.Minute})
		if n := len(h.w.callsOf("usage", orphan)); n != 0 {
			t.Errorf("usage calls for the orphan = %d, want none", n)
		}
	})
}

func TestLoopsAreNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.start()
		defer h.stop()
		got := h.group.names()
		slices.Sort(got)
		if want := []string{"assistant:example-a", "heartbeat", "orphans"}; !slices.Equal(got, want) {
			t.Errorf("loops = %q, want %q", got, want)
		}

		h.until(90 * time.Second)
		h.w.addSession("example-gone")
		h.until(3 * time.Minute)
		n := 0
		for _, name := range h.group.names() {
			if name == "orphan:example-gone" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("orphan:example-gone started %d times, want once", n)
		}
	})
}

// holdBound is the orphan-cwd hold with the default config: grace.interrupt
// 5m + grace.kill 2m + one supervision interval (1m).
const holdBound = 8 * time.Minute

// An orphan pane in the assistant's directory holds the start, reported as
// orphan_cwd until the bound, and the start follows the first pass after the
// orphan is gone.
func TestOrphanInCwdHoldsStartUntilGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.w.setCwd(orphan, h.a(exampleA).Cwd)
		h.start()
		defer h.stop()

		h.until(2 * time.Minute)
		st := h.statusOf(exampleA)
		if st.WaitReason != "orphan_cwd" || st.Running || !st.WaitUntil.Equal(h.t0.Add(holdBound)) {
			t.Errorf("status wait %q until %v running %v, want orphan_cwd until %v, not running", st.WaitReason, st.WaitUntil, st.Running, h.t0.Add(holdBound))
		}
		if n := len(h.w.times("new-session", exampleA)); n != 0 {
			t.Errorf("new-session while the orphan shares the cwd = %d, want none", n)
		}
		ev := h.eventsNamed("orphan_cwd_hold")
		if len(ev) != 1 || ev[0]["level"] != "info" || ev[0]["orphan"] != orphan {
			t.Errorf("hold events = %v, want one info event naming %s", ev, orphan)
		}

		h.until(2*time.Minute + 30*time.Second)
		h.w.remove(orphan)
		h.until(4 * time.Minute)
		wantTimes(t, "new-session", h.w.times("new-session", exampleA), []time.Duration{3 * time.Minute})
		if got := h.eventsNamed("orphan_cwd_hold_expired"); len(got) != 0 {
			t.Errorf("expired events = %v, want none", got)
		}
		if st := h.statusOf(exampleA); !st.Running || st.WaitReason == "orphan_cwd" {
			t.Errorf("status after the orphan is gone = running %v wait %q, want running", st.Running, st.WaitReason)
		}
	})
}

// An orphan that outlives the bound no longer holds the start, which goes ahead
// with one warning.
func TestOrphanInCwdHoldEndsAtTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.w.setCwd(orphan, h.a(exampleA).Cwd)
		h.w.kill = func(string) error { return errors.New("kill refused") } // the orphan never goes
		h.start()
		defer h.stop()

		h.until(holdBound + 3*time.Minute)
		wantTimes(t, "new-session", h.w.times("new-session", exampleA), []time.Duration{holdBound})
		ev := h.eventsNamed("orphan_cwd_hold_expired")
		if len(ev) != 1 || ev[0]["level"] != "warn" || ev[0]["orphan"] != orphan {
			t.Errorf("expired events = %v, want one warn event naming %s", ev, orphan)
		}
		if n := len(h.eventsNamed("orphan_cwd_hold")); n != 1 {
			t.Errorf("hold events = %d, want 1", n)
		}
	})
}

// An orphan in another directory holds nothing.
func TestOrphanInOtherCwdDoesNotHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.w.setCwd(orphan, filepath.Join(h.root, "elsewhere"))
		h.start()
		defer h.stop()
		h.until(time.Minute)
		wantTimes(t, "new-session", h.w.times("new-session", exampleA), []time.Duration{0})
		if got := h.eventsNamed("orphan_cwd_hold"); len(got) != 0 {
			t.Errorf("hold events = %v, want none", got)
		}
	})
}

// A failed read of the orphan's directory holds nothing and is logged once.
func TestOrphanCwdReadFailureDoesNotHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.w.setCwd(orphan, h.a(exampleA).Cwd)
		h.w.paneCwd = func(string) (string, error) { return "", errors.New("tmux: boom") }
		h.start()
		defer h.stop()
		h.until(time.Minute)
		wantTimes(t, "new-session", h.w.times("new-session", exampleA), []time.Duration{0})
		n := 0
		for _, e := range h.eventsNamed("action_failed") {
			if e["action"] == "orphan_cwd" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("orphan_cwd failures logged = %d, want 1", n)
		}
		if got := h.eventsNamed("orphan_cwd_hold"); len(got) != 0 {
			t.Errorf("hold events = %v, want none", got)
		}
	})
}
