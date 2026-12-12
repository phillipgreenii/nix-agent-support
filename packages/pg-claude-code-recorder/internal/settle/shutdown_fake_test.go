package settle_test

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// Moved from the real harness to the fake world: the Tick reads and writes
// only through the ports, so the Settler runs with no Store.

// A cancelled root context stops a Tick before its first Conversation; the same
// Tick with a live context settles it.
func TestTickStopsBetweenConversationsWhenContextDone(t *testing.T) {
	stage := func(e *fakeEnv) string {
		t.Helper()
		row, ok, err := e.world.Stage(orderSess)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return "none" // no stage row was written
		}
		return row.Stage
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e := newFakeEnv(t, 48*time.Hour, orderOffset, func(c *settle.Config) { c.Ctx = ctx })
	e.tick(t)
	if got := stage(e); got == settle.StageSettled {
		t.Fatalf("a Tick under a cancelled context still evaluated the Conversation (stage %s)", got)
	}
	e = newFakeEnv(t, 48*time.Hour, orderOffset, func(c *settle.Config) { c.Ctx = context.Background() })
	e.tick(t)
	if got := stage(e); got != settle.StageSettled {
		t.Fatalf("stage = %s after an uncancelled Tick, want settled", got)
	}
}
