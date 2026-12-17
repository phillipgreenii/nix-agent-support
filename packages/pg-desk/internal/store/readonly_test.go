package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-sqlite/sqliteopen"
)

// INV-MATTER-42: a store set aside into a read-only directory with a
// non-empty -wal beside it MUST NOT be read immutable, because immutable
// ignores the WAL and would serve an older store. OpenReadOnly refuses it and
// says why. The fixture's WAL holds a committed matter the main file lacks;
// the last step shows an immutable read really misses it, so the refusal is
// what keeps an export from silently dropping that matter.
func TestOpenReadOnlyRefusesImmutableWithWAL(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	src := filepath.Join(t.TempDir(), "pg-desk.db")
	s, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	s.sql.SetMaxOpenConns(1)
	mtWrite(t, s, MatterWrite{Facts: mtFacts("one"), Kind: "matter_created", Active: true, At: mtAt})
	if _, err := s.sql.ExecContext(context.Background(), "PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.sql.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	mtWrite(t, s, MatterWrite{Facts: mtFacts("two"), Kind: "matter_created", Active: true, At: mtAt})

	aside := filepath.Join(t.TempDir(), "aside")
	if err := os.Mkdir(aside, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(aside, "pg-desk.db")
	for _, suf := range []string{"", "-wal"} {
		data, err := os.ReadFile(src + suf)
		if err != nil {
			t.Fatal(err)
		}
		if suf == "-wal" && len(data) == 0 {
			t.Fatal("fixture: the WAL is empty, so the test would not exercise the guard")
		}
		if err := os.WriteFile(dst+suf, data, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(aside, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(aside, 0o755) })

	ro, err := OpenReadOnly(dst)
	if err == nil {
		_ = ro.Close()
		t.Fatal("OpenReadOnly read a store with a non-empty -wal immutable; want a refusal")
	}
	if !strings.Contains(err.Error(), "not read immutable") || !strings.Contains(err.Error(), dst+"-wal") {
		t.Errorf("error = %q, want the note naming %s-wal", err, dst)
	}

	// Control: what the refusal prevents. An immutable read of the same file
	// sees only the checkpointed matter.
	db, err := sql.Open("sqlite", sqliteopen.DSN(sqliteopen.ReadOnly(dst, 1))+"&immutable=1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ms, err := (&Store{sql: db, path: dst}).ListMatters(context.Background(), mtRepo)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 {
		t.Fatalf("control: an immutable read saw %d matters, want 1 (the WAL holds the second)", len(ms))
	}
}

// OpenReadOnly must read an existing store, refuse every write, and never
// create a missing file (INV-LINKS-1: the links verb is read-only).
func TestOpenReadOnlyReadsButNeverWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ro.db")
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertEntity(Entity{Repo: "o/r", EntityType: "pr", EntityID: "o/r#1", Facts: "{}", AsOf: "2026-10-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer func() { _ = ro.Close() }()

	e, found, err := ro.GetEntity(context.Background(), "o/r", "pr", "o/r#1")
	if err != nil || !found || e.EntityID != "o/r#1" {
		t.Fatalf("GetEntity = %+v, %v, %v", e, found, err)
	}
	if v, err := ro.SchemaVersion(context.Background()); err != nil || v != 2 {
		t.Fatalf("SchemaVersion = %d, %v; want 2", v, err)
	}
	if err := ro.UpsertEntity(Entity{Repo: "o/r", EntityType: "pr", EntityID: "o/r#2", Facts: "{}", AsOf: "x"}); err == nil {
		t.Fatal("write through a read-only handle succeeded")
	}
}

func TestOpenReadOnlyMissingFileIsAnErrorAndCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "absent.db")
	if _, err := OpenReadOnly(path); err == nil {
		t.Fatal("OpenReadOnly on a missing store returned no error")
	}
	if _, err := os.Stat(filepath.Join(dir, "sub")); !os.IsNotExist(err) {
		t.Fatalf("OpenReadOnly created %s (stat err: %v)", filepath.Join(dir, "sub"), err)
	}
}

// An empty (schema-less) file is not a readable pg-desk store.
func TestOpenReadOnlyEmptyFileFailsOnFirstRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err == nil {
		defer func() { _ = ro.Close() }()
		if _, _, err = ro.GetEntity(context.Background(), "o/r", "pr", "x"); err == nil {
			t.Fatal("reading a schema-less file returned no error")
		}
	}
}

// The writer and every connection of the read-only pool carry the standard
// pragma set (the shared helper's, proven field by field in its own tests); this
// proves pg-desk's opens apply it, on real SQLite, and that a read pass on the
// pool is not blocked by an open writer transaction.
func TestWriterAndReadPoolCarryTheStandardPragmas(t *testing.T) {
	// Other tests switch fsync off for speed; this one needs the production value.
	prev := synchronousPragma
	SetSynchronousForTests("")
	t.Cleanup(func() { SetSynchronousForTests(prev) })
	w, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	w.SeedLiveSizeForTest(t, 20, 100, 5)
	rd, err := OpenReadPool(w.Path(), 3)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()

	check := func(name string, s *Store, wantQueryOnly bool, wantJournal string) {
		t.Helper()
		var cache, temp, qo int
		var mmap int64
		var journal string
		for q, dst := range map[string]any{
			"PRAGMA cache_size": &cache, "PRAGMA temp_store": &temp, "PRAGMA mmap_size": &mmap,
			"PRAGMA query_only": &qo, "PRAGMA journal_mode": &journal,
		} {
			if err := s.sql.QueryRowContext(context.Background(), q).Scan(dst); err != nil {
				t.Fatal(err)
			}
		}
		if cache != -65536 || temp != 2 || mmap != 256<<20 || (qo == 1) != wantQueryOnly || journal != wantJournal {
			t.Fatalf("%s: cache=%d temp_store=%d mmap=%d query_only=%d journal=%s", name, cache, temp, mmap, qo, journal)
		}
	}
	check("writer", w, false, "wal")
	check("read pool", rd, true, "wal")
	var sync, fk int
	if err := w.sql.QueryRowContext(context.Background(), "PRAGMA synchronous").Scan(&sync); err != nil || sync != 1 {
		t.Fatalf("writer synchronous = %d, %v; want NORMAL (1)", sync, err)
	}
	if err := w.sql.QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("writer foreign_keys = %d, %v", fk, err)
	}
	if rd.sql.Stats().MaxOpenConnections != 3 {
		t.Fatalf("read pool size = %d", rd.sql.Stats().MaxOpenConnections)
	}
	if err := rd.UpsertEntity(Entity{Repo: "o/r", EntityType: "pr", EntityID: "x", Facts: "{}", AsOf: "x"}); err == nil {
		t.Fatal("write through the read pool succeeded")
	}
	// An open write transaction on the writer does not block a read on the pool.
	tx, err := w.sql.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(context.Background(), `UPDATE entity SET stale = 1`); err != nil {
		t.Fatal(err)
	}
	if n, err := rd.CountEntities(context.Background()); err != nil || n != 20 {
		t.Fatalf("read pool during a writer transaction: %d, %v", n, err)
	}
}
