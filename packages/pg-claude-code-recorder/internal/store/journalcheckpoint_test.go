package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openTailCounting opens dir and reports whether Open decoded only the tail.
func openTailCounting(t *testing.T, dir string) (*Store, bool) {
	t.Helper()
	before := journalTailOpens.Load()
	s := open(t, dir)
	return s, journalTailOpens.Load() > before
}

func checkpointDir(t *testing.T) (string, int64, string) {
	t.Helper()
	dir := t.TempDir()
	s := open(t, dir)
	id := seed(t, s)
	want, _ := s.Dump()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, JournalCheckpointName)); err != nil {
		t.Fatalf("no checkpoint after a clean close: %v", err)
	}
	return dir, id, want
}

func TestOpenReadsOnlyTailWhenCheckpointMatches(t *testing.T) {
	dir, id, want := checkpointDir(t)
	s, fast := openTailCounting(t, dir)
	if !fast {
		t.Fatal("a matching checkpoint did not shorten the journal read")
	}
	if got, _ := s.Dump(); got != want {
		t.Fatalf("dump changed:\n%s\n---\n%s", got, want)
	}
	if s.NewFileID() <= id {
		t.Fatal("file id reused")
	}
	if err := s.Commit(&Rec{T: TCommit, At: 20, File: id, Gen: 1, From: 10, To: 25, Size: 25, Tail: 78, TailLen: 15}); err != nil {
		t.Fatal(err)
	}
	want, _ = s.Dump()
	seq := s.LastSeq()
	_ = s.Close()

	s2, fast := openTailCounting(t, dir)
	defer func() { _ = s2.Close() }()
	if !fast {
		t.Fatal("second open did not use the checkpoint")
	}
	if got, _ := s2.Dump(); got != want || s2.LastSeq() != seq {
		t.Fatalf("state lost across checkpointed opens (seq %d want %d)", s2.LastSeq(), seq)
	}
}

func TestOpenReplaysTailPastCheckpointAfterCrash(t *testing.T) {
	dir, id, _ := checkpointDir(t)
	s := open(t, dir)
	// Simulate a crash: the checkpoint is from the first close; records follow it.
	cp, err := os.ReadFile(filepath.Join(dir, JournalCheckpointName))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(&Rec{T: TCommit, At: 20, File: id, Gen: 1, From: 10, To: 25, Size: 25, Tail: 78, TailLen: 15}); err != nil {
		t.Fatal(err)
	}
	want, _ := s.Dump()
	nextSeq := s.nextSeq
	_ = s.Close()
	if err := os.WriteFile(filepath.Join(dir, JournalCheckpointName), cp, 0o600); err != nil {
		t.Fatal(err)
	}
	s2, fast := openTailCounting(t, dir)
	defer func() { _ = s2.Close() }()
	if !fast {
		t.Fatal("stale checkpoint was not used")
	}
	if got, _ := s2.Dump(); got != want || s2.nextSeq != nextSeq {
		t.Fatalf("tail past the checkpoint lost: nextSeq %d want %d", s2.nextSeq, nextSeq)
	}
}

func TestOpenFallsBackWhenCheckpointDisagrees(t *testing.T) {
	cases := map[string]func(t *testing.T, dir string){
		"missing": func(t *testing.T, dir string) { _ = os.Remove(filepath.Join(dir, JournalCheckpointName)) },
		"garbage": func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, JournalCheckpointName), []byte("nope"), 0o600)
		},
		"wrong seq": func(t *testing.T, dir string) {
			writeJournalCheckpoint(dir, journalCheckpoint{LastSeq: 1, MaxFile: 1, Offset: journalSize(t, dir)})
		},
		"offset mid-record": func(t *testing.T, dir string) {
			writeJournalCheckpoint(dir, journalCheckpoint{LastSeq: 5, MaxFile: 1, Offset: journalSize(t, dir) - 3})
		},
		"offset past end": func(t *testing.T, dir string) {
			writeJournalCheckpoint(dir, journalCheckpoint{LastSeq: 5, MaxFile: 1, Offset: journalSize(t, dir) + 100})
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			dir, id, want := checkpointDir(t)
			damage(t, dir)
			before := journalDecodes.Load()
			s, _ := openTailCounting(t, dir)
			defer func() { _ = s.Close() }()
			if journalDecodes.Load() == before {
				t.Fatal("no journal decode on fallback")
			}
			if got, _ := s.Dump(); got != want {
				t.Fatalf("dump after fallback differs:\n%s\n---\n%s", got, want)
			}
			if s.NewFileID() <= id {
				t.Fatal("file id reused after fallback")
			}
		})
	}
}

func TestOpenFallsBackAndRebuildsWhenIndexLostDespiteCheckpoint(t *testing.T) {
	dir, _, _ := checkpointDir(t)
	for _, n := range []string{DBName, DBName + "-wal", DBName + "-shm"} {
		_ = os.Remove(filepath.Join(dir, n))
	}
	s := open(t, dir)
	defer func() { _ = s.Close() }()
	if !s.Rebuilt {
		t.Fatal("index was not rebuilt from the whole journal")
	}
	if got, _ := s.Dump(); !strings.Contains(got, "1|claude-transcript|append") || !strings.Contains(got, "1|1|bytes|first") {
		t.Fatalf("rebuild from checkpointed journal lost records:\n%s", got)
	}
}

func TestOpenTornTailWithCheckpointIsCutAndTailOnly(t *testing.T) {
	dir, id, _ := checkpointDir(t)
	good := journalSize(t, dir)
	f, err := os.OpenFile(filepath.Join(dir, JournalName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"seq":99,"t":"co`)
	_ = f.Close()
	s, fast := openTailCounting(t, dir)
	defer func() { _ = s.Close() }()
	if !fast || s.TornBytes == 0 {
		t.Fatalf("fast %v torn %d", fast, s.TornBytes)
	}
	if journalSize(t, dir) != good {
		t.Fatal("torn tail not cut back to the checkpointed prefix")
	}
	if s.NewFileID() <= id {
		t.Fatal("file id reused")
	}
}

func journalSize(t *testing.T, dir string) int64 {
	t.Helper()
	st, err := os.Stat(filepath.Join(dir, JournalName))
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}
