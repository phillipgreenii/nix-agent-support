package settle

import (
	"context"
	"testing"
	"time"
)

func (e *env) cancelled() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.sett.cfg.Ctx = ctx
}

func (e *env) running() { e.sett.cfg.Ctx = context.Background() }

// Removal checks the context between candidates: a cancelled one removes
// nothing and leaves the original file, and the next pass removes it.
func TestRemoveStopsBetweenCandidatesWhenContextDone(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(3, removeAge+24*time.Hour)
	e.cancelled()
	rep, err := e.sett.Remove(RemoveOptions{Sessions: []string{sess}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Removed) != 0 || !e.exists(e.transcript()) {
		t.Fatalf("removal ran under a cancelled context: %+v", rep)
	}
	e.running()
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		t.Fatalf("the next pass removed %v, want the Conversation", rep.Removed)
	}
}

// DoctorTick starts no cycle and runs no slice once the context is done.
func TestDoctorTickStopsWhenContextDone(t *testing.T) {
	e := rollEnv(t, 1)
	e.many(5)
	e.cancelled()
	e.tickDoctor()
	if e.sett.loadCursor().Active {
		t.Fatal("DoctorTick opened a cycle under a cancelled context")
	}
	e.running()
	e.tickDoctor()
	if !e.sett.loadCursor().Active {
		t.Fatal("DoctorTick did not open a cycle under a live context (test premise)")
	}
}
