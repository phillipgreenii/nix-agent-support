package parser_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit"
)

// bulkCorpus adds files copies of the transcript fixture, each its own session,
// and returns the kit (journal only; nothing parsed yet).
func bulkCorpus(t *testing.T, files int) *testkit.Kit {
	t.Helper()
	k := testkit.New(t)
	for i := 0; i < files; i++ {
		name := fmt.Sprintf("example-session-%d.jsonl", i)
		body := strings.ReplaceAll(transcriptFixture, "example-session-1", fmt.Sprintf("example-session-%d", i))
		k.Add("example-proj", name, body)
	}
	return k
}

// A bulk rebuild fills the per-key aggregate, equal to the GROUP BY over its rows.
func TestBulkRebuildFillsUnknownKeysTotal(t *testing.T) {
	bulk := bulkCorpus(t, 5)
	bulk.StoreOptions = store.Options{Rebuild: true, BulkRebuild: true, BulkRecords: 100}
	bulk.Reopen()
	bulk.Parse()
	if err := bulk.Store.FinishRebuild(); err != nil {
		t.Fatal(err)
	}
	if got := requireSummaryMatchesGroupBy(t, bulk); len(got) == 0 {
		t.Fatal("the fixture has no unknown keys, so the aggregate is untested")
	}
}
