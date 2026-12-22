package settle_test

import (
	"errors"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// Moved from the real harness to the fake world: with removal disabled, Remove
// refuses before it reads the store or the file system, and a Tick never starts
// the removal pass, so the Settler runs with no Store and no Copier.

func TestRemovalOffByDefaultAndTickNeverRemoves(t *testing.T) {
	e := newFakeEnv(t, 48*time.Hour, orderOffset, nil)
	e.tick(t) // settles the Conversation
	if _, err := e.sett.Remove(settle.RemoveOptions{Sessions: []string{orderSess}}); !errors.Is(err, settle.ErrRemovalDisabled) {
		t.Fatalf("Remove with removal disabled: %v", err)
	}
	e.tick(t)
	row, ok, err := e.world.Stage(orderSess)
	if err != nil || !ok || row.Stage != settle.StageSettled {
		t.Fatalf("stage %+v (ok %v, err %v), want settled and untouched", row, ok, err)
	}
}
