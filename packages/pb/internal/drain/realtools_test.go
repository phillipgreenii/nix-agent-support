package drain

import (
	"os"
	"os/exec"
	"testing"
)

// requireRealTools skips the test when a named real tool is not on PATH, and
// fails it when PB_REQUIRE_REAL_TOOLS=1. The nix gates that provide the tools
// set the switch, so a gate that lost a tool cannot pass by skipping the tests
// that need it. (The cmd/pb package carries its own tested copy: a test-only
// helper cannot be imported across packages.)
func requireRealTools(t testing.TB, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := exec.LookPath(n); err != nil {
			if os.Getenv("PB_REQUIRE_REAL_TOOLS") == "1" {
				t.Fatalf("%s not on PATH and PB_REQUIRE_REAL_TOOLS=1: a missing real tool fails the gate", n)
			}
			t.Skipf("%s not on PATH", n)
		}
	}
}
