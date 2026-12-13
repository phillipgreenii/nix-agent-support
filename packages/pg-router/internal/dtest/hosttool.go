package dtest

import (
	"os/exec"
	"testing"
)

// ToolPath resolves a host tool to an absolute path. A command payload runs
// with a fixed minimal PATH that a host (a Nix-managed Linux one, for example)
// need not provide the tools on, so a test payload calls them by absolute path.
// The test is skipped when the host lacks the tool.
func ToolPath(t testing.TB, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not found on the host PATH: %v", name, err)
	}
	return p
}
