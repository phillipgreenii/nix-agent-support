package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	xlifecycle "github.com/phillipgreenii/x/lifecycle"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/watcher"
)

// Close logs shutdown_started, one shutdown_phase per step in order, then
// shutdown_done. The daemon is Open-only (no Start) with one goLoop running.
func TestShutdownPhasesLoggedInOrder(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	d.goLoop("probe", func() { <-d.stop })
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(e.log.String(), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec["event"] {
		case obs.EvShutdownStarted:
			got = append(got, "started:"+rec["reason"].(string))
		case obs.EvShutdownPhase:
			got = append(got, rec["phase"].(string))
		case obs.EvShutdownDone:
			got = append(got, "done")
		}
	}
	want := "started:close,cancel,server_exporter,watcher,loops_wait,seen_flush,tracker,checkpoint_flush,store,done"
	if strings.Join(got, ",") != want {
		t.Fatalf("shutdown events %v, want %s", got, want)
	}
}

// Close is idempotent, and works on a daemon that never started.
func TestCloseTwiceAndWithoutStart(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	err1 := d.Close()
	err2 := d.Close()
	if err1 != nil || err2 != nil {
		t.Fatalf("Close errors %v, %v", err1, err2)
	}
	if n := strings.Count(e.log.String(), `"event":"`+obs.EvShutdownStarted+`"`); n != 1 {
		t.Fatalf("%d shutdown_started events, want 1", n)
	}
}

// With a run group, every goLoop is listed by the group, each shutdown step is
// its phase, and a Close that finishes before the deadline never fires the
// watchdog.
func TestGroupSeesLoopsAndCloseFinishesBeforeDeadline(t *testing.T) {
	e := newEnv(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exited := make(chan int, 1)
	var phases []string
	var mu sync.Mutex
	grp := xlifecycle.New(ctx, xlifecycle.Options{
		Deadline: time.Minute,
		Exit:     func(c int) { exited <- c },
		OnEvent: func(ev xlifecycle.Event) {
			if ev.Name == xlifecycle.EvPhase {
				mu.Lock()
				phases = append(phases, ev.Phase)
				mu.Unlock()
			}
		},
		Notify: func(parent context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
			return context.WithCancel(parent)
		},
	})
	d, err := Open(Options{Config: e.cfg, Logger: NewLogger(e.log), NoEvents: true, Version: "test", Procs: e.procs, Group: grp})
	if err != nil {
		t.Fatal(err)
	}
	d.goLoop("probe", func() { <-d.stop })
	grp.Go("daemon", func(ctx context.Context) error { <-ctx.Done(); return d.CloseCtx(ctx) })
	cancel()
	if err := grp.Run(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), phases...)
	mu.Unlock()
	if len(got) == 0 || got[len(got)-1] != "done" || got[0] != "cancel" {
		t.Fatalf("phases %v, want cancel ... done", got)
	}
	if grp.Fired() {
		t.Fatal("watchdog fired after a finished Close")
	}
	select {
	case <-exited:
		t.Fatal("hard exit after a finished Close")
	default:
	}
}

// A hint's ingest queued behind the copier lock (held as the settle removal
// pass holds it through WithLock) returns once the watcher's context ends, so
// the watcher phase of a shutdown is not pinned by it, and it is dropped
// without an ingest_failed log.
func TestHintSinkQueuedBehindCopierLockReturnsOnShutdown(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan struct{})
	go func() {
		_ = d.cp.WithLock(func() error { close(held); <-release; return nil })
		close(holderDone)
	}()
	<-held
	ctx, cancel := context.WithCancel(context.Background())
	returned := make(chan struct{})
	go func() {
		d.hintSink(ctx, watcher.Event{Path: "/example/projects/p/a.jsonl"})
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("hintSink returned while the copier lock was held and ctx live")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("hintSink still queued on the copier lock after ctx ended")
	}
	close(release)
	<-holderDone
	if strings.Contains(e.log.String(), "ingest_failed") {
		t.Fatalf("abandoned hint logged a failed ingest: %s", e.log.String())
	}
}

// An overrun exits with the configured code, and the late-bound providers
// installed by SetGroup add the sweep counters and name the step in progress.
func TestOverrunReportCarriesCountersAndPhase(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t) // opened outside the bubble: the store's goroutines are not durable-blocked there
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var logBuf bytes.Buffer
		exited := make(chan int, 1)
		grp := xlifecycle.New(ctx, xlifecycle.Options{
			Deadline: time.Second,
			ExitCode: 10,
			Log:      slog.New(slog.NewJSONHandler(&logBuf, nil)),
			Exit:     func(c int) { exited <- c },
			Notify: func(parent context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
				return context.WithCancel(parent)
			},
		})
		d.SetGroup(grp)
		d.filesTotal.Store(7)
		d.filesCopied.Store(3)
		d.setPhase("loops_wait")
		release := make(chan struct{})
		grp.Go("stuck", func(context.Context) error { <-release; return nil })
		cancel()
		done := make(chan struct{})
		go func() { _ = grp.Run(); close(done) }()
		if code := <-exited; code != 10 {
			t.Fatalf("exit code %d, want 10", code)
		}
		got := logBuf.String()
		for _, want := range []string{`"files_total":7`, `"files_copied":3`, `"backfill_done":false`, `loops_wait`} {
			if !strings.Contains(got, want) {
				t.Fatalf("overrun log lacks %s: %s", want, got)
			}
		}
		close(release)
		<-done
	})
}
