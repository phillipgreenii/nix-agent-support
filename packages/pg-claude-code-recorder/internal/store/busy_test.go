package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestIsBusyRecognisesARealBusyError(t *testing.T) {
	dir := t.TempDir()
	a := open(t, dir)
	seed(t, a)
	defer func() { _ = a.Close() }()

	// Hold the write lock on a second connection to the same file, then shorten
	// the busy timeout so the store's own write gives up quickly.
	old := busyTimeoutMS
	busyTimeoutMS = 50
	defer func() { busyTimeoutMS = old }()
	b, err := sql.Open("sqlite", "file:"+dir+"/"+DBName+"?_pragma=busy_timeout(50)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	conn, err := b.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `ROLLBACK`) }()

	werr := a.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `INSERT OR REPLACE INTO meta(key,value) VALUES('busy_probe','1')`)
		return err
	})
	if werr == nil {
		t.Fatal("write against a write-locked index.db succeeded")
	}
	if !IsBusy(werr) {
		t.Fatalf("IsBusy(%v) = false, want true", werr)
	}
}

func TestIsBusyRejectsOtherErrors(t *testing.T) {
	if IsBusy(nil) || IsBusy(errors.New("disk full")) {
		t.Fatal("IsBusy true for a non-busy error")
	}
	if !IsBusy(errors.New("wrap: database is locked (5) (SQLITE_BUSY)")) {
		t.Fatal("IsBusy false for a wrapped busy error")
	}
}
