package settle_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
)

// The same contract suites run against the in-memory fake world.

func TestStageBookContract_Fake(t *testing.T) {
	settletest.RunStageBookContract(t, settletest.FakeFactory)
}

func TestFileDirectoryContract_Fake(t *testing.T) {
	settletest.RunFileDirectoryContract(t, settletest.FakeFactory)
}

// TestFakeEffectLogDetails pins the Session and Detail string of each of the
// eight StageBook writes, and that reads are not logged.
func TestFakeEffectLogDetails(t *testing.T) {
	w, _ := settletest.FakeFactory(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 9, 0, 0, 123456789, time.FixedZone("x", 3600))
	const ts = "2026-12-01T08:00:00.123456789Z"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	b := w.Book
	must(b.ClearStage(ctx, "s1", "released", at, settle.Journal))
	must(b.CommitHeld(ctx, "s1", at, "check_failed", []settle.Failure{{File: 1}, {File: 2}}))
	must(b.CommitExtracting(ctx, "s1", at, []byte("plan!")))
	must(b.CommitRemovalPending(ctx, "s1", at, []byte("pend"), settle.Full))
	must(b.CommitSettled(ctx, settle.SettledCommit{
		Session: "s2", At: at, Method: "clone",
		Ranges: []settle.RangeRec{{File: 1}, {File: 2}, {File: 3}},
		Clones: map[settle.FileGen]string{{File: 1}: "t"},
	}))
	must(b.CommitRemoved(ctx, settle.RemovedCommit{Session: "s3", At: at, PathCloses: []settle.PathClose{{File: 1, Path: "p"}}}))
	must(b.CommitTornReset(ctx, 7, 2, at))
	must(b.CommitTornFact(ctx, 7, 2, 100, 160, at))
	_, _, _ = b.Stage("s1")
	_, _ = w.Files.FilesOf("s1")

	want := []settletest.Call{
		{Port: "StageBook", Method: "ClearStage", Session: "s1", Detail: "reason=released durability=journal"},
		{Port: "StageBook", Method: "CommitHeld", Session: "s1", Detail: "since=" + ts + " reason=check_failed failures=2"},
		{Port: "StageBook", Method: "CommitExtracting", Session: "s1", Detail: "at=" + ts + " plan_bytes=5"},
		{Port: "StageBook", Method: "CommitRemovalPending", Session: "s1", Detail: "at=" + ts + " pending_bytes=4 durability=full"},
		{Port: "StageBook", Method: "CommitSettled", Session: "s2", Detail: "at=" + ts + " method=clone ranges=3 clones=1"},
		{Port: "StageBook", Method: "CommitRemoved", Session: "s3", Detail: "at=" + ts + " path_closes=1"},
		{Port: "StageBook", Method: "CommitTornReset", Session: "", Detail: "file=7 gen=2 at=" + ts},
		{Port: "StageBook", Method: "CommitTornFact", Session: "", Detail: "file=7 gen=2 from=100 to=160 at=" + ts},
	}
	if got := w.Log.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("effect log:\n got %+v\nwant %+v", got, want)
	}
}
