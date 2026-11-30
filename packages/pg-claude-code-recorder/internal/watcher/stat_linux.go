//go:build linux

package watcher

import (
	"io/fs"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// infoFromStat reads the birth time with statx, because plain stat has none on
// Linux. The copier stores the same statx birth time in its identity rows, so
// leaving Birth zero here made every walked file mismatch its stored identity
// on a file system that reports a birth time. Birth stays zero where the file
// system reports none.
func infoFromStat(path string, fi fs.FileInfo) FileInfo {
	out := FileInfo{Path: path, Size: fi.Size(), ModTime: fi.ModTime()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		out.Dev = uint64(st.Dev) //nolint:unconvert // width differs per arch
		out.Ino = uint64(st.Ino) //nolint:unconvert
	}
	var stx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &stx); err == nil && stx.Mask&unix.STATX_BTIME != 0 {
		out.Birth = time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec))
	}
	return out
}
