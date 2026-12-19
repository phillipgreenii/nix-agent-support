//go:build contract || integration

package dtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
// performance assertion. It covers a whole test (its bd init and every bd call),
// and a real bd inside the nix build sandbox, run beside other builds, needs
// minutes for the longest tests.
const RealBDDeadline = 10 * time.Minute

// newRealBDStore returns a context and a runner rooted at a fresh private
// embedded bd store, whose identity is actor. The test is skipped when bd is not
// on PATH and fails when the store is not the private embedded one.
func newRealBDStore(t *testing.T, actor string) (context.Context, *beads.CLIRunner) {
	t.Helper()
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd not on PATH")
	}
	dir := t.TempDir()
	r := &beads.CLIRunner{Dir: dir, Env: HermeticBDEnv(), Actor: actor}
	ctx, cancel := context.WithTimeout(context.Background(), RealBDDeadline)
	t.Cleanup(cancel)
	if out, err := r.Run(ctx, "init", "--prefix", "sx", "--non-interactive", "-q", "--skip-agents", "--skip-hooks"); err != nil {
		t.Fatalf("bd init: %v\n%s", err, out)
	}
	meta, err := os.ReadFile(filepath.Join(dir, ".beads", "metadata.json"))
	if err != nil {
		t.Fatalf("read bd metadata: %v", err)
	}
	if !strings.Contains(string(meta), `"dolt_mode": "embedded"`) {
		t.Fatalf("bd init did not produce a private embedded store, refusing to continue:\n%s", meta)
	}
	return ctx, r
}
