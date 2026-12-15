package prelandeval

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
		{"pre-land-eval " + root + " main", root, true},
		{"pre-land-eval --no-ifd " + root + " drain/x", root, true},
		{"pre-land-eval --help", root, true},
		{"pre-land-eval -h", bare, true},
		{"bgrun pl -- pre-land-eval " + root + " main", root, true},
		{"cd " + root + " && bgrun pl -- pre-land-eval --no-ifd " + root + " main", root, true},
		// evaluating the flake runs its code: the working directory must be trusted
		{"pre-land-eval " + root + " main", bare, false},
		{"pre-land-eval " + root + " main", "", false},
		// other flags, a third positional, misplaced flags
		{"pre-land-eval --other " + root + " main", root, false},
		{"pre-land-eval " + root + " main extra", root, false},
		{"pre-land-eval " + root + " main --no-ifd", root, false},
		{"pre-land-eval " + root + " --no-ifd main", root, false},
		{"pre-land-eval " + root + " -x", root, false},
		{"pre-land-eval --help " + root, root, false},
		// operand shape
		{"pre-land-eval /home/nobody/x main", root, false},
		{"pre-land-eval rel main", root, false},
		{"pre-land-eval . main", root, false},
		{"pre-land-eval $R main", root, false},
		{"pre-land-eval " + root + " $REF", root, false},
		{"pre-land-eval " + root, root, false},
		{"pre-land-eval", root, false},
		{"pre-land-eval " + root + " main > out", root, false},
		{"pre-land-eval " + root + " $(echo main)", root, false},
		{"/usr/bin/pre-land-eval " + root + " main", root, false},
		{"other-tool " + root + " main", root, false},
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
