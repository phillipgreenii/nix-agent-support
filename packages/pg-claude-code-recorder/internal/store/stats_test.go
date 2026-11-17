package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func statRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.Read().QueryRowContext(context.Background(), `SELECT count(*) FROM sqlite_stat1`).Scan(&n); err != nil {
		return 0 // the table does not exist yet
	}
	return n
}

// A store opened and closed by the daemon path (no explicit call) ends with
// sqlite_stat1 present: Close collects when due.
func TestCloseCollectsStats(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	seedRecords(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if statRows(t, s) == 0 {
		t.Fatal("sqlite_stat1 is missing or empty after Close")
	}
	if s.CollectStatsDue(t.Context(), time.Now(), StatsEvery) {
		t.Fatal("Close did not stamp the collection")
	}
}

// NoCloseStats: a store that would otherwise collect on Close (the same flow
// as TestCloseCollectsStats) leaves no statistics and no stamp behind.
func TestNoCloseStatsSkipsTheStatisticsPass(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{NoCloseStats: true})
	if err != nil {
		t.Fatal(err)
	}
	seedRecords(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if n := statRows(t, s); n != 0 {
		t.Fatalf("sqlite_stat1 has %d rows after a NoCloseStats Close", n)
	}
	if !s.CollectStatsDue(t.Context(), time.Now(), StatsEvery) {
		t.Fatal("a NoCloseStats Close stamped the collection")
	}
}

func TestCollectStatsAfterClose(t *testing.T) {
	s, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := s.CollectStats(context.Background(), 0, time.Now()); err == nil {
		t.Fatal("want an error after Close")
	}
}

func seedRecords(t *testing.T, s *Store) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if _, err := s.wdb.ExecContext(context.Background(), `INSERT INTO records(file_id,gen,off,item,len,source,type,parser_version,session,time_ns) VALUES(1,1,?,0,10,'s','t',1,'example-session',?)`, i, i); err != nil {
			t.Fatal(err)
		}
	}
}

// A step that cannot finish inside the step budget is interrupted (releasing the
// write lock), retried smaller, and finally skipped: the pass reports
// ErrStatsSkipped naming the skipped targets and records the skip time, so the
// gate is not due again for StatsEvery (a pass that only skips must not re-run
// every hourly check forever).
func TestCollectStatsSkipsSlowStepAndDefersTheNextTry(t *testing.T) {
	s, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	seedRecords(t, s)
	old, oldPause := statsStepTimeout, statsPause
	statsStepTimeout = time.Nanosecond
	statsPause = time.Millisecond
	defer func() { statsStepTimeout, statsPause = old, oldPause }()
	now := time.Now()
	_, err = s.CollectStats(context.Background(), 400, now)
	if !errors.Is(err, ErrStatsSkipped) {
		t.Fatalf("err=%v, want ErrStatsSkipped", err)
	}
	if !strings.Contains(err.Error(), "records") {
		t.Fatalf("err=%q does not name a skipped target", err)
	}
	if s.CollectStatsDue(t.Context(), now.Add(StatsEvery-time.Minute), StatsEvery) {
		t.Fatal("a pass that skipped steps is due again before StatsEvery")
	}
	if !s.CollectStatsDue(t.Context(), now.Add(StatsEvery), StatsEvery) {
		t.Fatal("a skipped pass is never due again")
	}
	statsStepTimeout = old
	later := now.Add(StatsEvery)
	if _, err := s.CollectStats(context.Background(), 400, later); err != nil {
		t.Fatalf("retry with a normal budget: %v", err)
	}
	if s.CollectStatsDue(t.Context(), later, StatsEvery) {
		t.Fatal("completed retry did not stamp")
	}
}

// A step that keeps timing out sleeps statsPause between its retries (limits
// 400, 100, 50 is two retries), so a writer queued behind the lock can take it.
func TestAnalyzeStepPausesBetweenRetries(t *testing.T) {
	s, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	seedRecords(t, s)
	old := statsStepTimeout
	statsStepTimeout = time.Nanosecond
	defer func() { statsStepTimeout = old }()
	conn, err := s.checkpointDB().Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	const pause = 40 * time.Millisecond
	t0 := time.Now()
	ok, err := analyzeStep(context.Background(), conn, "records", 400, pause)
	if err != nil || ok {
		t.Fatalf("ok=%v err=%v, want a skipped step", ok, err)
	}
	if d := time.Since(t0); d < 2*pause {
		t.Fatalf("step took %v, want at least two pauses (%v)", d, 2*pause)
	}
}

// A collection samples each index instead of scanning it whole: with
// analysis_limit=MinAnalysisLimit, the planner statistics of the records_type
// index on 2,000 rows record MinAnalysisLimit+1 rows per key (the sampled prefix
// of the index), where a full ANALYZE records 2,000. This is the guard for the
// sampled-PRAGMA half of analyzeStep (the per-step timeout half is guarded by
// TestCollectStatsSkipsSlowStepAndDefersTheNextTry); it is deterministic and does not
// depend on how fast the host is.
func TestCollectStatsSamplesIndexesInsteadOfScanningWhole(t *testing.T) {
	const rows = 2000
	s, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.wdb.ExecContext(context.Background(), `INSERT INTO records(file_id,gen,off,item,len,source,type,parser_version,session,time_ns)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		SELECT 1,1,i,0,10,'s','t',1,'sess'||(i%50),i FROM n`, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectStats(context.Background(), MinAnalysisLimit, time.Now()); err != nil {
		t.Fatal(err)
	}
	var stat string
	if err := s.Read().QueryRowContext(context.Background(), `SELECT stat FROM sqlite_stat1 WHERE tbl='records' AND idx='records_type'`).Scan(&stat); err != nil {
		t.Fatal(err)
	}
	// A full scan of this index gives "2000 2000"; a sampled one gives "2000 51".
	if want := "2000 51"; stat != want {
		t.Fatalf("records_type stat=%q, want %q (a sampled analysis)", stat, want)
	}
}
