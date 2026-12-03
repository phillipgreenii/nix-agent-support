//go:build integration

package serve

import (
	"errors"
	"io"
	"os"
)

// copyClone is a ClonePolicy that reports clone mode and "clones" by copying
// bytes, so a test of the clone-mode group commit does not depend on the host
// volume supporting reflinks (ext4 does not).
type copyClone struct{}

func (copyClone) Probe(string, string) (bool, string) { return true, "test clone" }

func (copyClone) Clone(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func (copyClone) PrivateSize(string) (int64, error) { return 0, errors.ErrUnsupported }
