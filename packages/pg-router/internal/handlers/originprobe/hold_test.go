package originprobe

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/config"
)

func heldProber(t *testing.T) (*Prober, *script, *clock, config.WatchedOrigin) {
	t.Helper()
	repo := fakeRepo(t)
	w := config.WatchedOrigin{Key: "github.com/org/repo", RepoRoot: repo, Remote: "origin"}
	p, s, c := newProber(t, w)
	return p, s, c, w
}

func TestHoldDurationDoublesToTheCap(t *testing.T) {
	want := []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 4 * time.Hour, 4 * time.Hour}
	for i, w := range want {
		if got := HoldDuration(i + 1); got != w {
			t.Errorf("HoldDuration(%d) = %s, want %s", i+1, got, w)
		}
	}
}

func TestHoldGatesAndIsNotClearedByAnOKProbe(t *testing.T) {
	p, s, c, w := heldProber(t)
	s.set("", nil) // the handler's own probe is fine
	if d := p.Check(context.Background(), w); d.Gated {
		t.Fatal("no hold yet: must not gate")
	}
	p.ReportGitAuth(w.RepoRoot, "HANDBACK reason=git-auth: push failed")
	for _, after := range []time.Duration{0, 10 * time.Minute, 29 * time.Minute} {
		c.t = newClock().t.Add(after)
		d := p.Check(context.Background(), w)
		if !d.Gated || d.State.Class != AuthUnavailable {
			t.Fatalf("after %s: Gated=%v class=%s, want gated auth-unavailable", after, d.Gated, d.State.Class)
		}
	}
	// Even though every probe would have been ok, none ran while held.
	if n := s.count(); n != 1 {
		t.Errorf("probe ran %d times, want only the pre-hold run", n)
	}
	c.t = newClock().t.Add(30*time.Minute + time.Second)
	if d := p.Check(context.Background(), w); d.Gated {
		t.Fatal("hold expired: an ok probe must let dispatches resume")
	}
}

func TestHoldBacksOffWhileGitAuthRepeatsAndResetsOnACleanDispatch(t *testing.T) {
	p, _, c, w := heldProber(t)
	t0 := c.t
	p.ReportGitAuth(w.RepoRoot, "e1")
	h, _ := p.LoadHold(w.Key)
	if got := h.Until.Sub(t0); got != 30*time.Minute || h.Level != 1 {
		t.Fatalf("first: until +%s level %d", got, h.Level)
	}
	// It expires, a dispatch runs, and git-auth repeats: the hold doubles.
	c.t = t0.Add(31 * time.Minute)
	p.ReportGitAuth(w.RepoRoot, "e2")
	h, _ = p.LoadHold(w.Key)
	if got := h.Until.Sub(c.t); got != time.Hour || h.Level != 2 {
		t.Fatalf("second: hold %s level %d, want 1h level 2", got, h.Level)
	}
	for i := 0; i < 6; i++ {
		c.advance(5 * time.Hour)
		p.ReportGitAuth(w.RepoRoot, "again")
	}
	h, _ = p.LoadHold(w.Key)
	if got := h.Until.Sub(c.t); got != 4*time.Hour {
		t.Fatalf("hold %s, want the 4h cap", got)
	}
	// A dispatch that ends without git-auth resets the level.
	p.ReportNotGitAuth(w.RepoRoot)
	if _, ok := p.LoadHold(w.Key); ok {
		t.Fatal("a clean dispatch end must clear the hold record")
	}
	p.ReportGitAuth(w.RepoRoot, "e3")
	h, _ = p.LoadHold(w.Key)
	if got := h.Until.Sub(c.t); got != 30*time.Minute || h.Level != 1 {
		t.Fatalf("after reset: hold %s level %d, want 30m level 1", got, h.Level)
	}
}

func TestClearHoldLiftsItByHand(t *testing.T) {
	p, s, _, w := heldProber(t)
	s.set("", nil)
	p.ReportGitAuth(w.RepoRoot, "e")
	if d := p.Check(context.Background(), w); !d.Gated {
		t.Fatal("want gated")
	}
	if err := p.ClearHold(w.Key); err != nil {
		t.Fatal(err)
	}
	if err := p.ClearHold(w.Key); err != nil {
		t.Fatalf("clearing an absent hold must not fail: %v", err)
	}
	if d := p.Check(context.Background(), w); d.Gated {
		t.Fatal("cleared by hand: must not gate")
	}
}

func TestHoldIgnoresAnUnwatchedRootAndHonoursTheKillSwitch(t *testing.T) {
	p, s, _, w := heldProber(t)
	s.set("", nil)
	p.ReportGitAuth(t.TempDir(), "e") // not a watched origin's root
	if _, ok := p.LoadHold(w.Key); ok {
		t.Fatal("an unwatched root has nothing to hold")
	}
	p.ReportGitAuth(w.RepoRoot, "e")
	if err := p.Ignore(w.Key); err != nil {
		t.Fatal(err)
	}
	if d := p.Check(context.Background(), w); d.Gated {
		t.Fatal("the kill switch outranks a hold")
	}
}

func TestHoldIsListedInStatus(t *testing.T) {
	p, _, _, w := heldProber(t)
	var buf bytes.Buffer
	if err := p.WriteStatus(&buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "HOLD ") {
		t.Fatalf("no hold record: status must not print one:\n%s", buf.String())
	}
	p.ReportGitAuth(w.RepoRoot, "push failed")
	buf.Reset()
	if err := p.WriteStatus(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "HOLD "+w.Key+" level=1 active=true") || !strings.Contains(buf.String(), "origin clear-hold") {
		t.Fatalf("status lacks the hold line:\n%s", buf.String())
	}
}

func TestHoldEmitsEvents(t *testing.T) {
	p, _, _, w := heldProber(t)
	var kinds []string
	p.Emit = func(_, kind, _ string, _ map[string]any) error { kinds = append(kinds, kind); return nil }
	p.ReportGitAuth(w.RepoRoot, "e")
	p.ReportNotGitAuth(w.RepoRoot)
	if strings.Join(kinds, ",") != "origin_held,origin_hold_reset" {
		t.Fatalf("events = %v", kinds)
	}
}
