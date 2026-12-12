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

// A cycle that started late on a Sunday (23:54 local, 14h long) must be due the
// whole next Sunday, including a tick at 00:05, and not on other days.
func TestCycleDueAtWeekdayAnchorLateStart(t *testing.T) {
	sunday := time.Sunday
	week := 7 * 24 * time.Hour
	loc := time.FixedZone("EST", -5*3600)
	start := time.Date(2026, 12, 6, 23, 54, 0, 0, loc)
	dur := 14 * time.Hour
	end := start.Add(dur)
	for _, tc := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{"same Sunday after start", time.Date(2026, 12, 6, 23, 59, 0, 0, loc), false},
		{"Saturday", time.Date(2026, 12, 12, 23, 59, 0, 0, loc), false},
		{"next Sunday 00:05", time.Date(2026, 12, 13, 0, 5, 0, 0, loc), true},
		{"next Sunday noon", time.Date(2026, 12, 13, 12, 0, 0, 0, loc), true},
		{"next Sunday 23:59", time.Date(2026, 12, 13, 23, 59, 0, 0, loc), true},
		{"Monday after", time.Date(2026, 12, 14, 0, 5, 0, 0, loc), false},
	} {
		if got := cycleDueAt(week, end.UnixNano(), int64(dur), tc.now, &sunday); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Walk many weeks with ticks every minute that land up to one minute late and a
// host that wakes at a different time each Sunday (including 23:58 and 23:59):
// every Sunday gets a start.
func TestCycleDueAtWeekdayAnchorNoSkippedSunday(t *testing.T) {
	sunday := time.Sunday
	week := 7 * 24 * time.Hour
	loc := time.FixedZone("EST", -5*3600)
	dur := 14 * time.Hour
	end := time.Date(2026, 12, 6, 23, 54, 0, 0, loc).Add(dur) // first cycle starts late on a Sunday
	wake := []time.Duration{0, 23*time.Hour + 58*time.Minute, 6 * time.Hour, 23*time.Hour + 59*time.Minute, 12 * time.Hour, time.Minute, 20 * time.Hour}
	firstSunday := time.Date(2026, 12, 13, 0, 0, 0, 0, loc)
	for i := 0; i < 26; i++ {
		day := firstSunday.AddDate(0, 0, 7*i)
		tick := day.Add(wake[i%len(wake)])
		var started time.Time
		for ; tick.Weekday() == time.Sunday; tick = tick.Add(time.Minute) {
			if cycleDueAt(week, end.UnixNano(), int64(dur), tick, &sunday) {
				started = tick
				break
			}
		}
		if started.IsZero() {
			t.Fatalf("week %d: Sunday %v skipped", i, day)
		}
		dur = time.Duration(10+i%8) * time.Hour
		end = started.Add(dur)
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
