package session

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/phillipgreenii/ccpool/internal/store"
)

// closeTmux: lets the test control when HasSession flips to false, and scripts
// the CapturePane sequence so the pane-stability confirmation loop can be driven
// hermetically (no real claude, no clock fake).
type closeTmux struct {
	live      bool
	killed    bool
	keys      [][]string
	pasted    []string
	goneAfter int               // HasSession returns false after this many HasSession calls
	calls     int               // HasSession call count
	panes     []string          // scripted CapturePane sequence; last element is sticky
	capCalls  int               // CapturePane call count
	onKill    func(name string) // observes the tmux name at the moment KillSession runs; nil-safe
}

func (c *closeTmux) HasSession(string) bool {
	c.calls++
	if c.goneAfter > 0 && c.calls > c.goneAfter {
		return false
	}
	return c.live
}
func (c *closeTmux) NewSession(string, string, map[string]string, []string) error { return nil }
func (c *closeTmux) SendKeys(_ string, keys ...string) error {
	c.keys = append(c.keys, keys)
	return nil
}
func (c *closeTmux) Paste(_, body string) error { c.pasted = append(c.pasted, body); return nil }
func (c *closeTmux) KillSession(name string) error {
	c.killed = true
	if c.onKill != nil {
		c.onKill(name)
	}
	return nil
}

// CapturePane returns the scripted panes in order; once exhausted it keeps
// returning the LAST element (a stopped turn keeps rendering the same bytes).
// An empty script returns "" (Close* tests never inspect the pane).
func (c *closeTmux) CapturePane(string) (string, error) {
	if len(c.panes) == 0 {
		return "", nil
	}
	i := c.capCalls
	if i >= len(c.panes) {
		i = len(c.panes) - 1 // sticky last value
	}
	c.capCalls++
	return c.panes[i], nil
}

// tickingPanes returns n byte-distinct panes, each carrying a live counter, to
// model a turn that never stops animating. Callers that want "never confirms"
// MUST pass exactly cancelMaxSamples: a shorter slice would let the sticky-last
// value manufacture a run of identical reads at the tail and false-confirm.
func tickingPanes(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("✽ Working… (%ds · ↓ %d tokens · thinking with xhigh effort)", i+1, (i+1)*7)
	}
	return out
}

func TestCancel_confirmsWhenPaneGoesStable(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
	// Pane animates (thinking), then goes STATIC to a rewound input box with NO
	// "Interrupted" marker and NO live counter — the thinking-rewind end state
	// (rep1.post.txt). Stability must confirm even though no marker is present.
	thinking := "✽ Envisioning… (5s · ↓ 13 tokens · thinking with xhigh effort)"
	rewound := "❯ Think step by step in extensive detail...\n  -- INSERT --"
	tm := &closeTmux{live: true, panes: []string{thinking, rewound}}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Cancel(ctx, "a"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if tm.capCalls <= 1 {
		t.Errorf("expected confirmStable to poll more than once; capCalls=%d", tm.capCalls)
	}
	// burst of escapeBurst Escapes still happens
	escapes := 0
	for _, k := range tm.keys {
		if len(k) == 1 && k[0] == "Escape" {
			escapes++
		}
	}
	if escapes != escapeBurst {
		t.Errorf("sent %d Escapes, want %d", escapes, escapeBurst)
	}
	row, _, _ := st.GetByExternalID(ctx, "a")
	if row.State != store.Ready {
		t.Errorf("state = %s, want ready", row.State)
	}
}

func TestCancel_neverStableStaysWorking(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
	// Always-changing pane (a ticking counter) → never K identical reads →
	// unconfirmed. Exactly cancelMaxSamples distinct panes (see tickingPanes).
	tm := &closeTmux{live: true, panes: tickingPanes(cancelMaxSamples)}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	err := s.Cancel(ctx, "a")
	if !errors.Is(err, ErrCancelUnconfirmed) {
		t.Fatalf("err = %v, want ErrCancelUnconfirmed", err)
	}
	if tm.capCalls != cancelMaxSamples {
		t.Errorf("capCalls = %d, want %d (full sample budget)", tm.capCalls, cancelMaxSamples)
	}
	row, _, _ := st.GetByExternalID(ctx, "a")
	if row.State != store.Working {
		t.Errorf("state = %s, want working (not falsely idle)", row.State)
	}
}

func TestCancel_liveCounterBlocksFalseConfirm(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
	// Pathological: the pane is byte-identical on every read (would satisfy
	// stability) yet still carries a live counter line. The defense-in-depth
	// guard must reject it so we never confirm a turn rendering a (frozen) counter.
	frozen := "✽ Envisioning… (5s · ↓ 13 tokens · thinking with xhigh effort)"
	tm := &closeTmux{live: true, panes: []string{frozen}} // single element → sticky → always identical
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	err := s.Cancel(ctx, "a")
	if !errors.Is(err, ErrCancelUnconfirmed) {
		t.Fatalf("err = %v, want ErrCancelUnconfirmed (guard must block a frozen live-counter pane)", err)
	}
	row, _, _ := st.GetByExternalID(ctx, "a")
	if row.State != store.Working {
		t.Errorf("state = %s, want working", row.State)
	}
}

func TestSendInterrupt_abortsOnUnconfirmedCancel(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true, panes: tickingPanes(cancelMaxSamples)} // cancel will not confirm
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	_, err := s.Send(ctx, "a", "next prompt", ModeInterrupt)
	if !errors.Is(err, ErrCancelUnconfirmed) {
		t.Fatalf("Send(ModeInterrupt) err = %v, want ErrCancelUnconfirmed", err)
	}
	// must NOT have delivered (no paste) into the un-interrupted turn
	if len(tm.pasted) != 0 {
		t.Errorf("delivered %v; must abort before paste on unconfirmed cancel", tm.pasted)
	}
}

// TestCancel_notLiveErrors covers the not-live guard (cancelLocked: HasSession
// false -> error). Relocated from the contract suite (Cancel_NonexistentErrors):
// a missing/dead session is pure tmux-lookup logic, not a Claude contract.
func TestCancel_notLiveErrors(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: false} // no live tmux session
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Cancel(ctx, "a"); err == nil {
		t.Fatal("Cancel on a non-live session must error")
	}
	if tm.killed {
		t.Error("Cancel must not kill anything when the session is not live")
	}
}

// TestCancel_idleNormalizesToReady covers the idle short-circuit (cancelLocked:
// state Ready/Done -> normalize to ready, no Escape burst, no confirm). Relocated
// from the contract suite (Cancel_IdleNormalizes): cancelling an idle session is a
// store-state no-op, identical against any claude.
func TestCancel_idleNormalizesToReady(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true} // live but idle (state Ready)
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Cancel(ctx, "a"); err != nil {
		t.Fatalf("Cancel on an idle session must be a no-op success, got %v", err)
	}
	if len(tm.keys) != 0 {
		t.Errorf("idle cancel sent keys %v; want none (no Escape burst)", tm.keys)
	}
	if row, _, _ := st.GetByExternalID(ctx, "a"); row.State != store.Ready {
		t.Errorf("state = %s, want ready", row.State)
	}
}

// --- ccpool_cancel_total call-site behavior (design D6/D11, pg2-qye99.6) ---
// recordCancel is spied via the package-level indirection var (declared in
// session.go) so these tests observe exactly which outcome cancelLocked
// chose, without depending on telemetry's own process-wide lazy instrument
// singleton.

// withCancelSpy substitutes recordCancel with a spy for the duration of fn,
// then restores the real telemetry-backed function.
func withCancelSpy(t *testing.T, fn func(calls *[]string)) {
	t.Helper()
	orig := recordCancel
	t.Cleanup(func() { recordCancel = orig })
	var calls []string
	recordCancel = func(outcome string, _ []attribute.KeyValue) { calls = append(calls, outcome) }
	fn(&calls)
}

// TestCancel_recordsSuccessOnIdleShortCircuit: the already-idle/ready
// short-circuit is ONE of Cancel's two success returns (design D6 round-1
// semantic post-check finding) — it must record outcome=success too, not
// only the confirmed-cancel path.
func TestCancel_recordsSuccessOnIdleShortCircuit(t *testing.T) {
	withCancelSpy(t, func(calls *[]string) {
		ctx := context.Background()
		st := newMemStore(t)
		_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
		tm := &closeTmux{live: true}
		s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

		if err := s.Cancel(ctx, "a"); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
		if got := *calls; len(got) != 1 || got[0] != "success" {
			t.Errorf("recordCancel calls = %v, want [success]", got)
		}
	})
}

// TestCancel_recordsSuccessOnConfirmedCancel: the normal confirmed-cancel path
// (Escape burst + confirmStable, then Transition-to-Ready) also records
// outcome=success.
func TestCancel_recordsSuccessOnConfirmedCancel(t *testing.T) {
	withCancelSpy(t, func(calls *[]string) {
		ctx := context.Background()
		st := newMemStore(t)
		_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
		thinking := "✽ Envisioning… (5s · ↓ 13 tokens · thinking with xhigh effort)"
		rewound := "❯ Think step by step in extensive detail...\n  -- INSERT --"
		tm := &closeTmux{live: true, panes: []string{thinking, rewound}}
		s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

		if err := s.Cancel(ctx, "a"); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
		if got := *calls; len(got) != 1 || got[0] != "success" {
			t.Errorf("recordCancel calls = %v, want [success]", got)
		}
	})
}

// TestCancel_recordsUnconfirmedOnly: ErrCancelUnconfirmed is the ONLY
// non-success outcome this metric tracks (design binding decision, round-1
// finding).
func TestCancel_recordsUnconfirmedOnly(t *testing.T) {
	withCancelSpy(t, func(calls *[]string) {
		ctx := context.Background()
		st := newMemStore(t)
		_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
		tm := &closeTmux{live: true, panes: tickingPanes(cancelMaxSamples)} // never stabilizes
		s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

		err := s.Cancel(ctx, "a")
		if !errors.Is(err, ErrCancelUnconfirmed) {
			t.Fatalf("err = %v, want ErrCancelUnconfirmed", err)
		}
		if got := *calls; len(got) != 1 || got[0] != "unconfirmed" {
			t.Errorf("recordCancel calls = %v, want [unconfirmed]", got)
		}
	})
}

// TestCancel_notLiveDoesNotRecord: cancelLocked's generic technical-failure
// returns (no live pane here) are NOT outcome states this metric tracks —
// only the two success returns and ErrCancelUnconfirmed are.
func TestCancel_notLiveDoesNotRecord(t *testing.T) {
	withCancelSpy(t, func(calls *[]string) {
		ctx := context.Background()
		st := newMemStore(t)
		_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
		tm := &closeTmux{live: false}
		s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

		if err := s.Cancel(ctx, "a"); err == nil {
			t.Fatal("Cancel on a non-live session must error")
		}
		if got := *calls; len(got) != 0 {
			t.Errorf("recordCancel calls = %v, want none (not-live is not a tracked outcome)", got)
		}
	})
}

func TestClose_graceful(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true, goneAfter: 1} // vanishes after the first liveness poll
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !tm.killed {
		t.Error("close must still tear down a session that exists with a dead pane after /exit")
	}
	// /exit delivered (raw command, not space-guarded).
	sawExit := false
	for _, p := range tm.pasted {
		if p == "/exit" {
			sawExit = true
		}
	}
	if !sawExit {
		t.Errorf("close did not deliver /exit; pasted=%v", tm.pasted)
	}
}

// A session whose pane is dead but which still exists reads as not live
// (HasSession false), yet its tmux session and ptys remain. Close must kill it
// rather than skip teardown and report success.
func TestClose_killsDeadPaneSessionThatStillExists(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: false}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !tm.killed {
		t.Error("close must KillSession a not-live (dead pane) session, which may still exist")
	}
	if len(tm.pasted) != 0 {
		t.Errorf("no /exit should be delivered to a not-live session; pasted=%v", tm.pasted)
	}
}

func TestClose_forceKillsWhenExitIgnored(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true} // never vanishes → force kill
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !tm.killed {
		t.Error("close should force-kill when /exit is ignored")
	}
}

func TestClose_forceKillsWhenSessionStayedAfterExit(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true} // stays live after /exit
	ctl := &fakeControl{err: fmt.Errorf("pg-claude-control stop: exit 20: %w", ErrSessionStayed)}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Control: ctl, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(ctl.stops) != 1 {
		t.Errorf("stops = %v, want one Stop", ctl.stops)
	}
	if !tm.killed {
		t.Error("close must force-kill a session that stayed after /exit")
	}
}

func TestClose_otherStopErrorSkipsForceKill(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Ready, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true}
	ctl := &fakeControl{err: errors.New("pg-claude-control stop: exit 2: usage")}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Control: ctl, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err == nil {
		t.Fatal("Close must return an unrelated Stop error")
	}
	if tm.killed {
		t.Error("an unrelated Stop error must not force-kill")
	}
}

func TestClose_purgeDeletesRow(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Idle, TmuxSession: "cc-a"})
	tm := &closeTmux{live: false} // already cold
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", true); err != nil {
		t.Fatalf("Close purge: %v", err)
	}
	if _, ok, _ := st.GetByExternalID(ctx, "a"); ok {
		t.Error("--purge should delete the store row")
	}
}

// TestClose_nonPurgeKeepsRowNoStateChange: a non-purge close KEEPS the row and
// does NOT fabricate a settled state (ADR 0015). The row retains its last
// OBSERVED state (here: working); only the tmux session is torn down. Pruning is
// deferred to Reap, once the Claude session is gone from disk.
func TestClose_nonPurgeKeepsRowNoStateChange(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-a"})
	tm := &closeTmux{live: true, goneAfter: 1} // /exit lands; session vanishes
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	row, ok, _ := st.GetByExternalID(ctx, "a")
	if !ok {
		t.Fatal("non-purge close must KEEP the row")
	}
	if row.State != store.Working {
		t.Errorf("state = %s, want working UNCHANGED (close must not fabricate idle/errored)", row.State)
	}
}

// TestClose_nonPurgeDoesNotFabricateIdle: even an errored row is left exactly as
// observed — close never overwrites it with idle (ADR 0015 forbids the old
// reconcile-to-Done).
func TestClose_nonPurgeDoesNotFabricateIdle(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "csid", State: store.Errored, TmuxSession: "cc-a"})
	tm := &closeTmux{live: false}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "a", false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if row, _, _ := st.GetByExternalID(ctx, "a"); row.State != store.Errored {
		t.Errorf("state = %s, want errored (close must not overwrite the observed state)", row.State)
	}
}

// --- close_reason stamping (ADR 0072, Decision 4) ---

// TestClose_defaultReasonIsOperator: the operator/CLI entry point (Close) must
// stamp reason "operator" by default.
func TestClose_defaultReasonIsOperator(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "s1", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-s1"})
	tm := &closeTmux{live: true, goneAfter: 1} // /exit lands; session vanishes fast
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.Close(ctx, "s1", false); err != nil {
		t.Fatal(err)
	}
	row, _, _ := st.GetByExternalID(ctx, "s1")
	if row.CloseReason != "operator" {
		t.Fatalf("close_reason = %q, want operator", row.CloseReason)
	}
}

// TestClose_stampsReasonBeforeTeardown: the tmux fake records the row's
// close_reason at the moment KillSession runs (the force-kill teardown path,
// since tm.live never flips here) — the assertion is "reason visible before
// the session disappears".
func TestClose_stampsReasonBeforeTeardown(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	var seen string
	tm := &closeTmux{live: true} // never vanishes -> force kill after the wait budget
	tm.onKill = func(string) {
		row, _, _ := st.GetByExternalID(ctx, "s1")
		seen = row.CloseReason
	}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})
	_ = st.Insert(ctx, store.Session{ExternalID: "s1", ClaudeSessionID: "csid", State: store.Working, TmuxSession: "cc-s1"})

	if err := s.CloseReason(ctx, "s1", "cap_eviction", false); err != nil {
		t.Fatal(err)
	}
	if seen != "cap_eviction" {
		t.Fatalf("reason at kill time = %q; must be stamped BEFORE teardown", seen)
	}
}

// TestClose_purgeSkipsStamp: --purge deletes the row immediately, so the
// close-reason stamp is skipped entirely (nothing survives to read it off of).
func TestClose_purgeSkipsStamp(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "s1", ClaudeSessionID: "csid", State: store.Idle, TmuxSession: "cc-s1"})
	tm := &closeTmux{live: false}
	s := New(Deps{Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Now: func() time.Time { return time.Unix(1, 0) }})

	if err := s.CloseReason(ctx, "s1", "operator", true); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetByExternalID(ctx, "s1"); ok {
		t.Fatal("purge must delete the row")
	}
}
