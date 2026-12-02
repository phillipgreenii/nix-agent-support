package store

import (
	"context"
	"database/sql"
	"testing"
)

// dropFromIndex removes a file's rows from the index only, the state a commit
// the index refused (before the journal was cut back) left behind.
func dropFromIndex(t *testing.T, s *Store, id int64) {
	t.Helper()
	if err := s.WithWrite("", func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM paths WHERE file_id=?`,
			`DELETE FROM generations WHERE file_id=?`,
			`DELETE FROM files WHERE id=?`,
		} {
			if _, err := tx.ExecContext(context.Background(), q, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReplayWithoutOrphansExplainsAFilePredatingTheUndoFix(t *testing.T) {
	s := open(t, t.TempDir())
	defer func() { _ = s.Close() }()
	keep := seed(t, s)
	orphan := seed(t, s)
	dropFromIndex(t, s, orphan)
	fz, err := s.FreezeJournal()
	if err != nil {
		t.Fatal(err)
	}
	if full, _ := fz.Replay(); full == fz.Live {
		t.Fatal("setup: the full replay equals the index")
	}
	alt, orphans, err := fz.ReplayWithoutOrphans(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(orphans) != 1 || orphans[0] != orphan || orphans[0] == keep {
		t.Fatalf("orphans %v, want [%d]", orphans, orphan)
	}
	if alt != fz.Live {
		t.Fatalf("replay without the orphan differs from the index: %s", DumpDiff(alt, fz.Live))
	}
}

func TestReplayWithoutOrphansIgnoresAFileFromAfterTheUndoFix(t *testing.T) {
	s := open(t, t.TempDir())
	defer func() { _ = s.Close() }()
	id := s.NewFileID()
	if err := s.Commit(&Rec{T: TFile, At: UndoFixAt + 1, File: id, Source: "claude-transcript", Mode: "append", Dev: 1, Ino: 2, Birth: 3}); err != nil {
		t.Fatal(err)
	}
	dropFromIndex(t, s, id)
	fz, err := s.FreezeJournal()
	if err != nil {
		t.Fatal(err)
	}
	if _, orphans, err := fz.ReplayWithoutOrphans(context.Background()); err != nil || len(orphans) != 0 {
		t.Fatalf("a lost write after the fix was accepted as an orphan: %v %v", orphans, err)
	}
}

func TestReplayWithoutOrphansDoesNotHideADifferenceOfAnotherFile(t *testing.T) {
	s := open(t, t.TempDir())
	defer func() { _ = s.Close() }()
	other := seed(t, s)
	orphan := seed(t, s)
	dropFromIndex(t, s, orphan)
	if err := s.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE files SET last_size=last_size+1 WHERE id=?`, other)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	fz, err := s.FreezeJournal()
	if err != nil {
		t.Fatal(err)
	}
	alt, _, err := fz.ReplayWithoutOrphans(context.Background())
	if err != nil || alt == fz.Live {
		t.Fatalf("a difference unrelated to the orphan was hidden: %v", err)
	}
}
