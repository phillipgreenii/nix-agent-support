package claudetranscript

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestPendingBackgroundSubagents(t *testing.T) {
	start := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
	launched := func(id string, at time.Time) string {
		return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","content":%q}]}}`+"\n",
			at.Format(time.RFC3339Nano), "Async agent launched successfully.\nagentId: "+id+" (internal ID)\noutput_file: /tmp/x/"+id+".output")
	}
	notified := func(id, status string) string {
		return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"<task-notification><task-id>%s</task-id><status>%s</status></task-notification>"}}`+"\n", id, status)
	}
	handback := func(id string) string {
		return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"SubagentHandback from %s: done"}]}}`+"\n", id)
	}
	cases := []struct {
		name string
		body string
		now  time.Time
		want bool
	}{
		{"unanswered launch is pending", launched("a1b2", start), start.Add(10 * time.Minute), true},
		{"settled by completed notification", launched("a1b2", start) + notified("a1b2", "completed"), start.Add(time.Minute), false},
		{"settled by failed notification", launched("a1b2", start) + notified("a1b2", "failed"), start.Add(time.Minute), false},
		{"settled by handback", launched("a1b2", start) + handback("a1b2"), start.Add(time.Minute), false},
		{"other agent's notification leaves it pending", launched("a1b2", start) + notified("zz99", "completed"), start.Add(time.Minute), true},
		{"expired past default bound", launched("a1b2", start), start.Add(3 * time.Hour), false},
		{"no subagent", `{"type":"assistant"}` + "\n", start, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "sess.jsonl")
			writeBG(t, p, tc.body, tc.now)
			if got := PendingBackgroundSubagents(p, tc.now, 0); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if PendingBackgroundSubagents(filepath.Join(t.TempDir(), "missing.jsonl"), start, 0) {
		t.Error("missing transcript must report false")
	}
	p := filepath.Join(t.TempDir(), "s.jsonl")
	writeBG(t, p, launched("a1b2", start), start)
	if PendingBackgroundSubagents(p, start.Add(31*time.Minute), 30*time.Minute) {
		t.Error("explicit timeout must bound the wait")
	}
}
