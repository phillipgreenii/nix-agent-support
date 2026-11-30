//go:build linux

package btime

import "golang.org/x/sys/unix"

// NS reads the birth time of path (not following a final symlink) with
// statx; it is 0 on error or where the file system does not report one.
func NS(path string) int64 {
	var stx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &stx); err != nil {
		return 0
	}
	if stx.Mask&unix.STATX_BTIME == 0 {
		return 0
	}
	return stx.Btime.Sec*1e9 + int64(stx.Btime.Nsec)
}
