package safecmds

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestSafecmds_DailyPostCalendar pins the read-only daily-post-calendar form
// `--calendar NAME` plus the documented value flags, with or without the DAILY_*
// environment prefix; an unknown flag, a positional, a missing --calendar or a
// dynamic value stays unapproved.
func TestSafecmds_DailyPostCalendar(t *testing.T) {
	const env = "DAILY_DATE=2026-12-17 DAILY_START=2026-12-17T00:00:00-08:00 DAILY_END=2026-12-18T00:00:00-08:00 DAILY_TZ=America/Los_Angeles "
	tests := []struct {
		cmd  string
		want hookio.Decision
	}{
		{"daily-post-calendar --calendar me@example.com", hookio.Approve},
		{"/nix/store/abc-daily-post-calendar/bin/daily-post-calendar --calendar me@example.com", hookio.Approve},
		{env + "daily-post-calendar --calendar me@example.com", hookio.Approve},
		{"daily-post-calendar --calendar me@example.com --self-email me@example.com --working-hours 09:00-17:00 --meeting-statuses accepted,tentative --max-meeting-hours 8 --out-pattern '^(pto|ooo)' --horizon-days 30 --timeout 45", hookio.Approve},
		{"daily-post-calendar --calendar me@example.com --bogus x", hookio.NoOpinion},
		{"daily-post-calendar --calendar me@example.com --bogus", hookio.NoOpinion},
		{"daily-post-calendar --calendar me@example.com --output /tmp/x", hookio.NoOpinion},
		{"daily-post-calendar --calendar me@example.com extra", hookio.NoOpinion},
		{"daily-post-calendar 2026-12-17", hookio.NoOpinion},
		{"daily-post-calendar", hookio.NoOpinion},
		{"daily-post-calendar --timeout 45", hookio.NoOpinion},
		{"daily-post-calendar --calendar", hookio.NoOpinion},
		{"daily-post-calendar --calendar a --calendar b", hookio.NoOpinion},
		{"daily-post-calendar --calendar $CAL", hookio.NoOpinion},
		{"daily-post-calendar --calendar $(whoami)", hookio.NoOpinion},
	}
	for _, tt := range tests {
		if got := decideHost(t, tt.cmd); got != tt.want {
			t.Errorf("%q: got %s, want %s", tt.cmd, got, tt.want)
		}
	}
}
