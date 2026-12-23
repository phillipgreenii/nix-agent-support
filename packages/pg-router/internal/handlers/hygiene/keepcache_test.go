package hygiene

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/x/gitclient"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
)

// keptFixture is one closed-bead session whose worktree is dirty, in a pool the
// janitor walks with a keep cache.
type keptFixture struct {
	t       *testing.T
	lockDir string
	cwd     string
	cc      *fakeCC
	open    *guardOpener
	br      dtest.FakeBR
}

func newKeptFixture(t *testing.T) *keptFixture {
	t.Helper()
	cwd := filepath.Join(t.TempDir(), "wt")
	git := filepath.Join(cwd, ".git")
	if err := os.MkdirAll(git, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"HEAD": "ref: refs/heads/pg-router/zr-done\n", "index": "idx"} {
		if err := os.WriteFile(filepath.Join(git, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := &keptFixture{
		t: t, lockDir: t.TempDir(), cwd: cwd, open: newGuardOpener(),
		br: dtest.FakeBR{Out: map[string]string{"show zr-done --json": `{"status":"closed"}`}},
		cc: &fakeCC{ListSeq: [][]ccpool.Session{{{
			ExternalID: "pg-router-worker-zr-done",
			State:      ccpool.StateIdle,
			CWD:        cwd,
			Meta:       map[string]string{ccpool.MetaKeyBead: "zr-done"},
		}}}},
	}
	f.open.wm.dirty = []gitclient.StatusEntry{{}}
	return f
}

// walk runs one janitor-style reconcile and returns its counters.
func (f *keptFixture) walk() *passCounts {
	f.t.Helper()
	c := &passCounts{}
	ctx := withCounts(withResume(context.Background(), f.lockDir, "pool"), c)
	if n := reconcileClosedBeadSessions(ctx, f.cc, f.open.Open, f.br, "pg-router-", "/repo", nil); n != 0 {
		f.t.Fatalf("a kept session was closed (%d)", n)
	}
	c.finish(0)
	return c
}

func TestKeepCache_secondWalkOverUnchangedKeptWorktreeIsCached(t *testing.T) {
	f := newKeptFixture(t)

	first := f.walk()
	if first.Examined != 1 || first.Cached != 0 || first.Kept != 1 {
		t.Fatalf("first walk examined=%d cached=%d kept=%d, want 1/0/1", first.Examined, first.Cached, first.Kept)
	}
	opens := len(f.open.Opens)

	second := f.walk()
	if second.Cached != 1 || second.Examined != 0 || second.Unexamined != 0 {
		t.Fatalf("second walk cached=%d examined=%d unexamined=%d, want 1/0/0", second.Cached, second.Examined, second.Unexamined)
	}
	if len(f.open.Opens) != opens {
		t.Errorf("the cached candidate's worktree was opened again: %v", f.open.Opens)
	}
}

func TestKeepCache_changedWorktreeIsExaminedAgain(t *testing.T) {
	f := newKeptFixture(t)
	f.walk()

	// The index is rewritten (a commit, add, reset or stash): the verdict may differ.
	idx := filepath.Join(f.cwd, ".git", "index")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(idx, later, later); err != nil {
		t.Fatal(err)
	}
	if c := f.walk(); c.Examined != 1 || c.Cached != 0 {
		t.Fatalf("after an index change examined=%d cached=%d, want 1/0", c.Examined, c.Cached)
	}
	// And the new verdict is remembered in turn.
	if c := f.walk(); c.Cached != 1 {
		t.Errorf("walk after the re-examination cached=%d, want 1", c.Cached)
	}
}

func TestKeepCache_cleanedWorktreeIsClosedNotCached(t *testing.T) {
	f := newKeptFixture(t)
	f.walk()

	f.open.wm.dirty = nil
	idx := filepath.Join(f.cwd, ".git", "index")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(idx, later, later); err != nil {
		t.Fatal(err)
	}
	c := &passCounts{}
	ctx := withCounts(withResume(context.Background(), f.lockDir, "pool"), c)
	if n := reconcileClosedBeadSessions(ctx, f.cc, f.open.Open, f.br, "pg-router-", "/repo", nil); n != 1 {
		t.Fatalf("a clean, pushed worktree must be closed, got %d", n)
	}
	if c.Cached != 0 {
		t.Errorf("cached = %d, want 0", c.Cached)
	}
}

func TestKeepCache_recordExpiresAfterTTL(t *testing.T) {
	f := newKeptFixture(t)
	f.walk()

	raw, err := os.ReadDir(f.lockDir)
	if err != nil || len(raw) == 0 {
		t.Fatalf("no keep record written: %v %v", raw, err)
	}
	ctx := withKeepCache(withResume(context.Background(), f.lockDir, "pool"), "pg-router-")
	kc := keepCacheFrom(ctx)
	ref := sessionRef{id: "pg-router-worker-zr-done", cwd: f.cwd}
	if !kc.hit(ref) {
		t.Fatal("record must hit while fresh")
	}
	kc.now = func() time.Time { return time.Now().Add(keepCacheTTL + time.Minute) }
	if kc.hit(ref) {
		t.Error("record must not hit once older than the TTL")
	}
}

func TestKeepCache_unreadableKeepIsNotRemembered(t *testing.T) {
	f := newKeptFixture(t)
	f.open.wm.dirty = nil
	f.open.wm.statusErr = os.ErrDeadlineExceeded
	f.walk()
	if c := f.walk(); c.Cached != 0 || c.Examined != 1 {
		t.Errorf("a keep from an unreadable worktree must be re-examined: cached=%d examined=%d", c.Cached, c.Examined)
	}
}

// A detached HEAD with no upstream is kept as a fact about the worktree, so the
// second walk skips it. It was the most common keep reason in the review pool
// and was never remembered while it counted as an unreadable keep.
func TestKeepCache_detachedHeadKeepIsRemembered(t *testing.T) {
	f := newKeptFixture(t)
	f.open.wm.dirty = nil
	f.open.wm.hasUp = false
	f.open.wm.branchErr = gitclient.ErrDetachedHEAD
	if err := os.WriteFile(filepath.Join(f.cwd, ".git", "HEAD"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := f.walk(); c.Examined != 1 || c.Kept != 1 {
		t.Fatalf("first walk examined=%d kept=%d, want 1/1", c.Examined, c.Kept)
	}
	if c := f.walk(); c.Cached != 1 || c.Examined != 0 {
		t.Errorf("second walk cached=%d examined=%d, want 1/0", c.Cached, c.Examined)
	}
}

func TestKeepCache_notUsedWithoutAResumeSpec(t *testing.T) {
	f := newKeptFixture(t)
	for i := 0; i < 2; i++ {
		c := &passCounts{}
		reconcileClosedBeadSessions(withCounts(context.Background(), c), f.cc, f.open.Open, f.br, "pg-router-", "/repo", nil)
		if c.Cached != 0 || c.Candidates != 1 {
			t.Fatalf("walk %d without janitor context cached=%d candidates=%d", i, c.Cached, c.Candidates)
		}
	}
}

func TestKeepCache_recordsOfGoneSessionsArePruned(t *testing.T) {
	f := newKeptFixture(t)
	f.walk()
	f.cc.ListSeq = [][]ccpool.Session{{}}
	f.walk()
	if m, _ := filepath.Glob(filepath.Join(f.lockDir, keepFilePrefix+"*")); len(m) != 0 {
		t.Errorf("keep record of a gone session must be removed, found %v", m)
	}
}
