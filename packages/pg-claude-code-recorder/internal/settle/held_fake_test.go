package settle_test

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// Moved from the real harness to the fake world: Held reads the stage rows
// through the StageBook alone, so a held row written through the book is all
// the test needs.
func TestHeldListsStableColumnsAndRemedy(t *testing.T) {
	e := newFakeEnv(t, 48*time.Hour, orderOffset, nil)
	since := e.clk.Now()
	if err := e.world.CommitHeld(context.Background(), orderSess, since, settle.ReasonCopyTail, []settle.Failure{{
		File: 1, Path: "projects/example-project/x.jsonl", Reason: "copy_tail_mismatch", Detail: "tail hash differs",
	}}); err != nil {
		t.Fatal(err)
	}
	rows, err := e.sett.Held()
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %+v", err, rows)
	}
	if rows[0].Reason != settle.ReasonCopyTail || rows[0].Remedy == "" || rows[0].Files != 1 {
		t.Fatalf("%+v", rows[0])
	}
	if rows[0].Detail != "projects/example-project/x.jsonl: tail hash differs" || !rows[0].Since.Equal(since) {
		t.Fatalf("detail or since: %+v", rows[0])
	}
	for _, r := range settle.Reasons {
		if settle.Remedies[r] == "" {
			t.Errorf("reason %s has no remedy line", r)
		}
	}
}
