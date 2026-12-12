package settle

import "time"

// cycleDueAt reports whether a new doctor cycle starts. lastEndNS is the end of
// the last completed cycle (0 when none is known), lastDurationNS that cycle's
// length. The cycle is due when it ended at least interval minus the expected
// cycle length ago; the expected length is the previous duration, minExpectedCycle
// at least. A disabled interval (<= 0) is never due; an unknown last end is
// always due. A non-nil weekday further restricts a start to that day of the
// week (now's own location), so the first cycle after a restart waits for the
// next such day and later cycles land on it again. On that day the cycle is due
// all day, not only after the previous start plus interval: once the previous
// cycle started on an earlier calendar day and at least interval minus one day
// ago, a late start on the previous anchor day never leaves a window of minutes
// (and so never drops a week).
func cycleDueAt(interval time.Duration, lastEndNS, lastDurationNS int64, now time.Time, weekday *time.Weekday) bool {
	if interval <= 0 {
		return false
	}
	if weekday != nil && now.Weekday() != *weekday {
		return false
	}
	if lastEndNS == 0 {
		return true
	}
	expected := time.Duration(lastDurationNS)
	if expected < minExpectedCycle {
		expected = minExpectedCycle
	}
	if now.Sub(time.Unix(0, lastEndNS)) >= interval-expected {
		return true
	}
	if weekday == nil {
		return false
	}
	start := time.Unix(0, lastEndNS-lastDurationNS)
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	return start.Before(midnight) && now.Sub(start) >= interval-24*time.Hour
}
