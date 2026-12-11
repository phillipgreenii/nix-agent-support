package settletest

import (
	"context"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

func TestArchiveRecorderLogsEachCallAndReturnsTheCannedCommit(t *testing.T) {
	canned := settle.SettledCommit{Session: "s1", Method: "clone", Manifest: []byte("12345")}
	a := &ArchiveRecorder{Log: &EffectLog{}, Commit: canned}
	ctx := context.Background()
	got, err := a.WriteArchive(ctx, settle.ConvFiles{Session: "s1", Files: []settle.FileRow{{ID: 1}, {ID: 2}}}, settle.Clone)
	if err != nil || !reflect.DeepEqual(got, canned) {
		t.Fatalf("WriteArchive = %+v, %v", got, err)
	}
	_ = a.NewGeneration(settle.FileRow{ID: 7}, "full_hash_mismatch")
	_ = a.ReplaceCopy(settle.FileRow{ID: 7}, 2, "/t/x.tmp")
	_ = a.WriteCloneManifest(ctx, got)
	want := []Call{
		{Port: "ArchiveWriter", Method: "WriteArchive", Session: "s1", Detail: "mode=clone files=2"},
		{Port: "ArchiveWriter", Method: "NewGeneration", Detail: "file=7 reason=full_hash_mismatch"},
		{Port: "ArchiveWriter", Method: "ReplaceCopy", Detail: "file=7 gen=2 tmp=/t/x.tmp"},
		{Port: "ArchiveWriter", Method: "WriteCloneManifest", Session: "s1", Detail: "manifest_bytes=5"},
	}
	if g := a.Log.Snapshot(); !reflect.DeepEqual(g, want) {
		t.Fatalf("log = %+v\nwant %+v", g, want)
	}
}

func TestRemoverRecorderLogsCoveredInCallOrderWithDuplicates(t *testing.T) {
	r := &RemoverRecorder{Log: &EffectLog{}}
	if err := r.RemoveCopies(context.Background(), []settle.FileGen{{File: 3, Gen: 1}, {File: 3, Gen: 1}, {File: 4, Gen: 2}}); err != nil {
		t.Fatal(err)
	}
	_ = r.RemoveCopies(context.Background(), nil)
	want := []Call{
		{Port: "CopyRemover", Method: "RemoveCopies", Detail: "covered=3:1,3:1,4:2"},
		{Port: "CopyRemover", Method: "RemoveCopies", Detail: "covered="},
	}
	if g := r.Log.Snapshot(); !reflect.DeepEqual(g, want) {
		t.Fatalf("log = %+v\nwant %+v", g, want)
	}
}
