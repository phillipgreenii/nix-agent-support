package store

import (
	"context"
	"database/sql"
	"sync"
	"testing"
)

func commitFile(t *testing.T, s *Store) {
	t.Helper()
	id := s.NewFileID()
	if err := s.Commit(&Rec{T: TFile, At: 1, File: id, Source: "x", Mode: "append"}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointReaderPin(t *testing.T) {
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
	log, done, err := s.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	if done <= 0 || done >= log {
		t.Fatalf("pinned: log=%d checkpointed=%d, want 0 < checkpointed < log", log, done)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	log, done, err = s.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	if log == 0 {
		t.Fatal("WAL was reset: a passive checkpoint must not restart or truncate it")
	}
	if done != log {
		t.Fatalf("released: log=%d checkpointed=%d, want equal", log, done)
	}
}

func journalLimit(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRowContext(context.Background(), `PRAGMA journal_size_limit`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestJournalSizeLimitInDSN(t *testing.T) {
	s := open(t, t.TempDir())
	defer func() { _ = s.Close() }()
	want := 1073741824
	if JournalSizeLimit != want {
		t.Fatalf("JournalSizeLimit = %d", JournalSizeLimit)
	}
	for name, db := range map[string]*sql.DB{"write": s.wdb, "checkpoint": s.cdb} {
		if got := journalLimit(t, db); got != want {
			t.Errorf("%s connection: journal_size_limit = %d, want %d", name, got, want)
		}
		// Drop the pooled connection so the next use opens a new one: the
		// pragma must come back from the DSN, not from a one-off Exec.
		db.SetMaxIdleConns(0)
		if got := journalLimit(t, db); got != want {
			t.Errorf("%s connection after reconnect: journal_size_limit = %d, want %d", name, got, want)
		}
	}
}

func TestCheckpointConcurrentWithClose(t *testing.T) {
	s := open(t, t.TempDir())
	commitFile(t, s)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _, _ = s.Checkpoint()
			}
		}()
	}
	_ = s.Close()
	wg.Wait()
	if _, _, err := s.Checkpoint(); err == nil {
		t.Fatal("Checkpoint after Close returned nil error")
	}
}
