package claudetranscript

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"
)

// asyncAgentRE matches the Agent tool_result text of a background launch:
// "Async agent launched successfully.\nagentId: a1b2c3d4e5 (...)".
var asyncAgentRE = regexp.MustCompile(`agentId: (\w+)`)

// defaultSubagentTimeout bounds a background subagent that never reports, so a
// lost subagent cannot hold a session open forever.
const defaultSubagentTimeout = 2 * time.Hour

// PendingBackgroundSubagents reports whether the session behind the transcript
// at path launched a background subagent (an Agent tool_result "Async agent
// launched successfully" naming an agentId) that has not yet ended (taskEnded:
// its final <task-notification>, or a TaskStop) and whose launch is no older
// than timeout at now (zero => 2h). Any other later mention of the agentId
// leaves it pending: a worker commonly starts a Monitor whose command names the
// subagent's output file.
//
// A drain orchestrator that dispatches its implementer in the background ends
// its turn and sits idle for the whole run. A missing or unreadable transcript
// reports false.
func PendingBackgroundSubagents(path string, now time.Time, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = defaultSubagentTimeout
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	type rec struct {
		Timestamp string `json:"timestamp"`
	}
	deadlines := map[string]time.Time{}
	sc := newTranscriptScanner(f)
	for sc.Scan() {
		line := string(sc.Bytes())
		for id := range deadlines {
			if taskEnded(line, id) {
				delete(deadlines, id)
			}
		}
		if !strings.Contains(line, "Async agent launched successfully") {
			continue
		}
		m := asyncAgentRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var r rec
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		started, err := time.Parse(time.RFC3339Nano, r.Timestamp)
		if err != nil {
			continue
		}
		deadlines[m[1]] = started.Add(timeout)
	}
	if sc.Err() != nil {
		return false
	}
	for _, dl := range deadlines {
		if now.Before(dl) {
			return true
		}
	}
	return false
}
