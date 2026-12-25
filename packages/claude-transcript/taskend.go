package claudetranscript

import "strings"

// taskEnded reports whether one transcript line says that the background task
// id (a Monitor or a background subagent) is over. Two records do:
//
//   - a <task-notification> for the id that carries a <status> (completed,
//     failed, killed). The harness writes it once, when the task ends.
//   - the TaskStop result "Successfully stopped task: <id>", after which no
//     notification follows.
//
// Any other mention of the id leaves the task running, and mentions are
// common: a Monitor event is a <task-notification> with an <event> and no
// <status>, a worker's Monitor command names the output file of the subagent
// it watches, and a subagent's hand-back message arrives just before its
// notification. A subagent that stopped while background work of its own still
// runs also reports "completed", but its summary says that it "is waiting on
// its own background work" and the same id notifies again, so it is not over.
func taskEnded(line, id string) bool {
	if !strings.Contains(line, id) {
		return false
	}
	if strings.Contains(line, "Successfully stopped task: "+id) {
		return true
	}
	// One record may batch several notifications, so each block is read alone.
	blocks := strings.Split(line, "<task-notification>")
	for _, b := range blocks[1:] {
		b, _, _ = strings.Cut(b, "</task-notification>")
		// The tags come before the summary; what follows (an event's output, a
		// subagent's report) is free text that may contain anything.
		head, rest, _ := strings.Cut(b, "<summary>")
		if !strings.Contains(head, "<task-id>"+id+"</task-id>") || !strings.Contains(head, "<status>") {
			continue
		}
		summary, _, _ := strings.Cut(rest, "</summary>")
		if !strings.HasSuffix(summary, "is waiting on its own background work") {
			return true
		}
	}
	return false
}
