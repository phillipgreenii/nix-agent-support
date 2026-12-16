package orchestrator

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/config"
	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/event"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/item"
	"github.com/phillipgreenii/pg-router/internal/levels"
	"github.com/phillipgreenii/pg-router/internal/roles"
)

// The flox resource is a two-level credential-like scale whose unknown value is
// the WORST level (flox-sensor answers UNAVAILABLE for any failure, and a dead or
// absent sensor reads the unknown value), so a role that requires it is never
// started while flox is broken or unmeasured.
func floxRegistry() levels.Registry {
	return levels.Registry{"flox_zr": {Levels: []string{"AVAILABLE", "UNAVAILABLE"}, Unknown: "UNAVAILABLE"}}
}

func requireFloxAvailable() config.Compiled {
	return config.Compiled{Requirement: levels.Requirement{Clauses: []levels.Clause{
		{Text: "flox_zr >= AVAILABLE", Resource: "flox_zr", Allowed: []string{"AVAILABLE"}},
	}}}
}

// A role that requires the flox resource is not offered an event while the
// resource reads UNAVAILABLE (the event waits in the queue, not re-offered on
// every poll), a role with no requirement still runs, and the queued event is
// delivered as soon as the resource reads AVAILABLE again.
func TestDispatch_floxUnavailableHoldsTheRoleUntilAvailable(t *testing.T) {
	src := &stubLevels{cur: map[string]string{"flox_zr": "UNAVAILABLE"}}
	feedbackEvts := []event.Event{event.NewItemEvent("feedback.ready", "t", item.Item{ID: "zr-f"})}
	workerEvts := []event.Event{event.NewItemEvent("work.ready", "t", item.Item{ID: "zr-w"})}
	cfg := fastCfg(t)
	cfg.Requirements = map[string]config.Compiled{"feedback": requireFloxAvailable()}
	o := newOrch(cfg, testQuerySet(feedbackEvts, workerEvts))
	o.Cfg.Requirements = cfg.Requirements
	o.Reg = roles.RoleSet{
		{Name: "feedback", Enabled: true, Binds: []string{"feedback.ready"}},
		{Name: "worker", Enabled: true, Binds: []string{"work.ready"}},
	}
	o.Bindings = core.NewBindings(o.Reg.DeclaredBindTypes()...)
	q, err := eventqueue.New(eventqueue.NewMemStore(), eventqueue.WithLevelSource(src.snapshot), eventqueue.WithRegistry(floxRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range o.Reg {
		q.Register(o.NewListener(context.Background(), r))
	}
	o.RegisterLevels(q)
	handler := o.Handler.(*fakeHandler)

	exp := time.Now().Add(time.Hour)
	for _, e := range []eventqueue.Event{
		{ID: "f1", Type: "feedback.ready", Payload: map[string]any{"id": "zr-f"}, ExpiresAt: exp},
		{ID: "w1", Type: "work.ready", Payload: map[string]any{"id": "zr-w"}, ExpiresAt: exp},
	} {
		if _, err := q.Enqueue(e); err != nil {
			t.Fatal(err)
		}
	}

	// UNAVAILABLE: held, and still held on every further dispatch pass.
	for pass := 0; pass < 3; pass++ {
		q.Dispatch()
		if got := dispatchedRoles(handler); !slices.Equal(got, []string{"worker"}) {
			t.Fatalf("pass %d: dispatched to %v, want only the unconstrained worker while flox is UNAVAILABLE", pass, got)
		}
	}

	// AVAILABLE: the held role resumes without a restart.
	src.cur["flox_zr"] = "AVAILABLE"
	q.Dispatch()
	if got := dispatchedRoles(handler); !slices.Equal(got, []string{"feedback", "worker"}) {
		t.Fatalf("after flox read AVAILABLE dispatched to %v, want the queued feedback event delivered too", got)
	}

	// UNAVAILABLE again: a new event for the role is held again.
	src.cur["flox_zr"] = "UNAVAILABLE"
	if _, err := q.Enqueue(eventqueue.Event{ID: "f2", Type: "feedback.ready", Payload: map[string]any{"id": "zr-f2"}, ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	q.Dispatch()
	if got := dispatchedRoles(handler); !slices.Equal(got, []string{"feedback", "worker"}) {
		t.Fatalf("a second event dispatched to %v while flox is UNAVAILABLE again, want no new delivery", got)
	}
}
