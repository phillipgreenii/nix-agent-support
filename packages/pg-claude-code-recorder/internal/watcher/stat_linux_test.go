//go:build linux

package watcher

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// The walk's Birth must equal the statx birth time the copier stores, or every
// walked file mismatches its stored identity (the sweep then lstat-falls-back
// for each file and never finds an unchanged candidate).
func TestInfoFromStatReportsStatxBirthTime(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	var stx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, p, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &stx); err != nil {
		t.Fatal(err)
	}
	got := infoFromStat(p, fi)
	if stx.Mask&unix.STATX_BTIME == 0 {
		if !got.Birth.IsZero() {
			t.Fatalf("Birth = %v, want zero where the file system reports none", got.Birth)
		}
		return
	}
	if want := stx.Btime.Sec*1e9 + int64(stx.Btime.Nsec); got.Birth.UnixNano() != want {
		t.Fatalf("Birth = %d, want statx btime %d", got.Birth.UnixNano(), want)
	}
}
