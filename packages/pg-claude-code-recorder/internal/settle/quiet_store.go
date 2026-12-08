package settle

import (
	"context"
	"os"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/copier"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// storeQuiet is the QuietFacts over the store and the copier. It has two
// constructors: the run-lock one (settle) reads the per-tick seen cache, the
// store-only one (doctor) never does and so never needs the run lock.
type storeQuiet struct {
	st    *store.Store
	cp    *copier.Copier
	mtime func(path string) (time.Time, error)
	// seen returns the per-tick cache of the newest recorded change time per
	// file (nil or a nil map when there is none). Only the run-lock adapter has it.
	seen func() map[int64]int64
	// file returns the store row of a file the caller already holds; nil, or
	// a miss, reads the row from the store.
	file func(id int64) (store.File, bool)
}

var _ QuietFacts = (*storeQuiet)(nil)

// NewRunLockQuietFacts returns the QuietFacts whose caller holds the run lock:
// Newest consults seen (the per-tick cache, read at call time) before the store.
func NewRunLockQuietFacts(st *store.Store, cp *copier.Copier, mtime func(string) (time.Time, error), seen func() map[int64]int64, file func(int64) (store.File, bool)) QuietFacts {
	return &storeQuiet{st: st, cp: cp, mtime: mtime, seen: seen, file: file}
}

// NewStoreQuietFacts returns the QuietFacts that reads only through the store
// and takes no run lock (the doctor's).
func NewStoreQuietFacts(st *store.Store, cp *copier.Copier, mtime func(string) (time.Time, error)) QuietFacts {
	return &storeQuiet{st: st, cp: cp, mtime: mtime}
}

// resolve returns the store rows of files, in order; a row that cannot be found
// is skipped.
func (q *storeQuiet) resolve(files []FileRow) []store.File {
	out := make([]store.File, 0, len(files))
	var miss []int64
	got := make(map[int64]store.File, len(files))
	for _, fr := range files {
		if q.file != nil {
			if f, ok := q.file(fr.ID); ok {
				got[fr.ID] = f
				continue
			}
		}
		miss = append(miss, fr.ID)
	}
	if len(miss) > 0 {
		if fs, err := q.st.FilesByIDs(miss); err == nil {
			for _, f := range fs {
				got[f.ID] = f
			}
		}
	}
	for _, fr := range files {
		if f, ok := got[fr.ID]; ok {
			out = append(out, f)
		}
	}
	return out
}

// Newest is the newest of the files' original mtimes, else of the last time the
// recorder saw each file change; the files the cache lacks are read in one read
// transaction.
func (q *storeQuiet) Newest(ctx context.Context, files []FileRow) time.Time {
	var seen map[int64]int64
	if q.seen != nil {
		seen = q.seen()
	}
	var best, fallback time.Time
	var unresolved []store.File
	resolved := false
	type ident struct {
		ino   uint64
		birth int64
	}
	have := map[ident]bool{}
	for _, f := range q.resolve(files) {
		if p := q.cp.QuietOriginalPath(f); p != "" {
			if mt, err := q.mtime(p); err == nil {
				resolved = true
				have[ident{f.Ino, f.Birth}] = true
				if mt.After(best) {
					best = mt
				}
				continue
			}
		}
		unresolved = append(unresolved, f)
	}
	// A live row without its original, in a set where another row has its
	// original, is a superseded duplicate (its path now names another row or
	// another inode): its recorder time says nothing about the session. A row
	// the recorder saw deleted still counts, as does every row when no row
	// has an original. A row of any state that names the same inode and birth
	// time as a row with its original is a duplicate of it (a device change
	// leaves one, and the recorder marks the stale one deleted): its deletion
	// time is the recorder's, not the session's.
	var missing []store.File
	for _, f := range unresolved {
		if resolved && f.State != "deleted" {
			continue
		}
		if f.Ino != 0 && have[ident{f.Ino, f.Birth}] {
			continue
		}
		if v, ok := seen[f.ID]; ok {
			if t := time.Unix(0, max(f.FirstSeen, v)); t.After(fallback) {
				fallback = t
			}
		} else {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		for _, t := range lastSeenBatch(ctx, q.st, missing) {
			if t.After(fallback) {
				fallback = t
			}
		}
	}
	if fallback.After(best) {
		best = fallback
	}
	return best
}

// OriginalSize is the size of the file's original in the Claude directory; ok is
// false when no current path still names the file or it cannot be read.
func (q *storeQuiet) OriginalSize(f FileRow) (int64, bool) {
	rows := q.resolve([]FileRow{f})
	if len(rows) == 0 {
		return 0, false
	}
	p := q.cp.ReadOriginalPath(rows[0])
	if p == "" {
		return 0, false
	}
	fi, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	return fi.Size(), true
}

// TailMatches reports whether the original still holds the copy's tail bytes
// ending at copyOffset; true when there is no original to compare.
func (q *storeQuiet) TailMatches(f FileRow, copyOffset int64) bool {
	rows := q.resolve([]FileRow{f})
	if len(rows) == 0 {
		return true
	}
	p := q.cp.ReadOriginalPath(rows[0])
	if p == "" {
		return true
	}
	g, err := q.st.Generation(f.ID, f.CurGen)
	if err != nil {
		return true
	}
	g.CopyOffset = copyOffset
	return tailMatches(p, g)
}

// lastSeenBatch is the last-seen time of each file, read in one read
// transaction; a read error leaves each file at its FirstSeen.
func lastSeenBatch(ctx context.Context, st *store.Store, fs []store.File) []time.Time {
	ids := make([]int64, len(fs))
	for i, f := range fs {
		ids[i] = f.ID
	}
	var got map[int64]int64
	if err := st.ReadTxCtx(ctx, func(rd *store.Reader) (err error) {
		got, err = rd.LastSeenByFile(ids)
		return err
	}); err != nil {
		got = nil
	}
	out := make([]time.Time, len(fs))
	for i, f := range fs {
		out[i] = time.Unix(0, max(f.FirstSeen, got[f.ID]))
	}
	return out
}
