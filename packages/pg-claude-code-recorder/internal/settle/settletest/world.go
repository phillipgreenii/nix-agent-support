// Package settletest holds the test scaffolding of package settle: the World
// the contract suites run against, the Seeder that places files and
// generations, the effect log, and the contract suites themselves. Only test
// files import it; nothing in production does.
package settletest

import (
	"sync"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// World is the value a Factory returns: the ports under test, bundled so one
// factory serves both suites.
type World struct {
	Book  settle.StageBook     // the StageBook under test
	Files settle.FileDirectory // the FileDirectory under test
	Log   *EffectLog           // nil for the real-store world; the fake world's ordered effect log
}

// Seeder creates the files, paths and generations the ports only read. It is
// test scaffolding, not a port: ingest and the copier create these rows in
// production, so no port can. PutGeneration MUST be called after PlaceFile for
// the same file on every backend (a generation belongs to a file).
type Seeder interface {
	// PlaceFile records the file f (id, source, mode, last size, link, state,
	// paths) and places it in session. Calling it again for the same file id
	// and another session places the file in that session too. f.CurGen is not
	// written: a file's current generation is the highest generation put.
	PlaceFile(session string, f settle.FileRow)
	// PutGeneration records the generation g of an already placed file,
	// including its copy offset and, when set, its parse offset.
	PutGeneration(g settle.GenRow)
}

// Factory builds a fresh World and its Seeder for the calling test.
type Factory func(t *testing.T) (World, Seeder)

// Call is one entry of the effect log. All four fields are plain strings so a
// test compares a whole slice with one literal.
type Call struct {
	Port    string // the interface name
	Method  string // the Go method name, exactly as in the interface
	Session string // the session argument; "" for a call that has none
	Detail  string // a stable summary: space-separated key=value pairs, one format per method
}

// EffectLog is the ordered log of effect calls. The fake world appends to it.
type EffectLog struct {
	mu    sync.Mutex
	Calls []Call
}

// Append adds c at the end of the log.
func (l *EffectLog) Append(c Call) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Calls = append(l.Calls, c)
}

// Snapshot returns a copy of Calls in append order.
func (l *EffectLog) Snapshot() []Call {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Call(nil), l.Calls...)
}
