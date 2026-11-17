//go:build integration

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A WAL that grew past journal_size_limit is truncated to the limit once a
// complete checkpoint lets the next writer restart it (the file does not
// shrink by itself while the WAL merely sits idle).
func TestWALFileShrinksToLimitAfterCompleteCheckpoint(t *testing.T) {
	const limit = 64 * 1024
	dir := t.TempDir()
	s, err := Open(dir, Options{JournalSizeLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.wdb.ExecContext(context.Background(), `PRAGMA wal_autocheckpoint=0`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		commitFile(t, s)
	}
	wal := filepath.Join(dir, DBName+"-wal")
	fi, err := os.Stat(wal)
	if err != nil || fi.Size() <= 4*limit {
		t.Fatalf("setup: WAL %v %v, want well over %d", fi, err, limit)
	}
	log, done, err := s.Checkpoint()
	if err != nil || done != log {
		t.Fatalf("checkpoint log=%d done=%d err=%v", log, done, err)
	}
	commitFile(t, s) // the next writer restarts the WAL and applies the limit
	fi, err = os.Stat(wal)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > limit {
		t.Fatalf("WAL file is %d bytes after a complete checkpoint and a write, want <= %d", fi.Size(), limit)
	}
}

// A read transaction as a whole ends at the deadline, not only each statement.
func TestReadTransactionEndsAtTheDeadline(t *testing.T) {
	s, err := Open(t.TempDir(), Options{ReadTimeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	tx, err := s.Read().BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(context.Background(), `SELECT 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := tx.QueryRowContext(context.Background(), `SELECT 1`).Scan(&n); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a statement after the transaction deadline returned %v, want the deadline error", err)
	}
}

// A negative bound leaves the pool unbounded; zero takes the default.
func TestReadPoolBoundDefaults(t *testing.T) {
	if got := openBounded(t, 0).Read().Stats().MaxOpenConnections; got != 8 {
		t.Fatalf("default bound %d, want 8", got)
	}
	if got := openBounded(t, -1).Read().Stats().MaxOpenConnections; got != 0 {
		t.Fatalf("unbounded pool reports max %d, want 0", got)
	}
	if got := openBounded(t, 3).Read().Stats().MaxOpenConnections; got != 3 {
		t.Fatalf("bound %d, want 3", got)
	}
}

// A bulk rebuild is a new file: it is marked, and its session_ref index is built
// with the other deferred indexes at the end of the load.
func TestBulkRebuildIsMarkedAndBuildsTheSessionRefIndexAfterTheLoad(t *testing.T) {
	dir := seededDir(t)
	s, err := Open(dir, Options{FreeBytes: ampleFreeBytes, Rebuild: true, BulkRebuild: true})
	if err != nil {
		t.Fatal(err)
	}
	if !s.SessionRefReady() {
		t.Fatal("a rebuilt store is not marked ready")
	}
	if hasIndex(t, s, "records_session_ref_source_time") {
		t.Fatal("the session_ref index exists before the load: it must be deferred")
	}
	if err := s.FinishRebuild(); err != nil {
		t.Fatal(err)
	}
	if !hasIndex(t, s, "records_session_ref_source_time") {
		t.Fatal("FinishRebuild did not build the session_ref index")
	}
	_ = s.Close()
	s2, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if !s2.SessionRefReady() {
		t.Fatal("the mark did not survive the rebuild")
	}
}

// A v2 store written before the lookup ids existed gets the five records
// columns and the lookup tables at the next open; older rows keep NULL, a
// second open changes nothing and the schema version stays 2.
func TestOpenAddsTheLookupColumnsAndTablesToAnExistingStore(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	for _, q := range []string{
		`INSERT INTO records(id,file_id,gen,off,item,len,source,type,parser_version,session,time_ns) VALUES(1,1,1,0,-1,1,'claude-transcript','user',1,'example-session-1',5)`,
		`ALTER TABLE records DROP COLUMN cwd_id`, `ALTER TABLE records DROP COLUMN branch_id`, `ALTER TABLE records DROP COLUMN version_id`,
		`ALTER TABLE records DROP COLUMN entrypoint_id`, `ALTER TABLE records DROP COLUMN user_type_id`,
		`DROP TABLE lk_cwd`, `DROP TABLE lk_branch`, `DROP TABLE lk_version`, `DROP TABLE lk_entrypoint`, `DROP TABLE lk_user_type`,
	} {
		if _, err := s.wdb.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s = open(t, dir)
		var nulls, cols, tables int
		if err := s.Read().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM records WHERE id=1 AND cwd_id IS NULL AND branch_id IS NULL AND version_id IS NULL AND entrypoint_id IS NULL AND user_type_id IS NULL`).Scan(&nulls); err != nil || nulls != 1 {
			t.Fatalf("open %d: old row lookup ids not NULL: %d, %v", i, nulls, err)
		}
		if err := s.Read().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM pragma_table_info('records') WHERE name IN ('cwd_id','branch_id','version_id','entrypoint_id','user_type_id')`).Scan(&cols); err != nil || cols != 5 {
			t.Fatalf("open %d: %d lookup columns, %v", i, cols, err)
		}
		if err := s.Read().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('lk_cwd','lk_branch','lk_version','lk_entrypoint','lk_user_type')`).Scan(&tables); err != nil || tables != 5 {
			t.Fatalf("open %d: %d lookup tables, %v", i, tables, err)
		}
		if s.SchemaVersion(t.Context()) != SchemaVersion {
			t.Fatalf("schema_version %d, the lookup tables must not change it", s.SchemaVersion(t.Context()))
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// Each way the store can move past a row drops it at load.
func TestSeenLoadDropsRowsTheStoreHasMovedPast(t *testing.T) {
	cases := []struct {
		name string
		do   func(id int64) []*Rec
	}{
		{"size changed (last_size differs)", func(id int64) []*Rec {
			return []*Rec{{T: TCommit, At: 20, File: id, Gen: 1, From: 10, To: 25, Size: 25, Seq: 2}}
		}},
		{"path closed (rename)", func(id int64) []*Rec {
			return []*Rec{{T: TPathClose, At: 20, File: id, Path: seenPath}}
		}},
		{"tombstone", func(id int64) []*Rec {
			return []*Rec{{T: TTomb, At: 20, File: id, Path: seenPath}}
		}},
		{"new generation", func(id int64) []*Rec {
			return []*Rec{{T: TGen, At: 20, File: id, Gen: 2, Method: "bytes", Reason: "reset"}}
		}},
		{"inode changed", func(id int64) []*Rec {
			return []*Rec{{T: TIdent, At: 20, File: id, Dev: 1, Ino: 5, Birth: 3}}
		}},
		{"birth changed", func(id int64) []*Rec {
			return []*Rec{{T: TIdent, At: 20, File: id, Dev: 1, Ino: 2, Birth: 4}}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := open(t, t.TempDir())
			defer func() { _ = s.Close() }()
			id := seed(t, s)
			if err := s.SeenWrite([]SeenRow{seenRow(id)}, nil); err != nil {
				t.Fatal(err)
			}
			if rows := loadSeenT(t, s); len(rows) != 1 {
				t.Fatalf("row missing before the change: %+v", rows)
			}
			if err := s.Commit(c.do(id)...); err != nil {
				t.Fatal(err)
			}
			if rows := loadSeenT(t, s); len(rows) != 0 {
				t.Fatalf("row survived: %+v", rows)
			}
		})
	}
}

// serve --rebuild moves index.db aside and builds a new one, so no row of the
// old file ids can survive.
func TestRebuildStartsWithAnEmptySeenTable(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	id := seed(t, s)
	if _, err := s.SeenPrepare(1); err != nil {
		t.Fatal(err)
	}
	if err := s.SeenWrite([]SeenRow{seenRow(id)}, nil); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err := Open(dir, Options{FreeBytes: ampleFreeBytes, Rebuild: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if n, _ := s.SeenCount(); n != 0 {
		t.Fatalf("rows after a rebuild: %d", n)
	}
	if reset, err := s.SeenPrepare(1); err != nil || !reset {
		t.Fatalf("prepare after a rebuild: reset=%v err=%v, want a reset", reset, err)
	}
}

// A real store: CollectStats creates sqlite_stat1 with rows for the records
// indexes, stamps the day gate, and the next call finds nothing due.
func TestCollectStatsCreatesStat1AndGates(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if statRows(t, s) != 0 {
		t.Fatal("a fresh store already has statistics")
	}
	seedRecords(t, s)
	now := time.Now()
	if !s.CollectStatsDue(t.Context(), now, StatsEvery) {
		t.Fatal("never collected, yet not due")
	}
	n, err := s.CollectStats(context.Background(), 400, now)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 || statRows(t, s) == 0 {
		t.Fatalf("statements=%d rows=%d", n, statRows(t, s))
	}
	var idx int
	if err := s.Read().QueryRowContext(context.Background(), `SELECT count(*) FROM sqlite_stat1 WHERE tbl='records' AND idx='records_time'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("no records_time row: n=%d err=%v", idx, err)
	}
	if s.CollectStatsDue(t.Context(), now.Add(time.Hour), StatsEvery) {
		t.Fatal("due again an hour after a collection")
	}
	if !s.CollectStatsDue(t.Context(), now.Add(StatsEvery+time.Second), StatsEvery) {
		t.Fatal("not due after the interval")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// A first collection on a store without sqlite_stat1, with the writer running
// concurrently: no write fails and no single write waits near the busy_timeout.
// This is a smoke test of the plumbing only. On a fast host a full ANALYZE of
// 1,000 rows (and of 30,000 or 1,000,000, measured) finishes inside the limit,
// so it does NOT fail when the sampling or the per-step timeout in analyzeStep is
// removed; those are guarded by TestCollectStatsSamplesIndexesInsteadOfScanningWhole
// and TestCollectStatsSkipsSlowStepAndDefersTheNextTry. The scaled version is
// TestSoakFirstCollectionDoesNotBlockWriterNearBusyTimeout behind the soak tag.
// The pause between the 18 steps (100 ms each, 1.8 s of deliberate waiting) is
// shortened here: the smoke checks the writer, not the pacing; the soak keeps it.
func TestFirstCollectionDoesNotBlockWriterNearBusyTimeout(t *testing.T) {
	old := statsPause
	statsPause = time.Millisecond
	defer func() { statsPause = old }()
	firstCollectionWriterWait(t, 1000)
}

func TestAForcedRebuildBumpsTheEpochAndKeepsEveryObservation(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	seed(t, s)
	want, _ := s.Dump()
	epoch := s.Epoch()
	_ = s.Close()
	s2, err := Open(dir, Options{FreeBytes: ampleFreeBytes, Rebuild: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	got, _ := s2.Dump()
	if s2.Epoch() != epoch+1 || strip(got) != strip(want) {
		t.Fatalf("epoch %d (was %d); observations differ:\n%s\n---\n%s", s2.Epoch(), epoch, got, want)
	}
	// The observations replayed from the journal equal those in the database.
	replay, err := ReplayDump(filepath.Join(dir, JournalName))
	if err != nil || replay != got {
		t.Fatalf("journal replay differs from the database: %v", err)
	}
	// A normal start does not rebuild.
	_ = s2.Close()
	s3 := open(t, dir)
	defer func() { _ = s3.Close() }()
	if s3.Rebuilt || s3.Epoch() != epoch+1 {
		t.Fatalf("rebuilt=%v epoch %d", s3.Rebuilt, s3.Epoch())
	}
}

func TestCheckpointTruncateShrinksTheWAL(t *testing.T) {
	const limit = 64 * 1024
	dir := t.TempDir()
	s, err := Open(dir, Options{JournalSizeLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	wal := growWAL(t, s, dir, 200, limit)
	log, done, err := s.Checkpoint()
	if err != nil || log != done {
		t.Fatalf("passive checkpoint log=%d done=%d err=%v", log, done, err)
	}
	busy, err := s.CheckpointTruncate(time.Second)
	if err != nil || busy {
		t.Fatalf("truncate busy=%v err=%v", busy, err)
	}
	fi, err := os.Stat(wal)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > limit {
		t.Fatalf("WAL is %d bytes after TRUNCATE, want <= %d", fi.Size(), limit)
	}
	if got := fileCount(t, s); got != 200 {
		t.Fatalf("files after TRUNCATE = %d, want 200", got)
	}
}

func TestCheckpointTruncateIsBusyWhileAReaderPinsTheWAL(t *testing.T) {
	const limit = 64 * 1024
	dir := t.TempDir()
	s, err := Open(dir, Options{JournalSizeLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	commitFile(t, s)
	tx, err := s.rdb.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRowContext(context.Background(), `SELECT count(*) FROM files`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	wal := growWAL(t, s, dir, 200, limit)
	before, _ := os.Stat(wal)
	busy, err := s.CheckpointTruncate(100 * time.Millisecond)
	if err != nil || !busy {
		t.Fatalf("truncate with a reader: busy=%v err=%v, want busy", busy, err)
	}
	after, _ := os.Stat(wal)
	if after.Size() != before.Size() {
		t.Fatalf("busy attempt changed the WAL: %d -> %d", before.Size(), after.Size())
	}
	if got := fileCount(t, s); got != 201 {
		t.Fatalf("files after a busy TRUNCATE = %d, want 201 (nothing lost)", got)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	busy, err = s.CheckpointTruncate(time.Second)
	if err != nil || busy {
		t.Fatalf("truncate after the reader closed: busy=%v err=%v", busy, err)
	}
	if fi, _ := os.Stat(wal); fi.Size() > limit {
		t.Fatalf("WAL is %d bytes after the retry, want <= %d", fi.Size(), limit)
	}
	if got := fileCount(t, s); got != 201 {
		t.Fatalf("files after the retry = %d, want 201", got)
	}
	// The checkpoint connection keeps its normal busy_timeout.
	var ms int
	if err := s.cdb.QueryRowContext(context.Background(), `PRAGMA busy_timeout`).Scan(&ms); err != nil || ms != walBusyTimeoutMS {
		t.Fatalf("busy_timeout after TRUNCATE = %d err=%v", ms, err)
	}
}

// Negative control for the all-frames guard of the periodic TRUNCATE: a TRUNCATE
// attempted while a reader pins frames (a passive checkpoint would report
// log != done) holds the WAL write lock for its whole busy wait, so a writer
// stalls for about that long even though the TRUNCATE cannot finish. The daemon
// therefore attempts it only after a fresh passive checkpoint reached every
// frame, when no reader pins the WAL and the TRUNCATE returns at once.
func TestTruncateWithoutAllFramesStallsWriters(t *testing.T) {
	const wait = 400 * time.Millisecond
	s := open(t, t.TempDir())
	defer func() { _ = s.Close() }()
	commitFile(t, s)
	tx, err := s.rdb.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRowContext(context.Background(), `SELECT count(*) FROM files`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	commitFile(t, s)
	commitFile(t, s)
	if log, done, err := s.Checkpoint(); err != nil || done >= log {
		t.Fatalf("setup: passive checkpoint log=%d done=%d err=%v, want partial", log, done, err)
	}
	truncDone := make(chan struct{})
	go func() {
		defer close(truncDone)
		_, _ = s.CheckpointTruncate(wait)
	}()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	commitFile(t, s)
	stalled := time.Since(start)
	<-truncDone
	if stalled < wait/2 {
		t.Fatalf("writer took %v during an unguarded TRUNCATE, want >= %v (the stall the all-frames guard avoids)", stalled, wait/2)
	}
	_ = tx.Rollback()

	// With every frame checkpointed the same attempt does not delay a writer.
	if log, done, err := s.Checkpoint(); err != nil || done != log {
		t.Fatalf("passive checkpoint log=%d done=%d err=%v", log, done, err)
	}
	go func() { _, _ = s.CheckpointTruncate(wait) }()
	time.Sleep(10 * time.Millisecond)
	start = time.Now()
	commitFile(t, s)
	if d := time.Since(start); d >= wait/2 {
		t.Fatalf("writer took %v beside a guarded TRUNCATE, want < %v", d, wait/2)
	}
}

// growWAL commits n files with the automatic checkpoint off so the WAL file
// grows well past limit, and returns its path.
func growWAL(t *testing.T, s *Store, dir string, n int, limit int64) string {
	t.Helper()
	if _, err := s.wdb.ExecContext(context.Background(), `PRAGMA wal_autocheckpoint=0`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		commitFile(t, s)
	}
	wal := filepath.Join(dir, DBName+"-wal")
	fi, err := os.Stat(wal)
	if err != nil || fi.Size() <= 4*limit {
		t.Fatalf("setup: WAL %v %v, want well over %d", fi, err, limit)
	}
	return wal
}

func fileCount(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.wdb.QueryRowContext(context.Background(), `SELECT count(*) FROM files`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
