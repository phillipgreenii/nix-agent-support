//go:build linux

package watcher

import (
	"io/fs"
	"syscall"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/btime"
)

// infoFromStat reads the birth time with statx, because plain stat has none on
// Linux. The copier stores the same statx birth time in its identity rows (both
// read it through btime.NS), so leaving Birth zero here made every walked file
// mismatch its stored identity on a file system that reports a birth time.
// Birth stays zero where the file system reports none.
func infoFromStat(path string, fi fs.FileInfo) FileInfo {
	out := FileInfo{Path: path, Size: fi.Size(), ModTime: fi.ModTime()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		out.Dev = uint64(st.Dev) //nolint:unconvert // width differs per arch
		out.Ino = uint64(st.Ino) //nolint:unconvert
	}
	if ns := btime.NS(path); ns != 0 {
		out.Birth = time.Unix(0, ns)
	}
	return out
}
