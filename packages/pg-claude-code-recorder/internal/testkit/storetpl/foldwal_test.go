package storetpl

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A database whose schema is still in the WAL (the state Close leaves when its
// checkpoint runs out of time) becomes one plain file holding everything.
func TestFoldWALLeavesOnlyTheDatabaseFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.db")
	db, err := sql.Open("sqlite", "file:"+src+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE x(v); INSERT INTO x VALUES (7)`); err != nil {
		t.Fatal(err)
	}
	// Copied while a connection is open, so the WAL still holds the table.
	dst := filepath.Join(t.TempDir(), "b.db")
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(src + suffix)
		if err != nil || len(b) == 0 {
			t.Fatalf("read %q: %d bytes, %v", suffix, len(b), err)
		}
		if err := os.WriteFile(dst+suffix, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := foldWAL(dst); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dst + suffix); !os.IsNotExist(err) {
			t.Errorf("%s is left behind (stat: %v)", suffix, err)
		}
	}
	got, err := sql.Open("sqlite", "file:"+dst+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Close() }()
	var v int
	if err := got.QueryRowContext(t.Context(), `SELECT v FROM x`).Scan(&v); err != nil || v != 7 {
		t.Errorf("v = %d, %v; want 7", v, err)
	}
}
