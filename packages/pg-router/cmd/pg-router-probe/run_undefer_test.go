package main

import (
	"testing"
	"time"
)

// Subject: a NEW firing episode on a matched, future-deferred bead clears
// the deferral so the bead re-enters the escalation feed; human-family
// beads, undeferred beads and a repeat of the same episode are untouched.

func undeferTick(t *testing.T, bead connectorIssue) *spyDeps {
	t.Helper()
	opts := episodeOpts(t)
	start1 := t0.Add(-3 * time.Hour)
	start2 := t0.Add(-30 * time.Minute)
	seedAlertState(t, opts.snapshotPath, episodeFP, alertState{
		LastStartsAt: start1, Episodes: []time.Time{start1}, LastNoted: t0.Add(-time.Hour), LastSeen: t0.Add(-time.Hour),
	})
	spy := episodeSpy(start2, "B=7", []connectorIssue{bead}, nil)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	return spy
}

func deferredBead(state string, until time.Time, labels ...string) connectorIssue {
	b := openBead("zr-1", labels...)
	b.State = state
	b.DeferUntil = until.Format(time.RFC3339)
	return b
}

func TestNewEpisodeClearsFutureDeferralAndReopensDeferredBead(t *testing.T) {
	spy := undeferTick(t, deferredBead("deferred", t0.Add(48*time.Hour)))
	if len(spy.undeferred) != 1 || spy.undeferred[0].id != "zr-1" || !spy.undeferred[0].reopen {
		t.Fatalf("want one undefer with reopen, got %+v", spy.undeferred)
	}
}

func TestNewEpisodeClearsFutureDeferralOnOpenBeadWithoutReopen(t *testing.T) {
	spy := undeferTick(t, deferredBead("open", t0.Add(48*time.Hour)))
	if len(spy.undeferred) != 1 || spy.undeferred[0].reopen {
		t.Fatalf("want one undefer without reopen, got %+v", spy.undeferred)
	}
}

func TestNewEpisodeLeavesHumanFamilyDeferralAlone(t *testing.T) {
	for _, l := range humanFamilyLabels {
		spy := undeferTick(t, deferredBead("deferred", t0.Add(48*time.Hour), "escalated", l))
		if len(spy.undeferred) != 0 {
			t.Fatalf("label %q: deferral must be left alone, got %+v", l, spy.undeferred)
		}
	}
}

func TestNewEpisodeLeavesNonDeferredAndExpiredBeadsAlone(t *testing.T) {
	if spy := undeferTick(t, openBead("zr-1")); len(spy.undeferred) != 0 {
		t.Fatalf("not deferred: %+v", spy.undeferred)
	}
	if spy := undeferTick(t, deferredBead("open", t0.Add(-time.Hour))); len(spy.undeferred) != 0 {
		t.Fatalf("expired deferral: %+v", spy.undeferred)
	}
}

func TestRepeatOfSameEpisodeLeavesDeferralAlone(t *testing.T) {
	opts := episodeOpts(t)
	start := t0.Add(-30 * time.Minute)
	seedAlertState(t, opts.snapshotPath, episodeFP, alertState{
		LastStartsAt: start, Episodes: []time.Time{start}, LastNoted: t0.Add(-time.Minute), LastSeen: t0.Add(-time.Minute),
	})
	spy := episodeSpy(start, "B=7", []connectorIssue{deferredBead("deferred", t0.Add(48*time.Hour))}, nil)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.undeferred) != 0 {
		t.Fatalf("same episode must not undefer: %+v", spy.undeferred)
	}
}
