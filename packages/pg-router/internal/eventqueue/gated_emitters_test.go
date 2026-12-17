package eventqueue

import (
	"testing"

	"github.com/phillipgreenii/pg-router/internal/levels"
)

// GatedEmitters names every emitter whose enabled consumers are ALL held by
// level requirements, with the failing clauses of the consumer closest to
// admitting (the same attribution BlockedRequirements uses), and records no
// transition and fires no observer hook.
func TestGatedEmitters(t *testing.T) {
	q, src, obs := newLevelQueue(t, NewMemStore(), newClock())
	netUp := levels.Requirement{Clauses: []levels.Clause{{Index: 0, Resource: "net", Text: "net >= UP", Allowed: []string{"UP"}}}}
	q.RegisterEmitter("src", []levels.Consumer{{Req: reqDiskOK(), Enabled: true}, {Req: netUp, Enabled: true}})
	q.RegisterEmitter("off", []levels.Consumer{{Req: reqDiskOK(), Enabled: false}})
	q.RegisterEmitter("free", []levels.Consumer{{Req: reqDiskOK(), Enabled: true}})

	if got := q.GatedEmitters(); len(got) != 0 {
		t.Fatalf("everything admitted: got %+v", got)
	}

	// One consumer of src can still run (net is unknown, which is best), so it
	// is not gated; "free" is.
	src.set("disk", "CRITICAL")
	got := q.GatedEmitters()
	if len(got) != 1 || got[0].Emitter != "free" || len(got[0].Result.Failing) != 1 || got[0].Result.Failing[0].Resource != "disk" {
		t.Fatalf("only free is gated by disk: got %+v", got)
	}

	// Both consumers of src are now held: the closer one (net, 1 step against
	// disk's 2) names the failing clause. The disabled emitter is never gated.
	src.set("net", "DOWN")
	got = q.GatedEmitters()
	if len(got) != 2 || got[0].Emitter != "free" || got[1].Emitter != "src" {
		t.Fatalf("want free then src (name order), got %+v", got)
	}
	f := got[1].Result.Failing
	if len(f) != 1 || f[0].Resource != "net" || f[0].ClauseText != "net >= UP" || f[0].Level != "DOWN" {
		t.Fatalf("src failing = %+v, want the net clause at DOWN", f)
	}
	if len(obs.blocked) != 0 || len(obs.paused) != 0 {
		t.Fatalf("a read-only evaluation fired hooks: blocked=%v paused=%v", obs.blocked, obs.paused)
	}
}

func TestGatedEmitters_NoLevelSource(t *testing.T) {
	q, err := New(NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	q.RegisterEmitter("e", []levels.Consumer{{Req: reqDiskOK(), Enabled: true}})
	if got := q.GatedEmitters(); got != nil {
		t.Fatalf("no level source gates nothing, got %+v", got)
	}
}
