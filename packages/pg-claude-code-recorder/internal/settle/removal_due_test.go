package settle

import (
	"testing"
	"time"
)

// The decision at the boundaries of both thresholds, with a fixed clock.
func TestRemovalDueBoundaries(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	every := 30 * 24 * time.Hour
	recent := now.Add(-every / 2)
	cases := []struct {
		name            string
		settled, quiet  int
		last            time.Time
		wantDue         bool
		wantShare       float64
		share           float64
		dueEvery        time.Duration
		lastDescription string
	}{
		{name: "nothing settled", settled: 0, quiet: 0, last: time.Time{}, share: 0.1, wantDue: false},
		{name: "none quiet and never ran is not due", settled: 100, quiet: 0, share: 0.1, wantDue: false},
		{name: "share exactly at the threshold is not due", settled: 100, quiet: 10, last: recent, share: 0.1, wantDue: false, wantShare: 0.1},
		{name: "share one over the threshold is due", settled: 100, quiet: 11, last: recent, share: 0.1, wantDue: true, wantShare: 0.11},
		{name: "a run that never completed with quiet Conversations is due", settled: 100, quiet: 1, share: 0.1, wantDue: true, wantShare: 0.01},
		{name: "last run exactly dueEvery ago is not due", settled: 100, quiet: 1, last: now.Add(-every), share: 0.1, wantDue: false, wantShare: 0.01},
		{name: "last run one nanosecond over dueEvery is due", settled: 100, quiet: 1, last: now.Add(-every - time.Nanosecond), share: 0.1, wantDue: true, wantShare: 0.01},
		{name: "stale run but nothing quiet is not due", settled: 100, quiet: 0, last: now.Add(-2 * every), share: 0.1, wantDue: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			share, due := RemovalDue(c.settled, c.quiet, c.last, now, c.share, every)
			if due != c.wantDue {
				t.Fatalf("due = %v, want %v (share %v)", due, c.wantDue, share)
			}
			if c.wantShare != 0 && (share < c.wantShare-1e-9 || share > c.wantShare+1e-9) {
				t.Fatalf("share = %v, want %v", share, c.wantShare)
			}
		})
	}
}

// An operator run that completes with nothing to remove still counts as a completed run.
func TestRemoveOfNothingStillRecordsARun(t *testing.T) {
	e := newRemoveEnv(t, false)
	if _, err := e.sett.Remove(RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadRemovalRun(e.state); !ok {
		t.Fatal("no run recorded for a completed run that removed nothing")
	}
}
