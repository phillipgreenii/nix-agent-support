package pgrouter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func TestDoctorSurface(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	bare := t.TempDir()
	cases := []struct {
		cmd  string
		cwd  string
		want bool
	}{
		{"pg-router doctor", repo, true},
		{"pg-router doctor --clauses", repo, true},
		// doctor executes config-named commands: the cwd must be trusted
		{"pg-router doctor", bare, false},
		{"pg-router doctor", "", false},
		// unmodeled flags and verbs abstain
		{"pg-router doctor --socket /tmp/s", repo, false},
		{"pg-router doctor --token x", repo, false},
		{"pg-router doctor extra", repo, false},
		{"pg-router doctor --clauses --socket /tmp/s", repo, false},
		{"pg-router", repo, false},
		{"pg-router run-query query:x", repo, false},
		{"pg-router doctor > out", repo, false},
		{"pg-router doctor $(id)", repo, false},
		{"/usr/bin/pg-router doctor", repo, false},
	}
	for _, c := range cases {
		ti, _ := json.Marshal(map[string]string{"command": c.cmd})
		res, err := New().Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti, CWD: c.cwd})
		if got := err == nil && res.Decision == hookio.Approve; got != c.want {
			t.Errorf("%q (cwd %s) approve = %v, want %v", c.cmd, c.cwd, got, c.want)
		}
	}
}
