package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/repo"
	"github.com/phillipgreenii/pg-gwm/internal/state"
	"github.com/phillipgreenii/x/cmdrun"
)

func (e *env) mustReap(o ReapOptions) ReapResult {
	e.t.Helper()
	res, err := e.m.Reap(e.t.Context(), o)
	if err != nil {
		e.t.Fatalf("reap: %v", err)
	}
	return res
}

func (e *env) count(s state.Status) int {
	n := 0
	for _, w := range e.state().Worktrees {
		if w.Status == s {
			n++
		}
	}
	return n
}

func (e *env) rawState() string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.m.Store.Dir, "state.json"))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// worktreeList is git worktree list --porcelain over the main checkout.
func (e *env) worktreeList() string {
	e.t.Helper()
	if e.fake != nil {
		e.fake.mu.Lock()
		defer e.fake.mu.Unlock()
		return e.fake.worktreeList()
	}
	return e.git(e.repo.Dir, "worktree", "list", "--porcelain")
}

func (e *env) branchExists(name string) bool {
	e.t.Helper()
	if e.fake != nil {
		_, ok := e.fake.heads[name]
		return ok
	}
	return e.git(e.repo.Dir, "branch", "--list", name) != ""
}

// three leases: two released and one expired, each on its own branch.
func (e *env) twoReleasedOneExpired() []Record {
	e.t.Helper()
	var recs []Record
	for _, n := range []string{"a", "b"} {
		r := e.mustLease(LeaseRequest{Name: n, Branch: "br-" + n, Create: true})
		recs = append(recs, r)
	}
	recs = append(recs, e.mustLease(LeaseRequest{Name: "x", Branch: "br-x", Create: true, TTL: ptr(dur(e.t, "1h"))}))
	for _, r := range recs[:2] {
		if _, err := e.m.Release(e.t.Context(), LeaseKey{LeaseID: str(r.LeaseID)}); err != nil {
			e.t.Fatal(err)
		}
	}
	e.now = e.now.Add(2 * time.Hour)
	return recs
}

func TestReapMinTwo(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(2) })
	e.twoReleasedOneExpired()
	before := e.rawState()

	dry := e.mustReap(ReapOptions{DryRun: true})
	if len(dry.Kept) != 2 || len(dry.Removed) != 1 || dry.Outcome != ReapCompleted {
		t.Errorf("dry run = %+v", dry)
	}
	if e.rawState() != before {
		t.Error("the dry run changed the state")
	}
	if strings.Contains(e.events(), `"kind":"reap"`) {
		t.Error("the dry run wrote a reap event")
	}

	res := e.mustReap(ReapOptions{})
	if len(res.Kept) != 2 || len(res.Removed) != 1 || len(res.Created) != 0 {
		t.Fatalf("reap = %+v", res)
	}
	if e.count(state.Available) != 2 || len(e.state().Worktrees) != 2 {
		t.Errorf("state = %+v", e.state().Worktrees)
	}
	for _, b := range []string{"br-a", "br-b", "br-x"} {
		if !e.branchExists(b) {
			t.Errorf("branch %s was deleted", b)
		}
	}
	if !strings.Contains(e.events(), `"kind":"reap"`) {
		t.Error("no reap event")
	}
	rec, err := state.ReadReaperRecord(state.ReaperPath())
	if err != nil || rec.Repos[e.m.Repo.Label].Removed != 1 || rec.Repos[e.m.Repo.Label].Kept != 2 {
		t.Errorf("reaper.json = %+v, %v", rec, err)
	}
	if !rec.Started.IsZero() || rec.LastSuccess != nil {
		t.Errorf("a single-repository reap wrote the run fields: %+v", rec)
	}
	snap, _ := state.Counters{Path: state.CountersPath()}.Read()
	if c := snap.Repos[e.m.Repo.Label]; c == nil || c.ReapRemoved != 1 || c.ReapKept != 2 {
		t.Errorf("counters = %+v", c)
	}
}

func TestReapReuseOff(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	e.twoReleasedOneExpired()
	res := e.mustReap(ReapOptions{})
	if len(res.Removed) != 3 || len(res.Kept) != 0 || len(res.Created) != 1 {
		t.Fatalf("reap = %+v", res)
	}
	// Every reclaimed worktree is removed; only the fresh standby remains.
	if e.count(state.Available) != 1 || len(e.state().Worktrees) != 1 {
		t.Errorf("state = %+v", e.state().Worktrees)
	}
}

func TestReapShrinkAboveMax(t *testing.T) {
	e := newFakeEnv(t)
	var recs []Record
	for _, n := range []string{"a", "b", "c", "d"} {
		recs = append(recs, e.mustLease(LeaseRequest{Name: n, Detach: true}))
	}
	for _, r := range recs {
		e.makeAvailable(r.ID)
	}
	e.m = e.manager(func(c *config.RepoConfig) { c.Max = ptr(2) })
	res := e.mustReap(ReapOptions{})
	if len(res.Removed) != 2 || e.count(state.Available) != 2 {
		t.Errorf("reap = %+v, state = %+v", res, e.state().Worktrees)
	}
}

// serialProv fails the test if two creations overlap.
type serialProv struct {
	provision.Provisioner
	t       *testing.T
	inside  atomic.Int32
	created atomic.Int32
}

func (s *serialProv) Create(ctx context.Context, dir string, b provision.BranchSpec, reason string) error {
	if s.inside.Add(1) != 1 {
		s.t.Error("two creations ran at once")
	}
	defer s.inside.Add(-1)
	s.created.Add(1)
	return s.Provisioner.Create(ctx, dir, b, reason)
}

func TestReapCreatesStandbys(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(2) })
	sp := &serialProv{Provisioner: e.m.Prov, t: t}
	e.m.Prov = sp
	res := e.mustReap(ReapOptions{})
	if len(res.Created) != 2 || sp.created.Load() != 2 || e.count(state.Available) != 2 {
		t.Fatalf("reap = %+v", res)
	}
	for _, w := range e.state().Worktrees {
		if !exists(w.Path) || w.Lease != nil {
			t.Errorf("standby %+v", w)
		}
	}

	t.Run("the floor stops creation", func(t *testing.T) {
		e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min, c.FreeSpaceFloor = ptr(2), ptr(uint64(1)<<62) })
		res := e.mustReap(ReapOptions{})
		if len(res.Created) != 0 || len(res.Warnings) == 0 {
			t.Errorf("reap = %+v", res)
		}
		if !strings.Contains(e.events(), `"kind":"low-disk"`) {
			t.Error("no low-disk event")
		}
	})
}

// failRemove makes Remove fail while on.
type failRemove struct {
	provision.Provisioner
	on atomic.Bool
}

func (f *failRemove) Remove(ctx context.Context, dir string) error {
	if f.on.Load() {
		return errors.New("remove refused")
	}
	return f.Provisioner.Remove(ctx, dir)
}

func TestReapBroken(t *testing.T) {
	e := newFakeEnv(t)
	fr := &failRemove{Provisioner: e.m.Prov}
	e.m.Prov = fr
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	// A command died while preparing: the record says preparing, nothing holds it.
	e.seed(func(st *state.State) { st.Worktrees[0].Status = state.Preparing })

	fr.on.Store(true)
	res := e.mustReap(ReapOptions{})
	w, ok := e.worktreeOf(rec.ID)
	if !ok || w.Status != state.Broken || !exists(w.Path) || len(res.Broken) != 1 || len(res.Removed) != 0 {
		t.Fatalf("failed retry: %+v present=%v res=%+v", w, ok, res)
	}
	if !strings.Contains(e.events(), "remove refused") {
		t.Error("the failed retry left no event")
	}

	fr.on.Store(false)
	res = e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(w.Path) || len(res.Removed) != 1 {
		t.Errorf("second reap: res=%+v present=%v", res, ok)
	}
}

// TestRenewRacesReap keeps the unit run short: a few iterations of the
// renew-versus-reap race over the in-process fake stay in the unit gate, and
// the 50-iteration soak over real worktree git (TestRenewRacesReapSoak) sits
// behind the integration tag.
func TestRenewRacesReap(t *testing.T) {
	renewRacesReap(t, renewRacesReapUnitIterations, newFakeEnv)
}

const renewRacesReapUnitIterations = 2

// renewRacesReap runs the race over the environment mk builds: the unit test
// uses the in-process fake (the race is in the manager's locking), the soak
// real git.
func renewRacesReap(t *testing.T, iterations int, mk func(*testing.T, ...func(*config.RepoConfig)) *env) {
	e := mk(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
	for i := 0; i < iterations; i++ {
		rec := e.mustLease(LeaseRequest{Name: "n", Detach: true, TTL: ptr(dur(t, "1h"))})
		// Exactly one worktree must exist, or reap's keep budget (min 1) may
		// legitimately remove the expired one in favor of a stray released one.
		if n := len(e.state().Worktrees); n != 1 {
			t.Fatalf("iteration %d: %d worktrees before the race, want 1: %+v", i, n, e.state().Worktrees)
		}
		e.now = e.now.Add(2 * time.Hour) // the lease is now expired
		renewer := e.manager(func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
		var wg sync.WaitGroup
		var renewErr, reapErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, renewErr = renewer.Renew(context.Background(), LeaseKey{LeaseID: str(rec.LeaseID)}, nil, nil)
		}()
		go func() {
			defer wg.Done()
			_, reapErr = e.m.Reap(context.Background(), ReapOptions{})
		}()
		wg.Wait()
		if reapErr != nil {
			t.Fatalf("iteration %d: reap: %v", i, reapErr)
		}
		w, _ := e.worktreeOf(rec.ID)
		if renewErr == nil {
			if w.Status != state.Leased || w.Lease == nil || w.Lease.ID != str(rec.LeaseID) {
				t.Fatalf("iteration %d: renewed but the worktree is %+v", i, w)
			}
			if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
				t.Fatal(err)
			}
			// The release leaves the worktree released, not available; settle it
			// so the next lease reuses it instead of creating a second one.
			e.mustReap(ReapOptions{})
			continue
		}
		_ = wantErr(t, renewErr, "lease-lost", 25)
		if w.Lease != nil || w.Status != state.Available {
			t.Fatalf("iteration %d: lease lost but the worktree is %+v", i, w)
		}
	}
}

func TestReapMissingDir(t *testing.T) {
	t.Run("a deleted worktree directory", func(t *testing.T) {
		e := newFakeEnv(t)
		rec := e.mustLease(LeaseRequest{Name: "a", Branch: "br-a", Create: true})
		if err := os.RemoveAll(rec.WorktreePath); err != nil {
			t.Fatal(err)
		}
		res := e.mustReap(ReapOptions{})
		if _, ok := e.worktreeOf(rec.ID); ok || len(res.Removed) != 1 {
			t.Errorf("record kept or not reported: %+v", res)
		}
		if got := e.worktreeList(); strings.Contains(got, rec.WorktreePath) {
			t.Errorf("git still registers it:\n%s", got)
		}
		if !e.branchExists("br-a") {
			t.Error("the branch was deleted")
		}
	})

	t.Run("a missing worktree-root", func(t *testing.T) {
		e := newFakeEnv(t)
		rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
		before := e.rawState()
		if err := os.RemoveAll(e.m.Cfg.WorktreeRoot); err != nil {
			t.Fatal(err)
		}
		res := e.mustReap(ReapOptions{})
		if res.Outcome != ReapUnreachable || len(res.Warnings) != 1 {
			t.Errorf("reap = %+v", res)
		}
		if e.rawState() != before {
			t.Errorf("the state changed for %s", rec.ID)
		}
	})
}

// recordingRunner logs every program a call starts.
type recordingRunner struct {
	mu    sync.Mutex
	names []string
	next  cmdrun.Runner
}

func (r *recordingRunner) run(ctx context.Context, c cmdrun.Call) cmdrun.Result {
	r.mu.Lock()
	r.names = append(r.names, c.Name)
	r.mu.Unlock()
	return r.next(ctx, c)
}

func TestReapNoProcessProbe(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
	rr := &recordingRunner{next: e.fake.run}
	g := e.g
	g.Run = rr.run
	e.g = g
	e.m = e.manager(func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	if res := e.mustReap(ReapOptions{}); len(res.Kept) != 1 {
		t.Fatalf("reap = %+v", res)
	}
	if len(rr.names) == 0 {
		t.Fatal("the recorder saw no call")
	}
	for _, n := range rr.names {
		if n != "git" {
			t.Errorf("a reclaim started %q", n)
		}
	}
}

func TestReapSingleFlight(t *testing.T) {
	e := newFakeEnv(t)
	rel, err := e.m.Store.HoldReap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	res := e.mustReap(ReapOptions{})
	if res.Outcome != ReapSkipped {
		t.Errorf("outcome = %s", res.Outcome)
	}
	if strings.Contains(e.events(), `"kind":"reap"`) {
		t.Error("a skipped reap wrote an event")
	}
	if rec, _ := state.ReadReaperRecord(state.ReaperPath()); len(rec.Repos) != 0 {
		t.Errorf("a skipped reap wrote an entry: %+v", rec)
	}
}

func TestReapBusyRepoLock(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.LockWait = dur(t, "1s") })
	lk, err := e.m.Store.Lock(t.Context(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Unlock()
	res, err := e.m.Reap(t.Context(), ReapOptions{})
	_ = wantErr(t, err, "busy", 9)
	if res.Outcome != ReapSkipped {
		t.Errorf("outcome = %s", res.Outcome)
	}
}

func TestReapDeadline(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(2) })
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(-time.Second)})
	if res.Outcome != ReapDeadline || len(res.Created) != 0 {
		t.Errorf("reap = %+v", res)
	}
}

// reapAllEnv wires a second repository next to e's and the manager factory
// ReapAll needs.
func reapAllEnv(t *testing.T) (e *env, second *fakeGit, f config.File, mk func(repo.Repo) (*Manager, error)) {
	t.Helper()
	e = newFakeEnv(t)
	second = newFakeRepo(t)
	f = config.File{Repos: map[string]config.RepoConfig{e.mainDir: {}}}
	mk = func(rp repo.Repo) (*Manager, error) {
		fg := e.fake
		if rp.Main == second.main {
			fg = second
		}
		cfg := f.For(rp)
		return &Manager{
			Repo: rp, Cfg: cfg, Store: state.Open(rp.CommonDir),
			Prov: fg, Git: gitrun.Git{Run: fg.run},
			Registry: state.Registry{Path: state.RegistryPath()},
			Counters: state.Counters{Path: state.CountersPath()},
			Now:      func() time.Time { return e.now },
		}, nil
	}
	return
}

func TestReapAll(t *testing.T) {
	e, second, f, mk := reapAllEnv(t)
	rp2, err := repo.Resolve(t.Context(), gitrun.Git{Run: second.run}, second.main)
	if err != nil {
		t.Fatal(err)
	}
	m2, _ := mk(rp2)
	// One released worktree in each repository; the second is registered by
	// its lease, the first is configured.
	for _, m := range []*Manager{e.m, m2} {
		rec, err := m.Lease(t.Context(), LeaseRequest{Name: "a", Detach: true, BaseDir: m.Repo.Main})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
			t.Fatal(err)
		}
	}
	reg := state.Registry{Path: state.RegistryPath()}
	gone := filepath.Join(t.TempDir(), "vanished")
	if err := reg.Add(t.Context(), gone); err != nil {
		t.Fatal(err)
	}

	clock := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	reapAllNow = func() time.Time { return clock }
	t.Cleanup(func() { reapAllNow = time.Now })

	results := ReapAll(t.Context(), f, reg, mk, ReapOptions{})
	if len(results) != 3 {
		t.Fatalf("results = %+v", results)
	}
	outcomes := map[string]string{}
	for _, r := range results {
		outcomes[filepath.Base(r.Repo)] = r.Outcome
	}
	if outcomes["vanished"] != ReapUnreachable || outcomes[filepath.Base(e.m.Repo.Main)] != ReapCompleted || outcomes[filepath.Base(m2.Repo.Main)] != ReapCompleted {
		t.Errorf("outcomes = %v", outcomes)
	}
	if len(e.state().Worktrees) != 0 {
		t.Errorf("the configured repository kept %+v", e.state().Worktrees)
	}
	rec, err := state.ReadReaperRecord(state.ReaperPath())
	if err != nil {
		t.Fatal(err)
	}
	if rec.Outcome != ReapUnreachable || len(rec.Repos) != 3 || rec.LastSuccess == nil || !rec.Started.Equal(clock) {
		t.Errorf("reaper.json = %+v", rec)
	}
	if _, ok := rec.Repos[e.m.Repo.Label]; !ok {
		t.Errorf("no entry for %s in %+v", e.m.Repo.Label, rec.Repos)
	}
	if _, ok := rec.Repos[repo.PathLabel(gone)]; !ok {
		t.Errorf("no path-labelled entry for the vanished repository: %+v", rec.Repos)
	}
	entries, _ := reg.List()
	var missing bool
	for _, en := range entries {
		missing = missing || (en.Main == gone && en.MissingSince != nil)
	}
	if !missing {
		t.Errorf("the vanished path was not marked missing: %+v", entries)
	}

	clock = clock.Add(8 * 24 * time.Hour)
	ReapAll(t.Context(), f, reg, mk, ReapOptions{})
	entries, _ = reg.List()
	for _, en := range entries {
		if en.Main == gone {
			t.Errorf("the vanished path survived retention: %+v", entries)
		}
	}
}

func TestReapAllNothingAndFailures(t *testing.T) {
	newFakeEnv(t) // only for the XDG settings
	reg := state.Registry{Path: state.RegistryPath()}
	mk := func(repo.Repo) (*Manager, error) { return nil, errors.New("no manager") }
	// The persisted RFC 3339 stamps have second resolution, so the clock is
	// injected and advanced instead of sleeping.
	clock := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	reapAllNow = func() time.Time { return clock }
	t.Cleanup(func() { reapAllNow = time.Now })

	if res := ReapAll(t.Context(), config.File{}, reg, mk, ReapOptions{}); res == nil || len(res) != 0 {
		t.Fatalf("empty run = %#v", res)
	}
	rec, _ := state.ReadReaperRecord(state.ReaperPath())
	if rec.Outcome != ReapCompleted || rec.LastSuccess == nil {
		t.Fatalf("an empty run must be a success: %+v", rec)
	}
	first := *rec.LastSuccess

	e2 := newFakeRepo(t)
	f := config.File{Repos: map[string]config.RepoConfig{e2.main: {}}}
	clock = clock.Add(2 * time.Second)
	res := ReapAll(t.Context(), f, reg, mk, ReapOptions{})
	if len(res) != 1 || res[0].Outcome != ReapError {
		t.Fatalf("results = %+v", res)
	}
	rec, _ = state.ReadReaperRecord(state.ReaperPath())
	if rec.Outcome != ReapError || rec.LastSuccess == nil || !rec.LastSuccess.Equal(first) {
		t.Errorf("a failed run must carry the last success forward: %+v (first %v)", rec, first)
	}
	if _, ok := rec.Repos[repo.PathLabel(realPath(e2.main))]; !ok {
		t.Errorf("entries = %+v", rec.Repos)
	}
}

// A broken worktree git no longer knows (no .git link, no admin directory)
// has nothing git can preserve: one reap removes its directory and record.
func TestReapBrokenUnregisteredWorktreeIsRemoved(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	if err := os.WriteFile(filepath.Join(w.Path, "leftover.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(w.Path, ".git")); err != nil {
		t.Fatal(err)
	}
	e.fake.forget(w.Path)
	e.seed(func(st *state.State) { st.Worktrees[0].Status = state.Broken })

	res := e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(w.Path) || len(res.Removed) != 1 || e.count(state.Broken) != 0 {
		t.Fatalf("not removed: present=%v dir=%v res=%+v", ok, exists(w.Path), res)
	}
	if !strings.Contains(e.events(), `"kind":"remove"`) {
		t.Errorf("no remove event: %s", e.events())
	}
}

// A worktree reap created and no lease ever wrote into has no work to
// protect, so a tree left half-deleted by an interrupted removal is not
// preserved as a branch of deletions.
func TestReapBrokenNeverLeasedIsNotPreserved(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
	e.commitFile("tracked.txt", "one\n")
	e.mustReap(ReapOptions{})
	if len(e.state().Worktrees) != 1 {
		t.Fatalf("standby not created: %+v", e.state().Worktrees)
	}
	w := e.state().Worktrees[0]
	if err := os.Remove(filepath.Join(w.Path, "tracked.txt")); err != nil {
		t.Fatal(err)
	}
	e.seed(func(st *state.State) { st.Worktrees[0].Status = state.Broken })

	e.mustReap(ReapOptions{})
	if got := e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-"); len(got) != 0 {
		t.Errorf("a preserved branch was written: %q", got)
	}
	if len(e.state().Preserved) != 0 {
		t.Errorf("preserved recorded: %+v", e.state().Preserved)
	}
}

// A worktree a lease has held keeps its protection after it breaks.
func TestReapBrokenLeasedStillPreserved(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	e.write(w.Path, "work.txt", "mine\n")
	e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })
	e.mustReap(ReapOptions{})
	if got := e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-"); len(got) == 0 {
		t.Error("a once-leased worktree's work was not preserved")
	}
}

// A broken, once-leased worktree whose only obstacle is a stale index.lock has
// the lock swept before the preserving git add -A, so the work is preserved
// and the worktree removed instead of staying broken for ever.
func TestReapBrokenStaleIndexLockIsSweptBeforePreserve(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	e.write(w.Path, "work.txt", "mine\n")
	e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })
	e.fake.staleLock.Store(true)
	res := e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(w.Path) || len(res.Removed) != 1 {
		t.Fatalf("worktree not removed: res=%+v wts=%+v", res, e.state().Worktrees)
	}
	if got := e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-"); len(got) == 0 {
		t.Error("the work was not preserved")
	}
}

// A lock the sweep leaves alone (young or non-empty) still makes the reap
// retry later: the worktree stays broken, not removed.
func TestReapBrokenHeldIndexLockIsLeftAlone(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })
	lockErr := error(fmt.Errorf("git add -A: %w", gitrun.ErrStaleLock))
	e.fake.statusErr.Store(&lockErr)
	e.mustReap(ReapOptions{})
	if got, ok := e.worktreeOf(rec.ID); !ok || !exists(w.Path) || got.Status != state.Broken {
		t.Fatalf("worktree = ok=%v %+v", ok, got)
	}
}

// timeoutStatus makes every unsaved-work check of e time out, as a loaded
// host does, and returns the number of such checks from now on.
func (e *env) timeoutStatus() *atomic.Int32 {
	e.fake.statusCalls.Store(0)
	e.fake.timeoutStatus.Store(true)
	return &e.fake.statusCalls
}

// A git status that times out under host load shows only that git was slow:
// a once-leased available worktree stays available, no broken event is
// written, and the reap says it will check again.
func TestReapStatusTimeoutKeepsAvailableWorktree(t *testing.T) {
	tune := func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) }
	e := newFakeEnv(t, tune)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	e.mustReap(ReapOptions{})
	if e.count(state.Available) != 1 {
		t.Fatalf("setup: %+v", e.state().Worktrees)
	}
	calls := e.timeoutStatus()

	res := e.mustReap(ReapOptions{})
	if calls.Load() == 0 {
		t.Fatal("the unsaved-work check never ran")
	}
	if e.count(state.Available) != 1 || e.count(state.Broken) != 0 || len(res.Broken) != 0 {
		t.Fatalf("worktree not kept available: %+v res=%+v", e.state().Worktrees, res)
	}
	if strings.Contains(e.events(), `"kind":"broken"`) {
		t.Errorf("a broken event was written: %s", e.events())
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "later") || res.Outcome != ReapCompleted {
		t.Errorf("res = %+v", res)
	}
}

// A worktree no lease ever took has no unsaved work to protect, so the reap
// does not run the unsaved-work check on it.
func TestReapNeverLeasedAvailableSkipsUnsavedCheck(t *testing.T) {
	tune := func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) }
	e := newFakeEnv(t, tune)
	e.mustReap(ReapOptions{})
	if e.count(state.Available) != 1 || !e.state().Worktrees[0].NeverLeased {
		t.Fatalf("setup: %+v", e.state().Worktrees)
	}
	calls := e.timeoutStatus()
	e.mustReap(ReapOptions{})
	if calls.Load() != 0 {
		t.Errorf("git status ran %d times for a never-leased worktree", calls.Load())
	}
	if e.count(state.Available) != 1 {
		t.Errorf("worktrees = %+v", e.state().Worktrees)
	}
}

// A record an older build wrote lacks never_leased: the event log, which
// reaches back to its creation and holds no lease event for it, shows it was
// never leased. A lease event for it, or an event log that starts after its
// creation, keeps it protected.
func TestReapLegacyRecordNeverLeasedFromEventLog(t *testing.T) {
	tune := func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) }
	legacy := func(e *env) {
		// The store stamps events with the wall clock, not the Manager clock.
		e.seed(func(st *state.State) {
			st.Worktrees[0].NeverLeased, st.Worktrees[0].CreatedAt = false, time.Now().UTC()
		})
	}
	t.Run("no lease event", func(t *testing.T) {
		e := newFakeEnv(t, tune)
		e.mustReap(ReapOptions{})
		legacy(e)
		calls := e.timeoutStatus()
		e.mustReap(ReapOptions{})
		if calls.Load() != 0 {
			t.Errorf("git status ran %d times", calls.Load())
		}
	})
	t.Run("lease event", func(t *testing.T) {
		e := newFakeEnv(t, tune)
		rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
		if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
			t.Fatal(err)
		}
		e.mustReap(ReapOptions{})
		legacy(e)
		calls := e.timeoutStatus()
		e.mustReap(ReapOptions{})
		if calls.Load() == 0 {
			t.Error("a once-leased worktree skipped the unsaved-work check")
		}
	})
	t.Run("log starts after creation", func(t *testing.T) {
		e := newFakeEnv(t, tune)
		e.mustReap(ReapOptions{})
		legacy(e)
		e.seed(func(st *state.State) { st.Worktrees[0].CreatedAt = time.Now().UTC().AddDate(0, 0, -3) })
		calls := e.timeoutStatus()
		e.mustReap(ReapOptions{})
		if calls.Load() == 0 {
			t.Error("a worktree older than the event log skipped the unsaved-work check")
		}
	})
}

// A git status that times out in the broken retry leaves the record broken
// with its directory, to be retried; the next reap with a healthy git removes it.
func TestReapBrokenRetryStatusTimeoutStaysRetryable(t *testing.T) {
	e := newFakeEnv(t)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	e.write(w.Path, "work.txt", "mine\n")
	e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })
	before := e.state().Worktrees[0]
	e.timeoutStatus()

	res := e.mustReap(ReapOptions{})
	got, ok := e.worktreeOf(rec.ID)
	if !ok || got.Status != state.Broken || !exists(w.Path) || got.Reason != before.Reason {
		t.Fatalf("record changed: ok=%v %+v", ok, got)
	}
	if len(res.Warnings) == 0 || len(res.Removed) != 0 {
		t.Errorf("res = %+v", res)
	}

	e.fake.timeoutStatus.Store(false)
	e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(w.Path) {
		t.Errorf("not removed by the next reap")
	}
}

// clockProv advances the fake clock by step on every Create.
type clockProv struct {
	provision.Provisioner
	e    *env
	step time.Duration
}

func (c *clockProv) Create(ctx context.Context, dir string, b provision.BranchSpec, reason string) error {
	c.e.now = c.e.now.Add(c.step)
	return c.Provisioner.Create(ctx, dir, b, reason)
}

// A reap whose last create passes the deadline, and that leaves the pool at
// min with nothing else to do, is completed.
func TestReapCompletedWhenDeadlinePassesDuringFinalCreate(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	e.m.Prov = &clockProv{Provisioner: e.m.Prov, e: e, step: 2 * time.Minute}
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(time.Minute)})
	if res.Outcome != ReapCompleted || len(res.Created) != 1 {
		t.Fatalf("reap = %+v", res)
	}
	if res.StepsMS["create"] != (2 * time.Minute).Milliseconds() {
		t.Errorf("steps = %+v", res.StepsMS)
	}
}

// deadline means work was left undone: the pool is below min, or removals
// were skipped.
func TestReapDeadlineOnlyWhenWorkRemains(t *testing.T) {
	t.Run("pool below min", func(t *testing.T) {
		e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(2) })
		e.m.Prov = &clockProv{Provisioner: e.m.Prov, e: e, step: 2 * time.Minute}
		res := e.mustReap(ReapOptions{Deadline: e.now.Add(time.Minute)})
		if res.Outcome != ReapDeadline || len(res.Created) != 1 {
			t.Errorf("reap = %+v", res)
		}
	})
	t.Run("removals skipped", func(t *testing.T) {
		e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(2) })
		e.twoReleasedOneExpired()
		res := e.mustReap(ReapOptions{Deadline: e.now.Add(-time.Second)})
		if res.Outcome != ReapDeadline || len(res.Removed) != 0 || len(res.Kept) != 0 {
			t.Errorf("reap = %+v", res)
		}
	})
}

// The reap result and the reap event carry a start time and per-step
// durations.
func TestReapRecordsTimestampAndStepDurations(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	e.m.Prov = &clockProv{Provisioner: e.m.Prov, e: e, step: 3 * time.Second}
	start := e.now
	res := e.mustReap(ReapOptions{})
	if !res.Started.Equal(start.UTC()) {
		t.Errorf("started = %v, want %v", res.Started, start)
	}
	for _, k := range []string{"drop", "retry", "reclaim", "check", "create"} {
		if _, ok := res.StepsMS[k]; !ok {
			t.Errorf("steps_ms lacks %q: %+v", k, res.StepsMS)
		}
	}
	if res.StepsMS["create"] != 3000 {
		t.Errorf("create = %d ms, want 3000", res.StepsMS["create"])
	}
	_, evs := e.eventsByKind()
	var found bool
	for _, ev := range evs {
		if ev.Kind != "reap" {
			continue
		}
		found = true
		steps, ok := ev.Details["steps_ms"].(map[string]any)
		if !ok || steps["create"] != float64(3000) || ev.Details["started"] == nil {
			t.Errorf("reap event details = %+v", ev.Details)
		}
	}
	if !found {
		t.Error("no reap event")
	}
}

// A create that never returns ends at the run deadline: the reap does not
// wait for create-timeout, nothing is left broken (the next run creates it
// again), and the outcome is deadline.
func TestReapBoundsCreateAtRunDeadline(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Min = ptr(1) })
	blk := newBlocking(e.m.Prov)
	e.m.Prov = blk
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(100 * time.Millisecond)})
	if res.Outcome != ReapDeadline || len(res.Created) != 0 || len(res.Broken) != 0 {
		t.Fatalf("reap = %+v", res)
	}
	if e.count(state.Broken) != 0 || len(e.state().Worktrees) != 0 {
		t.Errorf("states = %+v", e.state().Worktrees)
	}
	rec, err := state.ReadReaperRecord(state.ReaperPath())
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := rec.Repos[e.m.Repo.Label]; !ok || !got.At.Equal(e.now.UTC()) {
		t.Errorf("the slow repository's entry = %+v (ok %v), want At %v", got, ok, e.now)
	}
}

// One repository whose create hangs does not hold back the record of the
// others: ReapAll returns at the deadline with every repository's entry
// stamped at its own reap.
func TestReapAllSlowCreateDoesNotDelayOtherRecords(t *testing.T) {
	e, _, f, mk := reapAllEnv(t)
	slow := mk
	mk = func(rp repo.Repo) (*Manager, error) {
		m, err := slow(rp)
		if err == nil && rp.Main == realPath(e.mainDir) {
			m.Cfg.Min = ptr(1)
			m.Prov = newBlocking(m.Prov)
		}
		return m, err
	}
	reg := state.Registry{Path: state.RegistryPath()}
	other := filepath.Join(t.TempDir(), "other")
	_ = other
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reapAllNow = func() time.Time { return clock }
	t.Cleanup(func() { reapAllNow = time.Now })

	results := ReapAll(t.Context(), f, reg, mk, ReapOptions{Deadline: e.now.Add(100 * time.Millisecond)})
	if len(results) == 0 {
		t.Fatal("no results")
	}
	rec, err := state.ReadReaperRecord(state.ReaperPath())
	if err != nil {
		t.Fatal(err)
	}
	slowRes := false
	for _, r := range results {
		if r.Repo == realPath(e.mainDir) {
			slowRes = true
			if r.Outcome != ReapDeadline {
				t.Errorf("slow repository outcome = %s", r.Outcome)
			}
		}
	}
	if !slowRes {
		t.Fatalf("slow repository missing from %+v", results)
	}
	if rec.Outcome != ReapDeadline || !rec.Ended.Equal(clock) {
		t.Errorf("run record = %+v", rec)
	}
	if got, ok := rec.Repos[e.m.Repo.Label]; !ok || got.Outcome != ReapDeadline {
		t.Errorf("slow repository entry = %+v (ok %v)", got, ok)
	}
}

// killedRemove deletes the tracked files of the worktree and then fails with
// slow git, as a git worktree remove killed by the reap deadline leaves it.
type killedRemove struct {
	provision.Provisioner
	on atomic.Bool
}

func (k *killedRemove) Remove(ctx context.Context, dir string) error {
	if k.on.Load() {
		_ = os.Remove(filepath.Join(dir, "tracked.txt"))
		return fmt.Errorf("git worktree remove: %w", gitrun.ErrTimedOut)
	}
	return k.Provisioner.Remove(ctx, dir)
}

// A worktree whose removal was killed partway (unlocked, tracked files
// deleted, nothing else) is removed by the next retry; the deleted files are
// not saved as work, so no preserved branch appears.
func TestReapBrokenRetryOfHalfRemovedWorktreeRemovesWithoutPreserving(t *testing.T) {
	e := newFakeEnv(t)
	e.commitFile("tracked.txt", "one\n")
	kr := &killedRemove{Provisioner: e.m.Prov}
	e.m.Prov = kr
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })

	kr.on.Store(true)
	e.mustReap(ReapOptions{})
	got, ok := e.worktreeOf(rec.ID)
	if !ok || got.Status != state.Broken || !got.RemovalStarted {
		t.Fatalf("after the killed removal: ok=%v %+v", ok, got)
	}
	if exists(filepath.Join(w.Path, "tracked.txt")) {
		t.Fatal("the fake removal did not delete the tracked file")
	}

	kr.on.Store(false)
	res := e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(w.Path) || len(res.Removed) != 1 {
		t.Errorf("retry: res=%+v present=%v", res, ok)
	}
	if b := e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-"); len(b) != 0 {
		t.Errorf("preserved branches: %v", b)
	}
}

// A lease that reuses an available worktree whose git status times out under
// host load shows only that git was slow: nothing was changed, so the worktree
// goes back to the pool as it was (not broken) and the requester gets a
// retry-later busy refusal; once git answers, the same worktree is leased.
func TestLeaseStatusTimeoutDoesNotBreakWorktree(t *testing.T) {
	tune := func(c *config.RepoConfig) { c.Reuse = true }
	e := newFakeEnv(t, tune)
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	before := e.state().Worktrees[0]
	calls := e.timeoutStatus()

	_, err := e.lease(LeaseRequest{Name: "b", Detach: true})
	if calls.Load() == 0 {
		t.Fatal("the unsaved-work check never ran")
	}
	var ce *Error
	if !errors.As(err, &ce) || ce.Name != "busy" {
		t.Fatalf("err = %v, want a busy refusal", err)
	}
	got := e.state().Worktrees
	if len(got) != 1 || got[0].Status != before.Status || got[0].Lease != nil || got[0].Status == state.Broken {
		t.Fatalf("worktree = %+v, want status %s with no lease", got, before.Status)
	}
	if strings.Contains(e.events(), `"kind":"broken"`) {
		t.Errorf("a broken event was written: %s", e.events())
	}

	e.fake.timeoutStatus.Store(false)
	rec2 := e.mustLease(LeaseRequest{Name: "b", Detach: true})
	if rec2.ID != rec.ID {
		t.Errorf("retry leased %s, want the same worktree %s", rec2.ID, rec.ID)
	}
}

// An unlocked worktree with no removal_started flag (an older build's
// half-removed tree) whose only changes are deleted tracked files is removed
// without preserving; the deletions are not work.
func TestReapBrokenRetryOfUnflaggedHalfRemovedWorktreeRemovesWithoutPreserving(t *testing.T) {
	e := newFakeEnv(t)
	e.commitFile("tracked.txt", "one\n")
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	w, _ := e.worktreeOf(rec.ID)
	e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })
	if err := e.m.Prov.Unlock(t.Context(), w.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(w.Path, "tracked.txt")); err != nil {
		t.Fatal(err)
	}

	res := e.mustReap(ReapOptions{})
	if _, ok := e.worktreeOf(rec.ID); ok || exists(w.Path) || len(res.Removed) != 1 {
		t.Errorf("retry: res=%+v present=%v", res, ok)
	}
	if b := e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-"); len(b) != 0 {
		t.Errorf("preserved branches: %v", b)
	}
}

// Real unsaved work in an unlocked broken worktree (a modified tracked file,
// or an untracked file next to the deletions) is still preserved.
func TestReapBrokenRetryOfUnlockedWorktreeWithRealWorkStillPreserves(t *testing.T) {
	for _, tc := range []struct {
		name  string
		touch func(dir string) error
	}{
		{"modified", func(d string) error { return os.WriteFile(filepath.Join(d, "tracked.txt"), []byte("two\n"), 0o644) }},
		{"untracked beside deletion", func(d string) error {
			if err := os.Remove(filepath.Join(d, "tracked.txt")); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(d, "mine.txt"), []byte("x\n"), 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newFakeEnv(t)
			e.commitFile("tracked.txt", "one\n")
			rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
			w, _ := e.worktreeOf(rec.ID)
			e.seed(func(st *state.State) { st.Worktrees[0].Status, st.Worktrees[0].Lease = state.Broken, nil })
			if err := e.m.Prov.Unlock(t.Context(), w.Path); err != nil {
				t.Fatal(err)
			}
			if err := tc.touch(w.Path); err != nil {
				t.Fatal(err)
			}
			e.mustReap(ReapOptions{})
			if b := e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-"); len(b) != 1 {
				t.Errorf("preserved branches = %v, want one", b)
			}
		})
	}
}

// slowStep advances the fake clock by step on every Remove.
type slowStep struct {
	provision.Provisioner
	e    *env
	step time.Duration
}

func (s *slowStep) Remove(ctx context.Context, dir string) error {
	s.e.now = s.e.now.Add(s.step)
	return s.Provisioner.Remove(ctx, dir)
}

// The retry step may use only a share of the reap deadline: after one retry
// spends it, the other broken worktree waits for the next reap and the reap is
// not reported late.
func TestReapRetryStepStopsAtItsShareOfTheDeadline(t *testing.T) {
	e := newFakeEnv(t)
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	b := e.mustLease(LeaseRequest{Name: "b", Owner: "o"})
	e.breakAll()
	e.m.Prov = &slowStep{Provisioner: e.m.Prov, e: e, step: 6 * time.Minute}

	res := e.mustReap(ReapOptions{Deadline: e.now.Add(10 * time.Minute)})
	_, okA := e.worktreeOf(a.ID)
	_, okB := e.worktreeOf(b.ID)
	if okA == okB {
		t.Fatalf("exactly one worktree should remain: a=%v b=%v res=%+v", okA, okB, res)
	}
	if res.Outcome == ReapDeadline {
		t.Errorf("outcome = %s, want the deadline left unreported", res.Outcome)
	}
}

// One stuck retry is cut at the retry share, not the whole deadline, and is
// left for the next reap.
func TestReapRetryStepBoundsOneStuckRetry(t *testing.T) {
	e := newFakeEnv(t)
	a := e.mustLease(LeaseRequest{Name: "a", Owner: "o"})
	e.breakAll()
	e.m.Prov = slowRemove{Provisioner: e.m.Prov, slowPath: a.WorktreePath}

	start := time.Now()
	// The bound has to leave room for a loaded host: the retry share is half
	// of the deadline, and the reap must end well before the whole deadline.
	res := e.mustReap(ReapOptions{Deadline: e.now.Add(10 * time.Second)})
	if took := time.Since(start); took > 9*time.Second {
		t.Errorf("reap took %s; the stuck retry used the whole deadline", took)
	}
	if _, ok := e.worktreeOf(a.ID); !ok {
		t.Error("the stuck worktree was dropped")
	}
	if res.Outcome == ReapDeadline {
		t.Errorf("outcome = %s", res.Outcome)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "share of the reap deadline") {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

// A stale index.lock is swept before the reclaim's unsaved-work check, so the
// reap reclaims the worktree instead of retrying it for ever.
func TestReapReclaimStaleIndexLockIsSweptBeforeUnsavedCheck(t *testing.T) {
	for _, expired := range []bool{false, true} {
		name := "released"
		if expired {
			name = "expired"
		}
		t.Run(name, func(t *testing.T) {
			e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
			rec := e.mustLease(LeaseRequest{Name: "a", Owner: "o", Detach: true, TTL: ptr(dur(t, "1h"))})
			w, _ := e.worktreeOf(rec.ID)
			if expired {
				e.write(w.Path, "work.txt", "mine\n")
				e.now = e.now.Add(2 * time.Hour)
			} else if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
				t.Fatal(err)
			}
			e.fake.staleLock.Store(true)
			res := e.mustReap(ReapOptions{})
			got, ok := e.worktreeOf(rec.ID)
			if !ok || got.Status != state.Available {
				t.Fatalf("worktree = ok=%v %+v, res=%+v", ok, got, res)
			}
			if !slices.Contains(res.Kept, rec.ID) {
				t.Errorf("kept = %v, want %s", res.Kept, rec.ID)
			}
			if e.fake.staleLock.Load() {
				t.Error("the stale lock was not swept")
			}
			if strings.Contains(e.events(), `"kind":"reclaim-retry"`) {
				t.Errorf("reclaim was retried:\n%s", e.events())
			}
			if expired && len(e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-")) == 0 {
				t.Error("the work was not preserved")
			}
		})
	}
}

// The reap's check of an available, once-leased worktree sweeps a stale lock
// before looking for work written since the lease ended.
func TestReapAvailableCheckStaleIndexLockIsSwept(t *testing.T) {
	e := newFakeEnv(t, func(c *config.RepoConfig) { c.Reuse, c.Min = true, ptr(1) })
	rec := e.mustLease(LeaseRequest{Name: "a", Detach: true})
	if _, err := e.m.Release(t.Context(), LeaseKey{LeaseID: str(rec.LeaseID)}); err != nil {
		t.Fatal(err)
	}
	e.mustReap(ReapOptions{})
	w, _ := e.worktreeOf(rec.ID)
	if w.Status != state.Available {
		t.Fatalf("worktree = %+v, want available", w)
	}
	e.write(w.Path, "work.txt", "mine\n")
	e.fake.staleLock.Store(true)
	e.mustReap(ReapOptions{})
	if len(e.fake.branchesWithPrefix("pg-gwm/dirty-reaped-")) == 0 {
		t.Error("the work was not preserved")
	}
	if got, ok := e.worktreeOf(rec.ID); !ok || got.Status == state.Broken {
		t.Errorf("worktree = ok=%v %+v", ok, got)
	}
}

func incompleteRunsOf(t *testing.T, label string) int {
	t.Helper()
	rec, err := state.ReadReaperRecord(state.ReaperPath())
	if err != nil {
		t.Fatal(err)
	}
	e, ok := rec.Repos[label]
	if !ok {
		t.Fatalf("no entry for %s in %+v", label, rec.Repos)
	}
	return e.IncompleteRuns
}

// One scheduled run writes a repository's entry twice (the repository's own
// reap and the run record); two deadline runs are two incomplete runs, not four.
func TestReapAllCountsOneIncompleteRunPerRun(t *testing.T) {
	e, _, f, mk := reapAllEnv(t)
	slow := mk
	mk = func(rp repo.Repo) (*Manager, error) {
		m, err := slow(rp)
		if err == nil && rp.Main == realPath(e.mainDir) {
			m.Cfg.Min = ptr(1)
			m.Prov = newBlocking(m.Prov)
		}
		return m, err
	}
	reg := state.Registry{Path: state.RegistryPath()}
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reapAllNow = func() time.Time { return clock }
	t.Cleanup(func() { reapAllNow = time.Now })

	for run := 1; run <= 2; run++ {
		results := ReapAll(t.Context(), f, reg, mk, ReapOptions{Deadline: e.now.Add(100 * time.Millisecond)})
		found := false
		for _, r := range results {
			if r.Repo == realPath(e.mainDir) {
				found = true
				if r.Outcome != ReapDeadline {
					t.Fatalf("run %d outcome = %s, want deadline", run, r.Outcome)
				}
			}
		}
		if !found {
			t.Fatalf("run %d: repository missing from %+v", run, results)
		}
		if got := incompleteRunsOf(t, e.m.Repo.Label); got != run {
			t.Fatalf("after %d deadline runs IncompleteRuns = %d, want %d", run, got, run)
		}
		e.now = e.now.Add(10 * time.Minute)
		clock = clock.Add(10 * time.Minute)
	}
}

// A repository newManager cannot open is written through pathEntry, which has
// no Manager; each run still counts once, and an entry written before the
// count existed (no Started) starts from its stored count.
func TestReapAllCountsConsecutiveManagerErrors(t *testing.T) {
	e := newFakeEnv(t)
	f := config.File{Repos: map[string]config.RepoConfig{e.mainDir: {}}}
	mk := func(repo.Repo) (*Manager, error) { return nil, errors.New("no manager") }
	reg := state.Registry{Path: state.RegistryPath()}
	label := repo.PathLabel(realPath(e.mainDir))
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reapAllNow = func() time.Time { return clock }
	t.Cleanup(func() { reapAllNow = time.Now })

	// An entry from before this change: no Started, no count.
	if err := state.UpdateRepoReap(t.Context(), state.ReaperPath(), state.RepoReap{Label: label, At: clock, Outcome: ReapCompleted}); err != nil {
		t.Fatal(err)
	}
	ReapAll(t.Context(), f, reg, mk, ReapOptions{})
	if got := incompleteRunsOf(t, label); got != 1 {
		t.Fatalf("after one error over an entry with a zero Started: %d, want 1", got)
	}
	clock = clock.Add(10 * time.Minute)
	ReapAll(t.Context(), f, reg, mk, ReapOptions{})
	if got := incompleteRunsOf(t, label); got != 2 {
		t.Fatalf("after two error runs: %d, want 2", got)
	}
}
