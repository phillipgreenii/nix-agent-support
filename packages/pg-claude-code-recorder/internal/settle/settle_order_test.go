package settle_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
)

// The shell effect-log order tests. Each builds the Settler over the fake
// world with no Store, no Copier and no Parser: every port is a settletest fake
// or recorder, and the test touches no real store, copier, parser or file.

const orderSess = "0a1b2c3d-0000-4000-8000-000000000001"

var orderT0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

const (
	orderFile   = int64(1)
	orderGen    = 1
	orderOffset = int64(312)
)

// orderEnv is a held session of one transcript, ready for a forced re-check,
// with every port of the Settler a settletest recorder.
type orderEnv struct {
	sett    *settle.Settler
	log     *settletest.EffectLog
	file    int64
	offset  int64
	archive *settletest.ArchiveRecorder
}

func newOrderEnv(t *testing.T, cloneMode bool) *orderEnv {
	t.Helper()
	orig := "/example/claude/projects/example-project/" + orderSess + ".jsonl"
	old := orderT0.Add(-48 * time.Hour)
	clk := clock.NewFake(orderT0)

	world := settletest.NewFakeWorld()
	world.PlaceFile(orderSess, settle.FileRow{ID: orderFile, Source: "claude-transcript", Mode: "append", LastSize: orderOffset, State: "ok", Paths: []string{orig}})
	world.PutGeneration(settle.GenRow{File: orderFile, Gen: orderGen, Method: "bytes", Reason: "first", CopyOffset: orderOffset, ParseOffset: orderOffset, TailHash: 1, TailLen: 8})
	// The session is held since after the file's last write, so a forced
	// re-check settles it and clears the hold first. The seeding is not part of
	// the order under test.
	if err := world.CommitHeld(context.Background(), orderSess, orderT0.Add(-time.Hour), "example", nil); err != nil {
		t.Fatal(err)
	}
	world.Log.Calls = nil

	log := world.Log
	archive := &settletest.ArchiveRecorder{Log: log, Commit: settle.SettledCommit{
		Session: orderSess, At: orderT0, Method: "bytes", Manifest: []byte("{}"),
		Ranges: []settle.RangeRec{{File: orderFile, Gen: orderGen, From: 0, To: orderOffset, Seg: "000001.seg"}},
	}}
	if cloneMode {
		archive.Commit.Method = "clone"
		archive.Commit.Ranges = nil
		archive.Commit.Clones = map[settle.FileGen]string{{File: orderFile, Gen: orderGen}: "clone.tmp"}
	}
	sett := settle.New(settle.Config{
		Clock: clk, Obs: obs.New(nil), ClaudeDir: "/example/claude", CloneMode: cloneMode,
		After: 24 * time.Hour, Recheck: time.Hour, MaxLineBytes: 1 << 20,
		Live:          func() (map[string]bool, error) { return map[string]bool{}, nil },
		Book:          world,
		Files:         world,
		Quiet:         &settletest.QuietRecorder{Log: log, NewestAt: old, Size: orderOffset, SizeOK: true, Tail: true},
		ArchiveWriter: archive,
		CopyRemover:   &settletest.RemoverRecorder{Log: log},
	})
	return &orderEnv{sett: sett, log: log, file: orderFile, offset: orderOffset, archive: archive}
}

func (e *orderEnv) settle(t *testing.T) settle.Outcome {
	t.Helper()
	out, err := e.sett.Recheck(orderSess)
	if err != nil {
		t.Fatal(err)
	}
	if out.Stage != settle.StageSettled || out.Skipped != "" {
		t.Fatalf("outcome = %+v, want settled", out)
	}
	return out
}

func orderAt(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func TestSettleShellOrder_Bytes(t *testing.T) {
	e := newOrderEnv(t, false)
	e.settle(t)
	f := fmt.Sprint(e.file)
	want := []settletest.Call{
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "OriginalSize", Detail: "file=" + f},
		{Port: "QuietFacts", Method: "TailMatches", Detail: fmt.Sprintf("file=%s offset=%d", f, e.offset)},
		{Port: "StageBook", Method: "ClearStage", Session: orderSess, Detail: "reason=check_passed durability=journal"},
		{Port: "ArchiveWriter", Method: "WriteArchive", Session: orderSess, Detail: "mode=bytes files=1"},
		{Port: "StageBook", Method: "CommitSettled", Session: orderSess, Detail: "at=" + orderAt(orderT0) + " method=bytes ranges=1 clones=0"},
		{Port: "CopyRemover", Method: "RemoveCopies", Detail: "covered=" + f + ":1"},
	}
	if got := e.log.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("effect log\n got: %v\nwant: %v", got, want)
	}
}

func TestSettleShellOrder_Clone(t *testing.T) {
	e := newOrderEnv(t, true)
	e.settle(t)
	f := fmt.Sprint(e.file)
	want := []settletest.Call{
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "OriginalSize", Detail: "file=" + f},
		{Port: "QuietFacts", Method: "TailMatches", Detail: fmt.Sprintf("file=%s offset=%d", f, e.offset)},
		{Port: "StageBook", Method: "ClearStage", Session: orderSess, Detail: "reason=check_passed durability=journal"},
		{Port: "ArchiveWriter", Method: "WriteArchive", Session: orderSess, Detail: "mode=clone files=1"},
		{Port: "ArchiveWriter", Method: "ReplaceCopy", Detail: "file=" + f + " gen=1 tmp=clone.tmp"},
		{Port: "ArchiveWriter", Method: "WriteCloneManifest", Session: orderSess, Detail: "manifest_bytes=2"},
		{Port: "StageBook", Method: "CommitSettled", Session: orderSess, Detail: "at=" + orderAt(orderT0) + " method=clone ranges=0 clones=1"},
	}
	if got := e.log.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("effect log\n got: %v\nwant: %v", got, want)
	}

	// A clone settle that the archive writer discards returns (false, nil) and
	// calls no port after WriteArchive.
	d := newOrderEnv(t, true)
	d.archive.Commit = settle.SettledCommit{Discarded: true}
	out, err := d.sett.Recheck(orderSess)
	if err != nil {
		t.Fatal(err)
	}
	if out.Skipped != "settle discarded" {
		t.Fatalf("outcome = %+v, want settle discarded", out)
	}
	calls := d.log.Snapshot()
	if last := calls[len(calls)-1]; last.Port != "ArchiveWriter" || last.Method != "WriteArchive" {
		t.Fatalf("last call = %v, want WriteArchive", last)
	}
}

// A Settler built with no Store, over the fake world, completes a Tick: the
// startup stage scan, the group build from AllFiles, the prefilter and the
// refresh all read the fake ledger.
func TestTickWithNoStoreReadsTheFakeLedger(t *testing.T) {
	e := newOrderEnv(t, false)
	if err := e.sett.Recover(); err != nil {
		t.Fatalf("Recover with no store = %v, want nil", err)
	}
	stats, err := e.sett.Tick()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Examined != 1 {
		t.Fatalf("Examined = %d, want 1 (the one session of the fake world)", stats.Examined)
	}
	counts, _, ok := e.sett.LastCounts()
	// The held session is due for its recheck, passes it over the fake reads and
	// settles through the recorders.
	if !ok || counts[settle.StageSettled] != 1 || stats.SettledNow != 1 {
		t.Fatalf("LastCounts = %v, %v, stats = %+v; want one session settled from the fake ledger", counts, ok, stats)
	}
	if got := e.log.Snapshot(); len(got) == 0 || got[len(got)-1].Method != "RemoveCopies" {
		t.Fatalf("effect log = %v, want a byte settle ending in RemoveCopies", got)
	}
}
