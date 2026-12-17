package settle

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// A stop that lands while one file of a multi-file Conversation is inside the
// removal sequence ends the sequence before the next file: removal returns
// without finishing the remaining files, leaves the removal pending (the state
// a crash leaves), and the next start finishes it.
func TestStopDuringARemovalEndsItBetweenFilesAndRecoveryFinishes(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.seed(3, removeAge+time.Hour)
	subs := []string{"a", "b", "c"}
	for i, n := range subs {
		rel := "projects/example-project/" + sess + "/subagents/agent-" + n + ".meta.json"
		e.write(rel, `{"agent":"`+n+`"}`, e.clk.Now().Add(-removeAge-time.Hour), false)
		e.ingest(rel)
		subs[i] = rel
	}
	e.tickSettleOnly()
	if got := e.stage(); got != StageSettled {
		t.Fatalf("stage = %s, want settled", got)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	e.hooks.AfterQuarantine = func(_, _ string) {
		once.Do(func() { close(entered); <-release })
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.sett.cfg.Ctx = ctx
	done := make(chan RemoveReport, 1)
	go func() {
		rep, _ := e.sett.Remove(RemoveOptions{Sessions: []string{sess}})
		done <- rep
	}()
	<-entered
	cancel() // the stop lands while the first file is mid-sequence
	close(release)
	select {
	case rep := <-done:
		if len(rep.Removed) != 0 || !hasReason(e.skipReasons(rep, sess), removalStopped) {
			t.Fatalf("%+v", rep)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("removal kept going after the stop")
	}
	if got := e.stage(); got != store.StageRemovalPending {
		t.Fatalf("stage = %s, want a pending removal left for recovery", got)
	}
	all := append([]string{e.transcript()}, subs...)
	gone := 0
	for _, rel := range all {
		if !e.exists(rel) {
			gone++
		}
	}
	if gone != 1 {
		t.Fatalf("%d of %d files gone, want exactly the one in flight", gone, len(all))
	}
	e.hooks.AfterQuarantine = nil
	e.running()
	e.crash()
	if got := e.stage(); got != store.StageRemoved {
		t.Fatalf("stage after recovery = %s, want removed", got)
	}
	for _, rel := range all {
		if e.exists(rel) {
			t.Fatalf("%s survived recovery", rel)
		}
	}
}

// A stop that lands inside the FIRST file's sequence (before its quarantine)
// leaves the removal pending with nothing lost, and recovery finishes it.
func TestStopInsideTheFirstFileLeavesTheRemovalPendingAndRecoveryFinishes(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.seed(3, removeAge+time.Hour)
	e.tickSettleOnly()
	if got := e.stage(); got != StageSettled {
		t.Fatalf("stage = %s, want settled", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.sett.cfg.Ctx = ctx
	e.hooks.BeforeQuarantine = func(_, _ string) { cancel() }
	rep, _ := e.sett.Remove(RemoveOptions{Sessions: []string{sess}})
	if len(rep.Removed) != 0 || !hasReason(e.skipReasons(rep, sess), removalStopped) {
		t.Fatalf("%+v", rep)
	}
	if got := e.stage(); got != store.StageRemovalPending {
		t.Fatalf("stage = %s, want a pending removal left for recovery", got)
	}
	e.hooks.BeforeQuarantine = nil
	e.running()
	e.crash()
	if got := e.stage(); got != store.StageRemoved {
		t.Fatalf("stage after recovery = %s, want removed", got)
	}
	if e.exists(e.transcript()) {
		t.Fatal("transcript survived recovery")
	}
}
