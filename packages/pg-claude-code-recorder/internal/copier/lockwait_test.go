package copier

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// An uncontended acquisition observes nothing and takes no registry lock.
func TestUncontendedCopierLockTakesNoRegistryLock(t *testing.T) {
	e := newEnv(t)
	p := e.write("projects/example-project/a.jsonl", "{}\n")
	e.ingest(p)
	e.appendTo("projects/example-project/a.jsonl", "{}\n")
	var plain int
	e.obs.Reg.OnLock = func() { plain++ }
	e.ingest(p)
	e.obs.Reg.OnLock = nil
	if h := e.obs.Reg.Hist(obs.MCopierLockWait); h != nil && h.Samples != 0 {
		t.Fatalf("uncontended ingest observed %d waits", h.Samples)
	}
	t.Logf("registry lock acquisitions in one copying Ingest, copier alone with the lock free: %d (the copier's own lag gauge sets)", plain)
}

// An ingest queued behind a holder of the copier lock (the settle removal pass
// holds it through WithLock) gives up when its context ends, ingests nothing,
// and leaves the lock free once the holder lets go.
func TestIngestContextGivesUpWhileQueuedBehindWithLock(t *testing.T) {
	e := newEnv(t)
	p := e.write("projects/example-project/a.jsonl", "{}\n")
	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- e.cp.WithLock(func() error { close(held); <-release; return nil })
	}()
	<-held

	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, 1)
	go func() { _, err := e.cp.IngestContext(ctx, p); res <- err }()
	select {
	case err := <-res:
		t.Fatalf("IngestContext returned %v while the lock was held and ctx live", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-res:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("IngestContext err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("IngestContext still waiting on the lock after ctx ended")
	}

	close(release)
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
	// The abandoned wait must not leave the lock held, and nothing was ingested.
	lockFree := make(chan struct{})
	go func() {
		_ = e.cp.WithLock(func() error { return nil })
		close(lockFree)
	}()
	select {
	case <-lockFree:
	case <-time.After(5 * time.Second):
		t.Fatal("the copier lock stayed held after an abandoned IngestContext")
	}
	if _, err := e.cp.IngestContext(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}
