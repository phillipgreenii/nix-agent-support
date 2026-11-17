package settle

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store/countdriver"
)

// oldChangedSinceSettle is the previous implementation, kept as the oracle: it
// reads every generation row of the whole store through AllGenerations.
func oldChangedSinceSettle(st *store.Store, c *conv) bool {
	sr, ok, err := st.SettledOf(c.session)
	if err != nil || !ok {
		return false
	}
	var m store.Manifest
	if json.Unmarshal(sr.Manifest, &m) != nil {
		return true
	}
	byID := map[int64]store.ManifestFile{}
	for _, f := range m.Files {
		byID[f.File] = f
	}
	gens, err := st.AllGenerations()
	if err != nil {
		return false
	}
	cur := map[[2]int64]int64{}
	for _, g := range gens {
		cur[[2]int64{g.File, int64(g.Gen)}] = g.CopyOffset
	}
	for _, f := range c.files {
		mf, ok := byID[f.ID]
		if !ok {
			return true
		}
		if f.Mode == "snapshot" {
			if f.CurGen != mf.Gen || f.LastSize != mf.Size {
				return true
			}
			continue
		}
		if f.CurGen != mf.Gen || cur[[2]int64{f.ID, int64(f.CurGen)}] != mf.Size {
			return true
		}
	}
	return false
}

type csEnv struct {
	t   *testing.T
	st  *store.Store
	s   *Settler
	cnt *countdriver.Counter
	n   int
}

var csDriverSeq int

func newCSEnv(t *testing.T) *csEnv {
	t.Helper()
	csDriverSeq++
	name := fmt.Sprintf("settle-changed-since-%d", csDriverSeq)
	cnt := countdriver.Register(name)
	st, err := openStore(t, t.TempDir(), store.Options{DriverName: name, NoCloseStats: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &csEnv{t: t, st: st, s: New(Config{Store: st}), cnt: cnt}
}

// appendFile commits an append-mode file with one generation (gen) whose copy
// offset is off, and returns its file row.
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
	e.settleRaw(session, m)
}

func (e *csEnv) settleRaw(session string, manifest []byte) {
	e.t.Helper()
	val, _ := json.Marshal(store.SettleRec{Manifest: manifest})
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
	build := func(t *testing.T, firstMismatch bool) (*csEnv, *conv) {
		e := newCSEnv(t)
		a := e.appendFile(1, 10)
		b := e.appendFile(1, 10)
		first := mf(a, 1, 10)
		if firstMismatch {
			first.Gen = 7 // differs from a.CurGen: found before any Generation read
		}
		e.settle("s", first, mf(b, 1, 10))
		dropTable(t, e.st, "generations")
		return e, &conv{session: "s", files: []store.File{a, b}}
	}
	t.Run("no earlier mismatch: both false", func(t *testing.T) {
		e, c := build(t, false)
		if old, got := oldChangedSinceSettle(e.st, c), e.s.changedSinceSettle(c); old || got {
			t.Fatalf("new %v, oracle %v", got, old)
		}
	})
	t.Run("earlier mismatch: old false, new true", func(t *testing.T) {
		e, c := build(t, true)
		if old, got := oldChangedSinceSettle(e.st, c), e.s.changedSinceSettle(c); old || !got {
			t.Fatalf("new %v, oracle %v, want new true and oracle false", got, old)
		}
	})
}

func TestChangedSinceSettleSnapshotFilesReadNoGeneration(t *testing.T) {
	e := newCSEnv(t)
	e.settle("s", store.ManifestFile{File: 9001, Mode: "snapshot", Gen: 1, Size: 7})
	c := &conv{session: "s", files: []store.File{{ID: 9001, Mode: "snapshot", CurGen: 1, LastSize: 7}}}
	e.cnt.Reset()
	if e.s.changedSinceSettle(c) {
		t.Fatal("changed")
	}
	if q := e.cnt.Queries(); q != 1 {
		t.Fatalf("queries = %d, want 1 (the settled read only)", q)
	}
}

// changedSinceSettle and the removal path MUST NOT read the whole generations
// table (AllGenerations stays in the store for its other callers).
func TestChangedSinceSettleRefreshAndRemoveNeverCallAllGenerations(t *testing.T) {
	calls := func(fn *ast.FuncDecl) bool {
		found := false
		ast.Inspect(fn, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "AllGenerations" {
					found = true
				}
			}
			return true
		})
		return found
	}
	fset := token.NewFileSet()
	seen := false
	for _, name := range []string{"settle.go", "remove.go"} {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if name == "settle.go" && fn.Name.Name == "changedSinceSettle" || fn.Name.Name == "refresh" {
				seen = true
			} else if name == "settle.go" {
				continue
			}
			if calls(fn) {
				t.Errorf("%s: %s calls AllGenerations", name, fn.Name.Name)
			}
		}
	}
	if !seen {
		t.Fatal("changedSinceSettle not found; the guard is stale")
	}
}
