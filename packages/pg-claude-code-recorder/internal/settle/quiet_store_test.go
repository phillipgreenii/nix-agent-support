package settle

import (
	"context"
	"os"
	"testing"
	"time"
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
