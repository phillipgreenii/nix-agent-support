package claudetranscript

import (
	"path/filepath"
	"testing"
	"time"
)

// The testdata/pending transcripts are the ends of real drain sessions, trimmed
// and scrubbed, cut at the moment the pg-router handler closed the session as
// dead although it was live and waiting (agent-finished-resumed: although it
// had already resumed). `at` is that moment.
func TestPendingWork_realParkedSessions(t *testing.T) {
	cases := []struct {
		file              string
		at                string
		monitor, subagent bool
	}{
		// Turn ended on a Monitor plus the background subagent it watches.
		{"monitor-wait.jsonl", "2026-12-21T09:22:22Z", true, true},
		// The Monitor delivered an event, the worker read it and went back to
		// waiting; its command names the subagent's output file.
		{"monitor-event-wait.jsonl", "2026-12-20T19:06:11Z", true, true},
		// Turn ended on a background subagent alone.
		{"background-agent-wait.jsonl", "2026-12-21T09:44:33Z", false, true},
		// The subagent finished and woke the worker; its Monitor still runs.
		{"agent-finished-resumed.jsonl", "2026-12-21T14:06:50Z", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tc.at)
			if err != nil {
				t.Fatal(err)
			}
			p := filepath.Join("testdata", "pending", tc.file)
			if got := PendingMonitors(p, at); got != tc.monitor {
				t.Errorf("PendingMonitors = %v, want %v", got, tc.monitor)
			}
			if got := PendingBackgroundSubagents(p, at, 0); got != tc.subagent {
				t.Errorf("PendingBackgroundSubagents = %v, want %v", got, tc.subagent)
			}
			// Nothing holds a session open for ever.
			late := at.Add(3 * time.Hour)
			if PendingMonitors(p, late) || PendingBackgroundSubagents(p, late, 0) {
				t.Error("still pending three hours later")
			}
		})
	}
}
