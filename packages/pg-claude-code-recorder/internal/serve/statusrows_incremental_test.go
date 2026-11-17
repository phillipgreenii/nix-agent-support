package serve

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

func smallChunks(t *testing.T, n int) {
	t.Helper()
	old := fileChunk
	fileChunk = n
	t.Cleanup(func() { fileChunk = old })
}

func flatten(v fileView) []store.File {
	var out []store.File
	for f := range v.All() {
		out = append(out, f)
	}
	return out
}

// viewNow reads the published rows the way the status loop does.
func viewNow(t *testing.T, d *Daemon) fileView {
	t.Helper()
	var v fileView
	err := d.st.ReadTxCtx(context.Background(), func(rd *store.Reader) (err error) {
		v, _, err = d.statusRows(context.Background(), rd)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func checkAgainstFresh(t *testing.T, d *Daemon, label string) {
	t.Helper()
	got := flatten(viewNow(t, d))
	want, err := d.st.AllFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || (len(got) > 0 && !reflect.DeepEqual(got, want)) {
		t.Fatalf("%s: cache has %d rows, a fresh AllFiles %d; first difference %s", label, len(got), len(want), firstDiff(got, want))
	}
}

func firstDiff(a, b []store.File) string {
	for i := 0; i < len(a) && i < len(b); i++ {
		if !reflect.DeepEqual(a[i], b[i]) {
			return fmt.Sprintf("row %d: %+v vs %+v", i, a[i], b[i])
		}
	}
	return "in length"
}

// A change committed between the tracker's Take and the read transaction leaves
// no stale row: the Take that precedes the snapshot never clears an id the
// snapshot cannot see, so the next Take reports the new commit and the next
// refresh reads it.
func TestStatusRowsCommitBetweenTakeAndReadLeavesNoStaleRow(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	commitFixture(t, d, filepath.Join(e.claude, "projects", "example-proj"), 5)
	checkAgainstFresh(t, d, "warm")
	commit := func(file, size int64) {
		t.Helper()
		if err := d.st.Commit(&store.Rec{T: store.TCommit, At: 50 + size, File: file, Gen: 1, From: 0, To: size, Size: size}); err != nil {
			t.Fatal(err)
		}
	}
	commit(200001, 111)
	fired := 0
	d.afterTake = func() {
		if fired++; fired == 1 {
			commit(200002, 222) // after Take: this id is reported by the NEXT Take
		}
	}
	_ = viewNow(t, d) // reads 200001 only: 200002 is dirty again for the next Take
	if fired == 0 {
		t.Fatal("the hook never ran")
	}
	d.afterTake = nil
	checkAgainstFresh(t, d, "next refresh")
	for f := range viewNow(t, d).All() {
		if f.ID == 200002 && f.LastSize != 222 {
			t.Fatalf("file 200002 holds size %d, want 222", f.LastSize)
		}
	}
}

// Rows arriving out of id order keep the view id-ascending, so Worst still
// picks the first maximum in id order.
func TestFileViewKeepsIDOrderForOutOfOrderArrival(t *testing.T) {
	smallChunks(t, 3)
	mk := func(ids ...int64) []store.File {
		out := make([]store.File, len(ids))
		for i, id := range ids {
			out[i] = store.File{ID: id}
		}
		return out
	}
	v := fileView{}.with(mk(50, 60, 70))
	v = v.with(mk(10, 20, 55, 65, 80, 90)) // below, between and above
	v = v.with(mk(5, 55, 95))              // replaces 55, new ids at both ends
	var got []int64
	for f := range v.All() {
		got = append(got, f.ID)
	}
	want := []int64{5, 10, 20, 50, 55, 60, 65, 70, 80, 90, 95}
	if !reflect.DeepEqual(got, want) || v.Len() != len(want) || v.maxID() != 95 {
		t.Fatalf("ids %v len %d max %d, want %v", got, v.Len(), v.maxID(), want)
	}
	for _, c := range v.chunks {
		if len(c) == 0 || len(c) > fileChunk {
			t.Fatalf("chunk of %d rows", len(c))
		}
	}

	// Worst through the daemon: two files with the same copy lag, ids arriving
	// high first; the lower id wins.
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	dir := filepath.Join(e.claude, "projects", "example-proj")
	for _, id := range []int64{700002, 700001} {
		p := filepath.Join(dir, strconv.FormatInt(id, 10)+".jsonl")
		if err := os.WriteFile(p, make([]byte, 50), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := d.st.Commit(
			&store.Rec{T: store.TFile, At: 1, File: id, Source: "transcript", Mode: "append", Size: 50},
			&store.Rec{T: store.TPath, At: 1, File: id, Path: p},
			&store.Rec{T: store.TGen, At: 1, File: id, Gen: 1},
		); err != nil {
			t.Fatal(err)
		}
	}
	cov, err := d.computeCoverageMode("summary", false, statAll)
	if err != nil {
		t.Fatal(err)
	}
	if cov.Worst == nil || cov.Worst.FileID != 700001 {
		t.Fatalf("worst %+v, want file 700001 (the first maximum in id order)", cov.Worst)
	}
	checkAgainstFresh(t, d, "after the two inserts")
}

// A failed read leaves the cache invalid, and the next refresh starts over.
func TestStatusRowsFailedReadInvalidatesTheCache(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	commitFixture(t, d, filepath.Join(e.claude, "projects", "example-proj"), 5)
	checkAgainstFresh(t, d, "warm")
	if err := d.st.Commit(&store.Rec{T: store.TState, At: 9, File: 200003, State: "copy_mismatch"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.rowsMu.Lock()
	err := d.syncFileRows(ctx)
	ok := d.rowsOK
	d.rowsMu.Unlock()
	if err == nil || ok {
		t.Fatalf("a cancelled read returned %v with the cache valid=%v, want an error and an invalid cache", err, ok)
	}
	checkAgainstFresh(t, d, "after the failed read")
}
