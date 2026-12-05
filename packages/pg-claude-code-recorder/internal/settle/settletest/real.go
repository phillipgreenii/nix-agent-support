package settletest

import (
	"context"
	"database/sql"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit/storetpl"
)

// seedAt is the time of every seeded record; seeding is not under test.
const seedAt = int64(1_000_000)

// RealFactory is the Factory of the real store: both ports are the store
// adapters over one store.Store in t.TempDir(), and Log is nil.
func RealFactory(t *testing.T) (World, Seeder) {
	t.Helper()
	dir := t.TempDir()
	storetpl.Prepare(t, dir, store.Options{})
	st, err := store.Open(dir, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	w := World{Book: settle.NewStoreStageBook(st), Files: settle.NewStoreFileDirectory(st)}
	return w, &realSeeder{t: t, st: st, nextOff: map[int64]int64{}, lastSize: map[int64]int64{}}
}

type realSeeder struct {
	t        *testing.T
	st       *store.Store
	nextOff  map[int64]int64 // next record offset per file
	lastSize map[int64]int64
}

func (s *realSeeder) PlaceFile(session string, f settle.FileRow) {
	s.t.Helper()
	ctx := context.Background()
	recs := []*store.Rec{{T: store.TFile, At: seedAt, File: f.ID, Source: f.Source, Mode: f.Mode, Link: f.Link, Size: f.LastSize}}
	for _, p := range f.Paths {
		recs = append(recs, &store.Rec{T: store.TPath, At: seedAt, File: f.ID, Path: p})
	}
	if f.State != "" && f.State != "ok" {
		recs = append(recs, &store.Rec{T: store.TState, At: seedAt, File: f.ID, State: f.State})
	}
	if err := s.st.CommitFullCtx(ctx, recs...); err != nil {
		s.t.Fatal(err)
	}
	s.lastSize[f.ID] = f.LastSize
	// A record row is what places a file in a session; the journal has no
	// record type for it (the parser writes it), so it is inserted directly.
	off := s.nextOff[f.ID]
	s.nextOff[f.ID] = off + 1
	err := s.st.WithWrite("", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sessions(session_id,first_time_ns) VALUES(?,0)`, session); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO records(file_id,gen,off,item,len,source,type,parser_version,session,time_ns,session_ref)
VALUES(?,0,?,0,1,?,'user',1,?,?,(SELECT session_ref FROM sessions WHERE session_id=?))`, f.ID, off, f.Source, session, seedAt, session)
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *realSeeder) PutGeneration(g settle.GenRow) {
	s.t.Helper()
	ctx := context.Background()
	recs := []*store.Rec{{T: store.TGen, At: g.Start.UnixNano(), File: g.File, Gen: g.Gen, Method: g.Method, Reason: g.Reason}}
	if g.CopyOffset > 0 {
		recs = append(recs, &store.Rec{T: store.TCommit, At: seedAt, File: g.File, Gen: g.Gen, To: g.CopyOffset, Tail: g.TailHash, TailLen: g.TailLen, Size: s.lastSize[g.File]})
	}
	if err := s.st.CommitFullCtx(ctx, recs...); err != nil {
		s.t.Fatal(err)
	}
	if g.ParseOffset != 0 {
		err := s.st.WithWrite("", func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE generations SET parse_offset=? WHERE file_id=? AND gen=?`, g.ParseOffset, g.File, g.Gen)
			return err
		})
		if err != nil {
			s.t.Fatal(err)
		}
	}
}
