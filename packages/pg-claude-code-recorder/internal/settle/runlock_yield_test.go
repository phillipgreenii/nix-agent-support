package settle

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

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
	e := newEnvWith(t, false, func(e *env) {
		e.extra = func(c *Config) { c.Obs = obs.New(slog.New(h)) }
	})
	old := slowRunLockWait
	slowRunLockWait = 10 * time.Millisecond
	t.Cleanup(func() { slowRunLockWait = old })

	unlock, _ := e.sett.lockRunWait("remove")
	done := make(chan struct{})
	go func() {
		defer close(done)
		u, _ := e.sett.lockRunWait("take_dirty")
		u()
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

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// yieldRun does nothing when nobody queues or the slice has not passed.
func TestYieldRunOnlyForQueuedCallersAfterTheSlice(t *testing.T) {
	e := newEnv(t, false)
	e.sett.yieldSlice = 10 * time.Millisecond
	unlock, _ := e.sett.lockRunWait("remove")
	defer unlock()
	time.Sleep(15 * time.Millisecond)
	if e.sett.yieldRun() {
		t.Fatal("yielded with nobody queued")
	}
	e.sett.yieldSlice = time.Hour
	e.sett.waiters.Add(1) // a queued caller
	defer e.sett.waiters.Add(-1)
	if e.sett.yieldRun() {
		t.Fatal("yielded before the slice passed")
	}
}
