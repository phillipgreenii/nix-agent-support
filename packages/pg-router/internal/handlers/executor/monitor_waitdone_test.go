package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// monitorTranscript writes a session transcript whose last record is a started
// Monitor (declared timeout timeoutMs), stamped mtime.
func monitorTranscript(t *testing.T, mtime time.Time, timeoutMs int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	line := fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Monitor started (task bk77dx7a8, timeout %dms). You will be notified."}]},"toolUseResult":{"taskId":"bk77dx7a8","timeoutMs":%d}}`+"\n",
		mtime.UTC().Format(time.RFC3339Nano), timeoutMs, timeoutMs)
	if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

// A live idle drain session with no close reason that is waiting on a started
// Monitor is not dead: the handler keeps waiting, closes nothing and parks nothing.
func TestWaitDoneRelease_idleLiveSessionOnMonitorIsNotEnded(t *testing.T) {
	mtime := time.Unix(1_000_000, 0)
	tr := monitorTranscript(t, mtime, 30*60*1000)
	r := inflightRun(t, mtime, tr, 3*time.Minute, 20*time.Minute)
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("got %v, want the wait still running when cancelled", r.err)
	}
	if len(r.cc.Closed) != 0 {
		t.Errorf("no CC.Close while a monitor is pending; Closed=%v", r.cc.Closed)
	}
	if len(r.bd.Updates) != 0 {
		t.Errorf("no release, human label or park note while a monitor is pending; updates=%v", r.bd.Updates)
	}
}

// Once the monitor's timeout has passed the quiet session is ended as before.
func TestWaitDoneRelease_idleSessionAfterMonitorTimeoutIsEnded(t *testing.T) {
	mtime := time.Unix(1_000_000, 0)
	tr := monitorTranscript(t, mtime, 5*60*1000)
	r := inflightRun(t, mtime, tr, 6*time.Minute, 0)
	assertEnded(t, r)
}

// subagentTranscript writes a transcript whose last record is the Agent tool's
// "Async agent launched successfully" result, stamped mtime.
func subagentTranscript(t *testing.T, mtime time.Time) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	line := fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"Async agent launched successfully.\nagentId: a1b2c3d4e5 (internal ID)"}]}}`+"\n",
		mtime.UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

// A live idle drain session whose transcript ends in an unanswered background
// subagent launch is waiting on it, not dead: nothing is closed or parked.
func TestWaitDoneRelease_idleLiveSessionOnBackgroundSubagentIsNotEnded(t *testing.T) {
	mtime := time.Unix(1_000_000, 0)
	tr := subagentTranscript(t, mtime)
	r := inflightRun(t, mtime, tr, 3*time.Minute, 20*time.Minute)
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("got %v, want the wait still running when cancelled", r.err)
	}
	if len(r.cc.Closed) != 0 {
		t.Errorf("no CC.Close while a subagent is pending; Closed=%v", r.cc.Closed)
	}
	if len(r.bd.Updates) != 0 {
		t.Errorf("no release, human label or park note while a subagent is pending; updates=%v", r.bd.Updates)
	}
}

// Past the 2h bound a lost subagent no longer holds the session open.
func TestWaitDoneRelease_idleSessionAfterSubagentBoundIsEnded(t *testing.T) {
	mtime := time.Unix(1_000_000, 0)
	tr := subagentTranscript(t, mtime)
	r := inflightRun(t, mtime, tr, 2*time.Hour+time.Minute, 0)
	assertEnded(t, r)
}
