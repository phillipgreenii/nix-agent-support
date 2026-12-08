package settle

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// The store-only Newest adapter (the doctor's) answers with the original's
// mtime, and with the recorder's last-seen time once the original is gone,
// reading only through the store and the copier (no run-lock cache).
func TestStoreQuietFactsNewest(t *testing.T) {
	e := newEnv(t, false)
	e.seed(2, 48*time.Hour)
	id := e.fileID()
	f, err := e.st.File(id)
	if err != nil {
		t.Fatal(err)
	}
	mtime := func(p string) (time.Time, error) {
		fi, err := os.Lstat(p)
		if err != nil {
			return time.Time{}, err
		}
		return fi.ModTime(), nil
	}
	q := NewStoreQuietFacts(e.st, e.cp, mtime)
	rows := []FileRow{fileRowOf(f, nil)}

	want := e.clk.Now().Add(-48 * time.Hour)
	if got := q.Newest(context.Background(), rows); !got.Equal(want) {
		t.Fatalf("Newest with the original present = %v, want its mtime %v", got, want)
	}

	if err := os.Remove(e.path(e.transcript())); err != nil {
		t.Fatal(err)
	}
	got := q.Newest(context.Background(), rows)
	if got.IsZero() || got.Before(time.Unix(0, f.FirstSeen)) {
		t.Fatalf("Newest without the original = %v, want at least first seen %v", got, time.Unix(0, f.FirstSeen))
	}
}

func lstatMtime(p string) (time.Time, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), nil
}

// staleDevice re-stamps the file's row with another device number and the same
// inode and birth time, the shape of a duplicate row left by an earlier reboot.
func (e *env) staleDevice(id int64) store.File {
	e.t.Helper()
	f, err := e.st.File(id)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.Commit(&store.Rec{T: store.TIdent, At: e.clk.Now().UnixNano(), File: id, Dev: f.Dev + 1, Ino: f.Ino, Birth: f.Birth}); err != nil {
		e.t.Fatal(err)
	}
	f, err = e.st.File(id)
	if err != nil || f.Dev == 0 {
		e.t.Fatalf("re-stamp: %v %+v", err, f)
	}
	return f
}

// A row whose device number is stale but whose path still holds the same inode
// and birth time answers with the original's own mtime, not the recorder's
// (re-copy) time, so a long-quiet session stays eligible.
func TestQuietNewestStaleDeviceUsesOriginalMtime(t *testing.T) {
	e := newEnv(t, false)
	e.seed(2, 40*24*time.Hour)
	f := e.staleDevice(e.fileID())
	e.clk.Advance(time.Hour) // a later re-copy or sweep moves the recorder's clock on
	q := NewStoreQuietFacts(e.st, e.cp, lstatMtime)
	want := e.clk.Now().Add(-time.Hour - 40*24*time.Hour)
	if got := q.Newest(context.Background(), []FileRow{fileRowOf(f, nil)}); !got.Equal(want) {
		t.Fatalf("Newest = %v, want original mtime %v", got, want)
	}
}

// The same stale-device row whose original was rewritten recently stays young.
func TestQuietNewestStaleDeviceRecentWriteStaysYoung(t *testing.T) {
	e := newEnv(t, false)
	e.seed(2, 40*24*time.Hour)
	f := e.staleDevice(e.fileID())
	recent := e.clk.Now().Add(-time.Minute)
	if err := os.Chtimes(e.path(e.transcript()), recent, recent); err != nil {
		t.Fatal(err)
	}
	q := NewStoreQuietFacts(e.st, e.cp, lstatMtime)
	if got := q.Newest(context.Background(), []FileRow{fileRowOf(f, nil)}); !got.Equal(recent) {
		t.Fatalf("Newest = %v, want %v", got, recent)
	}
}

// A different inode at the path is not the file: the recorder-time fallback
// applies, never the other file's mtime.
func TestQuietNewestOtherInodeFallsBackToRecorderTime(t *testing.T) {
	e := newEnv(t, false)
	e.seed(2, 40*24*time.Hour)
	f := e.staleDevice(e.fileID())
	p := e.path(e.transcript())
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := e.clk.Now().Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	q := NewStoreQuietFacts(e.st, e.cp, lstatMtime)
	got := q.Newest(context.Background(), []FileRow{fileRowOf(f, nil)})
	if got.Before(time.Unix(0, f.FirstSeen)) {
		t.Fatalf("Newest = %v, want the recorder fallback (at least first seen %v)", got, time.Unix(0, f.FirstSeen))
	}
}

// Rows the recorder marked deleted that share the live row's inode and birth
// time (duplicates left by a device change), plus a snapshot row, must not drag
// the quiet age to the recorder's deletion time: the original's mtime wins. A
// deleted row with another inode still counts.
func TestQuietNewestIgnoresDeletedDuplicateOfResolvedRow(t *testing.T) {
	e := newEnv(t, false)
	e.seed(2, 40*24*time.Hour)
	good, err := e.st.File(e.fileID())
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	recent := e.clk.Now().UnixNano()
	dupA, dupB, snap, other := good, good, good, good
	dupA.ID, dupA.State, dupA.FirstSeen = good.ID+1000, "deleted", recent
	dupB.ID, dupB.State, dupB.FirstSeen, dupB.Dev = good.ID+1001, "deleted", recent, good.Dev+1
	snap.ID, snap.Mode, snap.Ino, snap.Birth, snap.FirstSeen = good.ID+1002, "snapshot", good.Ino+7, good.Birth+7, recent
	other.ID, other.State, other.Ino, other.FirstSeen = good.ID+1003, "deleted", good.Ino+9, recent
	rows := map[int64]store.File{}
	for _, f := range []store.File{good, dupA, dupB, snap, other} {
		rows[f.ID] = f
	}
	lookup := func(id int64) (store.File, bool) { f, ok := rows[id]; return f, ok }
	seen := func() map[int64]int64 { return map[int64]int64{} }
	q := NewRunLockQuietFacts(e.st, e.cp, lstatMtime, seen, lookup)
	want := e.clk.Now().Add(-time.Hour - 40*24*time.Hour)
	fr := func(fs ...store.File) []FileRow {
		var out []FileRow
		for _, f := range fs {
			out = append(out, fileRowOf(f, nil))
		}
		return out
	}
	if got := q.Newest(context.Background(), fr(dupA, dupB, good, snap)); !got.Equal(want) {
		t.Fatalf("Newest = %v, want original mtime %v", got, want)
	}
	// A deleted row with a different inode is not a duplicate: it still counts.
	if got := q.Newest(context.Background(), fr(good, other)); !got.Equal(time.Unix(0, recent)) {
		t.Fatalf("Newest with a deleted other-inode row = %v, want %v", got, time.Unix(0, recent))
	}
}

// A superseded duplicate row (live, but its inode no longer matches the path)
// beside a row that has its original must not drag the quiet age to the
// recorder's own time: the original's mtime wins.
func TestQuietNewestIgnoresSupersededDuplicateRow(t *testing.T) {
	e := newEnv(t, false)
	e.seed(2, 40*24*time.Hour)
	good, err := e.st.File(e.fileID())
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	const other = "projects/example-project/other.jsonl"
	e.write(other, line(1), e.clk.Now().Add(-40*24*time.Hour), false)
	e.ingest(other)
	fl, err := e.st.FilesByCurrentPath(e.path(other))
	if err != nil || len(fl) == 0 {
		t.Fatalf("no second row: %v", err)
	}
	dup := fl[0]
	if err := e.st.Commit(&store.Rec{T: store.TIdent, At: e.clk.Now().UnixNano(), File: dup.ID, Dev: dup.Dev, Ino: dup.Ino + 1, Birth: dup.Birth}); err != nil {
		t.Fatal(err)
	}
	dup, err = e.st.File(dup.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	q := NewStoreQuietFacts(e.st, e.cp, lstatMtime)
	want := e.clk.Now().Add(-2*time.Hour - 40*24*time.Hour)
	got := q.Newest(context.Background(), []FileRow{fileRowOf(dup, nil), fileRowOf(good, nil)})
	if !got.Equal(want) {
		t.Fatalf("Newest = %v, want original mtime %v", got, want)
	}
}
