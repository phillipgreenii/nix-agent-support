package discover

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/event"
	"github.com/phillipgreenii/pg-router/internal/query"
)

// gateQuery blocks in Run until release is closed, counting started runs.
type gateQuery struct {
	query.Meta
	started *atomic.Int32
	release chan struct{}
	err     error
	events  []event.Event
}

func (g gateQuery) Validate() error        { return nil }
func (g gateQuery) BackingCommand() string { return "" }
func (g gateQuery) Run(ctx context.Context, _ query.Env) ([]event.Event, error) {
	g.started.Add(1)
	if g.release != nil {
		select {
		case <-g.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.events, g.err
}

func ownSrc(name string, q query.Query, exempt bool) query.Source {
	return query.Source{Name: name, Query: q, LatencyCritical: true, LoadBackoffExempt: exempt}
}

func periodMeta() query.Meta {
	return query.Meta{EmitTypes: []string{"e.ready"}, Trig: query.PeriodTrigger{Every: time.Minute}}
}

func TestOwnPass_SourcesPicksOnlyOwnPassSources(t *testing.T) {
	var n atomic.Int32
	ordinary := query.Source{Name: "ord", Query: gateQuery{Meta: periodMeta(), started: &n}}
	p := NewOwnPass(OwnPassConfig{Sources: query.SourceSet{ordinary, ownSrc("fast", gateQuery{Meta: periodMeta(), started: &n}, false)}})
	got := p.Sources()
	if len(got) != 1 || got[0].Name != "fast" {
		t.Fatalf("Sources = %v, want only fast", got)
	}
}

func TestOwnPass_TickPollsEmitsAndRecordsLastTick(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	var n atomic.Int32
	var reports []ProduceReport
	var mu sync.Mutex
	p := NewOwnPass(OwnPassConfig{
		Sources:  query.SourceSet{ownSrc("fast", gateQuery{Meta: periodMeta(), started: &n, events: []event.Event{itemEvt("e.ready", "x-1")}}, false)},
		Declared: core.NewBindings("e.ready"),
		Now:      func() time.Time { return clock },
		OnReport: func(r ProduceReport) { mu.Lock(); reports = append(reports, r); mu.Unlock() },
	})
	q := newQueue(t)
	started := p.Tick(context.Background(), q, false)
	p.Wait()
	if len(started) != 1 || started[0] != "fast" || n.Load() != 1 {
		t.Fatalf("started=%v runs=%d", started, n.Load())
	}
	if lt := p.LastTick(); !lt["fast"].Equal(clock) {
		t.Fatalf("LastTick = %v", lt)
	}
	if len(p.Failure()) != 0 {
		t.Fatalf("Failure = %v, want none", p.Failure())
	}
	if len(reports) != 1 || q.DepthByType()["e.ready"] != 1 {
		t.Fatalf("reports=%d depth=%v", len(reports), q.DepthByType())
	}
	// Period not elapsed: nothing starts.
	if s := p.Tick(context.Background(), q, false); len(s) != 0 {
		t.Fatalf("second tick started %v before the period elapsed", s)
	}
	// Period elapsed: starts again.
	clock = clock.Add(2 * time.Minute)
	if s := p.Tick(context.Background(), q, false); len(s) != 1 {
		t.Fatalf("tick after period started %v", s)
	}
	p.Wait()
	if n.Load() != 2 {
		t.Fatalf("runs = %d, want 2", n.Load())
	}
}

func TestOwnPass_InflightSourceNotStartedAgain(t *testing.T) {
	var n atomic.Int32
	release := make(chan struct{})
	p := NewOwnPass(OwnPassConfig{
		Sources:  query.SourceSet{ownSrc("slow", gateQuery{Meta: periodMeta(), started: &n, release: release}, false)},
		Declared: core.NewBindings("e.ready"),
		// A fixed-forward clock keeps the source due on every tick.
		Now: func() time.Time { return time.Unix(1_700_000_000, 0).Add(time.Duration(n.Load()) * time.Hour) },
	})
	q := newQueue(t)
	if s := p.Tick(context.Background(), q, false); len(s) != 1 {
		t.Fatalf("first tick started %v", s)
	}
	// Wait for the poll to be inside Run, then tick again.
	for n.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if s := p.Tick(context.Background(), q, false); len(s) != 0 {
		t.Fatalf("tick while in flight started %v", s)
	}
	close(release)
	p.Wait()
	if n.Load() != 1 {
		t.Fatalf("runs = %d, want 1", n.Load())
	}
}

func TestOwnPass_OnlyLoadExemptWhenGateSkipped(t *testing.T) {
	var n atomic.Int32
	p := NewOwnPass(OwnPassConfig{
		Sources: query.SourceSet{
			ownSrc("plain", gateQuery{Meta: periodMeta(), started: &n}, false),
			ownSrc("exempt", gateQuery{Meta: periodMeta(), started: &n}, true),
		},
		Declared: core.NewBindings("e.ready"),
	})
	started := p.Tick(context.Background(), newQueue(t), true)
	p.Wait()
	if len(started) != 1 || started[0] != "exempt" {
		t.Fatalf("started = %v, want only exempt", started)
	}
}

func TestOwnPass_FailureRecordedThenClearedOnSuccess(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	var n atomic.Int32
	failing := ownSrc("flaky", gateQuery{Meta: periodMeta(), started: &n, err: errors.New("boom")}, false)
	p := NewOwnPass(OwnPassConfig{
		Sources:  query.SourceSet{failing},
		Declared: core.NewBindings("e.ready"),
		Now:      func() time.Time { return clock },
	})
	p.Tick(context.Background(), newQueue(t), false)
	p.Wait()
	fi, ok := p.Failure()["flaky"]
	if !ok || fi.Count < 1 {
		t.Fatalf("Failure = %v, want an entry for flaky", p.Failure())
	}
	// Swap in a succeeding query under the same name and let the period elapse.
	p.cfg.Sources = query.SourceSet{ownSrc("flaky", gateQuery{Meta: periodMeta(), started: &n}, false)}
	clock = clock.Add(2 * time.Minute)
	p.Tick(context.Background(), newQueue(t), false)
	p.Wait()
	if len(p.Failure()) != 0 {
		t.Fatalf("Failure = %v, want cleared after a successful poll", p.Failure())
	}
}

func TestProduceWithCadence_usesCadenceClockAndLastTick(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	var n atomic.Int32
	src := query.Source{Name: "s", Query: gateQuery{Meta: periodMeta(), started: &n}}
	cad := Cadence{PollInterval: time.Minute, Now: func() time.Time { return clock }}
	declared := core.NewBindings("e.ready")
	q := newQueue(t)
	rpt, err := ProduceWithCadence(context.Background(), query.Env{}, query.SourceSet{src}, q, declared, cad)
	if err != nil || n.Load() != 1 {
		t.Fatalf("err=%v runs=%d", err, n.Load())
	}
	cad.LastTick = rpt.LastTick
	if _, err := ProduceWithCadence(context.Background(), query.Env{}, query.SourceSet{src}, q, declared, cad); err != nil || n.Load() != 1 {
		t.Fatalf("not-due pass: err=%v runs=%d", err, n.Load())
	}
	// Default clock (nil Now) path.
	if _, err := ProduceWithCadence(context.Background(), query.Env{}, query.SourceSet{src}, q, declared, Cadence{}); err != nil || n.Load() != 2 {
		t.Fatalf("zero cadence: err=%v runs=%d", err, n.Load())
	}
}

func TestRealSleep(t *testing.T) {
	if err := realSleep(context.Background(), 0); err != nil {
		t.Fatalf("zero wait: %v", err)
	}
	if err := realSleep(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("short wait: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := realSleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait: %v", err)
	}
}

func TestCadenceDue_noPeriodAlwaysDue(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cad := Cadence{LastTick: map[string]time.Time{"s": now}}
	if !cadenceDue(now, "s", nil, cad) {
		t.Fatal("no period configured must keep firing every pass")
	}
	cad.PollInterval = time.Minute
	if cadenceDue(now, "s", nil, cad) {
		t.Fatal("period not elapsed must not be due")
	}
}

func TestLevelPuller_RunOnce(t *testing.T) {
	cmd := &levelCmd{fn: map[string]func(context.Context, []string) ([]byte, error){
		"p": func(context.Context, []string) ([]byte, error) { return answer("cpu"), nil },
	}}
	ing := &fakeIngest{}
	p := newPuller(cmd, ing, nil, levelSrc("probe", "host", "p", time.Second))
	res, err := p.RunOnce(context.Background(), "probe", []string{"X=1"})
	if err != nil || res.Applied != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if _, err := p.RunOnce(context.Background(), "missing", nil); err == nil {
		t.Fatal("unknown level source must error")
	}
}

func TestRunLevelSource_withoutIngestIsIsolatedError(t *testing.T) {
	rpt := newProduceReport()
	s := levelSrc("probe", "host", "p", time.Second)
	if err := runLevelSource(context.Background(), query.Env{}, s, nil, nil, nil, &rpt, time.Now); err != nil {
		t.Fatal(err)
	}
	if rpt.SourceErrors["probe"] == nil {
		t.Fatal("want a recorded source error")
	}
}
