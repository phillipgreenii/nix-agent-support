package supervisor

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/control"
	"github.com/phillipgreenii/x/tmux"
)

// The supervision pass (ADR 0134): its cadence, the start ticks it consumes,
// the adoption bound, the budget, the message deadlines and the events.

func TestPassBudget(t *testing.T) {
	cases := []struct{ interval, graceKill, want time.Duration }{
		{time.Minute, 2 * time.Minute, 3*time.Minute + 30*time.Second},
		{30 * time.Second, 2 * time.Minute, 3 * time.Minute},
	}
	for _, c := range cases {
		if got := passBudget(c.interval, c.graceKill); got != c.want {
			t.Errorf("passBudget(%s, %s) = %s, want %s", c.interval, c.graceKill, got, c.want)
		}
	}
}

// A harness assistant is a literal, so it must resolve through the config's
// defaults exactly as a loaded one does.
func TestHarnessAssistantResolvesLikeLoad(t *testing.T) {
	const doc = `[paths]
tmux = "/example/bin/tmux"
claude = "/example/bin/claude"
pg_claude_control = "/example/bin/pg-claude-control"
shell = "/bin/zsh"
state_dir = "/example/state"
claude_json = "/example/home/.claude.json"

[[assistant]]
id = "example-a"
name = "Example a"
model = "claude-sonnet-5-5"
effort = "medium"
cwd = "/example/work/example-a"
prompt = "Resume your duties."
tick = "1m"
context.limit = 200000
context.nudge = 0.80
context.interrupt = 0.95
`
	loaded, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Assistants) != 1 {
		t.Fatalf("loaded %d assistants, want 1", len(loaded.Assistants))
	}
	h := newHarness(t, exampleA)
	lit, got := h.a(exampleA), loaded.Assistants[0]
	if h.cfg.Supervision != loaded.Supervision {
		t.Errorf("harness supervision = %+v, loaded %+v", h.cfg.Supervision, loaded.Supervision)
	}
	if a, b := lit.SuperviseEvery(h.cfg.Supervision), got.SuperviseEvery(loaded.Supervision); a != b {
		t.Errorf("SuperviseEvery: harness %s, loaded %s", a, b)
	}
	if a, b := lit.IdleAfterOrDefault(h.cfg.Supervision), got.IdleAfterOrDefault(loaded.Supervision); a != b {
		t.Errorf("IdleAfterOrDefault: harness %s, loaded %s", a, b)
	}
	if a, b := lit.Context.Points, got.Context.Points; a != b {
		t.Errorf("context points: harness %+v, loaded %+v", a, b)
	}
}

func TestStartTickPassedDuringLiveSessionIsConsumed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Tick = 30 * time.Minute
		h.start()
		defer h.stop()
		// The start tick at 30m falls due while the session lives and is
		// consumed by that pass, so the session that ends at 45m is replaced at
		// the 60m tick, not at the next pass.
		h.until(45 * time.Minute)
		h.w.die(exampleA, tmux.DeadInfo{})
		h.until(50 * time.Minute)
		st := h.statusOf(exampleA)
		if st.Running || st.WaitReason != waitScheduled || !st.WaitUntil.Equal(h.t0.Add(time.Hour)) {
			t.Errorf("at 50m: running %v wait %q until %v, want scheduled until 60m", st.Running, st.WaitReason, st.WaitUntil)
		}
		h.until(61 * time.Minute)
		wantTimes(t, "new-session", h.w.times("new-session", exampleA), minutes(0, 60))
	})
}

// The session id a usage read reports is current even after /clear changed it.
func TestSessionIDFollowsTheUsageAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.sessionID = func(name string, n int) string {
			if n >= 3 {
				return "sess-cleared-" + name
			}
			return "sess-" + name
		}
		h.start()
		defer h.stop()
		h.until(2 * time.Minute)
		if st := h.statusOf(exampleA); st.SessionID != "sess-"+exampleA {
			t.Errorf("session id = %q, want sess-%s", st.SessionID, exampleA)
		}
		h.until(3 * time.Minute)
		if st := h.statusOf(exampleA); st.SessionID != "sess-cleared-"+exampleA {
			t.Errorf("session id = %q, want the id the read reported", st.SessionID)
		}
	})
}

func TestNextStartCoalescesMissedTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Tick = 30 * time.Minute
		h.start()
		defer h.stop()
		// Ticks 30m, 60m and 90m pass during the session; the next start is 120m.
		h.until(95 * time.Minute)
		h.w.die(exampleA, tmux.DeadInfo{})
		h.until(100 * time.Minute)
		if st := h.statusOf(exampleA); !st.WaitUntil.Equal(h.t0.Add(2 * time.Hour)) {
			t.Errorf("wait until %v, want 120m", st.WaitUntil.Sub(h.t0))
		}
		h.until(121 * time.Minute)
		wantTimes(t, "new-session", h.w.times("new-session", exampleA), minutes(0, 120))
	})
}

func TestSupervisionRunsEveryIntervalWhateverTheStartTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Tick = 30 * time.Minute
		h.start()
		defer h.stop()
		h.until(5 * time.Minute)
		st := h.statusOf(exampleA)
		if st.SuperviseIntervalS != 60 || st.TickCount != 6 || !st.Ready || st.ContextLimit != 200000 || st.MeterReadsTotal != 5 {
			t.Errorf("status = interval %v, passes %d, ready %v, limit %d, reads %d; want 60 s, 6, true, 200000, 5",
				st.SuperviseIntervalS, st.TickCount, st.Ready, st.ContextLimit, st.MeterReadsTotal)
		}
		d := h.snapshot().Daemon
		if d.SuperviseIntervalS != 60 || d.LoopsTotal < 6 {
			t.Errorf("daemon = interval %v, loops %d; want 60 s and at least 6 passes", d.SuperviseIntervalS, d.LoopsTotal)
		}
		wantTimes(t, "usage", h.w.times("usage", exampleA), minutes(1, 2, 3, 4, 5))
	})
}

func TestAdoptPendingIsBoundedByStartTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.addPidlessSession(exampleA)
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)
		if n := len(h.w.callsOf("kill", exampleA)); n != 0 {
			t.Fatalf("kill calls before start_timeout = %d, want 0", n)
		}
		if st := h.statusOf(exampleA); !st.Running || st.Ready {
			t.Errorf("status running %v ready %v, want a known session that is not ready", st.Running, st.Ready)
		}
		h.until(6 * time.Minute)
		wantTimes(t, "kill", h.w.times("kill", exampleA), minutes(5))
		if n := len(h.eventsFor("start_stalled", exampleA)); n != 1 {
			t.Errorf("start_stalled events = %d, want 1", n)
		}
		for _, op := range []string{"usage", "submit", "interrupt", "stop", "signal"} {
			if n := len(h.w.callsOf(op, exampleA)); n != 0 {
				t.Errorf("%s calls = %d, want none without a pid", op, n)
			}
		}
		if _, err := os.Stat(filepath.Join(h.cfg.Paths.StateDir, "ladders")); !os.IsNotExist(err) {
			t.Errorf("ladders directory stat = %v, want it absent (no pid, no ladder file)", err)
		}
		if st := h.statusOf(exampleA); st.WaitReason != waitBackoff {
			t.Errorf("wait reason %q, want %q: the stalled end counts as a crash", st.WaitReason, waitBackoff)
		}
	})
}

func TestAdoptRetriesPanePIDEveryPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		readable := h.w.addPidlessSession(exampleA)
		h.start()
		defer h.stop()
		h.until(2 * time.Minute)
		if n := len(h.eventsFor("adopt", exampleA)); n != 0 {
			t.Fatalf("adopt events with no pid = %d, want 0", n)
		}
		readable()
		h.until(3 * time.Minute)
		if n := len(h.eventsFor("adopt", exampleA)); n != 1 {
			t.Errorf("adopt events = %d, want 1 once the pid reads", n)
		}
		if st := h.statusOf(exampleA); st.PID == 0 {
			t.Error("the pid was not recorded on the pass that read it")
		}
		h.until(4 * time.Minute)
		if st := h.statusOf(exampleA); !st.Ready || st.PID == 0 {
			t.Errorf("status ready %v pid %d, want ready with a pid", st.Ready, st.PID)
		}
	})
}

func TestExitRequestOnPidlessAdoptedSessionForceKills(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.addPidlessSession(exampleA)
		h.requestExit(exampleA)
		h.start()
		defer h.stop()
		h.until(time.Minute + time.Second)
		// The settle gate's time rule: one supervision interval after the request.
		wantActions(t, h, exampleA, "kill@1m0s")
		ev := h.eventsFor("force_kill", exampleA)
		if len(ev) != 1 || ev[0]["reason"] != "exit requested: pane pid unreadable" {
			t.Errorf("force_kill events = %v, want one for the unreadable pane pid", ev)
		}
		for _, op := range []string{"stop", "usage", "submit"} {
			if n := len(h.w.callsOf(op, exampleA)); n != 0 {
				t.Errorf("%s calls = %d, want none", op, n)
			}
		}
		h.until(3 * time.Minute)
		if h.exitRequested(exampleA) {
			t.Error("the exit request is still on file after the session ended")
		}
	})
}

// Messages carry an absolute deadline in the injected zone.

func TestNudgeTextStatesUpperBound(t *testing.T) {
	n := NudgeText("context at 80% (160000 of 200000 tokens)", msgDeadline, time.UTC)
	for _, want := range []string{"by 14:06", "sooner if context keeps growing", "write your notes or handoff as your AGENTS.md asks", "If you have already done this, ignore this message."} {
		if !strings.Contains(n, want) {
			t.Errorf("NudgeText = %q, want it to contain %q", n, want)
		}
	}
}

func TestMessageTextsUseTheInjectedLocation(t *testing.T) {
	est := time.FixedZone("EST", -5*3600)
	if a, b := NudgeText("r", msgDeadline, time.UTC), NudgeText("r", msgDeadline, est); !strings.Contains(a, "by 14:06") || !strings.Contains(b, "by 09:06") {
		t.Errorf("nudge in two zones = %q and %q, want 14:06 and 09:06", a, b)
	}
	if a, b := StopText("r", msgDeadline, time.UTC), StopText("r", msgDeadline, est); !strings.Contains(a, "by 14:06 at the latest") || !strings.Contains(b, "by 09:06 at the latest") {
		t.Errorf("stop in two zones = %q and %q, want 14:06 and 09:06", a, b)
	}
	// The package never reads the process zone: only the daemon's command does.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "time."+"Local") {
			t.Errorf("%s reads the process zone; take it from Deps.Location", name)
		}
	}
}

// Readings 162k, 191k and 200k a minute apart on a 200k limit give the nudge,
// the interrupt and the kill on three passes, and the stop text names the
// kill window's end in the injected zone while the behaviour wins when the
// meter keeps climbing.
func TestStopTextDeadlineMatchesKillWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.loc = time.FixedZone("EST", -5*3600)
		tokens := []int64{162000, 191000, 200000}
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			return control.Usage{SessionID: "sess-" + name, HaveContext: true, ContextTokens: tokens[min(n, len(tokens))-1]}, nil
		}
		h.w.kill = func(string) error { return nil }
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)
		wantActions(t, h, exampleA, "new-session@0s", "submit@1m0s", "interrupt@2m0s", "submit@2m0s", "signal@3m0s", "kill@4m0s")
		submits := h.w.callsOf("submit", exampleA)
		if len(submits) != 2 {
			t.Fatalf("submits = %d, want 2", len(submits))
		}
		// The bubble starts at midnight UTC; the interrupt at 2m has grace.kill
		// (2m) to run, so the stop text promises 00:04 UTC, 19:04 the evening before.
		if want := "by 19:04 at the latest, sooner"; !strings.Contains(submits[1].text, want) {
			t.Errorf("stop text = %q, want it to contain %q", submits[1].text, want)
		}
		if want := "Please finish your current step by 19:06, sooner"; !strings.Contains(submits[0].text, want) {
			t.Errorf("nudge text = %q, want it to contain %q", submits[0].text, want)
		}
		// The kill came at 3m, before the 4m the text promised as the latest.
		if got := h.w.times("signal", exampleA); !slices.Equal(got, minutes(3)) {
			t.Errorf("signal at %v, want 3m: the meter at the limit kills before the stated latest time", got)
		}
	})
}

// A fresh session already past the kill point is interrupted with its stop text
// first (a nudge is skipped), and killed a pass later.
func TestFreshSessionPastTheLimitInterruptsFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Context.Limit = 100000
		h.w.usage = usageTokens(120000)
		h.w.kill = func(string) error { return nil }
		h.start()
		defer h.stop()
		h.until(3 * time.Minute)
		wantActions(t, h, exampleA, "new-session@0s", "interrupt@1m0s", "submit@1m0s", "signal@2m0s", "kill@3m0s")
		subs := h.w.callsOf("submit", exampleA)
		if len(subs) != 1 || !strings.Contains(subs[0].text, "Stop now") {
			t.Errorf("submits = %+v, want only the stop text", subs)
		}
		ev := h.eventsFor("interrupt", exampleA)
		if len(ev) != 1 || !slices.Equal(anyStrings(ev[0]["skipped_rungs"]), []string{"nudge"}) || ev[0]["from_rung"] != "none" || ev[0]["to_rung"] != "interrupt" {
			t.Errorf("interrupt events = %v, want one skipping the nudge from none to interrupt", ev)
		}
		if ev := h.eventsFor("kill", exampleA); len(ev) != 1 || len(anyStrings(ev[0]["skipped_rungs"])) != 0 || ev[0]["skipped_rungs"] == nil {
			t.Errorf("kill events = %v, want one with an empty skipped_rungs array", ev)
		}
	})
}

// anyStrings is a JSON array of strings.
func anyStrings(v any) []string {
	var out []string
	if xs, ok := v.([]any); ok {
		for _, x := range xs {
			out = append(out, fmt.Sprint(x))
		}
	}
	return out
}

// sweepRung runs a session on a limit with points whose first reading is first
// tokens (when non-zero) and then tokens, and returns the status rung and
// reason after the reading of tokens.
func sweepRung(t *testing.T, limit int64, pts config.Points, first, tokens int64) (rung, reason string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		a := h.a(exampleA)
		a.Context.Limit, a.Context.Points = limit, pts
		at := time.Minute
		if first != 0 {
			at = 2 * time.Minute
		}
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			v := tokens
			if first != 0 && n == 1 {
				v = first
			}
			return control.Usage{SessionID: "sess-" + name, HaveContext: true, ContextTokens: v}, nil
		}
		h.start()
		defer h.stop()
		h.until(at)
		st := h.statusOf(exampleA)
		rung, reason = st.Rung, st.Reason
	})
	return rung, reason
}

func TestContextPointsSweep(t *testing.T) {
	at := func(limit int64, p float64) int64 { return int64(math.Round(float64(limit) * p)) }
	for _, limit := range []int64{100000, 200000, 300000} {
		pts := contextPoints
		n, i, k := at(limit, pts.Nudge), at(limit, pts.Interrupt), at(limit, pts.Kill)
		cases := []struct {
			name         string
			first, count int64
			want         string
		}{
			{"below the nudge", 0, n - 1, ""},
			{"at the nudge", 0, n, "nudge"},
			{"over the nudge", 0, n + 1, "nudge"},
			{"below the interrupt", 0, i - 1, "nudge"},
			{"at the interrupt", 0, i, "interrupt"},
			{"over the interrupt", 0, i + 1, "interrupt"},
			// The kill is reached only from the interrupt (a meter never skips it).
			{"below the kill", i, k - 1, "interrupt"},
			{"at the kill", i, k, "kill"},
			{"over the kill", i, k + 1, "kill"},
			{"at the kill from none interrupts first", 0, k, "interrupt"},
		}
		for _, c := range cases {
			t.Run(fmt.Sprintf("limit %d %s", limit, c.name), func(t *testing.T) {
				if got, _ := sweepRung(t, limit, pts, c.first, c.count); got != c.want {
					t.Errorf("rung at %d of %d tokens = %q, want %q", c.count, limit, got, c.want)
				}
			})
		}
	}

	// The deployed values: limit 222222 with points 0.80, 0.90 and 1.00.
	const limit = 222222
	drain := config.Points{Nudge: 0.8, Interrupt: 0.9, Kill: 1.0}
	for _, c := range []struct {
		name         string
		first, count int64
		want         string
	}{
		{"177777 does not nudge", 0, 177777, ""},
		{"177778 nudges", 0, 177778, "nudge"},
		{"199999 does not interrupt", 0, 199999, "nudge"},
		{"200000 interrupts", 0, 200000, "interrupt"},
		{"222221 does not kill", 200000, 222221, "interrupt"},
		{"222222 kills", 200000, 222222, "kill"},
	} {
		t.Run("drain "+c.name, func(t *testing.T) {
			got, reason := sweepRung(t, limit, drain, c.first, c.count)
			if got != c.want {
				t.Errorf("rung at %d tokens = %q, want %q", c.count, got, c.want)
			}
			if c.count == 200000 && reason != "context at 90% (200000 of 222222 tokens)" {
				t.Errorf("reason at 200000 = %q, want %q", reason, "context at 90% (200000 of 222222 tokens)")
			}
		})
	}
}

// The action events carry the rungs, the skipped rungs, the message and the
// ladder; a repeated force kill counts its repeats; the exit event carries how
// the session ended.
func TestActionEventShape(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		tokens := []int64{160000, 195000, 200000}
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			return control.Usage{SessionID: "sess-" + name, HaveContext: true, ContextTokens: tokens[min(n, len(tokens))-1]}, nil
		}
		h.w.kill = func(string) error { return nil }
		h.start()
		defer h.stop()
		h.until(5 * time.Minute)

		nudge := h.eventsFor("nudge", exampleA)
		if len(nudge) != 1 {
			t.Fatalf("nudge events = %v, want one", nudge)
		}
		e := nudge[0]
		if e["from_rung"] != "none" || e["to_rung"] != "nudge" || e["message_sent"] != true || e["message_kind"] != "nudge" || e["ladder_kind"] != "meter" {
			t.Errorf("nudge event = %v, want rungs none to nudge, message sent, kind nudge, ladder meter", e)
		}
		if sk, ok := e["skipped_rungs"].([]any); !ok || len(sk) != 0 {
			t.Errorf("skipped_rungs = %#v, want an empty array", e["skipped_rungs"])
		}
		if num(e["fraction"]) != 0.8 || num(e["context_tokens"]) != 160000 || num(e["limit_tokens"]) != 200000 || num(e["over_limit_for_s"]) != 0 {
			t.Errorf("nudge meter fields = %v", e)
		}
		if k := h.eventsFor("kill", exampleA); len(k) != 1 || k[0]["message_kind"] != "none" || k[0]["message_sent"] != false {
			t.Errorf("kill events = %v, want one sending no message", k)
		}
		fk := h.eventsFor("force_kill", exampleA)
		if len(fk) != 2 {
			t.Fatalf("force_kill events = %d, want 2", len(fk))
		}
		if _, ok := fk[0]["repeat"]; ok || num(fk[1]["repeat"]) != 1 {
			t.Errorf("force_kill repeat = %v then %v, want absent then 1", fk[0]["repeat"], fk[1]["repeat"])
		}
		samples := h.eventsFor("context_sample", exampleA)
		if len(samples) == 0 {
			t.Error("no context_sample events, want one per new tenth of the limit")
		}

		h.w.remove(exampleA)
		h.until(6 * time.Minute)
		ex := h.eventsFor("exited", exampleA)
		if len(ex) != 1 {
			t.Fatalf("exited events = %v, want one", ex)
		}
		x := ex[0]
		if x["ended_by"] != "context" || x["last_ladder_kind"] != "meter" || x["last_rung"] != "force-kill" || num(x["last_context_tokens"]) != 200000 || num(x["last_context_fraction"]) != 1 {
			t.Errorf("exited event = %v, want ended by context at force-kill with the last figures", x)
		}
		if _, ok := x["skipped_rungs"].([]any); !ok || x["over_limit_for_s"] == nil {
			t.Errorf("exited event = %v, want skipped_rungs and over_limit_for_s", x)
		}
		if st := h.statusOf(exampleA); st.LastExit == nil || st.LastExit.EndedBy != "context" {
			t.Errorf("last exit = %+v, want ended by context", st.LastExit)
		}
	})
}

// A failing usage read logs usage_failed once per class change, usage_failing
// at 5m, 30m and 2h, and usage_recovered on the next answer.
func TestUsageFailureEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		var failing atomic.Bool
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			if n > 1 && failing.Load() {
				if n%2 == 0 {
					return control.Usage{}, usageFailure(classBusy)
				}
				return control.Usage{}, usageFailure(classNoControl)
			}
			return control.Usage{SessionID: "sess-" + name, HaveContext: true, ContextTokens: 1000}, nil
		}
		h.start()
		defer h.stop()
		h.until(time.Minute)
		failing.Store(true)
		h.until(35 * time.Minute)
		if st := h.statusOf(exampleA); st.MeterError == "" || st.MeterFailures < 30 || st.MeterFailuresTotal != int64(st.MeterFailures) {
			t.Errorf("status meter error %q failures %d total %d, want a failing streak", st.MeterError, st.MeterFailures, st.MeterFailuresTotal)
		}
		classes := map[string]bool{}
		for _, e := range h.eventsFor("usage_failed", exampleA) {
			classes[fmt.Sprint(e["class"])] = true
		}
		if !classes[classBusy] || !classes[classNoControl] {
			t.Errorf("usage_failed classes = %v, want busy and no_control", classes)
		}
		failingEv := h.eventsFor("usage_failing", exampleA)
		if len(failingEv) < 2 {
			t.Fatalf("usage_failing events = %d, want the 5m and 30m ones", len(failingEv))
		}
		if got := num(failingEv[0]["failed_for_s"]); got < 300 || got >= 360 {
			t.Errorf("first usage_failing at %v s of failure, want just past 300", got)
		}
		failing.Store(false)
		h.until(37 * time.Minute)
		if n := len(h.eventsFor("usage_recovered", exampleA)); n != 1 {
			t.Errorf("usage_recovered events = %d, want 1", n)
		}
	})
}

// A slow successful read is logged once per episode, and a pass that outlasts
// its interval is reported once per episode.
func TestSlowReadAndOverrunAreReportedOncePerEpisode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		var states atomic.Int64
		h.w.state = func(string) {
			switch states.Add(1) {
			case 3, 4, 10:
				time.Sleep(90 * time.Second)
			}
		}
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			if n == 2 || n == 3 {
				time.Sleep(6 * time.Second)
			}
			return control.Usage{SessionID: "sess-" + name, HaveContext: true, ContextTokens: 1000}, nil
		}
		h.start()
		defer h.stop()
		h.until(20 * time.Minute)
		if n := len(h.eventsFor("supervise_overrun", exampleA)); n != 2 {
			t.Errorf("supervise_overrun events = %d, want 2 (two consecutive slow passes are one episode, then one more)", n)
		}
		if n := len(h.eventsFor("usage_slow", exampleA)); n != 1 {
			t.Errorf("usage_slow events = %d, want 1 (two slow reads in a row are one episode)", n)
		}
		if d := h.snapshot().Daemon; d.OverrunsTotal != 2 || d.LastOverrunAt.IsZero() {
			t.Errorf("daemon overruns %d at %v, want 2 and a time", d.OverrunsTotal, d.LastOverrunAt)
		}
	})
}

// A loop stuck in a call is reported by the heartbeat, once per episode.
func TestLoopSilentIsReportedByTheHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		release := make(chan struct{})
		var states atomic.Int64
		h.w.state = func(string) {
			if states.Add(1) == 3 {
				<-release
			}
		}
		h.start()
		defer h.stop()
		defer close(release)
		h.until(10 * time.Minute)
		ev := h.eventsFor("loop_silent", exampleA)
		if len(ev) != 1 {
			t.Fatalf("loop_silent events = %v, want one", ev)
		}
		// The last pass began at 1m; the bound is 1m + grace.kill 2m + 60s.
		if got := num(ev[0]["silent_for_s"]); got <= 240 || got > 270 {
			t.Errorf("silent_for_s = %v, want just over 240 s", got)
		}
	})
}
