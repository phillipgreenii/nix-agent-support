//go:build linux

package serve

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/btime"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/watcher"
)

// On Linux the watcher and the copier must agree on a file's identity,
// birth time included: the daemon builds the sweep's identities from watcher
// FileInfo and compares them with what the copier stored.

// sweptInfo is the watcher's own view of every file under the env's Claude
// directory, from a real sweep of a watcher that is not the daemon's.
func sweptInfo(t *testing.T, e *env) map[string]watcher.FileInfo {
	t.Helper()
	var got []watcher.FileInfo
	w, err := watcher.New(watcher.Config{
		Roots:         []string{e.claude},
		Sink:          func(watcher.Event) {},
		OnSweep:       func(files []watcher.FileInfo) { got = append([]watcher.FileInfo(nil), files...) },
		DisableEvents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Rescan(); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]watcher.FileInfo, len(got))
	for _, fi := range got {
		out[fi.Path] = fi
	}
	return out
}

func storedFile(t *testing.T, d *Daemon, path string) store.File {
	t.Helper()
	fs, err := d.st.FilesByCurrentPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 {
		t.Fatalf("%d stored files hold %s, want 1", len(fs), path)
	}
	return fs[0]
}

func birthOf(fi watcher.FileInfo) int64 {
	if fi.Birth.IsZero() {
		return 0
	}
	return fi.Birth.UnixNano()
}

func TestLinuxWatcherBirthEqualsCopierIdentityBirth(t *testing.T) {
	e := newEnv(t, false)
	p := e.transcript("a.jsonl", "{\"type\":\"user\"}\n", time.Now().Add(-time.Hour))
	d := e.open(t)
	defer func() { _ = d.Close() }()
	rescan(t, d)

	fi, ok := sweptInfo(t, e)[p]
	if !ok {
		t.Fatalf("the watcher's sweep did not report %s", p)
	}
	got, want := birthOf(fi), storedFile(t, d, p).Birth
	if got != want {
		t.Fatalf("watcher birth = %d, copier identity birth = %d; want equal", got, want)
	}
	ns := btime.NS(p)
	if ns == 0 {
		t.Logf("the file system of %s reports no birth time; only equality was checked", p)
		return
	}
	if got != ns {
		t.Fatalf("watcher birth = %d, statx birth = %d; want the watcher to carry the file system's birth time", got, ns)
	}
}

func TestLinuxSweepOverARecordedTreeShowsEveryFilePresent(t *testing.T) {
	e := newEnv(t, false)
	old := time.Now().Add(-time.Hour)
	names := []string{"a.jsonl", "b.jsonl", "c.jsonl", "d.jsonl"}
	for _, n := range names {
		e.transcript(n, "{\"type\":\"user\"}\n", old)
	}
	d := e.open(t)
	defer func() { _ = d.Close() }()
	rescan(t, d)

	var files []watcher.FileInfo
	for _, fi := range sweptInfo(t, e) {
		files = append(files, fi)
	}
	found, walked := walkIdentities(files)
	st, err := d.cp.SweepMissingWalk(found, walked)
	if err != nil {
		t.Fatal(err)
	}
	if st.Present != len(names) || st.LstatFallbacks != 0 {
		t.Fatalf("sweep stats %+v; want Present=%d and LstatFallbacks=0", st, len(names))
	}
}

func TestLinuxFileRenamedBeforeItsNewPathIsIngestedIsNotTombstoned(t *testing.T) {
	e := newEnv(t, false)
	p := e.transcript("a.jsonl", "{\"type\":\"user\"}\n", time.Now().Add(-time.Hour))
	d := e.open(t)
	defer func() { _ = d.Close() }()
	rescan(t, d)
	f := storedFile(t, d, p)

	np := filepath.Join(filepath.Dir(p), "b.jsonl")
	if err := os.Rename(p, np); err != nil {
		t.Fatal(err)
	}
	// The sweep's onSweep hook judges the old path before the event that
	// ingests the new one.
	rescan(t, d)
	if ts, err := d.st.Tombstones(f.ID); err != nil || len(ts) != 0 {
		t.Fatalf("tombstones of the renamed file = %v (err %v), want none", ts, err)
	}
	if got := storedFile(t, d, np); got.ID != f.ID || got.State == "deleted" {
		t.Fatalf("new path holds file %d (state %s), want file %d not deleted", got.ID, got.State, f.ID)
	}
}

func TestLinuxSeenRowWrittenFromWatcherInfoSurvivesSeenLoad(t *testing.T) {
	e := newEnv(t, false)
	p := e.transcript("a.jsonl", "{\"type\":\"user\"}\n", time.Now().Add(-time.Hour))
	d := e.open(t)
	defer func() { _ = d.Close() }()
	rescan(t, d)
	rescan(t, d) // caught up: the seen row is written from the walk's info
	d.seenDB.flush()

	rows, err := d.st.SeenLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Path == p {
			if want := storedFile(t, d, p).Birth; r.BirthNS != want {
				t.Fatalf("seen row birth = %d, stored birth = %d", r.BirthNS, want)
			}
			return
		}
	}
	t.Fatalf("SeenLoad returned no row for %s (rows: %+v)", p, rows)
}
