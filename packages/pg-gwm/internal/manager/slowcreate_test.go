package manager

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// slowCreateProv advances the fixed test clock by took inside Create and
// optionally fails it.
type slowCreateProv struct {
	provision.Provisioner
	e    *env
	took time.Duration
	err  error
}

func (s slowCreateProv) Create(ctx context.Context, dir string, b provision.BranchSpec, reason string) error {
	if s.err == nil {
		if err := s.Provisioner.Create(ctx, dir, b, reason); err != nil {
			return err
		}
	}
	s.e.now = s.e.now.Add(s.took)
	return s.err
}

func leasePhases(t *testing.T, e *env) map[string]int64 {
	t.Helper()
	snap, err := e.m.Counters.Read()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, rc := range snap.Repos {
		for phase, h := range rc.LeasePhases {
			out[phase] = h.Count
		}
	}
	return out
}

// A creation slower than the threshold logs a create-slow event carrying
// fsmonitor_disabled; one below it logs none. The lease-phase counters are
// the same either way.
func TestSlowCreateLogsFSMonitorDisabled(t *testing.T) {
	var phases []map[string]int64
	for _, took := range []time.Duration{5 * time.Second, 45 * time.Second} {
		e := newFakeEnv(t)
		e.m.SlowCreateAfter = 30 * time.Second
		e.m.Prov = slowCreateProv{Provisioner: e.m.Prov, e: e, took: took}
		e.mustLease(LeaseRequest{Name: "n", Detach: true})
		events := e.events()
		slow := strings.Contains(events, `"kind":"create-slow"`)
		if want := took > 30*time.Second; slow != want {
			t.Errorf("took %v: create-slow logged = %v, want %v\n%s", took, slow, want, events)
		}
		if slow && !strings.Contains(events, `"fsmonitor_disabled":true`) {
			t.Errorf("the event lacks fsmonitor_disabled:\n%s", events)
		}
		phases = append(phases, leasePhases(t, e))
	}
	if !reflect.DeepEqual(phases[0], phases[1]) {
		t.Errorf("lease phases differ between a fast and a slow create: %v vs %v", phases[0], phases[1])
	}
}

// A create that fails at its bound takes the existing failure path: the
// worktree is marked broken, and a slow failure is logged too.
func TestCreateTimeoutTakesFailPath(t *testing.T) {
	e := newFakeEnv(t)
	e.m.SlowCreateAfter = time.Second
	e.m.Prov = slowCreateProv{Provisioner: e.m.Prov, e: e, took: time.Minute, err: gitrun.ErrTimedOut}
	if _, err := e.lease(LeaseRequest{Name: "n", Detach: true}); err == nil {
		t.Fatal("lease succeeded although the create timed out")
	}
	got := e.state().Worktrees
	if len(got) != 1 || got[0].Status != state.Broken {
		t.Fatalf("state = %+v, want one broken worktree", got)
	}
	ev := e.events()
	for _, want := range []string{`"kind":"broken"`, `"kind":"create-slow"`, `"outcome":"error"`} {
		if !strings.Contains(ev, want) {
			t.Errorf("events lack %s:\n%s", want, ev)
		}
	}
}

// stopRecorder records StopFSMonitor and Remove in order.
type stopRecorder struct {
	provision.Provisioner
	calls *[]string
}

func (s stopRecorder) StopFSMonitor(ctx context.Context, dir string) error {
	*s.calls = append(*s.calls, "stop "+dir)
	return s.Provisioner.StopFSMonitor(ctx, dir)
}

func (s stopRecorder) Remove(ctx context.Context, dir string) error {
	*s.calls = append(*s.calls, "remove "+dir)
	return s.Provisioner.Remove(ctx, dir)
}

// Every removal path (a reap and a reclaim) stops the worktree's daemon
// before the removal.
func TestRemovalPathsStopFSMonitorFirst(t *testing.T) {
	e := newFakeEnv(t)
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	var calls []string
	e.m.Prov = stopRecorder{Provisioner: e.m.Prov, calls: &calls}
	e.breakAll()
	e.mustReap(ReapOptions{Deadline: time.Now().Add(time.Minute)})
	want := []string{"stop " + a.WorktreePath, "remove " + a.WorktreePath}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("reap removal calls = %v, want %v", calls, want)
	}
}
