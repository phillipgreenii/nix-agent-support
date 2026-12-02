package settle

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// rollEnv is an env whose settler runs the rolling doctor with budget bytes per
// slice (it survives crash(), which reopens the settler).
func rollEnv(t *testing.T, budget int64) *env {
	t.Helper()
	return newEnvWith(t, false, func(e *env) {
		e.extra = func(c *Config) {
			c.DoctorBytesPerSlice = budget
			c.DoctorInterval = 24 * time.Hour
			c.DoctorSliceEvery = time.Minute
		}
	})
}

// many ingests n small append files (ids 1..n) of the same size and returns
// that size.
func (e *env) many(n int) int64 {
	e.t.Helper()
	var size int64
	for i := 1; i <= n; i++ {
		rel := fmt.Sprintf("projects/example-project/other-%03d.jsonl", i)
		c := line(i)
		size = int64(len(c))
		e.write(rel, c, e.clk.Now().Add(-time.Hour), false)
		if _, err := e.cp.Ingest(e.path(rel)); err != nil {
			e.t.Fatal(err)
		}
	}
	return size
}

func (e *env) tickDoctor() {
	e.t.Helper()
	if err := e.sett.DoctorTick(); err != nil {
		e.t.Fatal(err)
	}
}

func TestRollingRequeuesOnceThenDrops(t *testing.T) {
	var c DoctorCursor
	c.requeue(7, false)
	c.requeue(7, true)  // the retry itself: dropped
	c.requeue(7, false) // already requeued once
	if !reflect.DeepEqual(c.Retry, []int64{7}) {
		t.Fatalf("retry %v", c.Retry)
	}
}

func TestRollingIdleSliceRunsTheIdleStepOncePerSlice(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.seed(5, time.Hour)
	calls := 0
	e.sett.SetDoctorIdleStep(func() error { calls++; return nil })
	e.tickDoctor() // a cycle is due: it runs, no idle step
	if calls != 0 {
		t.Fatalf("idle step ran in a working slice: %d", calls)
	}
	e.clk.Advance(time.Hour)
	e.tickDoctor()
	e.tickDoctor()
	if calls != 2 {
		t.Fatalf("idle step calls %d, want one per idle slice", calls)
	}
}

func TestBytesPerSliceZeroKeepsTheSynchronousPath(t *testing.T) {
	e := rollEnv(t, 0)
	e.seed(5, time.Hour)
	if err := e.sett.DoctorTick(); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadDoctor(e.state); ok {
		t.Fatal("the rolling tick ran with bytes_per_slice = 0")
	}
	res, err := e.sett.Doctor()
	if err != nil || res.FilesChecked != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if _, err := os.Stat(e.state + "/" + DoctorCursorFile); err == nil {
		t.Fatal("the synchronous path wrote a cursor")
	}
}

func TestRollingCycleReplaysTheJournalOnlyEveryJournalEvery(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.many(2)
	e.tickDoctor() // the first cycle replays the journal
	first := e.loadCursor().JournalCheckedNS
	if first != e.clk.Now().UnixNano() {
		t.Fatalf("journal_checked_ns %d after the first cycle, want %d", first, e.clk.Now().UnixNano())
	}
	e.clk.Advance(25 * time.Hour)
	e.tickDoctor() // a second cycle, a day later: no replay
	if c := e.loadCursor(); c.Active || c.JournalCheckedNS != first {
		t.Fatalf("second cycle replayed the journal: %+v, want journal_checked_ns %d", c, first)
	}
	e.clk.Advance(journalEvery)
	e.tickDoctor() // a cycle past journalEvery replays again
	if c := e.loadCursor(); c.JournalCheckedNS != e.clk.Now().UnixNano() {
		t.Fatalf("journal_checked_ns %d, want %d after journalEvery", c.JournalCheckedNS, e.clk.Now().UnixNano())
	}
}

// A journal older than the undo fix holds records of a file the index never
// applied. That is a notice, not a finding, and the replay is stamped done so
// the next cycles skip it.
func TestRollingCycleStampsTheJournalWhenOnlyOrphanRecordsDiffer(t *testing.T) {
	e := rollEnv(t, 1<<30)
	e.many(2)
	id := e.st.NewFileID()
	if err := e.st.Commit(&store.Rec{T: store.TFile, At: 5, File: id, Source: "claude-transcript", Mode: "append", Dev: 1, Ino: 99, Birth: 3}); err != nil {
		t.Fatal(err)
	}
	e.skipInv = true // the test makes the index disagree with the journal on purpose
	if err := e.st.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `DELETE FROM files WHERE id=?`, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range res.Mismatches {
		if m.Kind == MismatchJournal {
			t.Fatalf("an orphan journal record was reported as a mismatch: %+v", m)
		}
	}
	e.tickDoctor()
	if c := e.loadCursor(); c.JournalCheckedNS == 0 {
		t.Fatal("journal_checked_ns was not set: the replay would repeat every cycle")
	}
}

func (e *env) loadCursor() DoctorCursor { return e.sett.loadCursor() }
