package tokenguard

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/keychain"
)

// latch drives the rig to degraded token_rejected: the keychain keeps handing
// out "old", which the fake origin rejects.
func latch(t *testing.T, r *rig) {
	t.Helper()
	r.pjira.accept("not-old")
	r.start()
	r.clock.Advance(2 * time.Minute)
	_, _ = r.call()
	if st := r.guard.State(); !st.Degraded || st.Reason != ReasonTokenRejected {
		t.Fatalf("state = %+v, want degraded token_rejected", st)
	}
}

func okN(tok string, n int) []keychain.Result {
	out := make([]keychain.Result, n)
	for i := range out {
		out[i] = ok(tok)
	}
	return out
}

func TestProbeAtFiveMinutesClearsRejectedWithoutRestart(t *testing.T) {
	r := newRig(t, okN("old", 4)...)
	latch(t, r)
	launches := r.pjira.count()
	r.timer.AwaitPending(1)
	// Jira now accepts the token (the 401 was a transient origin error).
	r.pjira.accept("old")
	r.timer.Advance(5 * time.Minute)
	pe := r.rec.await(t, "token_probe")
	r.rec.await(t, "token_recovered")
	if pe.Attempt != 1 || pe.Result != "ok" {
		t.Errorf("probe event = %+v, want attempt 1 ok", pe)
	}
	if st := r.guard.State(); st.Degraded || st.Reason != "" {
		t.Fatalf("state = %+v, want healthy (the auth_degraded gauge reads 0)", st)
	}
	if r.pjira.count() != launches+1 {
		t.Errorf("launches %d, want exactly one probe launch after %d", r.pjira.count(), launches)
	}
	if _, err := r.call(); err != nil {
		t.Errorf("call after recovery: %v", err)
	}
	if r.timer.Pending() != 0 {
		t.Errorf("timers pending = %d, want none after recovery", r.timer.Pending())
	}
}

func TestProbesFollowTheScheduleAndStayDegraded(t *testing.T) {
	r := newRig(t, okN("old", 12)...)
	latch(t, r)
	launches := r.pjira.count()
	// Offsets from the latch: 5 min, 15 min, 1 h, then hourly (2 h, 3 h).
	steps := []struct {
		advance time.Duration
		attempt int
		next    time.Duration
	}{
		{5 * time.Minute, 1, 10 * time.Minute},
		{10 * time.Minute, 2, 45 * time.Minute},
		{45 * time.Minute, 3, time.Hour},
		{time.Hour, 4, time.Hour},
		{time.Hour, 5, time.Hour},
	}
	for _, s := range steps {
		r.timer.AwaitPending(1)
		r.timer.Advance(s.advance)
		ev := r.rec.await(t, "token_probe")
		if ev.Attempt != s.attempt || ev.Result != "failed" || ev.Next != s.next {
			t.Fatalf("probe event = %+v, want attempt %d failed next %v", ev, s.attempt, s.next)
		}
		if !r.guard.Degraded() {
			t.Fatalf("attempt %d cleared the degrade, want it latched", s.attempt)
		}
	}
	if got := r.pjira.count() - launches; got != len(steps) {
		t.Errorf("probe launches = %d, want %d", got, len(steps))
	}
	// A call is still refused while latched: it never reaches pjira.
	if _, err := r.call(); err == nil || r.pjira.count()-launches != len(steps) {
		t.Errorf("a normal call while degraded must be refused without a launch (err %v)", err)
	}
}

func TestProbeRereadsKeychainAndUsesRotatedToken(t *testing.T) {
	rot := newToken(t)
	r := newRig(t, ok("old"), ok("old"), ok(rot))
	latch(t, r)
	r.pjira.accept(rot)
	r.timer.AwaitPending(1)
	r.timer.Advance(5 * time.Minute)
	r.rec.await(t, "token_recovered")
	if r.store.token() != rot {
		t.Errorf("file %q, want the rotated token written before the probe", r.store.token())
	}
	if r.kc.Calls() != 3 || r.guard.Degraded() {
		t.Errorf("keychain reads %d degraded %v, want 3 reads and healthy", r.kc.Calls(), r.guard.Degraded())
	}
}

func TestProbeKeychainErrorKeepsLatchAndSchedulesNext(t *testing.T) {
	r := newRig(t, ok("old"), ok("old"), keychain.Fail(keychain.KindLocked), ok("old"))
	latch(t, r)
	launches := r.pjira.count()
	r.timer.AwaitPending(1)
	r.timer.Advance(5 * time.Minute)
	ev := r.rec.await(t, "token_probe")
	if ev.Result != "keychain_locked" || ev.Next != 10*time.Minute {
		t.Fatalf("probe event = %+v, want a keychain failure and the next probe in 10m", ev)
	}
	if st := r.guard.State(); st.Reason != ReasonTokenRejected {
		t.Errorf("reason %q, want token_rejected kept", st.Reason)
	}
	if r.pjira.count() != launches {
		t.Errorf("a failed keychain read must not launch a probe")
	}
	r.timer.AwaitPending(1)
	r.pjira.accept("old")
	r.timer.Advance(10 * time.Minute)
	r.rec.await(t, "token_recovered")
}

func TestCloseStopsProbing(t *testing.T) {
	r := newRig(t, okN("old", 4)...)
	latch(t, r)
	r.timer.AwaitPending(1)
	r.guard.Close()
	r.timer.Advance(5 * time.Minute)
	if r.kc.Calls() != 2 {
		t.Errorf("keychain reads = %d, want no probe read after Close", r.kc.Calls())
	}
	_ = context.Background
}
