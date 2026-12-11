package orchestrator

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/config"
	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/event"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/item"
	"github.com/phillipgreenii/pg-router/internal/levels"
	"github.com/phillipgreenii/pg-router/internal/query"
	"github.com/phillipgreenii/pg-router/internal/roles"
)

// pauseRecorder is a discover.SourceFailureObserver that records which sources
// were paused and which succeeded.
type pauseRecorder struct {
	mu        sync.Mutex
	paused    []string
	succeeded []string
}

func (p *pauseRecorder) OnSourceFailure(string, error) {}
func (p *pauseRecorder) OnSourceSucceeded(s string) {
	p.mu.Lock()
	p.succeeded = append(p.succeeded, s)
	p.mu.Unlock()
}

func (p *pauseRecorder) OnSourcePaused(s string) {
	p.mu.Lock()
	p.paused = append(p.paused, s)
	p.mu.Unlock()
}
func (p *pauseRecorder) OnSourceAttemptStart(string)                    {}
func (p *pauseRecorder) OnSourceAttemptEnd(string, time.Duration, bool) {}

func (p *pauseRecorder) reset() {
	p.mu.Lock()
	p.paused, p.succeeded = nil, nil
	p.mu.Unlock()
}

// An issue-decider-shaped deployment: one role requiring "cpu >= OK" that is
// the only consumer of one source, beside a role with no requirement on another
// source. At cpu TIGHT the constrained source is not polled (the pause hook
// fires, LastTick is unchanged) while the unconstrained one keeps polling; at
// PLENTY the constrained source is polled. This is the claim the per-role cpu
// requirement rests on once the host-load backoff gate is turned off.
func TestProduceTick_cpuRequirementPausesOnlyItsSource(t *testing.T) {
	cpuScale := []string{"PLENTY", "OK", "TIGHT", "EXHAUSTED"}
	compiled, errs := config.CompileRequires(
		config.ResourceSet{{Name: "cpu", Scale: cpuScale, Ignored: config.IgnoredAny, Unknown: "PLENTY"}},
		`role "issue-decider"`, []string{"cpu >= OK"},
	)
	if len(errs) != 0 {
		t.Fatalf("CompileRequires: %v", errs)
	}

	cfg := fastCfg(t)
	cfg.Requirements = map[string]config.Compiled{"issue-decider": compiled}
	decideEvts := []event.Event{event.NewItemEvent("decide.ready", "t", item.Item{ID: "i-1"})}
	otherEvts := []event.Event{event.NewItemEvent("other.ready", "t", item.Item{ID: "o-1"})}
	sources := query.SourceSet{
		{Name: "decide-source", Query: &fakeQuery{Meta: query.Meta{EmitTypes: []string{"decide.ready"}}, events: decideEvts}},
		{Name: "other-source", Query: &fakeQuery{Meta: query.Meta{EmitTypes: []string{"other.ready"}}, events: otherEvts}},
	}
	o := newOrch(cfg, sources)
	o.Cfg.Requirements = cfg.Requirements
	o.Reg = roles.RoleSet{
		{Name: "issue-decider", Enabled: true, Binds: []string{"decide.ready"}},
		{Name: "other", Enabled: true, Binds: []string{"other.ready"}},
	}
	o.Bindings = core.NewBindings(o.Reg.DeclaredBindTypes()...)
	obs := &pauseRecorder{}
	o.SourceFailureObserver = obs

	cur := &stubLevels{cur: map[string]string{"cpu": "TIGHT"}}
	q, err := eventqueue.New(eventqueue.NewMemStore(), eventqueue.WithLevelSource(cur.snapshot),
		eventqueue.WithRegistry(levels.Registry{"cpu": {Levels: cpuScale, Unknown: "PLENTY"}}))
	if err != nil {
		t.Fatal(err)
	}
	o.RegisterLevels(q)

	rpt, err := o.ProduceTick(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if rpt.Blocked["decide-source"] != "cpu" {
		t.Fatalf("Blocked = %v, want decide-source blocked by cpu at TIGHT", rpt.Blocked)
	}
	if _, polled := rpt.LastTick["decide-source"]; polled {
		t.Error("a source blocked by cpu must not be polled (LastTick set)")
	}
	if _, polled := o.LastTick()["decide-source"]; polled {
		t.Error("the orchestrator's LastTick for a blocked source must stay unchanged")
	}
	if !equalStringSets(obs.paused, []string{"decide-source"}) {
		t.Errorf("paused = %v, want [decide-source]", obs.paused)
	}
	if _, polled := rpt.LastTick["other-source"]; !polled {
		t.Errorf("other-source has no requirement and must still be polled; Blocked=%v", rpt.Blocked)
	}

	obs.reset()
	cur.cur["cpu"] = "PLENTY"
	rpt, err = o.ProduceTick(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if _, polled := rpt.LastTick["decide-source"]; !polled || len(rpt.Blocked) != 0 {
		t.Fatalf("at PLENTY decide-source must be polled; LastTick=%v Blocked=%v", rpt.LastTick, rpt.Blocked)
	}
	if len(obs.paused) != 0 {
		t.Errorf("paused = %v, want none at PLENTY", obs.paused)
	}
	if !equalStringSets(obs.succeeded, []string{"decide-source"}) && !equalStringSets(obs.succeeded, []string{"other-source", "decide-source"}) {
		t.Errorf("succeeded = %v, want decide-source polled", obs.succeeded)
	}
}

func equalStringSets(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	m := map[string]int{}
	for _, s := range got {
		m[s]++
	}
	for _, s := range want {
		m[s]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return true
}
