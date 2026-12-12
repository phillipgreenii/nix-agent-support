package settle_test

import (
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
)

// Moved from the real harness to the fake world: the dirty feed reads only the
// file directory, so the Settler runs over the fake world with no Store.

const (
	gSessA = "11111111-1111-4111-8111-111111111111"
	gSessB = "22222222-2222-4222-8222-222222222222"
	gSessC = "33333333-3333-4333-8333-333333333333"
)

// countingDir counts the reads of the file directory.
type countingDir struct {
	settle.FileDirectory
	mu    sync.Mutex
	reads int
}

func (c *countingDir) AllFiles() ([]settle.FileRow, error) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()
	return c.FileDirectory.AllFiles()
}

func (c *countingDir) Reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func (c *countingDir) Reset() {
	c.mu.Lock()
	c.reads = 0
	c.mu.Unlock()
}

type dirtyEnv struct {
	t     *testing.T
	world *settletest.FakeWorld
	dir   *countingDir
	s     *settle.Settler
	obs   *obs.Obs
	next  int64
}

func newDirtyEnv(t *testing.T) *dirtyEnv {
	t.Helper()
	world := settletest.NewFakeWorld()
	dir := &countingDir{FileDirectory: world}
	o := obs.New(nil)
	s := settle.New(settle.Config{
		Obs: o, ClaudeDir: "/c", Book: world, Files: dir,
		Quiet:         &settletest.QuietRecorder{Log: world.Log},
		ArchiveWriter: &settletest.ArchiveRecorder{Log: world.Log},
		CopyRemover:   &settletest.RemoverRecorder{Log: world.Log},
	})
	return &dirtyEnv{t: t, world: world, dir: dir, s: s, obs: o}
}

func (e *dirtyEnv) add(mode, path string) int64 {
	e.next++
	e.world.PlaceFile("none", settle.FileRow{ID: e.next, Source: "claude-transcript", Mode: mode, State: "ok", Paths: []string{path}})
	return e.next
}

// same builds the group map the way a pass does.
func (e *dirtyEnv) same(step string) {
	e.t.Helper()
	if _, err := settle.Groups(e.s); err != nil {
		e.t.Fatalf("%s: %v", step, err)
	}
}

func TestDirtyOnAKnownFileAddsExactlyItsSessionWithoutAStoreQuery(t *testing.T) {
	e := newDirtyEnv(t)
	a := e.add("append", "/c/projects/p/"+gSessA+".jsonl")
	e.add("append", "/c/projects/p/"+gSessB+".jsonl")
	e.same("placed")

	e.dir.Reset()
	e.s.Dirty(a, 123)
	if q := e.dir.Reads(); q != 0 {
		t.Fatalf("Dirty on a known file issued %d directory reads", q)
	}
	got := e.s.TakeDirty()
	if len(got) != 1 || got[gSessA] != 123 {
		t.Fatalf("dirty set %v, want only %s at 123", got, gSessA)
	}
	if q := e.dir.Reads(); q != 0 {
		t.Fatalf("TakeDirty with nothing unresolved issued %d directory reads", q)
	}
	if again := e.s.TakeDirty(); len(again) != 0 {
		t.Fatalf("set not cleared: %v", again)
	}
}

func TestDirtyOnAnUnknownFileRebuildsOnceThenResolves(t *testing.T) {
	e := newDirtyEnv(t)
	e.add("append", "/c/projects/p/"+gSessA+".jsonl")
	e.same("start")
	b := e.add("append", "/c/projects/p/"+gSessB+".jsonl") // not placed yet

	e.dir.Reset()
	e.s.Dirty(b, 7)
	e.s.Dirty(b, 9)
	if q := e.dir.Reads(); q != 0 {
		t.Fatalf("Dirty itself read the directory (%d)", q)
	}
	got := e.s.TakeDirty()
	if len(got) != 1 || got[gSessB] != 9 {
		t.Fatalf("dirty set %v, want %s at 9", got, gSessB)
	}
	if e.dir.Reads() == 0 {
		t.Fatal("the unknown file did not trigger a groups() read")
	}
	// Now known: no more reads.
	e.dir.Reset()
	e.s.Dirty(b, 11)
	if q := e.dir.Reads(); q != 0 {
		t.Fatalf("a resolved file still read the directory (%d)", q)
	}
	if got := e.s.TakeDirty(); got[gSessB] != 11 {
		t.Fatalf("resolved file: %v", got)
	}
}

func TestDirtyDropsAFileThatBelongsToNoConversation(t *testing.T) {
	e := newDirtyEnv(t)
	f := e.add("append", "/c/history.jsonl")
	e.s.Dirty(f, 1)
	if got := e.s.TakeDirty(); len(got) != 0 {
		t.Fatalf("a file outside every Conversation was kept: %v", got)
	}
}

func TestTenDirtyCallsForOneSessionLeaveOneEntry(t *testing.T) {
	e := newDirtyEnv(t)
	a1 := e.add("append", "/c/projects/p/"+gSessA+".jsonl")
	a2 := e.add("snapshot", "/c/projects/p/"+gSessA+"/subagents/x.jsonl")
	e.same("placed")
	for i := 0; i < 5; i++ {
		e.s.Dirty(a1, int64(i))
		e.s.Dirty(a2, int64(100+i))
	}
	got := e.s.TakeDirty()
	if len(got) != 1 {
		t.Fatalf("%d entries, want 1: %v", len(got), got)
	}
	select {
	case <-e.s.DirtyWake():
	default:
		t.Fatal("no wake signalled")
	}
	select {
	case <-e.s.DirtyWake():
		t.Fatal("the wake channel held more than one signal")
	default:
	}
}

func TestConcurrentDirtyCallsAreSafe(t *testing.T) {
	e := newDirtyEnv(t)
	var ids []int64
	for _, s := range []string{gSessA, gSessB, gSessC} {
		ids = append(ids, e.add("append", "/c/projects/p/"+s+".jsonl"))
	}
	e.same("placed")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				e.s.Dirty(ids[i%len(ids)], int64(i))
				if i%50 == 0 {
					e.s.LiveChanged()
					_ = e.s.TakeDirty()
				}
			}
		}()
	}
	wg.Wait()
	e.s.Dirty(ids[0], 1)
	if got := e.s.TakeDirty(); got[gSessA] != 1 {
		t.Fatalf("after the burst: %v", got)
	}
}

func TestFileSessionFollowsAFileThatMovesBetweenConversations(t *testing.T) {
	e := newDirtyEnv(t)
	f := e.add("append", "/c/projects/p/"+gSessA+".jsonl")
	e.same("placed")
	e.s.Dirty(f, 1)
	if got := e.s.TakeDirty(); got[gSessA] != 1 {
		t.Fatalf("before the move: %v", got)
	}
	e.world.RenamePath(f, "/c/projects/p/"+gSessA+".jsonl", "/c/projects/p/"+gSessB+".jsonl")
	e.same("moved")
	e.s.Dirty(f, 2)
	if got := e.s.TakeDirty(); len(got) != 1 || got[gSessB] != 2 {
		t.Fatalf("after the move: %v", got)
	}
}

func TestLiveChangedIsRememberedOnceAndSignals(t *testing.T) {
	e := newDirtyEnv(t)
	if e.s.TakeLiveChanged() {
		t.Fatal("live change reported before any")
	}
	e.s.LiveChanged()
	e.s.LiveChanged()
	select {
	case <-e.s.DirtyWake():
	default:
		t.Fatal("LiveChanged did not signal")
	}
	if !e.s.TakeLiveChanged() || e.s.TakeLiveChanged() {
		t.Fatal("LiveChanged must be taken exactly once")
	}
}

// The group rebuild TakeDirty does for a file it has not placed queues for the
// run lock through the same accounting as the other lock takers.
func TestTakeDirtyRebuildCountsItsRunLockWait(t *testing.T) {
	e := newDirtyEnv(t)
	e.add("append", "/c/projects/p/"+gSessA+".jsonl")
	e.same("start")
	b := e.add("append", "/c/projects/p/"+gSessB+".jsonl") // not placed yet
	e.s.Dirty(b, 1)

	unlock := settle.LockRunWait(e.s, "test_hold")
	done := make(chan time.Duration)
	go func() {
		_, w := settle.TakeDirtyWait(e.s)
		done <- w
	}()
	time.Sleep(20 * time.Millisecond)
	unlock()
	if w := <-done; w < 10*time.Millisecond {
		t.Fatalf("reported wait %v, want at least the time the lock was held", w)
	}
	lbl := map[string]string{"op": "take_dirty"}
	if n, _ := e.obs.Reg.Counter(obs.MSettleRunLockWaits, lbl); n != 1 {
		t.Fatalf("take_dirty waits counted %v, want 1", n)
	}
	if sec, _ := e.obs.Reg.Counter(obs.MSettleRunLockWaitSeconds, lbl); sec <= 0 {
		t.Fatalf("take_dirty wait seconds %v, want > 0", sec)
	}
}
