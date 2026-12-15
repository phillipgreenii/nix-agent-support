//go:build integration

// Hook-mode test for `pre-land-eval`: it execs the COMPILED hook binary with a
// real PreToolUse payload, so it pins the verdict of the live rule chain and not
// only the effect-engine corpus. The cmddesc schema alone left the form
// abstaining live, which denied it to a dontAsk lander.

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHook_PreLandEval(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		command string
		approve bool
	}{
		{"pre-land-eval " + cwd + " main", true},
		{"pre-land-eval --no-ifd " + cwd + " main", true},
		{"bgrun pl -- pre-land-eval " + cwd + " main", true},
		{"cd " + cwd + " && bgrun pl -- pre-land-eval " + cwd + " drain/x", true},
		{"pre-land-eval --other " + cwd + " main", false},
		{"pre-land-eval " + cwd + " main extra", false},
		{"pre-land-eval /home/nobody/elsewhere main", false},
		{"pre-land-eval $REPO main", false},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			run := runPreToolUse(t, bashPayload(cwd, "dontAsk", tc.command))
			got := run.decision() == "allow"
			if got != tc.approve {
				t.Errorf("decision = %q (%s), want approve=%v\nstdout: %s", run.decision(), run.reason(), tc.approve, run.stdout)
			}
		})
	}
}
