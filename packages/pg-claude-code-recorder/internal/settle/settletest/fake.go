package settletest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// FakeWorld is the in-memory StageBook and FileDirectory. It keeps stage rows,
// settled rows, generations, files and ranges in maps and appends every
// StageBook write to Log, in call order, as it is made. A write is atomic and
// instantly visible: the fake models read facts and effect order only.
type FakeWorld struct {
	Log *EffectLog

	mu       sync.Mutex
	stages   map[string]settle.StageRow
	settled  map[string]settle.SettledRow
	gens     map[settle.FileGen]settle.GenRow
	torn     map[settle.FileGen]settle.TornRow
	ranges   map[settle.FileGen][]settle.RangeRec
	files    map[int64]*fakeFile
	sessions map[string]map[int64]bool // session to the files placed in it
}

type fakeFile struct {
	row   settle.FileRow
	paths map[string]bool
}

var (
	_ settle.StageBook     = (*FakeWorld)(nil)
	_ settle.FileDirectory = (*FakeWorld)(nil)
	_ Seeder               = (*FakeWorld)(nil)
)

// NewFakeWorld returns an empty fake world with its own effect log.
func NewFakeWorld() *FakeWorld {
	return &FakeWorld{
		Log:      &EffectLog{},
		stages:   map[string]settle.StageRow{},
		settled:  map[string]settle.SettledRow{},
		gens:     map[settle.FileGen]settle.GenRow{},
		torn:     map[settle.FileGen]settle.TornRow{},
		ranges:   map[settle.FileGen][]settle.RangeRec{},
		files:    map[int64]*fakeFile{},
		sessions: map[string]map[int64]bool{},
	}
}

// FakeFactory is the Factory of the fake world: Book and Files are the fake,
// Log is its effect log, and the Seeder is the fake itself.
func FakeFactory(t *testing.T) (World, Seeder) {
	t.Helper()
	f := NewFakeWorld()
	return World{Book: f, Files: f, Log: f.Log}, f
}

func durName(d settle.Durability) string {
	if d == settle.Full {
		return "full"
	}
	return "journal"
}

func tstr(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (f *FakeWorld) log(method, session, detail string) {
	f.Log.Append(Call{Port: "StageBook", Method: method, Session: session, Detail: detail})
}

// PlaceFile records row and places it in session.
func (f *FakeWorld) PlaceFile(session string, row settle.FileRow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ff := f.files[row.ID]
	if ff == nil {
		ff = &fakeFile{paths: map[string]bool{}}
		f.files[row.ID] = ff
	}
	cur := ff.row.CurGen
	ff.row = row
	ff.row.CurGen = cur
	ff.row.Paths = nil
	if ff.row.State == "" {
		ff.row.State = "ok"
	}
	for _, p := range row.Paths {
		ff.paths[p] = true
	}
	if f.sessions[session] == nil {
		f.sessions[session] = map[int64]bool{}
	}
	f.sessions[session][row.ID] = true
}

// PutGeneration records g; the file's current generation is the highest put.
func (f *FakeWorld) PutGeneration(g settle.GenRow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gens[settle.FileGen{File: g.File, Gen: g.Gen}] = g
	if ff := f.files[g.File]; ff != nil && g.Gen > ff.row.CurGen {
		ff.row.CurGen = g.Gen
	}
}

// StageBook reads.

func (f *FakeWorld) Stage(session string) (settle.StageRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.stages[session]
	return r, ok, nil
}

func (f *FakeWorld) Stages(stages ...string) ([]settle.StageRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []settle.StageRow
	for _, r := range f.stages {
		if len(stages) == 0 || slices.Contains(stages, r.Stage) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Session < out[j].Session })
	return out, nil
}

func (f *FakeWorld) SettledOf(session string) (settle.SettledRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.settled[session]
	return r, ok, nil
}

func (f *FakeWorld) AllSettled() (map[string]settle.SettledRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]settle.SettledRow, len(f.settled))
	for k, r := range f.settled {
		out[k] = r
	}
	return out, nil
}

func (f *FakeWorld) CopyOffsets() (map[settle.FileGen]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[settle.FileGen]int64, len(f.gens))
	for k, g := range f.gens {
		out[k] = g.CopyOffset
	}
	return out, nil
}

func (f *FakeWorld) Generation(file int64, gen int) (settle.GenRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.gens[settle.FileGen{File: file, Gen: gen}]
	if !ok {
		return settle.GenRow{}, settle.ErrNotFound
	}
	return g, nil
}

func (f *FakeWorld) TornTailOf(file int64, gen int) (settle.TornRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.torn[settle.FileGen{File: file, Gen: gen}]
	return t, ok, nil
}

func (f *FakeWorld) ArchivedTo(file int64, gen int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rs := slices.Clone(f.ranges[settle.FileGen{File: file, Gen: gen}])
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].From < rs[j].From })
	var n int64
	for _, r := range rs {
		if r.From > n {
			break
		}
		if r.To > n {
			n = r.To
		}
	}
	return n, nil
}

// StageBook writes. Each appends its Call first, then applies the change.

func (f *FakeWorld) ClearStage(_ context.Context, session, reason string, _ time.Time, d settle.Durability) error {
	f.log("ClearStage", session, fmt.Sprintf("reason=%s durability=%s", reason, durName(d)))
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.stages, session)
	return nil
}

func (f *FakeWorld) CommitHeld(_ context.Context, session string, since time.Time, reason string, failures []settle.Failure) error {
	f.log("CommitHeld", session, fmt.Sprintf("since=%s reason=%s failures=%d", tstr(since), reason, len(failures)))
	val, _ := json.Marshal(failures)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stages[session] = settle.StageRow{Session: session, Stage: store.StageHeld, Reason: reason, Since: since, Detail: string(val)}
	return nil
}

func (f *FakeWorld) CommitExtracting(_ context.Context, session string, at time.Time, plan []byte) error {
	f.log("CommitExtracting", session, fmt.Sprintf("at=%s plan_bytes=%d", tstr(at), len(plan)))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stages[session] = settle.StageRow{Session: session, Stage: store.StageExtracting, Since: at, Detail: string(plan)}
	return nil
}

func (f *FakeWorld) CommitRemovalPending(_ context.Context, session string, at time.Time, pending []byte, d settle.Durability) error {
	f.log("CommitRemovalPending", session, fmt.Sprintf("at=%s pending_bytes=%d durability=%s", tstr(at), len(pending), durName(d)))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stages[session] = settle.StageRow{Session: session, Stage: store.StageRemovalPending, Since: at, Detail: string(pending)}
	return nil
}

func (f *FakeWorld) CommitSettled(_ context.Context, s settle.SettledCommit) error {
	f.log("CommitSettled", s.Session, fmt.Sprintf("at=%s method=%s ranges=%d clones=%d", tstr(s.At), s.Method, len(s.Ranges), len(s.Clones)))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stages[s.Session] = settle.StageRow{Session: s.Session, Stage: store.StageSettled, Since: s.At}
	f.settled[s.Session] = settle.SettledRow{Session: s.Session, Seq: f.settled[s.Session].Seq + 1, At: s.At, Method: s.Method, Manifest: slices.Clone(s.Manifest)}
	for _, r := range s.Ranges {
		k := settle.FileGen{File: r.File, Gen: r.Gen}
		f.ranges[k] = append(f.ranges[k], r)
	}
	return nil
}

func (f *FakeWorld) CommitRemoved(_ context.Context, r settle.RemovedCommit) error {
	f.log("CommitRemoved", r.Session, fmt.Sprintf("at=%s path_closes=%d", tstr(r.At), len(r.PathCloses)))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stages[r.Session] = settle.StageRow{Session: r.Session, Stage: store.StageRemoved, Reason: "removed", Since: r.At, Detail: string(r.Plan)}
	for _, pc := range r.PathCloses {
		if ff := f.files[pc.File]; ff != nil {
			delete(ff.paths, pc.Path)
		}
	}
	return nil
}

func (f *FakeWorld) CommitTornReset(_ context.Context, file int64, gen int, at time.Time) error {
	f.log("CommitTornReset", "", fmt.Sprintf("file=%d gen=%d at=%s", file, gen, tstr(at)))
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.torn, settle.FileGen{File: file, Gen: gen})
	return nil
}

func (f *FakeWorld) CommitTornFact(_ context.Context, file int64, gen int, from, to int64, at time.Time) error {
	f.log("CommitTornFact", "", fmt.Sprintf("file=%d gen=%d from=%d to=%d at=%s", file, gen, from, to, tstr(at)))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.torn[settle.FileGen{File: file, Gen: gen}] = settle.TornRow{File: file, Gen: gen, Off: from, Len: to - from, At: at}
	return nil
}

// FileDirectory.

func (f *FakeWorld) FilesOf(session string) ([]settle.FileRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]int64, 0, len(f.sessions[session]))
	for id := range f.sessions[session] {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []settle.FileRow
	for _, id := range ids {
		ff := f.files[id]
		row := ff.row
		for p := range ff.paths {
			row.Paths = append(row.Paths, p)
		}
		sort.Strings(row.Paths)
		out = append(out, row)
	}
	return out, nil
}

func (f *FakeWorld) SessionsOfFile(file int64) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for s, ids := range f.sessions {
		if ids[file] {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

// RenamePath closes the file's path from and opens to, the way a rename of the
// file on disk does. It is a seeding aid for tests, not a port method.
func (f *FakeWorld) RenamePath(file int64, from, to string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ff := f.files[file]; ff != nil {
		delete(ff.paths, from)
		ff.paths[to] = true
	}
}

// AllFiles returns every placed file with its current paths, in file id order.
func (f *FakeWorld) AllFiles() ([]settle.FileRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]int64, 0, len(f.files))
	for id := range f.files {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []settle.FileRow
	for _, id := range ids {
		ff := f.files[id]
		row := ff.row
		row.Paths = nil
		for p := range ff.paths {
			row.Paths = append(row.Paths, p)
		}
		sort.Strings(row.Paths)
		out = append(out, row)
	}
	return out, nil
}
