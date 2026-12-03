package main

import (
	"errors"
	"os"
	"testing"
)

// requireRealToolsEnv names the switch that turns a missing real tool from a
// silent skip into a failure. The nix gates that provide the tools set it, so
// a gate that lost a tool cannot pass by skipping the tests that need it.
const requireRealToolsEnv = "PB_REQUIRE_REAL_TOOLS"

// toolReporter is the part of testing.TB the tool check needs, so the check
// itself can be tested against a recorder.
type toolReporter interface {
	Helper()
	Skipf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// needTools skips the test when a named tool is not on PATH, or fails it when
// required is true.
func needTools(t toolReporter, required bool, look func(string) (string, error), names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := look(n); err != nil {
			if required {
				t.Fatalf("%s not on PATH and %s=1: a missing real tool fails the gate", n, requireRealToolsEnv)
				return
			}
			t.Skipf("%s not on PATH", n)
		}
	}
}

func realToolsRequired() bool { return os.Getenv(requireRealToolsEnv) == "1" }

type toolRecorder struct {
	skipped, failed string
}

func (r *toolRecorder) Helper()                   {}
func (r *toolRecorder) Skipf(f string, a ...any)  { r.skipped = f }
func (r *toolRecorder) Fatalf(f string, a ...any) { r.failed = f }
func lookOnly(have ...string) func(string) (string, error) {
	return func(n string) (string, error) {
		for _, h := range have {
			if h == n {
				return "/bin/" + n, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestNeedTools_missingToolSkipsUnlessRequired(t *testing.T) {
	var r toolRecorder
	needTools(&r, false, lookOnly("git"), "git", "wtdone")
	if r.skipped == "" || r.failed != "" {
		t.Errorf("optional: skipped=%q failed=%q, want a skip", r.skipped, r.failed)
	}
	r = toolRecorder{}
	needTools(&r, true, lookOnly("git"), "git", "wtdone")
	if r.failed == "" || r.skipped != "" {
		t.Errorf("required: skipped=%q failed=%q, want a failure", r.skipped, r.failed)
	}
	r = toolRecorder{}
	needTools(&r, true, lookOnly("git", "wtdone"), "git", "wtdone")
	if r.failed != "" || r.skipped != "" {
		t.Errorf("all present: skipped=%q failed=%q, want neither", r.skipped, r.failed)
	}
}

func TestRealToolsRequired_readsTheSwitch(t *testing.T) {
	t.Setenv(requireRealToolsEnv, "1")
	if !realToolsRequired() {
		t.Error("PB_REQUIRE_REAL_TOOLS=1 not honoured")
	}
	t.Setenv(requireRealToolsEnv, "")
	if realToolsRequired() {
		t.Error("an empty PB_REQUIRE_REAL_TOOLS must not require tools")
	}
}
