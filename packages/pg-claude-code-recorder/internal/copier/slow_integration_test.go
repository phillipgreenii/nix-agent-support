//go:build integration

package copier

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/faults"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/fsx"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/scope"
	"golang.org/x/sys/unix"
)

func TestIngestBatchSharesOneCommitAndOneDirSync(t *testing.T) {
	e := newEnv(t, func(e *env) { e.clone.ok = true })
	ps := batchPaths(e, 20, "s")
	e.rec.Reset()
	res := e.cp.IngestBatch(ps)
	evs := e.rec.Events()
	if got := countOps(evs, "mark", "commit"); got != 1 {
		t.Fatalf("journal commits = %d, want 1", got)
	}
	if got := countOps(evs, "syncdir", ""); got != 1 {
		t.Fatalf("dir syncs = %d, want 1", got)
	}
	// Order per the single-file contract: clone fsync, rename, dir sync, commit.
	if err := fsx.AssertOrder(evs,
		fsx.Step{Op: "sync", PathContains: ".tmp"}, fsx.Step{Op: "rename", PathContains: ".tmp"},
		fsx.Step{Op: "syncdir", PathContains: "copies"}, fsx.Step{Op: "mark", PathContains: "commit"}); err != nil {
		t.Fatal(err)
	}
	for i, r := range res {
		if r.Err != nil || r.Result.Action != "new-generation" || r.Result.File == 0 {
			t.Fatalf("result %d = %+v", i, r)
		}
		e.mustEqual(r.Result.File, fmt.Sprintf("{\"n\":%d}\n", i))
	}
}

// A crash between batches loses no committed file and leaves no half-recorded
// file: the first batch is recorded in full, the interrupted one not at all (its
// clones are unreferenced), and the interrupted batch is copied again after a
// restart.
func TestCrashBetweenBatchesLosesNothingCommittedAndNothingHalfRecorded(t *testing.T) {
	for _, point := range []string{"copy.batch-staged", "store.after-journal"} {
		t.Run(point, func(t *testing.T) {
			e := newEnv(t, func(e *env) { e.clone.ok = true })
			first := batchPaths(e, 5, "a")
			second := batchPaths(e, 5, "b")
			done := e.cp.IngestBatch(first)
			disarm := faults.ArmPanic(point)
			crashed := faults.Recover(func() { e.cp.IngestBatch(second) })
			disarm()
			if !crashed {
				t.Fatalf("%s never reached", point)
			}
			e.reopen()
			if err := e.cp.Recover(); err != nil {
				t.Fatal(err)
			}
			files, _ := e.st.AllFiles()
			wantAfterCrash := 5
			if point == "store.after-journal" {
				wantAfterCrash = 10 // the journal record is durable and replays whole
			}
			if len(files) != wantAfterCrash {
				t.Fatalf("files after crash = %d, want %d", len(files), wantAfterCrash)
			}
			for i, d := range done {
				e.mustEqual(d.Result.File, fmt.Sprintf("{\"n\":%d}\n", i))
			}
			for _, f := range files {
				// Every recorded file is whole: a generation whose offset matches its copy.
				g := e.gen(f.ID, f.CurGen)
				if g.CopyOffset == 0 {
					t.Fatalf("file %d recorded without its copy", f.ID)
				}
			}
			for _, br := range e.cp.IngestBatch(second) {
				if br.Err != nil {
					t.Fatal(br.Err)
				}
			}
			files, _ = e.st.AllFiles()
			if len(files) != 10 {
				t.Fatalf("files after recopy = %d, want 10 (no duplicates)", len(files))
			}
		})
	}
}

func TestChangeHookReportsABackfillBatchPerFile(t *testing.T) {
	e, l := hookedEnv(t)
	ps := batchPaths(e, 5, "b")
	res := e.cp.IngestBatch(ps)
	got := l.take()
	for i, r := range res {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		wantReport(t, "batch file "+string(rune('0'+i)), got, r.Result.File, int64(len("{\"n\":0}\n")))
	}
}

func TestENOTSUPAndEXDEVSelectByteModeWithoutError(t *testing.T) {
	for name, errno := range map[string]error{"ENOTSUP": unix.ENOTSUP, "EXDEV": unix.EXDEV} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(e *env) { e.clone.ok = true; e.clone.err = &os.LinkError{Op: "clone", Err: errno} })
			r := e.ingest(e.write(tx, "abc\n"))
			e.mustEqual(r.File, "abc\n")
			if g := e.gen(r.File, 1); g.Method != "bytes" {
				t.Fatalf("method %s", g.Method)
			}
			if got := e.eventAttr(obs.EvCopyMethod, "reason"); !contains(got, name) {
				t.Fatalf("reason %s not logged: %v", name, got)
			}
		})
	}
}

func TestTornLineIsCopiedAtOnce(t *testing.T) {
	e := newEnv(t)
	p := e.write(tx, "whole\npart")
	r := e.ingest(p)
	e.mustEqual(r.File, "whole\npart")
	e.appendTo(tx, "ial\n")
	e.ingest(p)
	e.mustEqual(r.File, "whole\npartial\n")
}

func TestHardLinkIsOneFileWithTwoPaths(t *testing.T) {
	e := newEnv(t)
	p := e.write(tx, "shared\n")
	l := e.abs("projects/example-project/link.jsonl")
	if err := os.Link(p, l); err != nil {
		t.Fatal(err)
	}
	r1, r2 := e.ingest(p), e.ingest(l)
	if r1.File != r2.File {
		t.Fatalf("hard link made two files: %d %d", r1.File, r2.File)
	}
	if cur, _ := e.st.CurrentPaths(r1.File); len(cur) != 2 {
		t.Fatalf("paths %v", cur)
	}
	e.mustEqual(r1.File, "shared\n")
}

func TestFullContentsAreNotInTheDatabaseOrJournal(t *testing.T) {
	e := newEnv(t)
	marker := "EXAMPLE-DISTINCT-MARKER-0123456789"
	body := strings.Repeat(marker+"\n", 500)
	e.ingest(e.write(tx, body))
	e.ingest(e.write("sessions/5.json", `{"note":"`+marker+`"}`))
	e.reopen() // checkpoints the WAL
	for _, name := range []string{"index.db", "index.db-wal", "observations.journal"} {
		b, err := os.ReadFile(filepath.Join(e.state, name))
		if err != nil {
			continue
		}
		if bytes.Contains(b, []byte(marker)) {
			t.Fatalf("%s holds file contents", name)
		}
	}
}

func TestCrashPointsRecoverOnReopen(t *testing.T) {
	for _, point := range []string{"copy.after-read", "copy.after-append", "copy.after-fsync", "copy.after-commit"} {
		t.Run(point, func(t *testing.T) {
			e := newEnv(t)
			p := e.write(tx, "alpha\n")
			r := e.ingest(p)
			e.appendTo(tx, "beta\ngamma\n")
			disarm := faults.ArmPanic(point)
			crashed := faults.Recover(func() { _, _ = e.cp.Ingest(p) })
			disarm()
			if !crashed {
				t.Fatalf("%s never reached", point)
			}
			e.reopen()
			if err := e.cp.Recover(); err != nil {
				t.Fatal(err)
			}
			e.ingest(p)
			e.mustEqual(r.File, "alpha\nbeta\ngamma\n")
			if v, _ := e.obs.Reg.Counter(obs.MDroppedBytes, map[string]string{"reason": obs.ReasonTrimmed}); v != 0 {
				t.Fatalf("%s: copy_trimmed dropped bytes %v with the source present", point, v)
			}
			trimmed := len(e.obs.EventsNamed(obs.EvCopyTrimmed))
			wantTrim := point == "copy.after-append" || point == "copy.after-fsync"
			if (trimmed == 1) != wantTrim {
				t.Fatalf("%s: copy_trimmed_on_start events = %d", point, trimmed)
			}
		})
	}
}

func TestRecoverCopyMismatchWithoutOriginalStartsNewGeneration(t *testing.T) {
	e := newEnv(t)
	p := e.write(tx, "0123456789\n")
	r := e.ingest(p)
	if err := os.Truncate(e.st.CopyPath(r.File, 1), 3); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if err := e.cp.Recover(); err != nil {
		t.Fatal(err)
	}
	f := e.file(r.File)
	if f.CurGen != 2 || f.State != "copy_mismatch" {
		t.Fatalf("file %+v", f)
	}
}

// A path that an older scope classified as unparsed snapshot (workflow
// subagent files) is ingested under its new source: the old file row keeps its
// stored versions but loses the path, and a new file row takes it over.
func TestSourceChangeStartsANewFileAndClosesTheOldPath(t *testing.T) {
	const wf = "projects/example-project/11111111-1111-4111-8111-111111111111/subagents/workflows/wf_1/"
	for _, c := range []struct {
		name, file, src, mode string
	}{
		{"transcript", "agent-a1.jsonl", scope.SrcTranscript, "append"},
		{"meta", "agent-a1.meta.json", scope.SrcSubagentMD, "snapshot"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			content := `{"agentType":"general-purpose"}` + "\n"
			p := e.write(wf+c.file, content)
			fi, _ := os.Lstat(p)
			ident, _ := identityOf(p, fi)
			// The state an older recorder left: the same path as unparsed snapshot.
			old, err := e.cp.createFile(p, ident, scope.SrcUnparsed, string(scope.Snapshot), "", 0)
			if err != nil {
				t.Fatal(err)
			}
			r := e.ingest(p)
			if r.File == old.ID {
				t.Fatal("the old unparsed row was continued")
			}
			nf := e.file(r.File)
			if nf.Source != c.src || nf.Mode != c.mode {
				t.Fatalf("new row %s/%s, want %s/%s", nf.Source, nf.Mode, c.src, c.mode)
			}
			if of := e.file(old.ID); of.Source != scope.SrcUnparsed {
				t.Fatalf("old row source %s", of.Source)
			}
			if cur, _ := e.st.CurrentPaths(old.ID); len(cur) != 0 {
				t.Fatalf("old row still holds %v", cur)
			}
			if cur, _ := e.st.CurrentPaths(r.File); len(cur) != 1 || cur[0] != p {
				t.Fatalf("new row paths %v", cur)
			}
			if again := e.ingest(p); again.File != r.File {
				t.Fatalf("second ingest moved to file %d", again.File)
			}
		})
	}
}

// A caller that queues behind a holder of the copier lock observes how long it
// queued, measured from before it asked for the lock. The injected clock moves
// while the caller is queued, so the wait is exact and nothing sleeps.
func TestCopierLockWaitIsObservedBeforeAcquiring(t *testing.T) {
	calls := map[string]func(e *env, p string){
		"Ingest":      func(e *env, p string) { _, _ = e.cp.Ingest(p) },
		"IngestBatch": func(e *env, p string) { e.cp.IngestBatch([]string{p}) },
		"SweepMissing": func(e *env, _ string) {
			_ = e.cp.SweepMissing(map[Identity]bool{})
		},
		"WithLock": func(e *env, _ string) { _ = e.cp.WithLock(func() error { return nil }) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p := e.write("projects/example-project/a.jsonl", "{}\n")
			queued := make(chan struct{})
			e.cp.onContended = func() {
				e.clk.Advance(250 * time.Millisecond) // the caller is queued while time passes
				close(queued)
			}
			e.cp.mu.Lock() // another holder
			done := make(chan struct{})
			go func() { call(e, p); close(done) }()
			<-queued
			e.cp.mu.Unlock()
			<-done
			h := e.obs.Reg.Hist(obs.MCopierLockWait)
			if h == nil || h.Samples != 1 {
				t.Fatalf("copier_lock_wait_seconds = %+v, want 1 sample", h)
			}
			if h.Sum != 0.25 {
				t.Fatalf("sum = %v, want 0.25", h.Sum)
			}
		})
	}
}

func TestPrivateScanSkipsVanishedFilesAndStopsWhenUnsupported(t *testing.T) {
	e, sc := scanEnv(t, 3)
	delete(sc.sizes, "9001.1") // listed, then PrivateSize says it is gone
	e.cp.PrivateScanStep(t0, time.Hour)
	if v, _ := gauge(t, e, obs.MCopiesPrivateSize); v != 20 {
		t.Fatalf("size = %v, want 20", v)
	}
	if v, _ := gauge(t, e, obs.MCopiesPrivateFiles); v != 2 {
		t.Fatalf("files = %v, want 2", v)
	}

	e2, sc2 := scanEnv(t, 3)
	sc2.err = errors.ErrUnsupported
	e2.cp.PrivateScanStep(t0, time.Hour)
	e2.cp.PrivateScanStep(t0.Add(2*time.Hour), time.Hour)
	if _, ok := gauge(t, e2, obs.MCopiesPrivateSize); ok {
		t.Fatal("gauge set on a platform that reports no private size")
	}
	if sc2.calls != 1 {
		t.Fatalf("kept probing after ErrUnsupported (%d calls)", sc2.calls)
	}
}

func batchPaths(e *env, n int, prefix string) []string {
	var ps []string
	for i := 0; i < n; i++ {
		ps = append(ps, e.write(fmt.Sprintf("projects/example-project/%s-%03d.jsonl", prefix, i), fmt.Sprintf("{\"n\":%d}\n", i)))
	}
	return ps
}
