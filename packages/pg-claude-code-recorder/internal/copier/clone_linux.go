//go:build linux

package copier

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// SystemClone is the production ClonePolicy on Linux: FICLONE where the file
// system supports it.
type SystemClone struct{}

// Probe checks the same st_dev and that the state directory's file system
// accepts FICLONE (a throwaway pair of files is cloned there). Without that
// second check a volume with no reflinks (ext4) reported clone mode, every
// per-file clone then fell back to bytes, and the settle stage, which has no
// byte fallback inside clone mode, discarded every settle.
func (SystemClone) Probe(stateDir, claudeDir string) (bool, string) {
	if !sameDevice(stateDir, claudeDir) {
		return false, "different volume"
	}
	if err := probeFICLONE(stateDir); err != nil {
		return false, "FICLONE unsupported: " + err.Error()
	}
	return true, "same volume; FICLONE supported"
}

func probeFICLONE(dir string) error {
	src, err := os.CreateTemp(dir, ".clone-probe-src-*")
	if err != nil {
		return err
	}
	defer func() { _ = src.Close(); _ = os.Remove(src.Name()) }()
	if _, err := src.WriteString("probe"); err != nil {
		return err
	}
	dst, err := os.OpenFile(filepath.Join(dir, filepath.Base(src.Name())+".dst"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close(); _ = os.Remove(dst.Name()) }()
	return unix.IoctlFileClone(int(dst.Fd()), int(src.Fd()))
}

// Clone clones src to dst with FICLONE.
func (SystemClone) Clone(src, dst string) error {
	in, err := os.OpenFile(src, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := unix.IoctlFileClone(int(out.Fd()), int(in.Fd())); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// PrivateSize is not reported on Linux.
func (SystemClone) PrivateSize(string) (int64, error) { return 0, errors.ErrUnsupported }
