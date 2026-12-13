package claudetranscript

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestPendingMonitors(t *testing.T) {
	start := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	started := func(id, text string, at time.Time) string {
		return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","content":%q}]},"toolUseResult":{"taskId":%q,"timeoutMs":900000}}`+"\n",
			at.Format(time.RFC3339Nano), text, id)
	}
	startedPlain := func(id, text string, at time.Time) string {
		return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","content":%q}]}}`+"\n",
			at.Format(time.RFC3339Nano), text)
	}
	mention := func(id string) string {
		return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"<task-notification><task-id>%s</task-id>event</task-notification>"}}`+"\n", id)
	}
	cases := []struct {
		name string
		body string
		now  time.Time
		want bool
	}{
		{"declared timeout not reached", started("b1", "Monitor started (task b1, timeout 900000ms). You will be notified", start), start.Add(10 * time.Minute), true},
		{"declared timeout passed", started("b1", "Monitor started (task b1, timeout 900000ms). You will be notified", start), start.Add(16 * time.Minute), false},
		{"expires-in text form", startedPlain("b2", "Monitor started (task b2, expires in 30m unless the source ends first", start), start.Add(25 * time.Minute), true},
		{"expires-in text form passed", startedPlain("b2", "Monitor started (task b2, expires in 30m unless the source ends first", start), start.Add(31 * time.Minute), false},
		{"later mention settles it", started("b1", "Monitor started (task b1, timeout 900000ms).", start) + mention("b1"), start.Add(time.Minute), false},
		{"mention of another task leaves it pending", started("b1", "Monitor started (task b1, timeout 900000ms).", start) + mention("zz"), start.Add(time.Minute), true},
		{"no monitor", `{"type":"assistant"}` + "\n", start, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "sess.jsonl")
			writeBG(t, p, tc.body, tc.now)
			if got := PendingMonitors(p, tc.now); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if PendingMonitors(filepath.Join(t.TempDir(), "missing.jsonl"), start) {
		t.Error("missing transcript must report false")
	}
}
