//go:build integration

package settle

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/copier"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/faults"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/lifecycle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/scope"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store/countdriver"
	_ "modernc.org/sqlite"
)

// A process that dies after the archive is flushed and before the "removal
// pending" record is committed must not have touched Claude's directory: the
// archive flush runs before the removal decision and before any rename.
func TestCrashBetweenArchiveFlushAndPendingRecordRemovesNothing(t *testing.T) {
	e := newRemoveEnv(t, false)
	content := e.oldSettled(6, removeAge+time.Hour)
	disarm := faults.ArmPanic("remove.before-pending")
	crashed := faults.Recover(func() { _, _ = e.sett.Remove(RemoveOptions{Sessions: []string{sess}}) })
	disarm()
	if !crashed {
		t.Fatal("the point between the archive flush and the pending record was not reached")
	}
	if e.readOrig(e.transcript()) != content {
		t.Fatal("the original changed before the pending record was committed")
	}
	e.crash()
	if got := e.stage(); got != StageSettled {
		t.Fatalf("stage after the crash and recovery = %s, want settled (no removal decision was made)", got)
	}
	if e.readOrig(e.transcript()) != content {
		t.Fatal("the original is gone after recovery")
	}
	// The next removal pass flushes the archive again and completes.
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		t.Fatalf("removal after recovery: %+v", rep)
	}
	if e.exists(e.transcript()) {
		t.Fatal("the original is still there after a completed removal")
	}
}

// A reader that pins an older snapshot of the WAL, with a write committed after
// it, keeps a TRUNCATE checkpoint from finishing. Removal does not checkpoint
// the index, so it must still succeed: the archive is flushed and the "removal
// pending" record is committed FULL (journal fsync), neither of which waits for
// a reader. This is the state a busy daemon is always in.
func TestRemovalSucceedsWhileAReaderPinsTheWAL(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(6, removeAge+time.Hour)
	rd, err := e.st.Read().BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Rollback() }()
	var n int
	if err := rd.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM files`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	// A write after the reader's snapshot: a checkpoint cannot truncate past it.
	if err := e.st.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `INSERT INTO meta(key,value) VALUES('barrier_probe','1') ON CONFLICT(key) DO UPDATE SET value='1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Prove the setup pins the WAL: the checkpoint the removal path used to run
	// reports busy while the reader is open.
	if err := e.st.Barrier(); err == nil {
		t.Fatal("the held reader did not pin the WAL, so this test proves nothing")
	}
	rep := e.remove(sess)
	if len(rep.Removed) != 1 {
		t.Fatalf("removal with a reader pinning the WAL: %+v (skipped %v)", rep, e.skipReasons(rep, sess))
	}
	if e.exists(e.transcript()) {
		t.Fatal("the original is still there after a completed removal")
	}
	if got := e.stage(); got != store.StageRemoved {
		t.Fatalf("stage = %s, want %s", got, store.StageRemoved)
	}
}

func TestChangedSinceSettleEquivalentToTheAllGenerationsOracle(t *testing.T) {
	type fixture struct {
		name string
		want bool
		make func(e *csEnv) *conv
	}
	snap := func(gen int, size int64) store.File {
		return store.File{ID: 9001, Mode: "snapshot", CurGen: gen, LastSize: size}
	}
	fixtures := []fixture{
		{"unlisted file", true, func(e *csEnv) *conv {
			a, b := e.appendFile(1, 10), e.appendFile(1, 5)
			e.settle("s", mf(a, 1, 10))
			return &conv{session: "s", files: []store.File{a, b}}
		}},
		{"snapshot different gen", true, func(e *csEnv) *conv {
			e.settle("s", store.ManifestFile{File: 9001, Mode: "snapshot", Gen: 1, Size: 7})
			return &conv{session: "s", files: []store.File{snap(2, 7)}}
		}},
		{"snapshot different size", true, func(e *csEnv) *conv {
			e.settle("s", store.ManifestFile{File: 9001, Mode: "snapshot", Gen: 1, Size: 7})
			return &conv{session: "s", files: []store.File{snap(1, 8)}}
		}},
		{"snapshot equal", false, func(e *csEnv) *conv {
			e.settle("s", store.ManifestFile{File: 9001, Mode: "snapshot", Gen: 1, Size: 7})
			return &conv{session: "s", files: []store.File{snap(1, 7)}}
		}},
		{"append different gen", true, func(e *csEnv) *conv {
			a := e.appendFile(2, 10)
			e.settle("s", mf(a, 1, 10))
			return &conv{session: "s", files: []store.File{a}}
		}},
		{"append different offset", true, func(e *csEnv) *conv {
			a := e.appendFile(1, 12)
			e.settle("s", mf(a, 1, 10))
			return &conv{session: "s", files: []store.File{a}}
		}},
		{"append equal", false, func(e *csEnv) *conv {
			a := e.appendFile(1, 10)
			e.settle("s", mf(a, 1, 10))
			return &conv{session: "s", files: []store.File{a}}
		}},
		{"no generation row equals offset zero", false, func(e *csEnv) *conv {
			a := e.missingGen(1)
			e.settle("s", mf(a, 1, 0))
			return &conv{session: "s", files: []store.File{a}}
		}},
		{"no generation row against a nonzero manifest size", true, func(e *csEnv) *conv {
			a := e.missingGen(1)
			e.settle("s", mf(a, 1, 5))
			return &conv{session: "s", files: []store.File{a}}
		}},
		{"manifest fails to unmarshal", true, func(e *csEnv) *conv {
			a := e.appendFile(1, 10)
			e.settleRaw("s", []byte(`"not an object"`))
			return &conv{session: "s", files: []store.File{a}}
		}},
		{"no settled row", false, func(e *csEnv) *conv {
			a := e.appendFile(1, 10)
			return &conv{session: "s", files: []store.File{a}}
		}},
	}
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			e := newCSEnv(t)
			c := fx.make(e)
			old := oldChangedSinceSettle(e.st, c)
			got := e.s.changedSinceSettle(c)
			if got != old {
				t.Fatalf("new %v, oracle %v", got, old)
			}
			if got != fx.want {
				t.Fatalf("got %v, want %v", got, fx.want)
			}
		})
	}

	// Store.Close leaves nil handles (a query after it panics), so the store
	// error is induced by dropping the settled table out from under it.
	t.Run("store error on the settled read is unchanged", func(t *testing.T) {
		e := newCSEnv(t)
		a := e.appendFile(1, 12)
		e.settle("s", mf(a, 1, 10))
		c := &conv{session: "s", files: []store.File{a}}
		dropTable(t, e.st, "settled")
		if old, got := oldChangedSinceSettle(e.st, c), e.s.changedSinceSettle(c); old || got {
			t.Fatalf("new %v, oracle %v, want both false", got, old)
		}
	})
}

func TestChangedSinceSettleWorkIsBoundedByTheConversation(t *testing.T) {
	measure := func(t *testing.T, unrelated int) (rows, queries int64, nAppend int) {
		e := newCSEnv(t)
		var files []store.File
		var mfs []store.ManifestFile
		for i := 0; i < 3; i++ {
			f := e.appendFile(1, int64(10+i))
			files = append(files, f)
			mfs = append(mfs, mf(f, 1, int64(10+i)))
		}
		e.settle("s", mfs...)
		for i := 0; i < unrelated; i += 500 {
			var recs []*store.Rec
			for j := 0; j < 500 && i+j < unrelated; j++ {
				id := e.st.NewFileID()
				recs = append(recs,
					&store.Rec{T: store.TFile, At: 10, File: id, Source: "claude-transcript", Mode: "append", Dev: 2, Ino: uint64(id)},
					&store.Rec{T: store.TGen, At: 11, File: id, Gen: 1, Method: "bytes", Reason: "first"})
			}
			if err := e.st.Commit(recs...); err != nil {
				t.Fatal(err)
			}
		}
		c := &conv{session: "s", files: files}
		e.cnt.Reset()
		if e.s.changedSinceSettle(c) {
			t.Fatal("unexpectedly changed")
		}
		return e.cnt.RowsRead(), e.cnt.Queries(), len(files)
	}
	r0, q0, n := measure(t, 0)
	r2k, q2k, _ := measure(t, 2000)
	if r0 != r2k {
		t.Fatalf("RowsRead depends on the table size: %d with 0 unrelated rows, %d with 2000", r0, r2k)
	}
	if max := int64(n + 1); q0 > max || q2k > max {
		t.Fatalf("queries %d / %d, want at most %d", q0, q2k, max)
	}
}

func TestEveryFileStateWriteFeedsTheDirtySet(t *testing.T) {
	t.Run("copy commit carries the new offset", func(t *testing.T) {
		e := newEnv(t, false)
		content := e.seed(3, time.Hour)
		if got := e.wantDirty("first copy"); got[sess] != int64(len(content)) {
			t.Fatalf("offset %d, want %d", got[sess], len(content))
		}
		more := line(9)
		e.write(e.transcript(), more, e.clk.Now(), true)
		e.ingest(e.transcript())
		if got := e.wantDirty("append"); got[sess] != int64(len(content+more)) {
			t.Fatalf("offset %d, want %d", got[sess], len(content+more))
		}
	})
	t.Run("backfill batch", func(t *testing.T) {
		e := newEnv(t, false)
		e.write(e.transcript(), line(1), e.clk.Now(), false)
		for _, r := range e.cp.IngestBatch([]string{e.path(e.transcript())}) {
			if r.Err != nil {
				t.Fatal(r.Err)
			}
		}
		if got := e.wantDirty("batch"); got[sess] != int64(len(line(1))) {
			t.Fatalf("offset %d", got[sess])
		}
	})
	t.Run("tombstone through a sweep", func(t *testing.T) {
		e := newEnv(t, false)
		e.seed(2, time.Hour)
		e.drain()
		if err := os.Remove(e.path(e.transcript())); err != nil {
			t.Fatal(err)
		}
		if err := e.cp.SweepMissing(map[copier.Identity]bool{}); err != nil {
			t.Fatal(err)
		}
		e.wantDirty("tombstone")
	})
	t.Run("doctor generation", func(t *testing.T) {
		e := newEnv(t, false)
		e.seed(5, time.Hour)
		file := e.fileID()
		f, _ := e.st.File(file)
		cp := e.st.CopyPath(file, f.CurGen)
		b, _ := os.ReadFile(cp)
		b[10] ^= 0xff
		if err := os.WriteFile(cp, b, 0o600); err != nil {
			t.Fatal(err)
		}
		e.drain()
		if _, err := e.sett.Doctor(); err != nil {
			t.Fatal(err)
		}
		e.wantDirty("doctor new generation")
	})
	t.Run("settler generation (torn tail)", func(t *testing.T) {
		e := newEnv(t, false)
		e.seed(2, 48*time.Hour)
		partial := `{"type":"user","uuid":"t2","sess`
		e.write(e.transcript(), partial, e.clk.Now().Add(-48*time.Hour), true)
		e.ingest(e.transcript())
		e.drain()
		e.tick()
		if facts, _ := e.st.TornTails(); len(facts) != 1 {
			t.Fatalf("no torn-tail fact written: %+v", facts)
		}
		e.wantDirty("torn-tail fact")
	})
	t.Run("removal path close", func(t *testing.T) {
		e := newEnv(t, false)
		e.remove_(true)
		e.oldSettled(6, removeAge+time.Hour)
		e.drain()
		if rep := e.remove(sess); len(rep.Removed) != 1 {
			t.Fatalf("%+v", rep)
		}
		e.wantDirty("removal closes the paths")
	})
	t.Run("extract path write", func(t *testing.T) {
		e := newEnv(t, false)
		e.removedConversation()
		e.drain()
		if _, err := e.sett.Extract(sess, ""); err != nil {
			t.Fatal(err)
		}
		e.wantDirty("extract registers the restored path")
	})
}

func TestRollingCycleChecksEachFileOnceAndSurvivesARestart(t *testing.T) {
	const n, perSlice, slices = 12, 4, 3
	e := rollEnv(t, 0)
	size := e.many(n)
	budget := size * perSlice
	e.extra = func(c *Config) {
		c.DoctorBytesPerSlice = budget
		c.DoctorInterval = 24 * time.Hour
		c.DoctorSliceEvery = time.Minute
	}
	counts := map[int64]int{}
	arm := func() { e.sett.doctorSeamRef().hashing = func(f int64) { counts[f]++ } }
	e.crash() // the settler is rebuilt with the budget
	arm()
	for i := 1; i <= slices; i++ {
		if i == 2 {
			e.crash() // a restart mid-cycle: the cursor file carries on
			arm()
		}
		if _, ok := LoadDoctor(e.state); ok {
			t.Fatalf("doctor.json written after %d slices, before the cycle ended", i-1)
		}
		e.tickDoctor()
	}
	got, ok := LoadDoctor(e.state)
	if !ok || got.FilesChecked != n || len(got.Mismatches) != 0 {
		t.Fatalf("after %d slices: %v %+v", slices, ok, got)
	}
	if got.AtNS != e.clk.Now().UnixNano() {
		t.Fatalf("at_ns %d, want the cycle end %d", got.AtNS, e.clk.Now().UnixNano())
	}
	if len(counts) != n {
		t.Fatalf("%d files hashed, want %d", len(counts), n)
	}
	for f, c := range counts {
		if c != 1 {
			t.Fatalf("file %d hashed %d times", f, c)
		}
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorLastRun, nil); v != float64(e.clk.Now().UnixNano())/1e9 {
		t.Fatalf("doctor_last_run_timestamp %v", v)
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorCycleProgress, nil); v != 1 {
		t.Fatalf("progress %v", v)
	}
	if c := e.loadCursor(); c.Active {
		t.Fatalf("cycle still open: %+v", c)
	}
}

func TestRollingSliceReleasesTheCopierLockBetweenFiles(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.many(3)
	inHash := make(chan struct{})
	release := make(chan struct{})
	e.sett.doctorSeamRef().hashing = func(int64) {
		inHash <- struct{}{}
		<-release
	}
	done := make(chan error, 1)
	go func() { done <- e.sett.DoctorTick() }()
	<-inHash // a file is being hashed
	got := make(chan struct{})
	go func() {
		_ = e.cp.WithLock(func() error { close(got); return nil })
	}()
	select {
	case <-got: // an ingest is not blocked while the slice hashes
	case <-time.After(5 * time.Second):
		t.Fatal("the copier lock is held while a file is hashed")
	}
	go func() {
		for range inHash {
		}
	}()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRollingDoctorEqualsTheSynchronousOracle(t *testing.T) {
	for name, build := range rollingFixtures {
		t.Run(name, func(t *testing.T) {
			sync := newEnv(t, false)
			build(t, sync)
			want, err := sync.sett.Doctor()
			if err != nil {
				t.Fatal(err)
			}
			roll := rollEnv(t, 1<<30)
			build(t, roll)
			got, err := roll.sett.Doctor()
			if err != nil {
				t.Fatal(err)
			}
			got.AtNS, want.AtNS = 0, 0
			for i := range got.Mismatches {
				got.Mismatches[i].Path = strings.TrimPrefix(got.Mismatches[i].Path, roll.claude)
			}
			for i := range want.Mismatches {
				want.Mismatches[i].Path = strings.TrimPrefix(want.Mismatches[i].Path, sync.claude)
			}
			// The journal finding's detail quotes rows holding each env's own
			// inode numbers; compare the part that names the table.
			for _, r := range []*DoctorResult{&got, &want} {
				for i := range r.Mismatches {
					if r.Mismatches[i].Kind == MismatchJournal {
						r.Mismatches[i].Detail, _, _ = strings.Cut(r.Mismatches[i].Detail, ": files: ")
					}
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("rolling %+v\nsynchronous %+v", got, want)
			}
		})
	}
}

func TestRollingRepairsACorruptCopyWithANewGeneration(t *testing.T) {
	e := rollEnv(t, 1<<30)
	content := e.seed(5, time.Hour)
	file := e.fileID()
	f, _ := e.st.File(file)
	rollingFixtures["corrupt copy"](t, e)
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 1 || !res.Mismatches[0].Repaired {
		t.Fatalf("%+v", res)
	}
	after, _ := e.st.File(file)
	if after.CurGen != f.CurGen+1 {
		t.Fatalf("generation %d, want %d", after.CurGen, f.CurGen+1)
	}
	e.ingest(e.transcript())
	if got := e.raw(file, len(content)); got != content {
		t.Fatal("the new generation does not hold the original's bytes")
	}
}

func TestRollingDropsAFindingWhenTheGenerationChangesBeforeTheRecheck(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.seed(5, time.Hour)
	file := e.fileID()
	f, _ := e.st.File(file)
	cp := e.st.CopyPath(file, f.CurGen)
	b, _ := os.ReadFile(cp)
	b[10] ^= 0xff
	if err := os.WriteFile(cp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	first := true
	e.sett.doctorSeamRef().recheck = func(id int64) {
		if !first {
			return
		}
		first = false
		orig := e.path(e.transcript())
		if err := e.cp.WithLock(func() error { return e.cp.NewGenerationLocked(f, orig, "test") }); err != nil {
			t.Error(err)
		}
	}
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 0 {
		t.Fatalf("a finding over a changed generation was kept: %+v", res.Mismatches)
	}
	if v := e.ctr(obs.MDoctorRaceSkips, nil); v != 1 {
		t.Fatalf("doctor_race_skips_total %v, want 1", v)
	}
}

func TestRollingCopyReclaimedUnderTheSliceIsSkippedGone(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.seed(5, time.Hour)
	e.skipInv = true // the test deletes a copy on purpose
	file := e.fileID()
	f, _ := e.st.File(file)
	calls := 0
	e.sett.doctorSeamRef().hashing = func(int64) {
		calls++
		_ = os.Remove(e.st.CopyPath(file, f.CurGen))
	}
	e.tickDoctor()
	if calls != 2 {
		t.Fatalf("file checked %d times, want once plus one requeue", calls)
	}
	if v := e.slices("skipped_gone"); v != 2 {
		t.Fatalf("skipped_gone %v, want 2", v)
	}
	res, ok := LoadDoctor(e.state)
	if !ok || len(res.Mismatches) != 0 {
		t.Fatalf("a reclaimed copy is not a mismatch: %v %+v", ok, res)
	}
}

func TestRollingSliceIsDeferredWhileTheCopierIsBehind(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.seed(5, time.Hour)
	e.obs.Reg.Set(obs.MCopyLagBytes, nil, float64(defaultLagBound)+1)
	e.tickDoctor()
	if v := e.slices("deferred"); v != 1 {
		t.Fatalf("deferred %v", v)
	}
	if _, ok := LoadDoctor(e.state); ok {
		t.Fatal("a deferred slice ran")
	}
	e.obs.Reg.Set(obs.MCopyLagBytes, nil, 0)
	e.tickDoctor()
	if _, ok := LoadDoctor(e.state); !ok {
		t.Fatal("the slice did not run once the copier caught up")
	}
}

func TestRollingCursorKeepsTheFindingsAcrossARestart(t *testing.T) {
	e := rollEnv(t, 1)
	size := e.many(3)
	_ = size
	f, _ := e.st.File(1)
	cp := e.st.CopyPath(1, f.CurGen)
	b, _ := os.ReadFile(cp)
	b[10] ^= 0xff
	if err := os.WriteFile(cp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	e.tickDoctor() // file 1: a finding, repaired
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorMismatchFiles, nil); v != 1 {
		t.Fatalf("doctor_mismatch_files after the first slice %v, want 1 (updated per slice)", v)
	}
	if _, ok := LoadDoctor(e.state); ok {
		t.Fatal("doctor.json written mid-cycle")
	}
	c := e.loadCursor()
	if !c.Active || len(c.Mismatches) != 1 || !c.Mismatches[0].Repaired || c.Mismatches[0].File != 1 {
		t.Fatalf("cursor %+v", c)
	}
	e.crash()
	e.tickDoctor()
	e.tickDoctor()
	res, ok := LoadDoctor(e.state)
	if !ok || len(res.Mismatches) != 1 || res.Mismatches[0].Kind != MismatchCopy || res.MismatchFiles != 1 || res.FilesChecked != 3 {
		t.Fatalf("after the restart: %v %+v", ok, res)
	}
}

func TestRollingNewCycleStartsWhenTheLastIsOlderThanIntervalMinusExpected(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.seed(5, time.Hour)
	e.tickDoctor()
	end, _ := LoadDoctor(e.state)
	// duration 0: the one-hour floor, so the next cycle starts 23 h after the end
	e.clk.Advance(23*time.Hour - time.Minute)
	e.tickDoctor()
	if got, _ := LoadDoctor(e.state); got.AtNS != end.AtNS {
		t.Fatal("a cycle started before interval minus the expected length")
	}
	e.clk.Advance(time.Minute)
	e.tickDoctor()
	if got, _ := LoadDoctor(e.state); got.AtNS != e.clk.Now().UnixNano() {
		t.Fatal("no new cycle once the last is old enough")
	}
	// a long previous cycle starts the next one earlier
	c := e.loadCursor()
	c.LastDurationNS = int64(3 * time.Hour)
	if err := e.sett.saveCursor(&c); err != nil {
		t.Fatal(err)
	}
	last, _ := LoadDoctor(e.state)
	e.clk.Advance(21*time.Hour - time.Minute)
	e.tickDoctor()
	if got, _ := LoadDoctor(e.state); got.AtNS != last.AtNS {
		t.Fatal("a cycle started early")
	}
	e.clk.Advance(time.Minute)
	e.tickDoctor()
	if got, _ := LoadDoctor(e.state); got.AtNS != e.clk.Now().UnixNano() {
		t.Fatal("the previous cycle's duration did not bring the next one forward")
	}
}

func TestDoctorRunTakesOverAnOpenCycleAndTheRollingTickStandsDown(t *testing.T) {
	e := rollEnv(t, 1)
	e.many(4)
	e.tickDoctor()
	if !e.loadCursor().Active {
		t.Fatal("no cycle open")
	}
	ans, err := e.sett.DoctorRun()
	if err != nil {
		t.Fatal(err)
	}
	if ans.TookOver == nil || ans.TookOver.TotalFiles != 4 || ans.TookOver.Processed != 1 || ans.FilesChecked != 4 {
		t.Fatalf("%+v", ans)
	}
	if e.loadCursor().Active {
		t.Fatal("the cycle is still open after the CLI run")
	}
	// a held cursor: the tick does nothing
	e.sett.doctorMuRef().Lock()
	before := e.slices("ok")
	e.clk.Advance(48 * time.Hour)
	e.tickDoctor()
	e.sett.doctorMuRef().Unlock()
	if e.slices("ok") != before {
		t.Fatal("a rolling slice ran while the CLI held the cursor")
	}
}

func TestRollingProjectionAndGauges(t *testing.T) {
	e := rollEnv(t, 0)
	size := e.many(5)
	e.sett.setDoctorBudget(size * 2)
	total, proj, err := e.sett.DoctorProjection()
	if err != nil || total != 5*size || proj != 3*time.Minute {
		t.Fatalf("%v: %d bytes, %v", err, total, proj)
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorProjectedCycle, nil); v != 180 {
		t.Fatalf("doctor_projected_cycle_seconds %v", v)
	}
	e.tickDoctor()
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorCycleProgress, nil); v != 0.4 {
		t.Fatalf("progress %v", v)
	}
	if h := e.obs.Reg.Hist(obs.MDoctorSliceDuration); h == nil || h.Samples != 1 {
		t.Fatalf("slice duration %+v", h)
	}
	e.clk.Advance(90 * time.Second)
	if err := e.sett.DoctorTick(); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorCursorAge, nil); v != 0 {
		t.Fatalf("cursor age %v right after a write", v)
	}
	for i := 0; i < 5; i++ {
		e.tickDoctor()
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorCycleDuration, nil); v != 90 {
		t.Fatalf("doctor_cycle_duration_seconds %v, want 90", v)
	}
}

func TestRollingArchiveHashingUsesTheSameBudget(t *testing.T) {
	e := rollEnv(t, 1)
	e.oldSettled(5, 48*time.Hour)
	e.tickDoctor()
	if _, ok := LoadDoctor(e.state); ok {
		t.Fatal("the cycle ended in the first slice although the budget was spent before the archives")
	}
	e.tickDoctor()
	res, ok := LoadDoctor(e.state)
	if !ok || res.ArchivesCheck != 1 || len(res.Mismatches) != 0 {
		t.Fatalf("%v %+v", ok, res)
	}
}

func TestDoctorFindsACorruptCopyAndStartsANewGeneration(t *testing.T) {
	e := newEnv(t, false)
	content := e.seed(5, time.Hour)
	file := e.fileID()
	f, _ := e.st.File(file)
	cp := e.st.CopyPath(file, f.CurGen)
	b, _ := os.ReadFile(cp)
	b[10] ^= 0xff // same size: only a full-hash comparison sees it
	if err := os.WriteFile(cp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 1 || res.Mismatches[0].Kind != MismatchCopy || !res.Mismatches[0].Repaired || res.MismatchFiles != 1 {
		t.Fatalf("%+v", res)
	}
	after, _ := e.st.File(file)
	if after.CurGen != f.CurGen+1 {
		t.Fatalf("generation %d, want %d", after.CurGen, f.CurGen+1)
	}
	e.ingest(e.transcript()) // the copier fills the new generation from byte 0
	if got := e.raw(file, len(content)); got != content {
		t.Fatal("the new generation does not hold the original's bytes")
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorMismatchFiles, nil); v != 1 {
		t.Fatalf("doctor_mismatch_files %v", v)
	}
	// The new generation is clean on the next run.
	res, _ = e.sett.Doctor()
	if len(res.Mismatches) != 0 {
		t.Fatalf("second run: %+v", res)
	}
}

func TestDoctorFindsAnArchiveThatDisagreesWithItsManifest(t *testing.T) {
	e := newEnv(t, false)
	e.oldSettled(5, 48*time.Hour)
	res, err := e.sett.Doctor()
	if err != nil || len(res.Mismatches) != 0 || res.ArchivesCheck != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	e.skipInv = true // the test damages the manifest file on purpose
	mp := filepath.Join(e.st.SegDir(sess), "manifest.json")
	if err := os.WriteFile(mp, []byte(`{"session":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ = e.sett.Doctor()
	if len(res.Mismatches) != 1 || res.Mismatches[0].Kind != MismatchManifest {
		t.Fatalf("%+v", res)
	}
}

// pg2-dt89wi: a commit writes the journal first and the index second. A doctor
// run that lands between the two must not report journal_differs_from_index on
// a live daemon: it waits for the commit and compares a frozen view.
func TestDoctorIgnoresACommitInFlight(t *testing.T) {
	e := newEnv(t, false)
	e.seed(3, time.Hour)
	inJournal := make(chan struct{})
	release := make(chan struct{})
	disarm := faults.Arm("store.after-journal", func() {
		close(inJournal)
		<-release
	})
	defer disarm()
	committed := make(chan error, 1)
	go func() {
		committed <- e.st.Commit(&store.Rec{T: store.TState, At: e.clk.Now().UnixNano(), File: 1, State: "copy_mismatch"})
	}()
	<-inJournal // the journal has the record, the index does not
	type answer struct {
		res DoctorResult
		err error
	}
	done := make(chan answer, 1)
	go func() {
		r, err := e.sett.Doctor()
		done <- answer{r, err}
	}()
	var a answer
	select {
	case a = <-done: // an unfrozen doctor finishes while the commit is stuck
	case <-time.After(300 * time.Millisecond):
		close(release)
		a = <-done
		release = nil
	}
	if release != nil {
		close(release)
	}
	if a.err != nil {
		t.Fatal(a.err)
	}
	for _, m := range a.res.Mismatches {
		if m.Kind == MismatchJournal {
			t.Fatalf("false journal mismatch during a commit: %+v", m)
		}
	}
	if err := <-committed; err != nil {
		t.Fatal(err)
	}
}

func TestDoctorRestoresAMissingSnapshotCopyFromAMatchingSource(t *testing.T) {
	e := newEnv(t, false)
	content := `{"agentType":"example"}`
	rel, _, stored := e.snapshotSettled(content)
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 0 || res.MismatchFiles != 0 {
		t.Fatalf("mismatches after repair: %+v", res)
	}
	if len(res.Notices) != 1 || res.Notices[0].Kind != NoticeRestored || !res.Notices[0].Repaired {
		t.Fatalf("notices: %+v", res.Notices)
	}
	if b, err := os.ReadFile(stored); err != nil || string(b) != content {
		t.Fatalf("stored bytes %q %v", b, err)
	}
	_ = rel
	again, _ := e.sett.Doctor()
	if len(again.Mismatches) != 0 || len(again.Notices) != 0 {
		t.Fatalf("second run: %+v", again)
	}
}

func TestDoctorReportsAnUnrecoverableMissingCopyAsANonCriticalNotice(t *testing.T) {
	for name, damage := range map[string]func(abs string) error{
		"source gone":    os.Remove,
		"source changed": func(abs string) error { return os.WriteFile(abs, []byte(`{"agentType":"changed"}`), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, false)
			rel, _, stored := e.snapshotSettled(`{"agentType":"example"}`)
			if err := damage(e.path(rel)); err != nil {
				t.Fatal(err)
			}
			res, err := e.sett.Doctor()
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Mismatches) != 0 || res.MismatchFiles != 0 {
				t.Fatalf("mismatches: %+v", res)
			}
			if k := noticeKinds(res); len(k) != 1 || k[0] != NoticeUnrecoverable {
				t.Fatalf("notices: %+v", res.Notices)
			}
			if _, err := os.Stat(stored); err == nil {
				t.Fatal("an unrecoverable entry was stored")
			}
			if v, ok := e.obs.Reg.Gauge(obs.MDoctorMismatchFiles, nil); !ok || v != 0 {
				t.Fatalf("doctor_mismatch_files %v %v", v, ok)
			}
		})
	}
}

// A file the current allowlist rejects was removed on purpose: doctor must not
// store it again, even though its source still exists and matches.
func TestDoctorDoesNotRestoreAnOutOfScopeFile(t *testing.T) {
	e := newEnv(t, false)
	content := `{"agentType":"example"}`
	rel, file, stored := e.snapshotSettled(content)
	// Point the manifest at a path the allowlist rejects (a scratchpad file).
	scratch := "projects/example-project/" + sess + "/scratchpad/note.md"
	e.write(scratch, content, e.clk.Now().Add(-48*time.Hour), false)
	st, ok, err := e.st.SettledOf(sess)
	if err != nil || !ok {
		t.Fatal(err)
	}
	var m store.Manifest
	if err := json.Unmarshal(st.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	for i := range m.Files {
		if m.Files[i].File == file {
			m.Files[i].Path = scratch
		}
	}
	b, _ := json.Marshal(m)
	if err := e.st.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE settled SET manifest=? WHERE session=?`, b, sess)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.st.SegDir(sess), "manifest.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = rel
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 0 || res.MismatchFiles != 0 {
		t.Fatalf("mismatches: %+v", res)
	}
	if k := noticeKinds(res); len(k) != 1 || k[0] != NoticeOutOfScope {
		t.Fatalf("notices: %+v", res.Notices)
	}
	if _, err := os.Stat(stored); err == nil {
		t.Fatal("an out-of-scope file was stored again")
	}
}

// A snapshot file whose row last recorded more bytes than its stored version
// holds (the row follows the source path, the version holds what was stored)
// must settle with the stored version's size next to its hash, so the archive
// agrees with its own manifest.
func TestSettleManifestRecordsTheStoredSizeOfASnapshotWhoseRowRecordsMore(t *testing.T) {
	e := newEnv(t, false)
	f, content := e.snapshotSettledFile()
	f.LastSize = 1022927
	c := &conv{session: sess, files: []store.File{f}, rel: map[int64]string{f.ID: "projects/x.json"}}
	m, err := e.sett.manifest(t.Context(), c, "clone", e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	mf := m.Files[0]
	if mf.Size != int64(len(content)) || mf.StoredSize() != int64(len(content)) {
		t.Fatalf("size %d stored %d, want %d", mf.Size, mf.StoredSize(), len(content))
	}
	if mf.LastSize == nil || *mf.LastSize != 1022927 || mf.ChangeSize() != 1022927 {
		t.Fatalf("last_size %v", mf.LastSize)
	}
	// The change check still sees the row's size, so the settle is not repeated.
	// (The change check itself is the table in changed_against_test.go.)
	b, _ := json.Marshal(m)
	if changedAgainst(store.Settled{Manifest: b}, c, nil) {
		t.Fatal("an unchanged snapshot file reads as changed")
	}
}

// A manifest written before last_size existed holds the row's size in size
// while the stored version is shorter: doctor must verify the stored bytes
// against the hash and report nothing, and extract must restore them.
func TestDoctorAndExtractAcceptALegacyManifestWithAShortStoredGeneration(t *testing.T) {
	e := newEnv(t, false)
	f, content := e.snapshotSettledFile()
	m := e.settledManifest()
	for i := range m.Files {
		if m.Files[i].File == f.ID {
			m.Files[i].Size, m.Files[i].LastSize = 1022927, nil // the shape that failed the doctor
		}
	}
	mb, _ := json.Marshal(m)
	val, _ := json.Marshal(store.SettleRec{Manifest: mb})
	if err := e.st.Commit(&store.Rec{T: store.TSettle, At: e.clk.Now().UnixNano(), Session: sess, Method: "clone", Val: string(val)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.st.SegDir(sess), "manifest.json"), mb, 0o600); err != nil {
		t.Fatal(err)
	}
	var mf store.ManifestFile
	for _, x := range e.settledManifest().Files {
		if x.File == f.ID {
			mf = x
		}
	}
	if mf.Size != 1022927 || mf.StoredSize() != int64(len(content)) {
		t.Fatalf("legacy shape not reproduced: size %d stored %d", mf.Size, mf.StoredSize())
	}
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 0 || res.MismatchFiles != 0 {
		t.Fatalf("mismatches: %+v", res.Mismatches)
	}
	tmp := filepath.Join(t.TempDir(), "restored")
	if err := e.sett.writeRestored(mf, tmp, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(tmp); string(b) != content {
		t.Fatalf("restored %q", b)
	}
}

func TestExtractRestoresByteExactAndRegistersSoTheCopierAttaches(t *testing.T) {
	e := newEnv(t, false)
	content, file := e.removedConversation()
	res, err := e.sett.Extract(sess, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Paths) != 1 || res.Resume != "claude --resume "+sess {
		t.Fatalf("%+v", res)
	}
	if got := e.readOrig(e.transcript()); got != content {
		t.Fatal("not byte-exact")
	}
	fi, _ := os.Stat(e.path(e.transcript()))
	if !fi.ModTime().Equal(e.clk.Now()) {
		t.Fatalf("modification time %v, want now %v", fi.ModTime(), e.clk.Now())
	}
	if e.stage() != StageQuiet {
		t.Fatalf("stage %s", e.stage())
	}
	// The copier attaches to the existing copy: the same file id, nothing copied again.
	files, _ := e.st.AllFiles()
	r, err := e.cp.Ingest(e.path(e.transcript()))
	if err != nil {
		t.Fatal(err)
	}
	after, _ := e.st.AllFiles()
	if r.File != file || len(after) != len(files) || r.Action != "unchanged" || r.Bytes != 0 {
		t.Fatalf("copier did not attach: %+v files %d -> %d", r, len(files), len(after))
	}
}

func TestExtractResetsTheQuietAge(t *testing.T) {
	e := newEnv(t, false)
	e.removedConversation()
	if _, err := e.sett.Extract(sess, ""); err != nil {
		t.Fatal(err)
	}
	e.ingest(e.transcript())
	e.tick()
	if e.stage() != StageQuiet {
		t.Fatalf("settled again at once: %s", e.stage())
	}
	e.clk.Advance(25 * time.Hour)
	e.tick()
	if e.stage() != StageSettled {
		t.Fatalf("stage after a quiet day = %s", e.stage())
	}
	// And it is not removable until a full remove.after passes from the extract.
	e.reconfig(func(c *Config) {})
	rep, _ := e.sett.Remove(RemoveOptions{DryRun: true, Sessions: []string{sess}})
	if len(rep.Candidates) != 0 || !hasReason(e.skipReasons(rep, sess), BlockQuietAge) {
		t.Fatalf("%+v", rep)
	}
}

func TestExtractRefusals(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(5, removeAge+time.Hour)
	if _, err := e.sett.Extract(sess, ""); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("session id exists under a project directory: %v", err)
	}
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		t.Fatalf("%+v", rep)
	}
	e.live[sess] = true
	if _, err := e.sett.Extract(sess, ""); !errors.Is(err, ErrHeldByLive) {
		t.Fatalf("live Process: %v", err)
	}
	e.live[sess] = false
	if _, err := e.sett.Extract("0a1b2c3d-0000-4000-8000-0000000000ff", ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown session: %v", err)
	}
	// Some other project directory holds the id.
	other := e.path("projects/other-project")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, sess+".jsonl"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sett.Extract(sess, ""); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("id under another project: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, sess+".jsonl")); string(b) != "x\n" {
		t.Fatal("the refusal touched the other file")
	}
}

func TestExtractToDirectoryNeverTouchesTheClaudeDirectory(t *testing.T) {
	e := newEnv(t, false)
	content, _ := e.removedConversation()
	before := snap(t, e.claude)
	to := filepath.Join(t.TempDir(), "out")
	res, err := e.sett.Extract(sess, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Paths) != 1 || res.Resume != "" {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(to, e.transcript())); string(b) != content {
		t.Fatal("bytes differ")
	}
	if d := before.Diff(snap(t, e.claude)); d != "" {
		t.Fatalf("--to changed the Claude directory: %s", d)
	}
	if e.stage() != "removed" {
		t.Fatalf("--to changed the stage: %s", e.stage())
	}
	if _, err := e.sett.Extract(sess, e.path("projects/inside")); !errors.Is(err, ErrBadTarget) {
		t.Fatalf("--to inside the Claude directory: %v", err)
	}
	if _, err := e.sett.Extract(sess, to); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("--to target exists: %v", err)
	}
}

func TestExtractRestoresSubFilesAndSnapshotFiles(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.seed(3, removeAge+time.Hour)
	meta := `{"agentType":"example"}`
	rel := "projects/example-project/" + sess + "/subagents/agent-1.meta.json"
	e.write(rel, meta, e.clk.Now().Add(-removeAge-time.Hour), false)
	e.ingest(rel)
	e.tickSettleOnly()
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		t.Fatalf("%+v", rep)
	}
	if e.exists(rel) {
		t.Fatal("the sub-file stayed")
	}
	if _, err := e.sett.Extract(sess, ""); err != nil {
		t.Fatal(err)
	}
	if e.readOrig(rel) != meta || !strings.HasPrefix(e.readOrig(e.transcript()), "{") {
		t.Fatal("not restored")
	}
}

// A settle hashes each copy, original and clone at most once.
func TestSettleHashesEachFileOnce(t *testing.T) {
	for _, clone := range []bool{true, false} {
		name := "bytes"
		if clone {
			name = "clone"
		}
		t.Run(name, func(t *testing.T) {
			hc := &hashCounter{}
			e := newEnvWith(t, clone, func(e *env) {
				e.extra = func(c *Config) { c.Hooks.OnHash = hc.hook }
			})
			e.seed(4, 48*time.Hour)
			e.tick()
			if e.stage() != StageSettled {
				t.Fatalf("stage %s", e.stage())
			}
			counts := hc.snapshot()
			if len(counts) == 0 {
				t.Fatal("no hash was observed")
			}
			for p, n := range counts {
				t.Logf("hashed %d x %s", n, p)
				if n > 1 {
					t.Errorf("%s hashed %d times in one settle", p, n)
				}
			}
		})
	}
}

// One statement loads every file's last-seen time, and reading them costs none,
// so the count per tick does not grow with the number of files.
func TestLastSeenStatementCountIsConstant(t *testing.T) {
	count := func(n int) (prefetch, reads int64) {
		e := newCSEnv(t)
		groups := lastSeenFixture(e, n)
		e.cnt.Reset()
		e.s.prefetchLastSeen(context.Background(), groups, map[string]bool{}, map[string]bool{})
		prefetch = e.cnt.Queries()
		e.cnt.Reset()
		for _, c := range groups {
			e.s.lastSeen(context.Background(), c.files[0])
		}
		return prefetch, e.cnt.Queries()
	}
	sp, sr := count(6)
	lp, lr := count(60)
	t.Logf("last-seen statements: 6 files prefetch %d reads %d, 60 files prefetch %d reads %d", sp, sr, lp, lr)
	if sp != lp || lp > 2 || sr != 0 || lr != 0 {
		t.Fatalf("statements grow with the data: prefetch %d/%d, reads %d/%d", sp, lp, sr, lr)
	}
}

func TestRemovalGaugesUpdateAfterARemovalDespiteTheCache(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(5, removeAge+time.Hour)
	e.allowQuarantine = true
	e.holders = func(string) ([]int, error) { return []int{os.Getpid() + 1}, nil }
	_ = e.st.Close()
	e.open()
	e.hooks.AfterQuarantine = func(_, p string) {
		if err := os.WriteFile(p, []byte("a new file\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
	walks := 0
	e.sett.walkQuarantine = func() []string { walks++; return e.sett.quarantineDirs() }
	e.tick() // primes the cache while no quarantine directory exists
	e.tick()
	if walks != 1 {
		t.Fatalf("walks = %d over two ticks, want 1", walks)
	}
	e.remove(sess) // the restore conflict leaves the original in a new quarantine directory
	e.tick()
	if v, _ := e.obs.Reg.Gauge(obs.MQuarantineFiles, nil); v != 1 {
		t.Fatalf("quarantine_files = %v after a removal, want 1", v)
	}
}

// TestRegistryQueryPlansStartFromTheSessionIndex guards the three reads that
// filter records by session AND source. records_source_type exists for the
// lifecycle engine's source-only scans; for these a session is far more
// selective, and the planner (on an unanalyzed test database; the live store is analyzed daily
// and the plans must hold either way) would prefer the
// source index and walk every registry record. The plans must start from
// records_session and never scan records or fields.
func TestRegistryQueryPlansStartFromTheSessionIndex(t *testing.T) {
	st, err := openStore(t, t.TempDir(), store.Options{NoCloseStats: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, err := sql.Open("sqlite", filepath.Join(st.Dir(), store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sources := []string{"session-registry", "claude-history", "claude-transcript", "other"}
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2000; i++ {
		if _, err := tx.ExecContext(context.Background(), `INSERT INTO records(id,file_id,gen,off,item,len,source,type,parser_version,session,time_ns)
VALUES(?,1,1,?,0,1,?,'x',1,?,?)`, i, i, sources[i%len(sources)], fmt.Sprintf("s%d", i%40), i); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(context.Background(), `INSERT OR IGNORE INTO field_names(name) VALUES('version')`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(context.Background(), `INSERT INTO fields(rec_id,name_id,s) VALUES(?,(SELECT id FROM field_names WHERE name='version'),'v')`, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	scan := regexp.MustCompile(`^SCAN (r|f|records|fields)\b`)
	for name, q := range map[string]string{
		"claudeVersion":    claudeVersionQuery,
		"registryVersions": registryVersionsQuery,
		"registryNames":    registryNamesQuery,
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+q, "s1")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var d string
				if err := rows.Scan(&id, &parent, &unused, &d); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, d)
				if scan.MatchString(d) {
					t.Errorf("plan scans: %q", d)
				}
			}
			if !strings.Contains(strings.Join(plan, "\n"), "SEARCH r USING INDEX records_session") {
				t.Errorf("plan does not start from records_session: %v", plan)
			}
		})
	}
}

// Real SQLite, the fake clock and the real remove path: a settled Conversation quiet past
// remove.after reads as due (no run ever completed), a dry run records nothing, a completed run
// records its time in the gauge and the state file, and a restarted Settler reads it back.
func TestRemovalDueGaugesAndLastRun(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(5, removeAge+time.Hour)
	e.clk.Advance(removeAge + time.Hour)
	refresh := func() {
		t.Helper()
		groups, err := e.sett.groups(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		e.sett.refreshRemovalGauges(context.Background(), groups, map[string]bool{}, e.clk.Now())
	}
	refresh()
	if got := gaugeOf(t, e, obs.MRemovalQuietShare); got != 1 {
		t.Fatalf("quiet share = %v, want 1", got)
	}
	if got := gaugeOf(t, e, obs.MRemovalDue); got != 1 {
		t.Fatalf("due = %v, want 1 (quiet Conversation and no run ever completed)", got)
	}
	if got := gaugeOf(t, e, obs.MRemovalLastRun); got != 0 {
		t.Fatalf("last run = %v, want 0 before any run", got)
	}

	if _, err := e.sett.Remove(RemoveOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.state, RemovalRunFile)); err == nil {
		t.Fatal("a dry run recorded a removal run")
	}

	at := e.clk.Now()
	e.remove(sess)
	if got, want := gaugeOf(t, e, obs.MRemovalLastRun), float64(at.UnixNano())/1e9; got != want {
		t.Fatalf("last run gauge = %v, want %v", got, want)
	}
	if r, ok := LoadRemovalRun(e.state); !ok || r.AtNS != at.UnixNano() {
		t.Fatalf("removal.json = %+v ok=%v, want at_ns %d", r, ok, at.UnixNano())
	}

	// A restarted Settler on the same state directory reads the time back at its first refresh.
	e.open()
	if got := gaugeOf(t, e, obs.MRemovalLastRun); got != 0 {
		t.Fatalf("fresh Settler last run = %v before a refresh, want 0", got)
	}
	e.sett.refreshRemovalGauges(context.Background(), map[string]*conv{}, map[string]bool{}, e.clk.Now())
	if got, want := gaugeOf(t, e, obs.MRemovalLastRun), float64(at.UnixNano())/1e9; got != want {
		t.Fatalf("reloaded last run = %v, want %v", got, want)
	}
}

// The facts the gauges use equal, per file, the last-seen time and byte count
// the exact per-file readers give (newest differs only by the original's mtime).
func TestBacklogFactsMatchPerFileReaders(t *testing.T) {
	e := newCSEnv(t)
	groups := lastSeenFixture(e, 20)
	var cs []*conv
	for _, c := range groups {
		cs = append(cs, c)
	}
	newest, bytes := e.s.backlogFacts(context.Background(), cs)
	for _, c := range cs {
		f := c.files[0]
		if want := perFileLastSeen(e.st, f); !newest[c.session].Equal(want) {
			t.Errorf("%s: newest %d, want %d", c.session, newest[c.session].UnixNano(), want.UnixNano())
		}
		if want := e.s.fileBytes(f); bytes[c.session] != want {
			t.Errorf("%s: bytes %d, want %d", c.session, bytes[c.session], want)
		}
	}
}

// A refresh of the removal gauges issues the same number of statements whether
// there are 6 or 60 settled Conversations, and never stats an original file
// (this Settler has no Mtime or Copier, so a stat would panic).
func TestRemovalGaugeRefreshStatementCountIsConstant(t *testing.T) {
	count := func(n int) int64 {
		e := newCSEnv(t)
		e.s.walkQuarantine = func() []string { return nil }
		groups := gaugeFixture(e, n)
		e.s.cfg.RemoveAfter = time.Nanosecond
		e.s.cfg.Obs = obs.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
		e.cnt.Reset()
		e.s.refreshRemovalGauges(context.Background(), groups, map[string]bool{}, time.Unix(0, 1<<40))
		if got, _ := e.s.cfg.Obs.Reg.Gauge(obs.MRemovalBacklogConvs, nil); got != float64(n) {
			t.Fatalf("backlog convs = %v, want %d", got, n)
		}
		return e.cnt.Queries()
	}
	small, large := count(6), count(60)
	t.Logf("statements per refresh: 6 conversations %d, 60 conversations %d", small, large)
	if small != large || large > 5 {
		t.Fatalf("statements grow with the data or are too many: %d vs %d", small, large)
	}
}

func TestDoctorRunRefreshesTheRemovalGaugesOnTheNextWake(t *testing.T) {
	e := quietRemovalWakeEnv(t)
	base := e.gaugeRefreshes()
	if _, err := e.sett.Doctor(); err != nil {
		t.Fatal(err)
	}
	e.wake()
	if got := e.gaugeRefreshes() - base; got != 1 {
		t.Fatalf("%d refreshes after a doctor run and a wake, want 1", got)
	}
}

func TestMaxPerRunAndMaxPerHour(t *testing.T) {
	ids := []string{"0a1b2c3d-0000-4000-8000-000000000002", "0a1b2c3d-0000-4000-8000-000000000003"}
	e := newRemoveEnv(t, false)
	e.reconfig(func(c *Config) { c.MaxPerRun, c.MaxPerHour = 1, 1 })
	e.seed(3, removeAge+time.Hour)
	for _, id := range ids {
		e.seedAs(id, removeAge+time.Hour)
	}
	e.tickSettleOnly()
	rep, err := e.sett.Remove(RemoveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Removed) != 1 || rep.SkipCounts[BlockRunCap] != 2 {
		t.Fatalf("maxPerRun: %+v", rep)
	}
	rep, _ = e.sett.Remove(RemoveOptions{})
	if len(rep.Removed) != 0 || rep.SkipCounts[BlockRunCap]+rep.SkipCounts[BlockHourCap] == 0 {
		t.Fatalf("maxPerHour within the hour: %+v", rep)
	}
	if rep.SkipCounts[BlockHourCap] == 0 {
		t.Fatalf("the hourly cap did not apply: %+v", rep)
	}
	e.clk.Advance(61 * time.Minute)
	rep, _ = e.sett.Remove(RemoveOptions{})
	if len(rep.Removed) != 1 {
		t.Fatalf("after the hour: %+v", rep)
	}
}

func TestRemovedToQuietWhenAPathReappears(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(5, removeAge+time.Hour)
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		t.Fatalf("%+v", rep)
	}
	e.write(e.transcript(), line(1), e.clk.Now(), false)
	e.ingest(e.transcript())
	e.tick()
	if got := e.stage(); got != StageQuiet {
		t.Fatalf("stage after a path reappeared = %s", got)
	}
}

// A dry run over many Conversations, each slow to read, yields the run lock at a
// bounded interval: a queued caller waits about one slice plus one Conversation,
// not the whole pass.
func TestDryRunRemoveYieldsRunLockInSlices(t *testing.T) {
	const (
		perSession = 40 * time.Millisecond
		sessions   = 6
		slice      = 20 * time.Millisecond
	)
	e := newEnvWith(t, false, func(e *env) {
		e.removeOn = true
		e.extra = func(c *Config) {
			c.Mtime = func(string) (time.Time, error) {
				time.Sleep(perSession)
				return t0, nil
			}
		}
	})
	e.seed(3, removeAge+time.Hour)
	for i := 1; i < sessions; i++ {
		e.seedAs(fmt.Sprintf("0a1b2c3d-0000-4000-8000-00000000010%d", i), removeAge+time.Hour)
	}
	e.tickSettleOnly()
	e.sett.yieldSlice = slice

	start := time.Now()
	var rep RemoveReport
	var rerr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		rep, rerr = e.sett.Remove(RemoveOptions{DryRun: true})
	}()
	time.Sleep(perSession) // inside the pass
	var maxWait time.Duration
	probes := 0
	for {
		select {
		case <-done:
			goto finished
		default:
		}
		u, w := e.sett.lockRunWait("probe")
		u()
		probes++
		if w > maxWait {
			maxWait = w
		}
		time.Sleep(5 * time.Millisecond)
	}
finished:
	total := time.Since(start)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(rep.Candidates)+len(rep.Skipped) < sessions {
		t.Fatalf("the dry run did not see every Conversation: %+v", rep)
	}
	if total < sessions*perSession/2 {
		t.Fatalf("pass took %v: the slow reads did not run", total)
	}
	// One Conversation (perSession) plus slack for the hand-off and the scheduler.
	if limit := slice + 2*perSession; maxWait > limit {
		t.Fatalf("a queued caller waited %v (probes %d, pass %v), want at most %v", maxWait, probes, total, limit)
	}
	if probes < 3 {
		t.Fatalf("only %d probes got the lock during a %v pass", probes, total)
	}
}

func TestCheckClausesFailOnTheirOwn(t *testing.T) {
	cases := map[string]struct {
		prep   func(e *env)
		reason string
	}{
		"copy_offset": {func(e *env) {
			e.write(e.transcript(), line(9), e.clk.Now().Add(-48*time.Hour), true) // not ingested
		}, ReasonCopyOffset},
		"parse_behind": {func(e *env) {
			e.write(e.transcript(), line(9), e.clk.Now().Add(-48*time.Hour), true)
			if _, err := e.cp.Ingest(e.path(e.transcript())); err != nil { // copied, not parsed
				t.Fatal(err)
			}
		}, ReasonParseBehind},
		"copy_tail": {func(e *env) {
			p := e.path(e.transcript())
			b, _ := os.ReadFile(p)
			b[len(b)-3] ^= 0x01 // same size, same newline, different tail
			_ = os.WriteFile(p, b, 0o644)
			_ = os.Chtimes(p, e.clk.Now().Add(-48*time.Hour), e.clk.Now().Add(-48*time.Hour))
		}, ReasonCopyTail},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, false)
			e.skipInv = name == "copy_tail"
			e.seed(3, 48*time.Hour)
			c.prep(e)
			e.tick()
			if got := e.heldReason(); got != c.reason {
				t.Fatalf("held reason %s, want %s", got, c.reason)
			}
		})
	}
}

func TestTornTail(t *testing.T) {
	torn := `{"type":"user","uuid":"t1","sessionId":"` + sess + `","timestamp":"2026-10-29T20:00:30Z","message":{"role":"user","content":"torn but whole"}}`
	t.Run("quiet parses a valid tail", func(t *testing.T) {
		e := newEnv(t, false)
		e.seed(2, 48*time.Hour)
		e.write(e.transcript(), torn, e.clk.Now().Add(-48*time.Hour), true)
		e.ingest(e.transcript())
		e.tick()
		if e.stage() != StageSettled {
			t.Fatalf("stage %s", e.stage())
		}
		if n, _ := e.st.TornTails(); len(n) != 0 {
			t.Fatal("a parsed tail left a fact")
		}
	})
	t.Run("quiet invalid tail records a fact and the check passes", func(t *testing.T) {
		e := newEnv(t, false)
		first := e.seed(2, 48*time.Hour)
		partial := `{"type":"user","uuid":"t2","sess`
		e.write(e.transcript(), partial, e.clk.Now().Add(-48*time.Hour), true)
		e.ingest(e.transcript())
		e.tick()
		if e.stage() != StageSettled {
			t.Fatalf("stage %s", e.stage())
		}
		facts, _ := e.st.TornTails()
		if len(facts) != 1 || facts[0].Len != int64(len(partial)) || facts[0].Off != int64(len(first)) {
			t.Fatalf("facts %+v", facts)
		}
		if got := e.raw(e.fileID(), len(first+partial)); got != first+partial {
			t.Fatal("tail bytes not kept in the archive")
		}
		if len(e.obs.EventsNamed(obs.EvTornTailPending)) == 0 {
			t.Fatal("no torn_tail_pending event")
		}
		// Later growth (a newline) invalidates the fact and parses.
		e.write(e.transcript(), "\n", e.clk.Now(), true)
		e.ingest(e.transcript())
		e.clk.Advance(25 * time.Hour)
		e.tick()
		if f, _ := e.st.TornTails(); len(f) != 0 {
			t.Fatalf("fact survived growth: %+v", f)
		}
	})
	t.Run("at maxLineBytes holds", func(t *testing.T) {
		e := newEnv(t, false)
		e.seed(2, 48*time.Hour)
		e.write(e.transcript(), strings.Repeat("x", 1<<20), e.clk.Now().Add(-48*time.Hour), true)
		e.ingest(e.transcript())
		e.tick()
		if got := e.heldReason(); got != ReasonTornTooLong {
			t.Fatalf("reason %s", got)
		}
	})
	t.Run("not yet quiet records no fact", func(t *testing.T) {
		e := newEnv(t, false)
		e.seed(2, 48*time.Hour)
		e.write(e.transcript(), `{"half`, e.clk.Now().Add(-time.Hour), true)
		e.ingest(e.transcript())
		e.tick()
		if f, _ := e.st.TornTails(); len(f) != 0 || e.stage() != StageQuiet {
			t.Fatalf("facts %+v stage %s", f, e.stage())
		}
	})
}

func TestCrashPointsConverge(t *testing.T) {
	for _, point := range []string{"settle.after-temp", "settle.after-rename", "settle.after-commit", "settle.partial-delete"} {
		t.Run(point, func(t *testing.T) {
			e := newEnv(t, false)
			content := e.seed(6, 48*time.Hour)
			file := e.fileID()
			disarm := faults.ArmPanic(point)
			crashed := faults.Recover(func() { _, _ = e.sett.Tick() })
			disarm()
			if !crashed {
				t.Fatalf("%s not reached", point)
			}
			e.crash()
			e.tick()
			if e.stage() != StageSettled {
				t.Fatalf("stage %s after recovery", e.stage())
			}
			if got := e.raw(file, len(content)); got != content {
				t.Fatal("bytes lost")
			}
			f, _ := e.st.File(file)
			if _, err := os.Stat(e.st.CopyPath(file, f.CurGen)); !os.IsNotExist(err) {
				t.Fatal("covered copy bytes remain after recovery")
			}
		})
	}
}

func TestTickReturnsStats(t *testing.T) {
	e := newEnv(t, false)
	id := func(n int) string { return fmt.Sprintf("0a1b2c3d-0000-4000-8000-00000000010%d", n) }
	for i := 1; i <= 3; i++ {
		e.seedSession(id(i), 4, 48*time.Hour)
	}
	first, err := e.sett.Tick()
	if err != nil {
		t.Fatal(err)
	}
	if want := (TickStats{Examined: 3, SettledNow: 3, Transitions: 3}); first != want {
		t.Fatalf("first tick %+v, want %+v", first, want)
	}
	e.seedSession(id(4), 4, time.Minute)
	e.live[id(4)] = true
	e.seedSession(id(5), 4, 48*time.Hour)
	got, err := e.sett.Tick()
	if err != nil {
		t.Fatal(err)
	}
	if want := (TickStats{Examined: 5, Unchanged: 3, SettledNow: 1, Transitions: 1}); got != want {
		t.Fatalf("second tick %+v, want %+v", got, want)
	}
}

// The counts a refresh publishes are the figures it sets on the
// conversations_by_stage gauge, live and quiet included, from the one tick.
func TestLastCountsAreThePublishedGaugeFigures(t *testing.T) {
	e := newEnv(t, false)
	if _, _, ok := e.sett.LastCounts(); ok {
		t.Fatal("counts published before any refresh")
	}
	e.fiveStageFixture()
	e.tick()
	got, at, ok := e.sett.LastCounts()
	if !ok || at.IsZero() {
		t.Fatalf("no counts after a tick: %v %v", ok, at)
	}
	want := map[string]int{"live": 2, "quiet": 1, "held": 1, "settled": 1, "removal_pending": 0, "removed": 0}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("published %s = %d, want %d (all: %v)", k, got[k], w, got)
		}
		if g, _ := e.obs.Reg.Gauge(obs.MConversationsByStage, map[string]string{"stage": k}); int(g) != got[k] {
			t.Errorf("gauge %s = %v, published %d", k, g, got[k])
		}
	}
	got["live"] = 99 // the returned map is a copy
	if again, _, _ := e.sett.LastCounts(); again["live"] != 2 {
		t.Fatalf("LastCounts shares its map: %v", again)
	}
}

func TestSettledPrefilterMatchesPerStatementEvaluation(t *testing.T) {
	e := newCSEnv(t)
	groups, live := settledFixture(e, 30)
	before, unchanged := e.s.settledPrefilter(context.Background(), groups, live)
	stages, _ := e.st.Stages()
	if len(before) != len(stages) {
		t.Fatalf("before has %d stages, store %d", len(before), len(stages))
	}
	for session, c := range groups {
		// What evaluate would conclude for a settled row without a live process.
		want := !live[session] && !e.s.changedSinceSettle(c)
		if unchanged[session] != want {
			t.Errorf("%s: prefilter %v, per-statement %v", session, unchanged[session], want)
		}
	}
	if len(unchanged) == 0 || len(unchanged) == len(groups) {
		t.Fatalf("fixture is not mixed: %d of %d unchanged", len(unchanged), len(groups))
	}
}

func TestSettledPrefilterUsesOneReadTransaction(t *testing.T) {
	e := newCSEnv(t)
	groups, live := settledFixture(e, 40)
	e.cnt.Reset()
	for session, c := range groups {
		if !live[session] {
			e.s.changedSinceSettle(c)
		}
	}
	e.st.Stages() //nolint:errcheck // counted only
	perStatementTx, perStatementQ := e.cnt.Transactions(), e.cnt.Queries()

	e.cnt.Reset()
	e.s.settledPrefilter(context.Background(), groups, live)
	batchedTx, batchedQ := e.cnt.Transactions(), e.cnt.Queries()
	t.Logf("settle pass over %d conversations: per statement %d transactions for %d statements; prefilter %d transactions for %d statements",
		len(groups), perStatementTx, perStatementQ, batchedTx, batchedQ)
	if batchedTx != 1 {
		t.Fatalf("prefilter took %d transactions, want 1", batchedTx)
	}
	if perStatementTx < 50 || batchedQ > perStatementQ {
		t.Fatalf("per-statement %d tx/%d q, batched %d q", perStatementTx, perStatementQ, batchedQ)
	}
}

// The prefilter's statement count does not grow with the number of
// Conversations or files: Stages, the settled rows and the copy offsets are
// each one statement.
func TestSettledPrefilterStatementCountIsConstant(t *testing.T) {
	count := func(n int) int64 {
		e := newCSEnv(t)
		groups, live := settledFixture(e, n)
		e.cnt.Reset()
		e.s.settledPrefilter(context.Background(), groups, live)
		return e.cnt.Queries()
	}
	small, large := count(6), count(18)
	t.Logf("prefilter statements: %d conversations %d, %d conversations %d", 6, small, 18, large)
	if small != large || large > 4 {
		t.Fatalf("statements grow with the data: %d for 6 conversations, %d for 18", small, large)
	}
}

// A stuck lsof is killed when its context ends, and Wait does not hang on a
// descendant that kept the pipe open.
func TestLsofHoldersStopsStuckLsofOnCancel(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nsleep 300 &\nexec sleep 300\n"
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := LsofHoldersCtx(ctx, "/nonexistent")
	if err == nil {
		t.Fatal("a killed lsof reported no error: removal would treat it as 'no holder'")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("LsofHoldersCtx took %v after its context ended", d)
	}
}

// The removal pass of a Tick runs through Config.Timer, once per tick; the
// operator remove operation does not.
func TestTickTimesTheRemovalPassAndRemoveDoesNot(t *testing.T) {
	calls := 0
	e := newEnvWith(t, false, func(e *env) {
		e.removeOn = true
		e.extra = func(c *Config) {
			c.Timer = func(step func() error) error { calls++; return step() }
		}
	})
	e.oldSettled(5, removeAge+1)
	e.tick()
	if calls != 1 {
		t.Fatalf("Timer calls after one tick = %d, want 1", calls)
	}
	e.tick()
	if calls != 2 {
		t.Fatalf("Timer calls after two ticks = %d, want 2", calls)
	}
	e.remove(sess)
	if calls != 2 {
		t.Fatalf("the operator remove used the Timer: %d calls", calls)
	}
}

// A poll wake with no dirty work, no due Conversation and nothing new in the
// store sends no statement to the database, with the real lifecycle engine
// answering which Conversations are live. Every Conversation stays settled, so a
// wake that re-derived anything from the store would show.
func TestPollWakeWithNoDirtyWorkReadsNothing(t *testing.T) {
	csDriverSeq++
	name := fmt.Sprintf("settle-poll-%d", csDriverSeq)
	cnt := countdriver.Register(name)
	st, err := openStore(t, t.TempDir(), store.Options{DriverName: name, NoCloseStats: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	const n = 200
	var recs []*store.Rec
	for i := 0; i < n; i++ {
		session := fmt.Sprintf("0a1b2c3d-0000-4000-8000-%012d", i)
		id := st.NewFileID()
		m, _ := json.Marshal(store.Manifest{Session: session, Method: "bytes", Files: []store.ManifestFile{{File: id, Mode: "append", Gen: 1, Size: 10}}})
		val, _ := json.Marshal(store.SettleRec{Manifest: m})
		recs = append(
			recs,
			&store.Rec{T: store.TFile, At: 10, File: id, Source: "claude-transcript", Mode: "append", Dev: 1, Ino: uint64(i + 1), Birth: 3},
			&store.Rec{T: store.TPath, At: 10, File: id, Path: "/c/projects/p/" + session + ".jsonl"},
			&store.Rec{T: store.TGen, At: 11, File: id, Gen: 1, Method: "bytes", Reason: "first"},
			&store.Rec{T: store.TCommit, At: 12, File: id, Gen: 1, From: 0, To: 10, Size: 10, Tail: 1, TailLen: 1},
			&store.Rec{T: store.TSettle, At: 20, Session: session, Method: "bytes", Val: string(val)},
			&store.Rec{T: store.TStage, At: 30, Session: session, State: store.StageSettled},
		)
	}
	if err := st.Commit(recs...); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Unix(0, 1e12))
	cp, err := copier.New(copier.Config{Store: st, Scope: scope.New("/c", ""), Clock: clk, Clone: &fakeClone{}, JSONRetries: 1})
	if err != nil {
		t.Fatal(err)
	}
	eng := &lifecycle.Engine{St: st}
	s := New(Config{Store: st, Copier: cp, ClaudeDir: "/c", Clock: clk, Mode: ModeEvent, Live: eng.LiveSessions})

	if _, err := s.Tick(); err != nil { // the start-up reconciliation
		t.Fatal(err)
	}
	if _, err := s.Wake(clk.Now()); err != nil { // settles into the steady state
		t.Fatal(err)
	}
	cnt.Reset()
	for i := 0; i < 3; i++ {
		clk.Advance(5 * time.Second)
		ws, err := s.Wake(clk.Now())
		if err != nil {
			t.Fatal(err)
		}
		if ws.Examined != 0 {
			t.Fatalf("poll wake %d examined %d Conversations, want 0", i, ws.Examined)
		}
	}
	if q, r := cnt.Queries(), cnt.RowsRead(); q != 0 || r != 0 {
		t.Fatalf("three idle poll wakes sent %d statements and read %d rows, want none", q, r)
	}
}

// removedConversation seeds, settles and removes the Conversation; it returns
// the original bytes and the original file's id.
func (e *env) removedConversation() (string, int64) {
	e.t.Helper()
	e.remove_(true)
	content := e.oldSettled(6, removeAge+time.Hour)
	file := e.fileID()
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		e.t.Fatalf("%+v", rep)
	}
	return content, file
}

func (e *env) ctr(name string, labels map[string]string) float64 {
	v, _ := e.obs.Reg.Counter(name, labels)
	return v
}

func (e *env) slices(outcome string) float64 {
	return e.ctr(obs.MDoctorSlices, map[string]string{"outcome": outcome})
}

// rollingFixtures build a store with one thing wrong each; the rolling run must
// report exactly what the synchronous run reports on the same fixture.
var rollingFixtures = map[string]func(*testing.T, *env){
	"corrupt copy": func(t *testing.T, e *env) {
		e.seed(5, time.Hour)
		f, _ := e.st.File(e.fileID())
		cp := e.st.CopyPath(f.ID, f.CurGen)
		b, _ := os.ReadFile(cp)
		b[10] ^= 0xff
		if err := os.WriteFile(cp, b, 0o600); err != nil {
			t.Fatal(err)
		}
	},
	"bad manifest": func(t *testing.T, e *env) {
		e.oldSettled(5, 48*time.Hour)
		e.skipInv = true // the test damages the manifest file on purpose
		if err := os.WriteFile(e.st.SegDir(sess)+"/manifest.json", []byte(`{"session":"other"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	},
	"journal differs": func(t *testing.T, e *env) {
		e.seed(3, time.Hour)
		e.skipInv = true
		if err := e.st.WithWrite("", func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE files SET last_size=last_size+1`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	},
	"clean": func(t *testing.T, e *env) { e.seed(5, time.Hour) },
}

// hashCounter counts the full-content hashes a settler computes, per path.
type hashCounter struct {
	mu sync.Mutex
	n  map[string]int
}

func (h *hashCounter) hook(p string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n == nil {
		h.n = map[string]int{}
	}
	h.n[p]++
}

func (h *hashCounter) snapshot() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]int{}
	for k, v := range h.n {
		out[k] = v
	}
	return out
}

func gaugeOf(t *testing.T, e *env, name string) float64 {
	t.Helper()
	v, _ := e.obs.Reg.Gauge(name, nil)
	return v
}

// reconfig reopens the environment with a changed settle configuration.
func (e *env) reconfig(f func(*Config)) {
	e.t.Helper()
	_ = e.st.Close()
	e.extra = f
	e.open()
}

// remove_ turns remove.enable on (the helper keeps tests readable).
func (e *env) remove_(on bool) {
	e.t.Helper()
	e.removeOn = on
	_ = e.st.Close()
	e.open()
}

// seedAs seeds a second Conversation (a different session id).
func (e *env) seedAs(id string, age time.Duration) {
	e.t.Helper()
	var s string
	for i := 1; i <= 3; i++ {
		s += strings.ReplaceAll(line(i), sess, id)
	}
	rel := "projects/example-project/" + id + ".jsonl"
	e.write(rel, s, e.clk.Now().Add(-age), false)
	e.ingest(rel)
	e.parseAll()
}

// seedSession writes n lines for one session id, quiet since age, and ingests it.
func (e *env) seedSession(id string, n int, age time.Duration) {
	e.t.Helper()
	var s string
	for i := 1; i <= n; i++ {
		s += strings.ReplaceAll(line(i), sess, id)
	}
	rel := "projects/example-project/" + id + ".jsonl"
	e.write(rel, s, e.clk.Now().Add(-age), false)
	e.ingest(rel)
	e.parseAll()
}

// fiveStageFixture seeds 2 live, 1 quiet, 1 held and 1 settled Conversation.
func (e *env) fiveStageFixture() {
	e.t.Helper()
	id := func(n int) string { return fmt.Sprintf("0a1b2c3d-0000-4000-8000-00000000020%d", n) }
	for i := 1; i <= 2; i++ {
		e.seedSession(id(i), 3, 48*time.Hour)
		e.live[id(i)] = true
	}
	e.seedSession(id(3), 3, time.Minute) // written a minute ago: not quiet long enough to settle
	e.seedSession(id(4), 3, 48*time.Hour)
	// A write the copier has not caught up with holds the Conversation.
	e.write("projects/example-project/"+id(4)+".jsonl", line(9), e.clk.Now().Add(-48*time.Hour), true)
	e.seedSession(id(5), 3, 48*time.Hour)
}

// missingGen is an append file whose current generation has no row.
func (e *csEnv) missingGen(gen int) store.File {
	return store.File{ID: e.st.NewFileID(), Mode: "append", CurGen: gen}
}

// drain empties the dirty set and returns what it held.
func (e *env) drain() map[string]int64 { return e.sett.TakeDirty() }

func (e *env) wantDirty(what string) map[string]int64 {
	e.t.Helper()
	got := e.drain()
	if _, ok := got[sess]; !ok {
		e.t.Fatalf("%s: the Conversation is not in the dirty set %v", what, got)
	}
	return got
}

// snapshotSettled seeds a settled Conversation holding one in-scope snapshot
// file and returns its relative path, its file id and its stored-bytes path.
func (e *env) snapshotSettled(content string) (rel string, file int64, stored string) {
	e.t.Helper()
	rel = "projects/example-project/" + sess + "/subagents/agent-1.meta.json"
	age := e.clk.Now().Add(-48 * time.Hour)
	e.write(rel, content, age, false)
	e.ingest(rel)
	e.oldSettled(3, 48*time.Hour)
	fl, err := e.st.FilesByCurrentPath(e.path(rel))
	if err != nil || len(fl) == 0 {
		e.t.Fatalf("no snapshot file: %v", err)
	}
	stored = e.st.SnapshotPath(fl[0].ID, 1)
	// Reproduce the live damage: no plain copy and no archive range.
	if err := e.st.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `DELETE FROM ranges WHERE file_id=?`, fl[0].ID)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Remove(stored); err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	return rel, fl[0].ID, stored
}

func noticeKinds(res DoctorResult) []string {
	var k []string
	for _, n := range res.Notices {
		k = append(k, n.Kind)
	}
	return k
}

// snapshotSettledFile seeds a settled Conversation holding one snapshot file
// and returns its row and the content its stored version holds.
func (e *env) snapshotSettledFile() (store.File, string) {
	e.t.Helper()
	content := `{"agentType":"example"}`
	rel := "projects/example-project/" + sess + "/subagents/agent-1.meta.json"
	e.write(rel, content, e.clk.Now().Add(-48*time.Hour), false)
	e.ingest(rel)
	e.oldSettled(3, 48*time.Hour)
	fl, err := e.st.FilesByCurrentPath(e.path(rel))
	if err != nil || len(fl) == 0 {
		e.t.Fatalf("no snapshot file: %v", err)
	}
	return fl[0], content
}

func (e *env) settledManifest() store.Manifest {
	e.t.Helper()
	st, ok, err := e.st.SettledOf(sess)
	if err != nil || !ok {
		e.t.Fatalf("not settled: %v", err)
	}
	var m store.Manifest
	if err := json.Unmarshal(st.Manifest, &m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

// gaugeFixture is lastSeenFixture with every Conversation also committed as
// settled, so the removal gauges consider it.
func gaugeFixture(e *csEnv, n int) map[string]*conv {
	groups := lastSeenFixture(e, n)
	for session := range groups {
		if err := e.st.Commit(&store.Rec{T: store.TStage, At: 1, Session: session, State: StageSettled}); err != nil {
			e.t.Fatal(err)
		}
	}
	return groups
}

func (s *Settler) doctorMuRef() *sync.Mutex { return &s.doctor.mu }

// setDoctorBudget changes bytes_per_slice after the settler was built.
func (s *Settler) setDoctorBudget(n int64) { s.doctor.bytesPerSlice = n }

func (s *Settler) saveCursor(c *DoctorCursor) error { return s.doctor.saveCursor(c) }

// settledFixture settles n sessions of one file each; every third session
// changes after its settle, and every fifth is live.
func settledFixture(e *csEnv, n int) (groups map[string]*conv, live map[string]bool) {
	groups, live = map[string]*conv{}, map[string]bool{}
	for i := 0; i < n; i++ {
		session := fmt.Sprintf("s%03d", i)
		f := e.appendFile(1, 10)
		e.settle(session, mf(f, 1, 10))
		if err := e.st.Commit(&store.Rec{T: store.TStage, At: 30, Session: session, State: store.StageSettled}); err != nil {
			e.t.Fatal(err)
		}
		if i%3 == 0 {
			f.LastSize = 99
			// A generation advance is what "changed since settle" means for an append file.
			f.CurGen = 2
		}
		groups[session] = &conv{session: session, files: []store.File{f}}
		if i%5 == 0 {
			live[session] = true
		}
	}
	return groups, live
}
