package settle

import (
	"testing"
	"time"
)

// cycleInterval (24h) MUST exceed 2*minExpectedCycle (2h) so that the due
// threshold (interval minus expected) stays positive for both the floor case
// and a long-previous-cycle case; cycleLong (5h) MUST exceed minExpectedCycle
// so the "previous duration wins over the floor" case is distinct from the
// floor case. cycleStep (1s) is the smallest probe that is far from clock
// resolution and still one unit across a boundary.
const (
	cycleInterval = 24 * time.Hour
	cycleLong     = 5 * time.Hour
	cycleStep     = time.Second
)

func TestCycleDueAt(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	endedAgo := func(ago time.Duration) int64 { return now.Add(-ago).UnixNano() }
	floorThreshold := cycleInterval - minExpectedCycle
	longThreshold := cycleInterval - cycleLong
	tests := []struct {
		name     string
		interval time.Duration
		end      int64
		dur      int64
		want     bool
	}{
		{"disabled interval is never due", 0, endedAgo(1000 * time.Hour), 0, false},
		{"negative interval is never due", -time.Hour, 0, 0, false},
		{"never completed is due", cycleInterval, 0, 0, true},
		{"floor: one under the threshold", cycleInterval, endedAgo(floorThreshold - cycleStep), 0, false},
		{"floor: exactly the threshold", cycleInterval, endedAgo(floorThreshold), 0, true},
		{"floor: one over the threshold", cycleInterval, endedAgo(floorThreshold + cycleStep), 0, true},
		{"a short previous cycle uses the floor", cycleInterval, endedAgo(floorThreshold - cycleStep), int64(minExpectedCycle - cycleStep), false},
		{"previous cycle equal to the floor", cycleInterval, endedAgo(floorThreshold), int64(minExpectedCycle), true},
		{"long previous cycle: one under", cycleInterval, endedAgo(longThreshold - cycleStep), int64(cycleLong), false},
		{"long previous cycle: exactly", cycleInterval, endedAgo(longThreshold), int64(cycleLong), true},
		{"long previous cycle: one over", cycleInterval, endedAgo(longThreshold + cycleStep), int64(cycleLong), true},
		{"a cycle longer than the interval is always due", time.Hour, endedAgo(0), int64(cycleLong), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cycleDueAt(tc.interval, tc.end, tc.dur, now, nil); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// A weekday anchor makes a start wait for that day: a restart on a Wednesday
// with a never-completed (or long-stale) doctor waits for the next Sunday, and
// the following cycle (ended Sunday afternoon, interval seven days) is due again
// exactly the next Sunday, not earlier and not later in the week.
func TestCycleDueAtWeekdayAnchor(t *testing.T) {
	sunday := time.Sunday
	week := 7 * 24 * time.Hour
	// 2026-12-09 is a Wednesday; 2026-12-13 the next Sunday.
	wed := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if wed.Weekday() != time.Wednesday {
		t.Fatalf("fixture: %v", wed.Weekday())
	}
	// Walk a fake clock in 1h steps from the restart: the first due moment is the
	// first hour of the next Sunday, never a weekday.
	now := wed
	for !cycleDueAt(week, 0, 0, now, &sunday) {
		now = now.Add(time.Hour)
		if now.After(wed.Add(8 * 24 * time.Hour)) {
			t.Fatal("never due")
		}
	}
	if want := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC); !now.Equal(want) {
		t.Fatalf("first start %v, want %v", now, want)
	}
	// That cycle ran 14h and ended Sunday 14:00. The next one is due the
	// following Sunday at 00:00 (interval minus the 14h expected length), and not on
	// any day before it.
	end := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	dur := int64(14 * time.Hour)
	now = end
	for !cycleDueAt(week, end.UnixNano(), dur, now, &sunday) {
		now = now.Add(time.Hour)
		if now.After(end.Add(9 * 24 * time.Hour)) {
			t.Fatal("never due")
		}
	}
	if want := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC); !now.Equal(want) {
		t.Fatalf("second start %v, want %v", now, want)
	}
	// Without the anchor the same state is due on a weekday.
	if !cycleDueAt(week, 0, 0, wed, nil) {
		t.Fatal("unanchored never-completed doctor is not due")
	}
}

func TestJournalDueOnlyEveryJournalEvery(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		name    string
		checked int64
		want    bool
	}{
		{"never", 0, true},
		{"a day ago", now.Add(-24 * time.Hour).UnixNano(), false},
		{"just under the period", now.Add(-journalEvery + time.Minute).UnixNano(), false},
		{"at the period", now.Add(-journalEvery).UnixNano(), true},
	} {
		if got := journalDue(c.checked, now); got != c.want {
			t.Errorf("%s: journalDue = %v, want %v", c.name, got, c.want)
		}
	}
}
