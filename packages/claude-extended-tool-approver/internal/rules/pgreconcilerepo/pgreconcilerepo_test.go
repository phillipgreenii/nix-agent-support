package pgreconcilerepo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

func TestSurface(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	bare := t.TempDir()
	pe := patheval.New(root)
	cases := []struct {
		cmd  string
		cwd  string
		want bool
	}{
		{"pg-reconcile-repo " + root, root, true},
		{"pg-reconcile-repo --help", root, true},
		{"pg-reconcile-repo -h", bare, true},
		{"bgrun reconcile-base -- pg-reconcile-repo " + root, root, true},
		{"cd " + root + " && bgrun reconcile-base -- pg-reconcile-repo " + root, root, true},
		// the tool runs the repo's own gate: the working directory must be trusted
		{"pg-reconcile-repo " + root, bare, false},
		{"pg-reconcile-repo " + root, "", false},
		// flags that run arbitrary commands or skip the gate stay unapproved
		{"pg-reconcile-repo --check-cmd true " + root, root, false},
		{"pg-reconcile-repo --no-check " + root, root, false},
		{"pg-reconcile-repo " + root + " --no-check", root, false},
		{"bgrun r -- pg-reconcile-repo --no-check " + root, root, false},
		{"pg-reconcile-repo --help " + root, root, false},
		// operand shape
		{"pg-reconcile-repo /home/nobody/x", root, false},
		{"pg-reconcile-repo rel", root, false},
		{"pg-reconcile-repo .", root, false},
		{"pg-reconcile-repo $R", root, false},
		{"pg-reconcile-repo " + root + " extra", root, false},
		{"pg-reconcile-repo", root, false},
		{"pg-reconcile-repo " + root + " > out", root, false},
		{"pg-reconcile-repo $(echo " + root + ")", root, false},
		{"/usr/bin/pg-reconcile-repo " + root, root, false},
		{"other-tool " + root, root, false},
	}
	for _, c := range cases {
		ti, _ := json.Marshal(map[string]string{"command": c.cmd})
		res, err := New(pe).Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti, CWD: c.cwd})
		got := err == nil && res.Decision == hookio.Approve
		if got != c.want {
			t.Errorf("%q (cwd %s) approve = %v, want %v", c.cmd, c.cwd, got, c.want)
		}
	}
}
