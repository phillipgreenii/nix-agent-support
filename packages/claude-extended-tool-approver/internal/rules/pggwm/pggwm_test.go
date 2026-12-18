package pggwm

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

func TestReadOnlySurface(t *testing.T) {
	cases := map[string]bool{
		"pg-gwm list":                                           true,
		"pg-gwm list --include-unmanaged":                       true,
		"pg-gwm list --format=json":                             true,
		"pg-gwm list --format json":                             true,
		"pg-gwm config check":                                   true,
		"pg-gwm info --name x":                                  true,
		"pg-gwm preserved list":                                 true,
		"pg-gwm reap --dry-run":                                 true,
		"pg-gwm reap --dry-run --all-repos":                     true,
		"pg-gwm version":                                        true,
		"pg-gwm completion zsh":                                 true,
		"pg-gwm reap":                                           false,
		"pg-gwm reap --all-repos":                               false,
		"pg-gwm reap --dry-run=false":                           false,
		"pg-gwm preserved prune":                                false,
		"pg-gwm preserved":                                      false,
		"pg-gwm serve":                                          false,
		"pg-gwm lease --name x":                                 false,
		"pg-gwm lease --name tc-1 -b drain/tc-1 --print=path":   true,
		"pg-gwm lease -b drain/tc-1 --name tc-1 --print path":   true,
		"pg-gwm lease --name x -b y":                            false,
		"pg-gwm lease --name x -b y --print=json":               false,
		"pg-gwm lease --name x -b y --print=path --repo /etc":   false,
		"pg-gwm lease --name x -b y --print=path --detach main": false,
		"pg-gwm lease --name x -b y --print=path --name z":      false,
		"pg-gwm lease --name x -b -y --print=path":              false,
		"pg-gwm lease --name $X -b y --print=path":              false,
		"pg-gwm list --repo /etc":                               false,
		"pg-gwm config check --config /etc/x":                   false,
		"pg-gwm list extra":                                     false,
		"pg-gwm list --bogus":                                   false,
		"pg-gwm list --format $X":                               false,
		"pg-gwm list > out":                                     false,
		"pg-gwm":                                                false,
	}
	for cmd, want := range cases {
		ti, _ := json.Marshal(map[string]string{"command": cmd})
		res, err := New().Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti})
		got := err == nil && res.Decision == hookio.Approve
		if got != want {
			t.Errorf("%q approve = %v, want %v", cmd, got, want)
		}
	}
}

// TestLeaseHelpAndRepo pins the two lease forms a drain session runs beyond the
// bare lease shape: `lease --help` and `lease ... --repo <abs>`. --repo is
// approved only with a path evaluator that can write the path (the schema
// path-checks it like git -C); the rule built without one abstains.
func TestLeaseHelpAndRepo(t *testing.T) {
	repo := t.TempDir()
	pe := patheval.New(repo)
	lease := "pg-gwm lease --name drain/x -b drain/x --print=path"
	cases := []struct {
		cmd    string
		withPE bool
		want   bool
	}{
		{"pg-gwm lease --help", false, true},
		{"pg-gwm lease -h", false, true},
		{"pg-gwm lease --help extra", false, false},
		{"pg-gwm lease --help --name x", false, false},
		{lease + " --repo " + repo, true, true},
		{"pg-gwm lease --repo " + repo + " --name drain/x -b drain/x --print=path", true, true},
		{lease + " --repo=" + repo, true, true},
		{lease + " --repo " + repo, false, false},
		{lease + " --repo /etc", true, false},
		{lease + " --repo " + repo + "/../../etc", true, false},
		{lease + " --repo relative/path", true, false},
		{lease + " --repo $R", true, false},
		{lease + " --repo " + repo + " --repo " + repo, true, false},
		{"pg-gwm lease --name x -b y --repo " + repo, true, false},
	}
	for _, c := range cases {
		rule := New()
		if c.withPE {
			rule = NewWithPaths(pe)
		}
		ti, _ := json.Marshal(map[string]string{"command": c.cmd})
		res, err := rule.Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti})
		if got := err == nil && res.Decision == hookio.Approve; got != c.want {
			t.Errorf("%q (pe=%v) approve = %v, want %v", c.cmd, c.withPE, got, c.want)
		}
	}
}
