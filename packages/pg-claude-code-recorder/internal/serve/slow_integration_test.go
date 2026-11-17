//go:build integration

package serve

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/proc"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/server"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/watcher"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/wire"
	"go.uber.org/goleak"
)

// The first backfill group-commits: over N new files the journal commits are at
// most about N/backfillBatch (plus the files that fall back to the ordinary
// path, none here), not one or more per file. Group commit applies in clone
// mode; on a volume without clone the files take the byte-mode path and the
// test has nothing to measure.
func TestBackfillGroupCommitsFirstCopies(t *testing.T) {
	e := newEnv(t, false)
	d, err := Open(Options{Config: e.cfg, Logger: NewLogger(e.log), NoEvents: true, Version: "test", Procs: e.procs, Clone: copyClone{}})
	if err != nil {
		t.Fatal(err)
	}
	e.d = d
	defer func() { _ = d.Close() }()
	n := 3*backfillBatch + 5
	var files []watcher.FileInfo
	base := time.Now()
	for i := 0; i < n; i++ {
		p := e.transcript(fmt.Sprintf("s-%03d.jsonl", i), fmt.Sprintf("{\"n\":%d}\n", i), base.Add(-time.Duration(i)*time.Second))
		files = append(files, watcher.FileInfo{Path: p, ModTime: base.Add(-time.Duration(i) * time.Second), Size: 1})
	}
	var commits atomic.Int64
	d.st.OnCommit(func() { commits.Add(1) })
	d.backfill(d.rootCtx(), files)
	if !d.backfillDone.Load() {
		t.Fatal("backfill did not finish")
	}
	got := commits.Load()
	max := int64((n + backfillBatch - 1) / backfillBatch)
	if got > max {
		t.Fatalf("journal commits = %d for %d files, want at most %d (one per batch of %d)", got, n, max, backfillBatch)
	}
	all, err := d.st.AllFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != n {
		t.Fatalf("recorded files = %d, want %d", len(all), n)
	}
	// Every file is whole.
	for _, f := range all {
		g, err := d.st.Generation(f.ID, f.CurGen)
		if err != nil || g.CopyOffset == 0 {
			t.Fatalf("file %d generation %+v err %v", f.ID, g, err)
		}
		if _, err := os.Stat(filepath.Join(d.st.Dir(), "copies", fmt.Sprintf("%d.%d", f.ID, f.CurGen))); err != nil {
			t.Fatal(err)
		}
	}
}

// A header at the clamp floor ends a statement that never returns with
// query_timeout, well before query.timeout, and counts as a deadline cancel.
// The header "1" is clamped up to wire.MinDeadline (1 s), a production constant
// and the point of the test, so this test waits 1 s by design (measured 1.04 s
// plain, 1.13 s -race) and cannot be shortened without changing that constant.
func TestDeadlineHeaderAtTheFloorTimesOutARealStatement(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	d.srv = server.New(d.obs, d.cfg.Clients, d.hello)
	d.srv.SetQueryTimeout(d.cfg.QueryTimeout)
	spinOp(d)

	code, body := postHeader(d, "test.spin", "1")
	if code != http.StatusGatewayTimeout || !strings.Contains(body, wire.ErrQueryTimeout) {
		t.Fatalf("answered %d %s, want query_timeout", code, body)
	}
	if v, _ := d.obs.Reg.Counter(obs.MRequestCancelled, map[string]string{"op": "test.spin", "reason": "deadline"}); v != 1 {
		t.Fatalf("deadline cancels %v", v)
	}
	if v, _ := d.obs.Reg.Counter(obs.MQueryTimeouts, map[string]string{"op": "test.spin"}); v != 1 {
		t.Fatalf("query_timeouts_total %v", v)
	}
	// The connection went back to the pool clean: a read after it succeeds.
	if err := d.st.ReadTx(func(r *store.Reader) error {
		var n int
		return r.Q().QueryRow(`SELECT 1`).Scan(&n)
	}); err != nil {
		t.Fatalf("read after the timeout: %v", err)
	}
}

// Daemon.Close closes the process table when it can be closed, so the kqueue
// loop (started by the first watch) is gone afterwards.
//
// The real table is the thing under test, so the fake proc.System of the other
// tests cannot stand in: only the real one has a kqueue loop whose goroutine
// can leak. The 1 s (measured 1.02 s plain, 1.11 s -race) is Real.Close waiting
// for that loop's own one-second wake, a production interval; it is not a test
// number and stays.
func TestDaemonCloseStopsTheProcessTableLoop(t *testing.T) {
	opt := goleak.IgnoreCurrent()
	e := newEnv(t, false)
	real := proc.NewReal()
	d, err := Open(Options{Config: e.cfg, Logger: NewLogger(e.log), NoEvents: true, Version: "test", Procs: real})
	if err != nil {
		t.Fatal(err)
	}
	e.d = d
	stop, err := real.Watch(os.Getpid(), func(time.Time) {}) // starts the loop where there is one
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := goleak.Find(opt); err != nil {
		t.Fatalf("a process-table goroutine outlived Daemon.Close: %v", err)
	}
}

// A steady-state lazy coverage pass must not allocate the per-file lag maps
// each time: the per-pass allocation count and bytes stay under a bound that
// the former per-call map build (one entry per file) would exceed by far.
func TestCoverageLazyDoesNotRebuildPerFileLagMaps(t *testing.T) {
	e := newEnv(t, false)
	d := e.open(t)
	seedFiles(t, d, e.claude, 2000)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = e.open(t)
	defer func() { _ = d.Close() }()
	ctx := context.Background()
	run := func() {
		if _, err := d.computeCoverageFrom(ctx, &d.st.Reader, "summary", false, statLazy, 0); err != nil {
			t.Fatal(err)
		}
	}
	run() // warm the status cache and the pooled maps
	var before, after runtime.MemStats
	const passes = 10
	runtime.ReadMemStats(&before)
	for i := 0; i < passes; i++ {
		run()
	}
	runtime.ReadMemStats(&after)
	perPass := (after.TotalAlloc - before.TotalAlloc) / passes
	t.Logf("bytes per lazy coverage pass (2000 files): %d", perPass)
	// Two per-file maps of 2000 entries cost well over 100 KiB per pass.
	const maxBytes = 40 << 10
	if perPass > maxBytes {
		t.Fatalf("a lazy coverage pass allocated %d bytes, want at most %d", perPass, maxBytes)
	}
}

// Each production loop body is driven once through its real loop function (the
// goroutine body Start launches, fed by the ticker seam) and its run counter
// rises by exactly one.
func TestEachProductionLoopRecordsExactlyOneRunPerTick(t *testing.T) {
	cases := []struct {
		name   string
		tick   string   // the seam name the test fires
		passes []string // loops the tick records
		run    func(*Daemon)
		mod    func(*env)
	}{
		{"settle tick and its removal pass", obs.LoopSettleTick, []string{obs.LoopRemovalPass, obs.LoopSettleTick}, (*Daemon).settleLoop, func(e *env) { e.cfg.SettleMode = "scan"; e.cfg.RemoveEnable = true }},
		{"refresh gauges", obs.LoopRefreshGauges, []string{obs.LoopRefreshGauges}, (*Daemon).refreshLoop, nil},
		{"wal checkpoint", obs.LoopWALCheckpoint, []string{obs.LoopWALCheckpoint}, (*Daemon).walCheckpointLoop, nil},
		{"tracker tick and poll", obs.LoopTrackerTick, []string{obs.LoopTrackerTick, obs.LoopTrackerPoll}, (*Daemon).trackLoop, nil},
		{"doctor", obs.LoopDoctor, []string{obs.LoopDoctor}, (*Daemon).doctorLoop, func(e *env) { e.cfg.DoctorInterval = time.Hour }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, d, f := seamDaemon(t, c.mod)
			startLoop(d, func() { c.run(d) })
			f.fire(t, c.tick, c.passes...)
			for _, l := range c.passes {
				if got := loopRuns(d, l, "ok") + loopRuns(d, l, "error"); got != 1 {
					t.Errorf("%s runs = %v after one tick, want 1", l, got)
				}
				if h := d.obs.Reg.HistL(obs.MLoopDuration, loopLabels(l)); h == nil || h.Samples != 1 {
					t.Errorf("%s duration samples %+v, want 1", l, h)
				}
			}
		})
	}
}

// The sweep and the first catch-up stay under the configured cap on the daemon's
// clock and still ingest every file.
func TestSweepAndCatchUpRespectTheCapAndStillFinish(t *testing.T) {
	const rate, files = 10, 30
	e, d, clk := fakeClockDaemon(t, func(e *env) { e.cfg.MaxFilesPerSecond = rate })
	old := clk.Now().Add(-time.Hour)
	for i := 0; i < files; i++ {
		e.transcript(fmt.Sprintf("f%02d.jsonl", i), "{\"type\":\"user\"}\n", old)
	}
	start := clk.Now()
	// The pacer waits on the clock; the fake clock advances only when told to.
	stopAdv := make(chan struct{})
	defer close(stopAdv)
	go func() {
		for {
			select {
			case <-stopAdv:
				return
			default:
			}
			if clk.Waiters() > 0 {
				clk.Advance(10 * time.Millisecond)
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	if err := d.Watcher().Rescan(); err != nil {
		t.Fatal(err)
	}
	// One pass ingests each file twice (catch-up, then the sweep's own event on
	// the first sweep); both are paced against the same cap.
	min := time.Duration(2*files-1) * time.Second / rate
	if got := clk.Now().Sub(start); got < min {
		t.Fatalf("pass took %v on the fake clock, cap %d/s over %d ingests needs at least %v", got, rate, 2*files, min)
	}
	n := ingestCount(d, "copied") + ingestCount(d, "new_generation") + ingestCount(d, "unchanged")
	if n < files {
		t.Fatalf("only %v of %d files ingested", n, files)
	}
}

// A small, old, unchanged snapshot file (the registry and session-mode JSON
// files: about half of the files a real sweep walks) is skipped without being
// opened, like a large one. This is the regression guard for sweeps that
// re-ingested every small snapshot file every time.
func TestUnchangedSmallSnapshotIsNotOpened(t *testing.T) {
	for _, size := range []int{10, 64 << 10, largeSnap} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := newSnapEnv(t, size)
			for i := range 3 {
				if n := s.opensDuring(t); n != 0 {
					t.Fatalf("sweep %d opened %d source files over unchanged files, want 0", i, n)
				}
			}
			before := ingestCount(s.d, "snapshot")
			s.write(strings.Repeat("b", size)) // same size, new content, mtime restored to old
			if err := os.Chtimes(s.path, time.Now().Add(-30*time.Minute), time.Now().Add(-30*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if n := s.opensDuring(t); n == 0 {
				t.Fatal("a small snapshot file with a new mtime was not opened")
			}
			if got := ingestCount(s.d, "snapshot") - before; got != 1 {
				t.Fatalf("changed snapshot stored %v times, want 1", got)
			}
		})
	}
}

// A status call that hits the cache must allocate a small constant number of
// objects, independent of how many files the store holds. A change that makes
// the call rebuild or copy a per-file structure fails here at once. The bound is
// a modest margin over the measured count (see the log line).
func TestCacheHitStatusAllocatesAConstantNumberOfObjects(t *testing.T) {
	const maxStatusAllocs = 40 // measured 31 for both sizes
	const maxRowsAllocs = 0    // a statusRows cache hit returns the cached slices
	count := func(files int) (status, rows float64) {
		e := newEnv(t, false)
		d := e.open(t)
		defer func() { _ = d.Close() }()
		commitFixture(t, d, filepath.Join(e.claude, "projects", "example-proj"), files)
		if err := d.refreshStatus(); err != nil {
			t.Fatal(err)
		}
		err := d.st.ReadTxCtx(context.Background(), func(rd *store.Reader) error {
			_, _, e := d.statusRows(context.Background(), rd)
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		status = testing.AllocsPerRun(20, func() {
			if _, werr := d.opStatus(context.Background(), nil); werr != nil {
				t.Fatal(werr)
			}
		})
		rows = testing.AllocsPerRun(20, func() {
			if _, _, err := d.statusRows(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
		})
		return status, rows
	}
	s1, r1 := count(10)
	s2, r2 := count(400)
	t.Logf("opStatus allocs: %.0f (10 files), %.0f (400 files); statusRows hit allocs: %.0f, %.0f", s1, s2, r1, r2)
	if s1 > maxStatusAllocs || s2 > maxStatusAllocs {
		t.Fatalf("a cache-hit status call allocated %.0f and %.0f objects, want at most %d", s1, s2, maxStatusAllocs)
	}
	if s2 > s1+2 {
		t.Fatalf("status allocations grew with the file count: %.0f for 10 files, %.0f for 400", s1, s2)
	}
	if r1 > maxRowsAllocs || r2 > maxRowsAllocs {
		t.Fatalf("a statusRows cache hit allocated %.0f and %.0f objects, want %d", r1, r2, maxRowsAllocs)
	}
}

// After every step of a randomized sequence of inserts (ids arriving out of
// order), copy commits, state changes, deletes, un-deletes by identity, path
// changes, a large batch and rolled back writes, the cache equals a fresh
// AllFiles. The chunks are tiny so the splits and merges happen.
func TestStatusRowsCacheEqualsAFreshAllFilesThroughARandomSequence(t *testing.T) {
	smallChunks(t, 4)
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	rng := rand.New(rand.NewSource(7))
	dir := filepath.Join(e.claude, "projects", "example-proj")
	var ids []int64
	have := map[int64]bool{}
	newID := func() int64 {
		for {
			id := int64(500000 + rng.Intn(400)) // out of order, with gaps
			if !have[id] {
				have[id] = true
				ids = append(ids, id)
				return id
			}
		}
	}
	at := int64(1)
	insert := func() {
		id := newID()
		at++
		recs := []*store.Rec{
			{T: store.TFile, At: at, File: id, Source: "transcript", Mode: "append", Size: 10},
			{T: store.TPath, At: at, File: id, Path: filepath.Join(dir, strconv.FormatInt(id, 10)+".jsonl")},
			{T: store.TGen, At: at, File: id, Gen: 1},
		}
		if err := d.st.Commit(recs...); err != nil {
			t.Fatal(err)
		}
	}
	for range 6 {
		insert()
	}
	checkAgainstFresh(t, d, "initial")
	for step := 0; step < 200; step++ {
		at++
		pick := func() int64 { return ids[rng.Intn(len(ids))] }
		var recs []*store.Rec
		label := ""
		switch op := rng.Intn(11); op {
		case 0, 1:
			insert()
			label = "insert"
		case 2:
			f := pick()
			recs = []*store.Rec{{T: store.TCommit, At: at, File: f, Gen: 1, From: 0, To: at, Size: at}}
			label = "commit"
		case 3:
			recs = []*store.Rec{{T: store.TState, At: at, File: pick(), State: "copy_mismatch"}}
			label = "state"
		case 4:
			f := pick()
			recs = []*store.Rec{{T: store.TTomb, At: at, File: f, Path: "/gone"}}
			label = "deleted"
		case 5:
			recs = []*store.Rec{{T: store.TIdent, At: at, File: pick(), Dev: 3, Ino: uint64(at), Birth: at}}
			label = "ident (un-delete)"
		case 6:
			f := pick()
			recs = []*store.Rec{{T: store.TPath, At: at, File: f, Path: filepath.Join(dir, "moved"+strconv.FormatInt(at, 10)+".jsonl")}}
			label = "path"
		case 7:
			recs = []*store.Rec{{T: store.TSnap, At: at, File: pick(), Version: int(at), Size: at}}
			label = "snapshot"
		case 8: // a large batch of mixed records, the shape of a bulk rebuild
			for range 40 {
				f := pick()
				recs = append(recs, &store.Rec{T: store.TCommit, At: at, File: f, Gen: 1, From: 0, To: at, Size: at})
			}
			label = "batch"
		case 9: // a rolled back write: the epoch moves and the cache must start over
			if err := d.st.WithWrite("", func(*sql.Tx) error { return errors.New("undo") }); err == nil {
				t.Fatal("the failing write returned nil")
			}
			label = "rollback"
		default:
			recs = []*store.Rec{{T: store.TStage, At: at, Session: "s", State: store.StageHeld}}
			label = "stage (no file)"
		}
		if len(recs) > 0 {
			if err := d.st.Commit(recs...); err != nil {
				t.Fatal(err)
			}
		}
		checkAgainstFresh(t, d, "step "+strconv.Itoa(step)+" "+label)
	}
	// The forced full path (the flag the existing tests use) also equals a fresh read.
	d.rowsOK = false
	checkAgainstFresh(t, d, "forced full")
}

// Readers iterate a published view while refreshes publish new ones (run with
// -race): a view is never written after it is published.
func TestStatusRowsReadersIterateAPublishedViewDuringARefresh(t *testing.T) {
	smallChunks(t, 8)
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	commitFixture(t, d, filepath.Join(e.claude, "projects", "example-proj"), 60)
	v := viewNow(t, d)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				sum := int64(0)
				for f := range v.All() {
					sum += f.LastSize
				}
				_ = sum
			}
		}()
	}
	for i := int64(0); i < 60; i++ {
		if err := d.st.Commit(&store.Rec{T: store.TCommit, At: 100 + i, File: 200001 + i%60, Gen: 1, From: 0, To: 1000 + i, Size: 1000 + i}); err != nil {
			t.Fatal(err)
		}
		_ = viewNow(t, d)
	}
	close(stop)
	wg.Wait()
	checkAgainstFresh(t, d, "after the readers")
}

// One file-only commit must allocate a small fraction of what rebuilding the
// whole table did (the figure the old per-commit AllFiles rebuild cost).
func TestStatusRowsOneChangeAllocatesAFractionOfAWholeRead(t *testing.T) {
	const files = 600 // 12 chunks of 50: one change copies about a twelfth
	smallChunks(t, 50)
	e := newEnv(t, false)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	commitFixture(t, d, filepath.Join(e.claude, "projects", "example-proj"), files)
	checkAgainstFresh(t, d, "warm")
	bytesOf := func(fn func()) uint64 {
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		fn()
		runtime.ReadMemStats(&b)
		return b.TotalAlloc - a.TotalAlloc
	}
	whole := bytesOf(func() {
		if _, err := d.st.AllFiles(); err != nil {
			t.Fatal(err)
		}
	})
	if err := d.st.Commit(&store.Rec{T: store.TCommit, At: 77, File: 200100, Gen: 1, From: 0, To: 7, Size: 7}); err != nil {
		t.Fatal(err)
	}
	incr := bytesOf(func() { _ = viewNow(t, d) })
	t.Logf("whole read %d bytes, one-change refresh %d bytes (%.1f%%)", whole, incr, 100*float64(incr)/float64(whole))
	if incr*5 > whole {
		t.Fatalf("one-change refresh allocated %d bytes, more than 20%% of the %d of a whole read", incr, whole)
	}
}

// A sweep aborted part-way leaves the store consistent: the next sweep ingests
// everything, and the result equals an uninterrupted run over the same corpus.
func TestSweepAbortThenNextSweepIngestsEverything(t *testing.T) {
	const n = 30
	e := newEnv(t, false)
	e.cfg.MaxFilesPerSecond = 100
	paceCorpus(e, n)
	d := e.open(t)
	defer func() { _ = d.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel) // inside the paced catch-up
	if err := d.w.RescanContext(ctx); !errors.Is(err, watcher.ErrSweepAborted) {
		t.Fatalf("first sweep err = %v, want ErrSweepAborted", err)
	}
	if err := d.w.Rescan(); err != nil {
		t.Fatal(err)
	}
	got, err := d.coverage("files")
	if err != nil {
		t.Fatal(err)
	}

	ref := newEnv(t, false)
	paceCorpus(ref, n)
	rd := ref.open(t)
	defer func() { _ = rd.Close() }()
	if err := rd.w.Rescan(); err != nil {
		t.Fatal(err)
	}
	want, err := rd.coverage("files")
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != want.Files || got.Files != n || got.Backfill.Copied != want.Backfill.Copied {
		t.Fatalf("after abort+resweep files %d copied %d; uninterrupted files %d copied %d", got.Files, got.Backfill.Copied, want.Files, want.Backfill.Copied)
	}
}

// Real SQLite: a WAL over the limit with every frame checkpointed is truncated
// and wal_bytes follows; with a limit above the WAL nothing is attempted.
func TestMaybeTruncateShrinksARealWAL(t *testing.T) {
	d, clk, _ := tickEnv()
	dir := t.TempDir()
	s, err := store.Open(dir, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for i := 0; i < 200; i++ {
		if err := s.Commit(&store.Rec{T: store.TFile, At: 1, File: s.NewFileID(), Source: "x", Mode: "append"}); err != nil {
			t.Fatal(err)
		}
	}
	wal := filepath.Join(dir, store.DBName+"-wal")
	fi, err := os.Stat(wal)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("setup: WAL %v %v", fi, err)
	}
	d.st = s
	d.cfg = config.Config{StateDir: dir, WALTruncateAbove: fi.Size() + 1}
	d.backfillDone.Store(true)
	d.maybeTruncate()
	if truncCount(d, "ok") != 0 {
		t.Fatal("attempted at a WAL below the threshold")
	}
	d.cfg.WALTruncateAbove = 1
	clk.Advance(time.Minute)
	d.maybeTruncate()
	if truncCount(d, "ok") != 1 {
		t.Fatalf("ok=%v busy=%v error=%v", truncCount(d, "ok"), truncCount(d, "busy"), truncCount(d, "error"))
	}
	fi, err = os.Stat(wal)
	if err != nil || fi.Size() > store.JournalSizeLimit {
		t.Fatalf("WAL after TRUNCATE %v %v", fi, err)
	}
	if v, _ := d.obs.Reg.Gauge(obs.MWALBytes, nil); v != float64(fi.Size()) {
		t.Fatalf("wal_bytes = %v, file is %d", v, fi.Size())
	}
}
