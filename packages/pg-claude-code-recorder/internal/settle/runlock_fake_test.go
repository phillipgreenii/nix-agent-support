package settle_test

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// Moved from the real harness to the fake world: the run lock and the yield
// need no ledger read, so the Settler runs over the fake world with no Store.

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// The slow-wait line names the holder the waiter queued behind and how long that
// holder kept the lock.
func TestSlowRunLockWaitNamesTheHolder(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	h := slog.NewJSONHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), nil)
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) { c.Obs = obs.New(slog.New(h)) })
	old := settle.SetSlowRunLockWait(10 * time.Millisecond)
	t.Cleanup(func() { settle.SetSlowRunLockWait(old) })

	unlock := settle.LockRunWait(e.sett, "remove")
	done := make(chan struct{})
	go func() {
		defer close(done)
		settle.LockRunWait(e.sett, "take_dirty")()
	}()
	time.Sleep(60 * time.Millisecond)
	unlock()
	<-done

	mu.Lock()
	defer mu.Unlock()
	out := buf.String()
	for _, want := range []string{`"msg":"settle_run_lock_wait_slow"`, `"op":"take_dirty"`, `"holder_op":"remove"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log line lacks %s:\n%s", want, out)
		}
	}
	if !strings.Contains(out, `"holder_held_ms":`) || strings.Contains(out, `"holder_held_ms":0,`) || strings.Contains(out, `"holder_held_ms":0}`) {
		t.Fatalf("holder_held_ms missing or zero:\n%s", out)
	}
}

// yieldRun does nothing when nobody queues or the slice has not passed.
func TestYieldRunOnlyForQueuedCallersAfterTheSlice(t *testing.T) {
	e := newFakeEnv(t, time.Hour, orderOffset, nil)
	settle.SetYieldSlice(e.sett, 10*time.Millisecond)
	unlock := settle.LockRunWait(e.sett, "remove")
	defer unlock()
	time.Sleep(15 * time.Millisecond)
	if settle.YieldRun(e.sett) {
		t.Fatal("yielded with nobody queued")
	}
	settle.SetYieldSlice(e.sett, time.Hour)
	settle.AddWaiters(e.sett, 1) // a queued caller
	defer settle.AddWaiters(e.sett, -1)
	if settle.YieldRun(e.sett) {
		t.Fatal("yielded before the slice passed")
	}
}
