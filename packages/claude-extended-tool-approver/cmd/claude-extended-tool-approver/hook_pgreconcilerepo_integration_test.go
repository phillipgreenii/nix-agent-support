//go:build integration

// Hook-mode test for `pg-reconcile-repo`: it execs the COMPILED hook binary with a
// real PreToolUse payload, so it pins the verdict of the live rule chain and not
// only the effect-engine corpus. The cmddesc schema alone once left the path form
// abstaining live, which denied it to a dontAsk session.

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHook_PgReconcileRepo(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		command string
		approve bool
	}{
		{"pg-reconcile-repo " + cwd, true},
		{"bgrun reconcile-base -- pg-reconcile-repo " + cwd, true},
		{"cd " + cwd + " && bgrun reconcile-base -- pg-reconcile-repo " + cwd, true},
		{"pg-reconcile-repo --check-cmd true " + cwd, false},
		{"pg-reconcile-repo --no-check " + cwd, false},
		{"pg-reconcile-repo /home/nobody/elsewhere", false},
		{"pg-reconcile-repo $REPO", false},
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
