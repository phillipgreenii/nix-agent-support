package settle_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store/countdriver"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit/storetpl"
)

var csDriverSeq int

type csEnv struct {
	t   *testing.T
	st  *store.Store
	s   *settle.Settler
	cnt *countdriver.Counter
	n   int
}

func newCSEnv(t *testing.T) *csEnv {
	t.Helper()
	csDriverSeq++
	name := fmt.Sprintf("settle-changed-since-ext-%d", csDriverSeq)
	cnt := countdriver.Register(name)
	opt := store.Options{DriverName: name, NoCloseStats: true}
	dir := t.TempDir()
	storetpl.Prepare(t, dir, opt)
	st, err := store.Open(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &csEnv{t: t, st: st, s: settle.New(settle.Config{Store: st}), cnt: cnt}
}

func (e *csEnv) appendFile(gen int, off int64) store.File {
	e.t.Helper()
	id := e.st.NewFileID()
	e.n++
	recs := []*store.Rec{
		{T: store.TFile, At: 10, File: id, Source: "claude-transcript", Mode: "append", Dev: 1, Ino: uint64(e.n), Birth: 3},
		{T: store.TPath, At: 10, File: id, Path: fmt.Sprintf("/c/projects/p/f%d.jsonl", e.n)},
	}
	for g := 1; g <= gen; g++ {
		recs = append(recs, &store.Rec{T: store.TGen, At: 11, File: id, Gen: g, Method: "bytes", Reason: "first"})
	}
	if off > 0 {
		recs = append(recs, &store.Rec{T: store.TCommit, At: 12, File: id, Gen: gen, From: 0, To: off, Size: off, Tail: 1, TailLen: 1})
	}
	if err := e.st.Commit(recs...); err != nil {
		e.t.Fatal(err)
	}
	return store.File{ID: id, Mode: "append", CurGen: gen, LastSize: off}
}

func (e *csEnv) settle(session string, files ...store.ManifestFile) {
	e.t.Helper()
	m, _ := json.Marshal(store.Manifest{Session: session, Method: "bytes", Files: files})
	val, _ := json.Marshal(store.SettleRec{Manifest: m})
	if err := e.st.Commit(&store.Rec{T: store.TSettle, At: 20, Session: session, Method: "bytes", Val: string(val)}); err != nil {
		e.t.Fatal(err)
	}
}

func mf(f store.File, gen int, size int64) store.ManifestFile {
	return store.ManifestFile{File: f.ID, Mode: f.Mode, Gen: gen, Size: size}
}

func dropTable(t *testing.T, st *store.Store, table string) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(st.Dir(), store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(context.Background(), `DROP TABLE `+table); err != nil {
		t.Fatal(err)
	}
}

// A store whose generations table cannot be read (SettledOf still works): the
// old code returned false before comparing anything; per-file reads may report
// a mismatch found before the failing read. That ordering difference is
// accepted; with no earlier mismatch both return false.
func TestChangedSinceSettleStoreErrorOrderingDifference(t *testing.T) {
	build := func(t *testing.T, firstMismatch bool) (*csEnv, []store.File) {
		e := newCSEnv(t)
		a := e.appendFile(1, 10)
		b := e.appendFile(1, 10)
		first := mf(a, 1, 10)
		if firstMismatch {
			first.Gen = 7
		}
		e.settle("s", first, mf(b, 1, 10))
		dropTable(t, e.st, "generations")
		return e, []store.File{a, b}
	}
	t.Run("no earlier mismatch: false", func(t *testing.T) {
		e, files := build(t, false)
		if got := e.s.ChangedSinceSettle("s", files); got {
			t.Fatalf("got %v, want false", got)
		}
	})
	t.Run("earlier mismatch: true", func(t *testing.T) {
		e, files := build(t, true)
		if got := e.s.ChangedSinceSettle("s", files); !got {
			t.Fatalf("got %v, want true", got)
		}
	})
}

func TestChangedSinceSettleSnapshotFilesReadNoGeneration(t *testing.T) {
	e := newCSEnv(t)
	e.settle("s", store.ManifestFile{File: 9001, Mode: "snapshot", Gen: 1, Size: 7})
	files := []store.File{{ID: 9001, Mode: "snapshot", CurGen: 1, LastSize: 7}}
	e.cnt.Reset()
	if e.s.ChangedSinceSettle("s", files) {
		t.Fatal("changed")
	}
	if q := e.cnt.Queries(); q != 1 {
		t.Fatalf("queries = %d, want 1 (the settled read only)", q)
	}
}
