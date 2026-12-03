package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/control"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/ladder"
	"github.com/phillipgreenii/x/jsonllogger/jsonlloggertest"
	"github.com/phillipgreenii/x/tmux"
)

// Ladder persistence, hand-off, restore, reset and cleanup (4.6 of the plan).

// The harness' context points are 0.80, 0.95 and 1.00 of 200000 tokens.
const (
	nudgeTokens     = 165000 // 82%: a nudge
	interruptTokens = 195000 // 97%: an interrupt (from none)
	killTokens      = 200000 // 100%: a kill
)

func nudgeReason(tokens int64) string {
	return fmt.Sprintf("context at %d%% (%d of 200000 tokens)", tokens*100/200000, tokens)
}

func (h *harness) ladderDir() string { return filepath.Join(h.cfg.Paths.StateDir, "ladders") }

// ladderFile reads the assistant's ladder file; it fails the test on a missing
// or invalid file.
func (h *harness) ladderFile(id string) ladderFile {
	h.t.Helper()
	f, err := readLadderFile(h.cfg.Paths.StateDir, id)
	if err != nil {
		h.t.Fatalf("ladder file of %s: %v", id, err)
	}
	return f
}

// hasLadderFile reports whether the ladder file exists, valid or not.
func (h *harness) hasLadderFile(id string) bool {
	_, err := os.Stat(filepath.Join(h.ladderDir(), id+".json"))
	return err == nil
}

// seedLadder writes f as a daemon of an earlier life left it.
func (h *harness) seedLadder(f ladderFile) {
	h.t.Helper()
	if f.Version == 0 {
		f.Version = 1
	}
	if f.WrittenAt.IsZero() {
		f.WrittenAt = time.Now()
	}
	if err := writeLadderFile(h.cfg.Paths.StateDir, f); err != nil {
		h.t.Fatal(err)
	}
}

// breakLadderDir makes every ladder file write fail: the directory is moved
// aside (its files kept) and a plain file takes its name.
func (h *harness) breakLadderDir() {
	h.t.Helper()
	if err := os.Rename(h.ladderDir(), h.ladderDir()+".keep"); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(h.ladderDir(), nil, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// fixLadderDir undoes breakLadderDir.
func (h *harness) fixLadderDir() {
	h.t.Helper()
	if err := os.Remove(h.ladderDir()); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Rename(h.ladderDir()+".keep", h.ladderDir()); err != nil {
		h.t.Fatal(err)
	}
}

// adopted is a seeded ladder file for the session addSession returned pid for.
func adopted(pid int, rung, kind string, at time.Time, sent bool) ladderFile {
	return ladderFile{
		ID: exampleA, SessionID: "sess-" + exampleA, PID: pid, Kind: kind, Rung: rung, At: at,
		Reason: nudgeReason(nudgeTokens), Sent: sent,
	}
}

// gate is a channel a fake blocks on until the test opens it.
type gate chan struct{}

func newGate(t *testing.T) gate {
	g := make(gate)
	t.Cleanup(g.open)
	return g
}

func (g gate) wait() { <-g }

func (g gate) open() {
	select {
	case <-g:
	default:
		close(g)
	}
}

func submitTexts(h *harness, id string) []string {
	var out []string
	for _, c := range h.w.callsOf("submit", id) {
		out = append(out, c.text)
	}
	return out
}

func TestLadderFileHoldsSentFalseBeforeBlockingSendAndSentTrueAfter(t *testing.T) {
	check := func(t *testing.T, h *harness, what, rung, kind string, sent, interrupted bool) {
		t.Helper()
		f := h.ladderFile(exampleA)
		if f.Rung != rung || f.Kind != kind || f.Sent != sent || f.Interrupted != interrupted || f.PID != firstPID {
			t.Errorf("%s: file rung %q kind %q sent %v interrupted %v pid %d; want %q %q %v %v %d",
				what, f.Rung, f.Kind, f.Sent, f.Interrupted, f.PID, rung, kind, sent, interrupted, firstPID)
		}
	}
	t.Run("nudge", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			g := newGate(t)
			h.w.usage = usageTokens(nudgeTokens)
			h.w.submit = func(string, string) error { g.wait(); return nil }
			h.start()
			defer h.stop()
			h.until(time.Minute)
			check(t, h, "while the submit blocks", "nudge", "meter", false, false)
			if f := h.ladderFile(exampleA); f.Reason != nudgeReason(nudgeTokens) || !f.At.Equal(h.t0.Add(time.Minute)) {
				t.Errorf("file reason %q at %v, want the nudge's reason and time", f.Reason, f.At)
			}
			g.open()
			h.until(time.Minute)
			check(t, h, "after the submit returned", "nudge", "meter", true, false)
		})
	})
	t.Run("interrupt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			interrupt, submit := newGate(t), newGate(t)
			h.w.usage = usageTokens(interruptTokens)
			h.w.interrupt = func(string) error { interrupt.wait(); return nil }
			h.w.submit = func(string, string) error { submit.wait(); return nil }
			h.start()
			defer h.stop()
			h.until(time.Minute)
			check(t, h, "while the interrupt blocks", "interrupt", "meter", false, false)
			interrupt.open()
			h.until(time.Minute)
			check(t, h, "while the stop text blocks", "interrupt", "meter", false, true)
			submit.open()
			h.until(time.Minute)
			check(t, h, "after the stop text", "interrupt", "meter", true, true)
		})
	})
	t.Run("kill signal", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			g := newGate(t)
			h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
				tokens := int64(interruptTokens)
				if n >= 2 {
					tokens = killTokens
				}
				return control.Usage{SessionID: "sess-" + name, HaveContext: true, ContextTokens: tokens}, nil
			}
			h.w.signal = func(string) error { g.wait(); return nil }
			h.start()
			defer h.stop()
			h.until(2 * time.Minute)
			check(t, h, "while the signal blocks", "kill", "meter", false, false)
			g.open()
			h.until(2 * time.Minute)
			check(t, h, "after the signal", "kill", "meter", true, false)
		})
	})
	t.Run("graceful stop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.addSession(exampleA)
			h.requestExitAged(exampleA, 2*time.Minute)
			g := newGate(t)
			h.w.stop = func(ctx context.Context, name string) error {
				select {
				case <-g:
				case <-ctx.Done():
					return ctx.Err()
				}
				h.w.die(name, tmuxDead)
				return nil
			}
			h.start()
			defer h.stop()
			check(t, h, "while the stop blocks", "kill", "exit", false, false)
			if st := h.statusOf(exampleA); st.OwedRung != "kill" {
				t.Errorf("owed rung while the stop blocks = %q, want kill", st.OwedRung)
			}
			g.open()
			h.until(0)
			check(t, h, "after the stop", "kill", "exit", true, false)
			if st := h.statusOf(exampleA); st.OwedRung != "" {
				t.Errorf("owed rung after the stop = %q, want none", st.OwedRung)
			}
		})
	})
	t.Run("force kill", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.addSession(exampleA)
			h.requestExitAged(exampleA, 2*time.Minute)
			h.w.stop = func(context.Context, string) error { return nil } // sent, but the session stays
			g := newGate(t)
			h.w.kill = func(string) error { g.wait(); return nil } // and so does it after the kill
			h.start()
			defer h.stop()
			h.until(time.Minute)
			check(t, h, "while the tmux kill blocks", "force-kill", "exit", false, false)
			g.open()
			h.until(time.Minute)
			check(t, h, "after the tmux kill", "force-kill", "exit", true, false)
		})
	})
}

func TestFailedSendIsRetriedOnTheNextPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		h.w.submit = func(string, string) error {
			if len(h.w.callsOf("submit", exampleA)) == 1 {
				return fmt.Errorf("pg-claude-control submit: %w: not accepting input", control.ErrBusy)
			}
			return nil
		}
		h.start()
		defer h.stop()
		h.until(time.Minute)
		if f := h.ladderFile(exampleA); f.Sent {
			t.Error("file says sent after a failed submit")
		}
		if st := h.statusOf(exampleA); st.OwedRung != "nudge" || st.OwedAttempts != 1 || !st.OwedSince.Equal(h.t0.Add(time.Minute)) {
			t.Errorf("status owed %q attempts %d since %v, want nudge, 1, 1m", st.OwedRung, st.OwedAttempts, st.OwedSince)
		}
		h.until(2 * time.Minute)
		texts := submitTexts(h, exampleA)
		if len(texts) != 2 || texts[0] != texts[1] {
			t.Fatalf("submit texts = %q, want the same text twice", texts)
		}
		if want := NudgeText(nudgeReason(nudgeTokens), h.t0.Add(time.Minute+5*time.Minute), h.loc); texts[0] != want {
			t.Errorf("text = %q, want %q", texts[0], want)
		}
		if f := h.ladderFile(exampleA); !f.Sent {
			t.Error("file says unsent after the retry succeeded")
		}
		h.until(5 * time.Minute)
		if n := len(h.w.callsOf("submit", exampleA)); n != 2 {
			t.Errorf("submit calls = %d, want 2 (nothing is sent again once sent)", n)
		}
		if st := h.statusOf(exampleA); st.OwedRung != "" || st.OwedAttempts != 0 {
			t.Errorf("status owed %q attempts %d, want none once sent", st.OwedRung, st.OwedAttempts)
		}
		resend := h.eventsFor("message_resend", exampleA)
		if len(resend) != 1 || num(resend[0]["attempt"]) != 2 || resend[0]["ok"] != true {
			t.Errorf("message_resend events = %v, want one for attempt 2, ok", resend)
		}
		if n := len(h.eventsFor("nudge", exampleA)); n != 0 {
			t.Errorf("nudge events = %d, want 0 (the only nudge action failed, and a resend logs message_resend)", n)
		}
		if n := len(h.eventsFor("action_failed", exampleA)); n != 1 {
			t.Errorf("action_failed events = %d, want 1 for the original send", n)
		}
	})
}

func TestCancelBeforeCallStartsLeavesSentFalse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		h.start()
		defer h.stop()
		h.until(time.Minute)
		if f := h.ladderFile(exampleA); !f.Sent {
			t.Fatal("setup: the nudge was not sent")
		}
		// A pass whose context ended before the call started runs no call and
		// leaves the message owed: bounded returns the context's error.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		ran := false
		if err := bounded(ctx, time.Second, func(context.Context) error { ran = true; return nil }); err == nil || ran {
			t.Errorf("bounded on a cancelled context ran %v err %v, want no call and an error", ran, err)
		}
	})
}

func TestRestoreWithSentFalseResendsOnceThenWritesSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		at := time.Now().Add(-time.Minute)
		h.seedLadder(adopted(pid, "nudge", "meter", at, false))
		h.w.usage = usageTokens(nudgeTokens)
		h.start()
		defer h.stop()
		h.until(3 * time.Minute)
		texts := submitTexts(h, exampleA)
		if want := NudgeText(nudgeReason(nudgeTokens), at.Add(5*time.Minute), h.loc); len(texts) != 1 || texts[0] != want {
			t.Errorf("submits = %q, want the owed nudge once, with the original deadline", texts)
		}
		if f := h.ladderFile(exampleA); !f.Sent || !f.At.Equal(at) {
			t.Errorf("file sent %v at %v, want sent at the original time %v", f.Sent, f.At, at)
		}
		ev := h.eventsFor("ladder_restored", exampleA)
		if len(ev) != 1 || ev[0]["restored_rung"] != "nudge" || ev[0]["restored_kind"] != "meter" || ev[0]["owed_message"] != true {
			t.Errorf("ladder_restored events = %v, want one for the owed nudge", ev)
		}
		if st := h.statusOf(exampleA); !st.LadderRestored || st.Rung != "nudge" {
			t.Errorf("status restored %v rung %q, want true and nudge", st.LadderRestored, st.Rung)
		}
	})
}

func TestRestoreWithSentTrueSendsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		at := time.Now().Add(-time.Minute)
		h.seedLadder(adopted(pid, "nudge", "meter", at, true))
		h.w.usage = usageTokens(nudgeTokens)
		h.start()
		defer h.stop()
		h.until(3 * time.Minute)
		if n := len(h.w.callsOf("submit", exampleA)); n != 0 {
			t.Errorf("submit calls = %d, want 0 (the nudge was sent before the restart)", n)
		}
		ev := h.eventsFor("ladder_restored", exampleA)
		if len(ev) != 1 || ev[0]["owed_message"] != false {
			t.Errorf("ladder_restored events = %v, want one without an owed message", ev)
		}
		// The restored time step counts from the restored At: 4m after the adoption.
		h.until(5 * time.Minute)
		wantTimes(t, "interrupt", h.w.times("interrupt", exampleA), minutes(4))
	})
}

func TestAdoptedNudgedSessionIsNotNudgedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		h.seedLadder(adopted(pid, "nudge", "meter", time.Now(), true))
		h.w.usage = usageTokens(nudgeTokens + 5000)
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)
		if n := len(h.w.callsOf("submit", exampleA)); n != 0 {
			t.Errorf("submit calls = %d, want 0", n)
		}
	})
}

func TestAdoptedSessionIsNotRenudgedWhenFirstReadsFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		h.seedLadder(adopted(pid, "interrupt", "meter", time.Now(), true))
		h.w.usage = func(context.Context, string, int, time.Time) (control.Usage, error) {
			return control.Usage{}, usageFailure(classBusy)
		}
		h.start()
		defer h.stop()
		h.until(time.Minute + time.Second)
		wantActions(t, h, exampleA) // no action at all in the first passes
		if f := h.ladderFile(exampleA); f.Rung != "interrupt" || !f.Sent {
			t.Errorf("file rung %q sent %v, want the interrupt untouched", f.Rung, f.Sent)
		}
		// The kill is the restored rung's own time step, at the restored At + grace.kill.
		h.until(3 * time.Minute)
		wantActions(t, h, exampleA, "signal@2m0s", "kill@3m0s")
	})
}

func TestRestoredAtIsClampedToNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		h.seedLadder(adopted(pid, "nudge", "meter", time.Now().Add(time.Hour), true))
		h.w.usage = usageTokens(nudgeTokens)
		h.start()
		defer h.stop()
		h.until(0)
		if st := h.statusOf(exampleA); !st.RungAt.Equal(h.t0) {
			t.Errorf("rung_at = %v, want the restoring pass's time %v (a future At is clamped)", st.RungAt, h.t0)
		}
	})
}

func TestRestoreOutcomes(t *testing.T) {
	cases := []struct {
		name    string
		seed    func(h *harness, pid int)
		restore bool
		reason  string
		removed bool
	}{
		{"no file", func(*harness, int) {}, false, "no_file", false},
		{"another pid", func(h *harness, pid int) {
			h.seedLadder(adopted(pid+7, "interrupt", "meter", time.Now(), true))
		}, false, "pid_mismatch", true},
		{"bad JSON", func(h *harness, _ int) {
			if err := os.MkdirAll(h.ladderDir(), 0o700); err != nil {
				h.t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.ladderDir(), exampleA+".json"), []byte("{"), 0o600); err != nil {
				h.t.Fatal(err)
			}
		}, false, "unreadable", true},
		{"unknown rung", func(h *harness, pid int) {
			h.seedLadder(adopted(pid, "flush", "meter", time.Now(), true))
		}, false, "unreadable", true},
		{"zero at", func(h *harness, pid int) {
			h.seedLadder(adopted(pid, "nudge", "meter", time.Time{}, true))
		}, false, "unreadable", true},
		{"wrong id", func(h *harness, pid int) {
			f := adopted(pid, "nudge", "meter", time.Now(), true)
			f.ID = exampleA
			h.seedLadder(f)
			data, err := os.ReadFile(filepath.Join(h.ladderDir(), exampleA+".json"))
			if err != nil {
				h.t.Fatal(err)
			}
			data = []byte(strings.Replace(string(data), `"id": "`+exampleA+`"`, `"id": "`+exampleB+`"`, 1))
			if err := os.WriteFile(filepath.Join(h.ladderDir(), exampleA+".json"), data, 0o600); err != nil {
				h.t.Fatal(err)
			}
		}, false, "unreadable", true},
		{"valid", func(h *harness, pid int) {
			h.seedLadder(adopted(pid, "nudge", "meter", time.Now(), true))
		}, true, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, exampleA)
				pid := h.w.addSession(exampleA)
				c.seed(h, pid)
				h.start()
				defer h.stop()
				h.until(0)
				ev := h.eventsFor("adopt", exampleA)
				if len(ev) != 1 || ev[0]["ladder_restored"] != c.restore {
					t.Fatalf("adopt events = %v, want one with ladder_restored %v", ev, c.restore)
				}
				if got, _ := ev[0]["ladder_restore_reason"].(string); got != c.reason {
					t.Errorf("ladder_restore_reason = %q, want %q", got, c.reason)
				}
				if c.removed && h.hasLadderFile(exampleA) {
					t.Error("the unusable file was not removed")
				}
				st := h.statusOf(exampleA)
				if st.LadderRestored != c.restore {
					t.Errorf("status ladder_restored = %v, want %v", st.LadderRestored, c.restore)
				}
				if !c.restore && st.Rung != "" {
					t.Errorf("status rung %q, want a fresh ladder", st.Rung)
				}
			})
		})
	}
}

// A duplicate is better than a loss: a crash between the send and the sent=true
// write leaves the message owed, and the next daemon sends it once more.
func TestCrashBetweenSendAndSentWriteDuplicatesExactlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		// The send succeeds, and the file is made unwritable at once: the sent=true
		// write cannot land, as when the process dies right after the send.
		h.w.submit = func(string, string) error { h.breakLadderDir(); return nil }
		h.start()
		h.until(time.Minute)
		h.stop()
		h.fixLadderDir() // what the dead process left: the nudge, unsent
		if f := h.ladderFile(exampleA); f.Sent {
			t.Fatal("setup: the file already says sent")
		}

		h2 := newHarness(t, exampleA)
		h2.cfg.Paths.StateDir = h.cfg.Paths.StateDir
		h2.w = h.w
		h2.w.submit = nil
		h2.start()
		defer h2.stop()
		h2.until(3 * time.Minute)
		texts := submitTexts(h, exampleA)
		if len(texts) != 2 || texts[0] != texts[1] {
			t.Errorf("submits = %q, want the same nudge exactly twice", texts)
		}
		if f := h2.ladderFile(exampleA); !f.Sent {
			t.Error("file says unsent after the restarted loop sent it")
		}
	})
}

func TestOwedGracefulStopAfterRestartReissuesGracefulStop(t *testing.T) {
	exitFile := func(pid int, at time.Time, sent bool) ladderFile {
		f := adopted(pid, "kill", "exit", at, sent)
		f.Reason = "exit requested"
		return f
	}
	t.Run("sent false", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			pid := h.w.addSession(exampleA)
			h.requestExitAged(exampleA, 30*time.Second)
			h.seedLadder(exitFile(pid, time.Now().Add(-30*time.Second), false))
			h.start()
			defer h.stop()
			h.until(0)
			wantActions(t, h, exampleA, "stop@0s") // the graceful stop again, not a force kill
			if f := h.ladderFile(exampleA); !f.Sent {
				t.Error("file says unsent after the stop succeeded")
			}
		})
	})
	t.Run("sent true", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			pid := h.w.addSession(exampleA)
			h.requestExitAged(exampleA, 30*time.Second)
			h.seedLadder(exitFile(pid, time.Now().Add(-30*time.Second), true))
			h.w.kill = func(string) error { return nil } // the session survives
			h.start()
			defer h.stop()
			h.until(2 * time.Minute)
			wantActions(t, h, exampleA, "kill@0s", "kill@1m0s", "kill@2m0s") // force kills, no stop
			if n := len(h.w.callsOf("stop", exampleA)); n != 0 {
				t.Errorf("stop calls = %d, want 0", n)
			}
		})
	})
	t.Run("gate skipped after a restart", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// A first graceful stop waits for the settle gate while the turn runs; the
			// owed one of a restored exit ladder does not.
			h := newHarness(t, exampleA)
			pid := h.w.addSession(exampleA)
			h.transcript = &fakeTranscript{st: TranscriptState{TurnEnded: false, ModTime: time.Now()}}
			h.requestExit(exampleA)
			h.seedLadder(exitFile(pid, time.Now(), false))
			h.start()
			defer h.stop()
			h.until(0)
			wantActions(t, h, exampleA, "stop@0s")
		})
	})
	t.Run("first stop waits for the gate", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.addSession(exampleA)
			h.transcript = &fakeTranscript{st: TranscriptState{TurnEnded: false, ModTime: time.Now()}}
			h.requestExit(exampleA)
			h.start()
			defer h.stop()
			h.until(30 * time.Second)
			wantActions(t, h, exampleA)
			h.until(time.Minute)
			wantActions(t, h, exampleA, "stop@1m0s")
		})
	})
}

func TestOwedGracefulStopFallsThroughToForceKillAfterFailures(t *testing.T) {
	t.Run("hanging stop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.addSession(exampleA)
			h.requestExitAged(exampleA, 2*time.Minute)
			h.w.stop = func(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() }
			h.start()
			defer h.stop()
			h.until(2*time.Minute + 30*time.Second)
			// The stop returns at grace.kill + StopMargin; the first pass after that
			// is past At + grace.kill, so Step force-kills instead of re-issuing it.
			wantActions(t, h, exampleA, "stop@0s", "kill@2m15s")
		})
	})
}

func TestInterruptResendDoesNotReInterruptAfterInterruptSucceeded(t *testing.T) {
	t.Run("stop text times out", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.usage = usageTokens(interruptTokens)
			h.w.submit = func(string, string) error {
				if len(h.w.callsOf("submit", exampleA)) == 1 {
					return fmt.Errorf("pg-claude-control submit: %w", context.DeadlineExceeded)
				}
				return nil
			}
			h.start()
			defer h.stop()
			h.until(time.Minute)
			if f := h.ladderFile(exampleA); !f.Interrupted || f.Sent {
				t.Errorf("file interrupted %v sent %v, want true and false", f.Interrupted, f.Sent)
			}
			h.until(2 * time.Minute)
			wantActions(t, h, exampleA, "new-session@0s", "interrupt@1m0s", "submit@1m0s", "submit@2m0s") // one interrupt only
			if f := h.ladderFile(exampleA); !f.Interrupted || !f.Sent {
				t.Errorf("file interrupted %v sent %v, want true and true", f.Interrupted, f.Sent)
			}
		})
	})
	t.Run("busy repeats both calls", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.usage = usageTokens(interruptTokens)
			h.w.submit = func(string, string) error {
				if len(h.w.callsOf("submit", exampleA)) <= 2 {
					return fmt.Errorf("pg-claude-control submit: %w: not accepting input", control.ErrBusy)
				}
				return nil
			}
			h.start()
			defer h.stop()
			h.until(2 * time.Minute)
			// The resend's submit is busy: the interrupt is made again, then the text.
			wantActions(t, h, exampleA, "new-session@0s", "interrupt@1m0s", "submit@1m0s", "submit@2m0s", "interrupt@2m0s", "submit@2m0s")
		})
	})
	t.Run("a failed interrupt is repeated", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, exampleA)
			h.w.usage = usageTokens(interruptTokens)
			h.w.interrupt = func(string) error {
				if len(h.w.callsOf("interrupt", exampleA)) == 1 {
					return fmt.Errorf("pg-claude-control interrupt: %w", context.DeadlineExceeded)
				}
				return nil
			}
			h.start()
			defer h.stop()
			h.until(time.Minute)
			if f := h.ladderFile(exampleA); f.Interrupted || f.Sent {
				t.Errorf("file interrupted %v sent %v, want neither after a failed interrupt", f.Interrupted, f.Sent)
			}
			h.until(2 * time.Minute)
			wantActions(t, h, exampleA, "new-session@0s", "interrupt@1m0s", "interrupt@2m0s", "submit@2m0s")
		})
	})
}

func TestResendIsBoundedAndLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		noMod := fmt.Errorf("pg-claude-control submit: %w: no inbox", control.ErrNoControl)
		h.w.submit = func(_, text string) error {
			if strings.Contains(text, "Stop now") {
				return noMod
			}
			return noMod
		}
		h.start()
		defer h.stop()
		// The nudge fires at 1m: attempts at 1m to 5m, the interrupt time step at 6m.
		h.until(4 * time.Minute)
		if st := h.statusOf(exampleA); st.OwedRung != "nudge" || st.OwedAttempts != 4 {
			t.Errorf("at 4m owed %q attempts %d, want nudge and 4", st.OwedRung, st.OwedAttempts)
		}
		if n := len(h.eventsFor("message_undelivered", exampleA)); n != 0 {
			t.Errorf("message_undelivered before the fifth attempt = %d, want 0", n)
		}
		h.until(5*time.Minute + 30*time.Second)
		wantTimes(t, "nudge submits", h.w.times("submit", exampleA), minutes(1, 2, 3, 4, 5))
		var attempts []float64
		for _, ev := range h.eventsFor("message_resend", exampleA) {
			attempts = append(attempts, num(ev["attempt"]))
		}
		if !slices.Equal(attempts, []float64{2, 3, 4}) {
			t.Errorf("message_resend attempts = %v, want [2 3 4]", attempts)
		}
		if n := len(h.eventsFor("message_undelivered", exampleA)); n != 1 {
			t.Errorf("message_undelivered = %d, want 1 at the fifth attempt", n)
		}
		if st := h.statusOf(exampleA); st.OwedAttempts != 5 {
			t.Errorf("owed attempts = %d, want 5", st.OwedAttempts)
		}
		h.until(7 * time.Minute)
		// The interrupt time step is not moved by the resends; it supersedes the nudge.
		wantTimes(t, "interrupt", h.w.times("interrupt", exampleA), minutes(6))
		dropped := h.eventsFor("message_dropped", exampleA)
		if len(dropped) != 1 || dropped[0]["superseded_rung"] != "nudge" || dropped[0]["to_rung"] != "interrupt" {
			t.Errorf("message_dropped events = %v, want one superseding the nudge", dropped)
		}
		// The interrupt's own message is owed in turn, counted afresh.
		if st := h.statusOf(exampleA); st.OwedRung != "interrupt" || st.OwedAttempts != 2 {
			t.Errorf("at 7m owed %q attempts %d, want the interrupt owed, its original send and one resend failed", st.OwedRung, st.OwedAttempts)
		}
		// The nudge never reached the mod: not the permission-prompt hint.
		if st := h.statusOf(exampleA); st.Hint != nudgeUndeliveredHint {
			t.Errorf("hint = %q, want %q", st.Hint, nudgeUndeliveredHint)
		}
		// The owed interrupt is superseded by the kill at At + grace.kill, and no
		// attempt count above five is reachable for a non-exit rung.
		h.until(8 * time.Minute)
		wantTimes(t, "signal", h.w.times("signal", exampleA), minutes(8))
	})
}

func TestResentMessageTextCarriesTheSameAbsoluteDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(interruptTokens)
		h.w.interrupt = func(string) error { return nil }
		h.w.submit = func(string, string) error {
			if len(h.w.callsOf("submit", exampleA)) == 1 {
				return errors.New("submit failed")
			}
			return nil
		}
		h.start()
		defer h.stop()
		h.until(2 * time.Minute)
		texts := submitTexts(h, exampleA)
		want := StopText(nudgeReason(interruptTokens), h.t0.Add(time.Minute+2*time.Minute), h.loc)
		if len(texts) != 2 || texts[0] != want || texts[1] != want {
			t.Errorf("stop texts = %q, want the same text with the deadline At + grace.kill twice", texts)
		}
	})
}

// clearAtThirdRead answers usage with id sess-1 and then, from the third read
// on, sess-2 (a /clear), at the given token counts before and after it.
func clearAtThirdRead(before, after int64) func(context.Context, string, int, time.Time) (control.Usage, error) {
	return func(_ context.Context, _ string, n int, _ time.Time) (control.Usage, error) {
		if n >= 3 {
			return control.Usage{SessionID: "sess-2", HaveContext: true, ContextTokens: after}, nil
		}
		return control.Usage{SessionID: "sess-1", HaveContext: true, ContextTokens: before}, nil
	}
}

func TestLadderResetsWhenSessionIdChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = clearAtThirdRead(nudgeTokens, 1000) // the new conversation is small
		h.start()
		defer h.stop()
		h.until(2 * time.Minute)
		if f := h.ladderFile(exampleA); f.Rung != "nudge" || f.SessionID != "sess-1" {
			t.Fatalf("setup: file rung %q session %q, want a nudge for sess-1", f.Rung, f.SessionID)
		}
		h.until(3 * time.Minute)
		if h.hasLadderFile(exampleA) {
			t.Error("the ladder file survived the reset")
		}
		ev := h.eventsFor("ladder_reset", exampleA)
		if len(ev) != 1 || ev[0]["from_session_id"] != "sess-1" || ev[0]["to_session_id"] != "sess-2" ||
			ev[0]["prior_rung"] != "nudge" || ev[0]["prior_kind"] != "meter" || ev[0]["owed_dropped"] != false {
			t.Errorf("ladder_reset events = %v, want one from sess-1 to sess-2 at nudge", ev)
		}
		if st := h.statusOf(exampleA); st.LadderResets != 1 || st.Rung != "" || st.Reason != "" {
			t.Errorf("status resets %d rung %q reason %q, want 1 and a ladder back at none", st.LadderResets, st.Rung, st.Reason)
		}
	})
}

func TestResetSessionCanBeNudgedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = clearAtThirdRead(nudgeTokens, nudgeTokens)
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)
		wantTimes(t, "nudges", h.w.times("submit", exampleA), minutes(1, 3))
		if f := h.ladderFile(exampleA); f.SessionID != "sess-2" || f.Rung != "nudge" || !f.At.Equal(h.t0.Add(3*time.Minute)) {
			t.Errorf("file rung %q session %q at %v, want a new nudge for sess-2 at 3m", f.Rung, f.SessionID, f.At)
		}
	})
}

func TestClearWhileDaemonDownResetsOnFirstRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		f := adopted(pid, "nudge", "meter", time.Now(), true)
		f.SessionID = "sess-before-clear"
		h.seedLadder(f)
		h.w.usage = func(_ context.Context, _ string, _ int, _ time.Time) (control.Usage, error) {
			return control.Usage{SessionID: "sess-after-clear", HaveContext: true, ContextTokens: 1000}, nil
		}
		h.start()
		defer h.stop()
		h.until(0)
		ev := h.eventsFor("ladder_reset", exampleA)
		if len(ev) != 1 || ev[0]["from_session_id"] != "sess-before-clear" || ev[0]["to_session_id"] != "sess-after-clear" {
			t.Errorf("ladder_reset events = %v, want one for the clear that happened while the daemon was down", ev)
		}
		if h.hasLadderFile(exampleA) {
			t.Error("the restored file survived the reset")
		}
	})
}

func TestLadderResetReportsOwedDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			id := "sess-1"
			if n >= 3 {
				id = "sess-2"
			}
			return control.Usage{SessionID: id, HaveContext: true, ContextTokens: nudgeTokens}, nil
		}
		h.w.submit = func(string, string) error {
			if len(h.w.callsOf("submit", exampleA)) <= 2 {
				return errors.New("submit failed")
			}
			return nil
		}
		h.start()
		defer h.stop()
		h.until(3 * time.Minute)
		ev := h.eventsFor("ladder_reset", exampleA)
		if len(ev) != 1 || ev[0]["owed_dropped"] != true {
			t.Errorf("ladder_reset events = %v, want one with owed_dropped true", ev)
		}
	})
}

func TestNoResetOnFractionDropOrFirstLearnedId(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		pid := h.w.addSession(exampleA)
		// The seeded file has no session id yet: the first id learned is no reset.
		f := adopted(pid, "nudge", "meter", time.Now(), true)
		f.SessionID = ""
		h.seedLadder(f)
		h.w.usage = func(_ context.Context, name string, n int, _ time.Time) (control.Usage, error) {
			tokens := int64(nudgeTokens)
			if n >= 2 {
				tokens = 1000 // the context fell: no reset by itself
			}
			return control.Usage{SessionID: "sess-1", HaveContext: true, ContextTokens: tokens}, nil
		}
		h.start()
		defer h.stop()
		h.until(3 * time.Minute)
		if n := len(h.eventsFor("ladder_reset", exampleA)); n != 0 {
			t.Errorf("ladder_reset events = %d, want 0", n)
		}
		if st := h.statusOf(exampleA); st.Rung != "nudge" {
			t.Errorf("rung = %q, want the nudge kept", st.Rung)
		}
	})
}

// An exit ladder makes no read, so the id check is driven directly.
func TestSessionIdChangeDuringExitRequestKeepsExitLadder(t *testing.T) {
	logger, buf := jsonlloggertest.New(t, EventLogOptions()...)
	l := &assistantLoop{s: &supervisor{d: Deps{Events: logger}, cfg: configWithState(t)}, a: assistantFor(exampleA)}
	l.sess = &session{target: target{name: exampleA, sessionID: "sess-2"}, ladder: ladder.State{Kind: ladder.KindExit, Rung: ladder.RungKill, At: ladderT0}}
	l.checkSessionID(t.Context(), ladderT0, "sess-1", "sess-2")
	if l.sess.ladder.Kind != ladder.KindExit || l.sess.ladder.Rung != ladder.RungKill || l.sess.ladderResets != 0 {
		t.Errorf("ladder %+v resets %d, want the exit ladder kept", l.sess.ladder, l.sess.ladderResets)
	}
	for _, r := range buf.Records(t) {
		if r["event"] == "ladder_reset" {
			t.Errorf("ladder_reset logged for an exit ladder: %v", r)
		}
	}
}

func TestSessionIdCapturedBeforeOverwrite(t *testing.T) {
	// usage() assigns the new id; the previous one must reach the check.
	logger, buf := jsonlloggertest.New(t, EventLogOptions()...)
	cfg := configWithState(t)
	l := &assistantLoop{s: &supervisor{d: Deps{Events: logger}, cfg: cfg}, a: assistantFor(exampleA)}
	l.sess = &session{
		target: target{name: exampleA, sessionID: "sess-2", pid: 1},
		ladder: ladder.State{Kind: ladder.KindMeter, Rung: ladder.RungNudge, At: ladderT0, Owed: true},
	}
	l.sess.prevID = "sess-1"
	l.checkSessionID(t.Context(), ladderT0, l.sess.prevID, l.sess.sessionID)
	if l.sess.ladder.Rung != ladder.RungNone || l.sess.ladderResets != 1 {
		t.Errorf("ladder %+v resets %d, want a reset", l.sess.ladder, l.sess.ladderResets)
	}
	var got []map[string]any
	for _, r := range buf.Records(t) {
		if r["event"] == "ladder_reset" {
			got = append(got, r)
		}
	}
	if len(got) != 1 || got[0]["from_session_id"] != "sess-1" || got[0]["to_session_id"] != "sess-2" || got[0]["owed_dropped"] != true {
		t.Errorf("ladder_reset events = %v, want one from sess-1 to sess-2 with the owed message dropped", got)
	}
}

func TestLadderFileRemovedWhenSessionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Tick = time.Hour // the next start tick is far away
		h.w.usage = usageTokens(nudgeTokens)
		h.start()
		defer h.stop()
		h.until(time.Minute)
		if !h.hasLadderFile(exampleA) {
			t.Fatal("no ladder file while the session is above rung none")
		}
		h.w.remove(exampleA) // the session is gone, a start is not due
		h.until(2 * time.Minute)
		if h.hasLadderFile(exampleA) {
			t.Error("the ladder file survived the session's end")
		}
	})
}

func TestLadderFileRemovedWhenPaneDies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		h.start()
		defer h.stop()
		h.until(time.Minute)
		h.w.die(exampleA, tmuxDead)
		h.until(2 * time.Minute)
		if h.hasLadderFile(exampleA) {
			t.Error("the ladder file survived the dead pane")
		}
	})
}

func TestStaleLadderFileIsRemovedByAPassWithNoSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Enabled = false // no start is ever due
		h.seedLadder(adopted(firstPID, "nudge", "meter", time.Now(), true))
		// A file of an assistant that is not in the config is left (a few bytes).
		gone := adopted(firstPID, "nudge", "meter", time.Now(), true)
		gone.ID = "example-gone"
		h.seedLadder(gone)
		h.start()
		defer h.stop()
		h.until(0)
		if h.hasLadderFile(exampleA) {
			t.Error("a stale ladder file was not removed by a pass with no session")
		}
		if !h.hasLadderFile("example-gone") {
			t.Error("the file of an assistant removed from the config was removed, want it left")
		}
	})
}

func TestOrphanLoopDoesNotPersistOrResend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		h.w.submit = func(name, _ string) error {
			if name == orphan {
				return errors.New("submit failed")
			}
			return nil
		}
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)
		if h.hasLadderFile(orphan) {
			t.Error("an orphan's ladder was persisted")
		}
		if n := len(h.w.callsOf("submit", orphan)); n != 1 {
			t.Errorf("orphan submits = %d, want the one nudge (no resend)", n)
		}
		if n := len(h.eventsFor("message_resend", orphan)); n != 0 {
			t.Errorf("message_resend events for the orphan = %d, want 0", n)
		}
	})
}

func TestOrphanLoopRemovesItsLadderFileWhenItsSessionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		const orphan = "example-gone"
		h.w.addSession(orphan)
		// A file the session's assistant left before the config dropped it.
		f := adopted(firstPID, "nudge", "meter", time.Now(), true)
		f.ID = orphan
		h.seedLadder(f)
		h.start()
		defer h.stop()
		h.until(time.Minute)
		if !h.hasLadderFile(orphan) {
			t.Fatal("setup: the file is gone while the orphan session lives")
		}
		h.w.remove(orphan)
		h.until(2 * time.Minute)
		if h.hasLadderFile(orphan) {
			t.Error("the orphan loop left its ladder file after the session ended")
		}
	})
}

func TestSentTrueWriteFailureDoesNotResendForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		h.w.submit = func(string, string) error { h.breakLadderDir(); return nil }
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)
		if n := len(h.w.callsOf("submit", exampleA)); n != 1 {
			t.Errorf("submit calls = %d, want 1: the owed flag in memory clears when the send succeeds", n)
		}
		failed := h.eventsFor("ladder_state_write_failed", exampleA)
		if len(failed) != 1 {
			t.Errorf("ladder_state_write_failed events = %d, want 1 (once per distinct error)", len(failed))
		}
		if n := len(h.eventsNamed("loop_panic")); n != 0 {
			t.Errorf("loop_panic events = %d, want a write failure to be harmless", n)
		}
		// The write is retried each pass: once the directory is writable it lands.
		h.fixLadderDir()
		h.until(5 * time.Minute)
		if f := h.ladderFile(exampleA); !f.Sent {
			t.Error("the sent=true write was not retried")
		}
	})
}

func TestLadderWriteFailureIsNotFatal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		// The ladder directory is unusable from the start: a plain file holds its name.
		if err := os.MkdirAll(h.cfg.Paths.StateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.ladderDir(), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		h.start()
		defer h.stop()
		h.until(5 * time.Minute)
		wantTimes(t, "nudge", h.w.times("submit", exampleA), minutes(1)) // the pass was not stopped, and sent once
		if n := len(h.eventsFor("ladder_state_write_failed", exampleA)); n != 1 {
			t.Errorf("ladder_state_write_failed events = %d, want 1 for the same error repeated", n)
		}
	})
}

func TestForceKillWritesTheFileOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.addSession(exampleA)
		h.requestExitAged(exampleA, 2*time.Minute)
		h.w.stop = func(context.Context, string) error { return nil }
		h.w.kill = func(string) error { return nil } // the session never goes
		h.start()
		defer h.stop()
		h.until(time.Minute)
		first := h.ladderFile(exampleA)
		if first.Rung != "force-kill" || !first.Sent {
			t.Fatalf("file rung %q sent %v, want a sent force-kill", first.Rung, first.Sent)
		}
		h.until(5 * time.Minute)
		if n := len(h.w.callsOf("kill", exampleA)); n < 4 {
			t.Fatalf("kill calls = %d, want the force kill on every pass", n)
		}
		if got := h.ladderFile(exampleA); !got.WrittenAt.Equal(first.WrittenAt) {
			t.Errorf("file written at %v, want it written once (at %v)", got.WrittenAt, first.WrittenAt)
		}
	})
}

func TestNoLadderFileWrittenWhenPaneUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.panePID = func(string) (int, error) { return 0, errors.New("tmux: no pane pid") }
		h.start()
		defer h.stop()
		h.until(30 * time.Second) // started by the daemon, its pane pid never readable
		h.requestExitAged(exampleA, 2*time.Minute)
		h.until(90 * time.Second)
		if h.hasLadderFile(exampleA) {
			t.Error("a ladder file was written while the pane pid is unknown")
		}
		if st := h.statusOf(exampleA); st.OwedRung != "kill" {
			t.Errorf("owed rung = %q, want the graceful stop owed in memory", st.OwedRung)
		}
	})
}

func TestNudgeNotDeliveredIsNotThePermissionPromptHint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(nudgeTokens)
		h.w.submit = func(_, text string) error {
			if strings.Contains(text, "Time to wrap up") {
				return errors.New("submit failed")
			}
			return nil
		}
		h.start()
		defer h.stop()
		h.until(7 * time.Minute)
		wantTimes(t, "interrupt", h.w.times("interrupt", exampleA), minutes(6))
		if st := h.statusOf(exampleA); st.Hint != nudgeUndeliveredHint {
			t.Errorf("hint = %q, want %q", st.Hint, nudgeUndeliveredHint)
		}
	})
}

func TestMessageTextsAreIdempotent(t *testing.T) {
	for name, text := range map[string]string{
		"nudge": NudgeText("r", msgDeadline, time.UTC),
		"stop":  StopText("r", msgDeadline, time.UTC),
	} {
		if !strings.Contains(text, "ignore this message") {
			t.Errorf("%s text %q does not say to ignore it when the work is done", name, text)
		}
	}
}

func TestAdoptEventCarriesNoRestoreWithoutAFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.addSession(exampleA)
		h.start()
		defer h.stop()
		h.until(0)
		if n := len(h.eventsFor("ladder_restored", exampleA)); n != 0 {
			t.Errorf("ladder_restored events = %d, want none without a file", n)
		}
	})
}

// tmuxDead is the dead-pane info a stopped fake session reports.
var tmuxDead = tmux.DeadInfo{}

// configWithState is a config whose state directory is a fresh temporary one.
func configWithState(t *testing.T) config.Config {
	cfg := config.Defaults()
	cfg.Paths.StateDir = t.TempDir()
	return cfg
}

// assistantFor is a minimal enabled assistant for tests that build a loop by hand.
func assistantFor(id string) config.Assistant {
	return config.Assistant{ID: id, Enabled: true, Tick: time.Minute}
}
