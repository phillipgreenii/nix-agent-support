package settle_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// countingBook wraps a StageBook, counting reads and optionally failing every
// generation read with genErr.
type countingBook struct {
	settle.StageBook
	settledReads, genReads int
	genErr                 error
}

func (b *countingBook) SettledOf(session string) (settle.SettledRow, bool, error) {
	b.settledReads++
	return b.StageBook.SettledOf(session)
}

func (b *countingBook) Generation(file int64, gen int) (settle.GenRow, error) {
	b.genReads++
	if b.genErr != nil {
		return settle.GenRow{}, b.genErr
	}
	return b.StageBook.Generation(file, gen)
}

func mf(f store.File, gen int, size int64) store.ManifestFile {
	return store.ManifestFile{File: f.ID, Mode: f.Mode, Gen: gen, Size: size}
}

// settledBook returns a fake book holding a settled row for session whose
// manifest names files.
func settledBook(t *testing.T, session string, files ...store.ManifestFile) *countingBook {
	t.Helper()
	w := settletest.NewFakeWorld()
	m, err := json.Marshal(store.Manifest{Session: session, Method: "bytes", Files: files})
	if err != nil {
		t.Fatal(err)
	}
	err = w.CommitSettled(context.Background(), settle.SettledCommit{Session: session, At: time.Unix(20, 0), Method: "bytes", Manifest: m})
	if err != nil {
		t.Fatal(err)
	}
	return &countingBook{StageBook: w}
}

// A book whose generation reads fail (SettledOf still works): the previous
// implementation read every generation up front and returned false before
// comparing anything (oracle answer: false in both cases); per-file reads may
// report a mismatch found before the failing read. That ordering difference is
// accepted; with no earlier mismatch the answer is false.
func TestChangedSinceSettleStoreErrorOrderingDifference(t *testing.T) {
	a := store.File{ID: 1, Mode: "append", CurGen: 1, LastSize: 10}
	b := store.File{ID: 2, Mode: "append", CurGen: 1, LastSize: 10}
	build := func(t *testing.T, firstMismatch bool) *countingBook {
		first := mf(a, 1, 10)
		if firstMismatch {
			first.Gen = 7 // differs from a.CurGen: found before any Generation read
		}
		bk := settledBook(t, "s", first, mf(b, 1, 10))
		bk.genErr = errors.New("generations unreadable")
		return bk
	}
	t.Run("no earlier mismatch: false", func(t *testing.T) {
		if got := settle.ChangedSinceSettleFrom(build(t, false), "s", []store.File{a, b}); got {
			t.Fatalf("got %v, want false", got)
		}
	})
	t.Run("earlier mismatch: true", func(t *testing.T) {
		if got := settle.ChangedSinceSettleFrom(build(t, true), "s", []store.File{a, b}); !got {
			t.Fatalf("got %v, want true", got)
		}
	})
}

func TestChangedSinceSettleSnapshotFilesReadNoGeneration(t *testing.T) {
	bk := settledBook(t, "s", store.ManifestFile{File: 9001, Mode: "snapshot", Gen: 1, Size: 7})
	files := []store.File{{ID: 9001, Mode: "snapshot", CurGen: 1, LastSize: 7}}
	if settle.ChangedSinceSettleFrom(bk, "s", files) {
		t.Fatal("changed")
	}
	if bk.settledReads != 1 || bk.genReads != 0 {
		t.Fatalf("settled reads = %d, generation reads = %d, want 1 and 0", bk.settledReads, bk.genReads)
	}
}
