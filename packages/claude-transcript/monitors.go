package claudetranscript

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// monitorStartedRE matches the tool_result text of a started Monitor:
// "Monitor started (task b1qts65hn, timeout 900000ms)" or
// "Monitor started (task bk77dx7a8, expires in 30m ...)".
var monitorStartedRE = regexp.MustCompile(`Monitor started \(task (\w+)(?:, timeout (\d+)ms| expires in (\d+)([smh]))?`)

// defaultMonitorTimeout bounds a started Monitor whose result states no timeout,
// so a monitor that is never reported on cannot hold a session open forever.
const defaultMonitorTimeout = 30 * time.Minute

// PendingMonitors reports whether the session behind the transcript at path
// has a Monitor that was started, has not yet reached its declared timeout at
// now, and has not been mentioned again since it started (a monitor event, a
// stop and the expiry notice all name the task id in a later record).
//
// A drain worker that waits on a running test or on a subagent's commit via
// Monitor ends its turn, so ccpool reads the session as idle and its transcript
// is quiet for the whole wait, although it is at work. A missing or unreadable
// transcript reports false.
func PendingMonitors(path string, now time.Time) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	type rec struct {
		Timestamp string `json:"timestamp"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Result struct {
			TaskID    string  `json:"taskId"`
			TimeoutMs float64 `json:"timeoutMs"`
		} `json:"toolUseResult"`
	}
	deadlines := map[string]time.Time{}
	sc := newTranscriptScanner(f)
	for sc.Scan() {
		line := string(sc.Bytes())
		// A later record naming a pending task settles it.
		for id := range deadlines {
			if strings.Contains(line, id) && !strings.Contains(line, "Monitor started (task "+id) {
				delete(deadlines, id)
			}
		}
		if !strings.Contains(line, "Monitor started (task ") {
			continue
		}
		var r rec
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		m := monitorStartedRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id := m[1]
		started, err := time.Parse(time.RFC3339Nano, r.Timestamp)
		if err != nil {
			continue
		}
		timeout := defaultMonitorTimeout
		switch {
		case r.Result.TaskID == id && r.Result.TimeoutMs > 0:
			timeout = time.Duration(r.Result.TimeoutMs * float64(time.Millisecond))
		case m[2] != "":
			if ms, err := strconv.ParseInt(m[2], 10, 64); err == nil && ms > 0 {
				timeout = time.Duration(ms) * time.Millisecond
			}
		case m[3] != "":
			if n, err := strconv.ParseInt(m[3], 10, 64); err == nil && n > 0 {
				unit := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour}[m[4]]
				timeout = time.Duration(n) * unit
			}
		}
		deadlines[id] = started.Add(timeout)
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
