package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// parkedTranscript copies testdata/idle-wait/<name> to a temporary directory,
// stamped with the time of its last write. The files are the ends of real drain
// sessions (trimmed and scrubbed) that the handler closed as dead within 30
// seconds, live and waiting on work they had started.
func parkedTranscript(t *testing.T, name, lastWrite string) (path string, mtime time.Time) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "idle-wait", name))
	if err != nil {
		t.Fatal(err)
	}
	mtime, err = time.Parse(time.RFC3339Nano, lastWrite)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "s.jsonl")
	writeStamped(t, path, string(b), mtime)
	return path, mtime
}

func writeStamped(t *testing.T, path, body string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func assertStillWaiting(t *testing.T, r inflightResult) {
	t.Helper()
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("got %v, want the wait still running when cancelled", r.err)
	}
	if len(r.cc.Closed) != 0 {
		t.Errorf("a working session must not be closed; Closed=%v", r.cc.Closed)
	}
	if len(r.bd.Updates) != 0 {
		t.Errorf("no release, label or park note for a working session; updates=%v", r.bd.Updates)
	}
}

// A session that ended its turn to wait on work it started is not dead, in any
// completion mode: the handler keeps waiting, closes nothing and parks nothing.
// The probe spans the 2 minute quiet window.
func TestWaitDone_realWaitingSessionIsNotEndedInAnyMode(t *testing.T) {
	cases := []struct{ file, lastWrite string }{
		{"monitor-wait.jsonl", "2026-12-21T09:21:58.4Z"},
		{"monitor-event-wait.jsonl", "2026-12-20T19:05:46.408Z"},
		{"background-agent-wait.jsonl", "2026-12-21T09:44:03.423Z"},
	}
	modes := []roles.Completion{roles.CloseOnly, roles.CloseOrHandback, roles.CloseOrTriage, roles.CloseOrSplitTriage, roles.CloseOrRelease}
	for _, tc := range cases {
		for _, mode := range modes {
			t.Run(tc.file+"/"+string(mode), func(t *testing.T) {
				tr, mtime := parkedTranscript(t, tc.file, tc.lastWrite)
				r := inflightRunMode(t, mode, mtime, tr, 100*time.Second, 150*time.Second, nil)
				assertStillWaiting(t, r)
			})
		}
	}
}

// Past every bound (the Monitor's timeout, the subagent's 2 hours) the same
// session is ended, so a lost watcher cannot hold a pool slot for ever.
func TestWaitDone_waitingSessionIsEndedPastItsBounds(t *testing.T) {
	tr, mtime := parkedTranscript(t, "monitor-wait.jsonl", "2026-12-21T09:21:58.4Z")
	bound := 2 * time.Hour // the subagent's, the longer of the two
	r := inflightRunMode(t, roles.CloseOrHandback, mtime, tr, bound-time.Minute, 0, nil)
	assertEnded(t, r)
	if r.endAge < bound-10*time.Second || r.endAge > bound+time.Minute {
		t.Errorf("ended %v after the last write, want about %v", r.endAge, bound)
	}
}

const idleText = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}` + "\n"

// ccpool leaves the row idle when a finished subagent or a Monitor event wakes
// the session, so a close-or-handback session that is writing its transcript is
// at work although its row says idle.
func TestWaitDoneHandback_idleRowStillWritingIsNotEnded(t *testing.T) {
	mtime := time.Unix(1_000_000, 0)
	tr := filepath.Join(t.TempDir(), "s.jsonl")
	writeStamped(t, tr, idleText, mtime)
	r := inflightRunMode(t, roles.CloseOrHandback, mtime, tr, 10*time.Second, 6*time.Minute, func(now time.Time) {
		if now.Unix()%60 == 0 { // one write a minute, inside the 2 minute window
			writeStamped(t, tr, idleText, now)
		}
	})
	assertStillWaiting(t, r)
}

// A quiet close-or-handback session that waits on nothing is still ended, once
// the quiet window has passed.
func TestWaitDoneHandback_quietIdleSessionIsEnded(t *testing.T) {
	mtime := time.Unix(1_000_000, 0)
	tr := filepath.Join(t.TempDir(), "s.jsonl")
	writeStamped(t, tr, idleText, mtime)
	r := inflightRunMode(t, roles.CloseOrHandback, mtime, tr, 10*time.Second, 0, nil)
	assertEnded(t, r)
	if r.endAge < 2*time.Minute || r.endAge > 3*time.Minute {
		t.Errorf("ended %v after the last write, want just over the 2m window", r.endAge)
	}
}

// The session is woken while the handler waits for quiet, starts a Monitor and
// ends its turn again: the quiet that follows is that wait, not the end.
func TestWaitDone_monitorStartedDuringTheQuietWaitIsNotEnded(t *testing.T) {
	for _, mode := range []roles.Completion{roles.CloseOrHandback, roles.CloseOrRelease} {
		t.Run(string(mode), func(t *testing.T) {
			mtime := time.Unix(1_000_000, 0)
			tr := filepath.Join(t.TempDir(), "s.jsonl")
			writeStamped(t, tr, idleText, mtime)
			woken := false
			r := inflightRunMode(t, mode, mtime, tr, 10*time.Second, 6*time.Minute, func(now time.Time) {
				if !woken && now.Sub(mtime) >= time.Minute {
					woken = true
					b, err := os.ReadFile(monitorTranscript(t, now, 30*60*1000))
					if err != nil {
						t.Fatal(err)
					}
					writeStamped(t, tr, idleText+string(b), now)
				}
			})
			assertStillWaiting(t, r)
		})
	}
}
