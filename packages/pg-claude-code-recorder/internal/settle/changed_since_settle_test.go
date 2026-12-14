package settle

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store/countdriver"
)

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
