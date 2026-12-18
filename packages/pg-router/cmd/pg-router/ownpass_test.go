package main

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/config"
	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/event"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/orchestrator"
	"github.com/phillipgreenii/pg-router/internal/query"
)

// blockingQuery is an ordinary source that does not return until released (a
// slow poll), or its ctx ends.
type blockingQuery struct {
	query.Meta
	started chan struct{}
	release chan struct{}
}

func (blockingQuery) Validate() error        { return nil }
func (blockingQuery) BackingCommand() string { return "" }
func (b blockingQuery) Run(ctx context.Context, _ query.Env) ([]event.Event, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return nil, nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A slow ordinary source holding the serial producer pass does not delay a
// latency-critical source: the dedicated pass keeps polling it every period,
// while the serial pass never polls it.
func TestOwnPass_slowOrdinarySourceDoesNotDelayLatencyCriticalSource(t *testing.T) {
	q, err := eventqueue.New(eventqueue.NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	var critPolls atomic.Int64
	meta := query.Meta{EmitTypes: []string{"t1"}, Trig: query.PeriodTrigger{}}
	slow := blockingQuery{Meta: meta, started: make(chan struct{}, 1), release: make(chan struct{})}
	o := &orchestrator.Orchestrator{
		Cfg: config.Config{
			Queries: query.SourceSet{
				{Name: "slow", Query: slow},
				{Name: "crit", Query: countingQuery{Meta: meta, polls: &critPolls}, LatencyCritical: true},
			},
			LoadBackoffThreshold: 0,
		},
		Bindings: core.NewBindings("t1"),
	}
	prevTick := ownPassTick
	ownPassTick = 5 * time.Millisecond
	t.Cleanup(func() { ownPassTick = prevTick })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The serial tick blocks inside the slow source.
	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		runOneTick(ctx, o.Cfg, o, &core.Service{}, q, "", io.Discard)
	}()
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("serial pass never reached the slow source")
	}

	startOwnPass(ctx, o.Cfg, o.OwnPass(), q)
	eventually(t, "three polls of the latency-critical source while the serial pass is blocked", func() bool {
		return critPolls.Load() >= 3
	})
	select {
	case <-tickDone:
		t.Fatal("serial pass finished before the slow source was released; the test proved nothing")
	default:
	}

	close(slow.release)
	<-tickDone
	cancel()
	o.OwnPass().Wait()
	// The serial pass never polls an own-pass source: every poll came from the loop.
	if got := critPolls.Load(); got < 3 {
		t.Fatalf("polls = %d, want >= 3", got)
	}
}

// With the own-pass loop not running, the serial pass (ordinary and exempt
// variants) leaves a latency-critical source alone.
func TestOwnPass_serialPassSkipsLatencyCriticalSource(t *testing.T) {
	q, err := eventqueue.New(eventqueue.NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	var polls atomic.Int64
	meta := query.Meta{EmitTypes: []string{"t1"}, Trig: query.PeriodTrigger{}}
	o := &orchestrator.Orchestrator{
		Cfg: config.Config{
			Queries: query.SourceSet{
				{Name: "crit", Query: countingQuery{Meta: meta, polls: &polls}, LatencyCritical: true, LoadBackoffExempt: true},
			},
			LoadBackoffThreshold: 50,
		},
		Bindings: core.NewBindings("t1"),
	}
	for _, load := range []float64{10, 94} {
		pinLoad1(t, load, true)
		runOneTick(context.Background(), o.Cfg, o, &core.Service{}, q, "", io.Discard)
	}
	if got := polls.Load(); got != 0 {
		t.Fatalf("serial pass polled the latency-critical source %d time(s), want 0", got)
	}
}

// Under the host-load gate the dedicated pass honors it: a source is polled
// only when it is also load-backoff exempt.
func TestOwnPass_honorsLoadBackoff(t *testing.T) {
	q, err := eventqueue.New(eventqueue.NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	var gated, exempt atomic.Int64
	meta := query.Meta{EmitTypes: []string{"t1"}, Trig: query.PeriodTrigger{}}
	o := &orchestrator.Orchestrator{
		Cfg: config.Config{
			Queries: query.SourceSet{
				{Name: "gated", Query: countingQuery{Meta: meta, polls: &gated}, LatencyCritical: true},
				{Name: "exempt", Query: countingQuery{Meta: meta, polls: &exempt}, LatencyCritical: true, LoadBackoffExempt: true},
			},
			LoadBackoffThreshold: 50,
		},
		Bindings: core.NewBindings("t1"),
	}
	p := o.OwnPass()
	p.Tick(context.Background(), q, true)
	p.Wait()
	if gated.Load() != 0 || exempt.Load() != 1 {
		t.Fatalf("under load: gated=%d exempt=%d, want 0 and 1", gated.Load(), exempt.Load())
	}
	p.Tick(context.Background(), q, false)
	p.Wait()
	if gated.Load() != 1 || exempt.Load() != 2 {
		t.Fatalf("after load fell: gated=%d exempt=%d, want 1 and 2", gated.Load(), exempt.Load())
	}
}
