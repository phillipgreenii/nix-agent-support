package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdruntest"
)

// The shipped bare-command manifest of this binary: every program the code
// runs by bare name, as derived by the scanner, and who supplies it.
const (
	bareModuleRoot = "../.."
	bareMainPkg    = "cmd/pg-rescue-triage"
	bareManifest   = "../../share/bare-commands/pg-rescue-triage.txt"
)

func TestBareCommandsManifest(t *testing.T) {
	cmdruntest.AssertBareCommandsManifest(t, bareModuleRoot, bareMainPkg, bareManifest)
}

// bareRecorder records whether the assertion failed instead of failing the
// surrounding test.
type bareRecorder struct {
	testing.TB
	failed bool
}

func (r *bareRecorder) Helper()               {}
func (r *bareRecorder) Errorf(string, ...any) { r.failed = true }
func (r *bareRecorder) Fatalf(string, ...any) { r.failed = true; runtime.Goexit() }

func assertFails(t *testing.T, manifest string) bool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "m.txt")
	if err := os.WriteFile(path, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &bareRecorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		cmdruntest.AssertBareCommandsManifest(r, bareModuleRoot, bareMainPkg, path)
	}()
	<-done
	return r.failed
}

// TestBareCommandsManifestDetectsDeletedLine is the negative control: the
// shipped manifest passes, and the same manifest with any one entry removed
// is reported as a mismatch.
func TestBareCommandsManifestDetectsDeletedLine(t *testing.T) {
	data, err := os.ReadFile(bareManifest)
	if err != nil {
		t.Fatal(err)
	}
	if assertFails(t, string(data)) {
		t.Fatal("the shipped manifest must pass")
	}
	lines := strings.Split(string(data), "\n")
	entries := 0
	for i, line := range lines {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		entries++
		rest := append(append([]string{}, lines[:i]...), lines[i+1:]...)
		if !assertFails(t, strings.Join(rest, "\n")) {
			t.Errorf("deleting the line %q was not reported", strings.TrimSpace(line))
		}
	}
	if entries == 0 {
		t.Fatal("the manifest has no entries")
	}
}
