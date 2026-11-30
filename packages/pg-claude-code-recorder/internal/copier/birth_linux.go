//go:build linux

package copier

import (
	"syscall"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/btime"
)

// birthNS reads the birth time through the shared statx reader; it is 0 where
// the file system does not report one.
func birthNS(path string, _ *syscall.Stat_t) int64 { return btime.NS(path) }
