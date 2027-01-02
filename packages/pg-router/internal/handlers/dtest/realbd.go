//go:build contract || integration

package dtest

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
)

// Shared setup for the repo's real-bd suites (global rule V-3): a fresh private
// embedded bd store per test, and an environment that cannot reach this
// machine's shared dolt server. The suites that use it sit behind a build tag
// (`contract` for the real-bd contract check, `integration` for the opt-in
// integration suite); this file is built under either so both share one setup.

// RealBDDeadline is a hang guard for real bd runs under heavy host load, not a
// performance assertion. It covers a whole test (its bd calls), and a real bd
// inside the nix build sandbox, run beside other builds, needs minutes for the
// longest tests.
const RealBDDeadline = 10 * time.Minute

// templateInitDeadline bounds the one `bd init` of the template store. It
// is a hang guard like RealBDDeadline; a real init needs 25-115 s on a loaded
// builder.
const templateInitDeadline = 5 * time.Minute

// templateDirEnv names a directory the test processes of one run share, so that
// the packages `go test` runs side by side initialise one store between them.
// The nix check sets it to a directory of that build. Unset, each process
// initialises its own.
const templateDirEnv = "REALBD_TEMPLATE_DIR"

// The embedded bd store costs 25-115 s to initialise on a loaded builder, and
// every test wants a fresh one. So a run initialises ONE template store (real
// `bd init`, real embedded dolt) and every test gets its own private copy of
// that directory: no two tests share a database, so none can come to rely on
// another's data. The template is left for the OS or the build sandbox to
// reclaim.
var (
	templateOnce sync.Once
	templateDir  string
	templateErr  error
)

func realBDTemplate() (string, error) {
	templateOnce.Do(func() {
		shared := os.Getenv(templateDirEnv)
		if shared == "" {
			if shared, templateErr = os.MkdirTemp("", "realbd-template-"); templateErr != nil {
				return
			}
		}
		templateDir, templateErr = ensureTemplate(shared, initStore)
	})
	return templateDir, templateErr
}

// ensureTemplate returns the initialised store under root, running initFn in it
// only when no process has finished doing so. An exclusive file lock makes the
// other processes wait, and a marker written after a successful init keeps a
// half-made store from being used.
func ensureTemplate(root string, initFn func(dir string) error) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	lock, err := os.OpenFile(filepath.Join(root, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer lock.Close() // closing releases the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", fmt.Errorf("lock the template store: %w", err)
	}
	store, done := filepath.Join(root, "store"), filepath.Join(root, "done")
	if _, err := os.Stat(done); err == nil {
		return store, nil
	}
	if err := os.RemoveAll(store); err != nil {
		return "", err
	}
	if err := os.MkdirAll(store, 0o700); err != nil {
		return "", err
	}
	if err := initFn(store); err != nil {
		return "", err
	}
	return store, os.WriteFile(done, nil, 0o600)
}

func initStore(dir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), templateInitDeadline)
	defer cancel()
	r := &beads.CLIRunner{Dir: dir, Env: HermeticBDEnv(), Timeout: templateInitDeadline}
	if out, err := r.Run(ctx, "init", "--prefix", "sx", "--non-interactive", "-q", "--skip-agents", "--skip-hooks"); err != nil {
		return fmt.Errorf("bd init: %w\n%s", err, out)
	}
	return nil
}

// copyTree copies src into dst (which exists), preserving file modes and
// symlinks.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		default:
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm()|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		}
	})
}

// newRealBDStore returns a context and a runner rooted at a fresh private
// embedded bd store, whose identity is actor. The store is a private copy of a
// template initialised once per run (see realBDTemplate). The test is skipped
// when bd is not on PATH and fails when the store is not the private embedded
// one.
func newRealBDStore(t *testing.T, actor string) (context.Context, *beads.CLIRunner) {
	t.Helper()
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd not on PATH")
	}
	tmpl, err := realBDTemplate()
	if err != nil {
		t.Fatalf("initialise the template bd store: %v", err)
	}
	dir := t.TempDir()
	if err := copyTree(tmpl, dir); err != nil {
		t.Fatalf("copy the template bd store: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), RealBDDeadline)
	t.Cleanup(cancel)
	r := &beads.CLIRunner{Dir: dir, Env: HermeticBDEnv(), Actor: actor}
	meta, err := os.ReadFile(filepath.Join(dir, ".beads", "metadata.json"))
	if err != nil {
		t.Fatalf("read bd metadata: %v", err)
	}
	if !strings.Contains(string(meta), `"dolt_mode": "embedded"`) {
		t.Fatalf("bd init did not produce a private embedded store, refusing to continue:\n%s", meta)
	}
	return ctx, r
}
