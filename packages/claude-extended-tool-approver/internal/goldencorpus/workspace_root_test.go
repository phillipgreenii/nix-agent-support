package goldencorpus

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWorkspaceRootFixtureMaterialize pins the host-independence fixture: a row
// recorded under a real workspace checkout names that checkout's path, and the
// grade must come from a throwaway tree, never from whatever the host has at
// that path.
func TestWorkspaceRootFixtureMaterialize(t *testing.T) {
	const ws = "/home/tcadmin/workspace"
	fx := PathStateFixture{
		CWD:             ws + "/homelab/sub",
		WorkspaceRoot:   ws,
		WorkspaceRepos:  []string{ws + "/homelab"},
		LinkedWorktrees: []string{ws + "/homelab/.worktrees/w1"},
	}
	tree, err := fx.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Cleanup()
	if strings.HasPrefix(tree.CWD, ws) {
		t.Fatalf("cwd %q still names the host path", tree.CWD)
	}
	if st, err := os.Stat(tree.CWD); err != nil || !st.IsDir() {
		t.Fatalf("cwd %q is not a directory: %v", tree.CWD, err)
	}
	root := filepath.Dir(filepath.Dir(tree.CWD)) // ws/homelab/sub -> ws
	if _, err := os.Stat(filepath.Join(root, "pn-workspace.toml")); err != nil {
		t.Errorf("workspace marker missing: %v", err)
	}
	head, err := os.ReadFile(filepath.Join(root, "homelab", ".git", "HEAD"))
	if err != nil || string(head) != "ref: refs/heads/main\n" {
		t.Errorf("canonical clone HEAD = %q, %v", head, err)
	}
	if st, err := os.Stat(filepath.Join(root, "homelab", ".worktrees", "w1", ".git")); err != nil || !st.Mode().IsRegular() {
		t.Errorf("linked worktree .git must be a gitdir file: %v", err)
	}
	cmd := tree.Expand("git -C " + ws + "/homelab/.worktrees/w1 status; ls " + ws)
	if strings.Contains(cmd, ws) {
		t.Errorf("expanded command %q still names the host path", cmd)
	}
	if !strings.Contains(cmd, filepath.Join(root, "homelab", ".worktrees", "w1")) {
		t.Errorf("worktree path not mapped in %q", cmd)
	}
	tree.Cleanup()
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("cleanup left %q behind", root)
	}
}

func TestWorkspaceRootFixtureRefusals(t *testing.T) {
	const ws = "/home/tcadmin/workspace"
	for name, fx := range map[string]PathStateFixture{
		"relative root":      {CWD: ws, WorkspaceRoot: "ws"},
		"root slash":         {CWD: ws, WorkspaceRoot: "/"},
		"repo outside root":  {CWD: ws, WorkspaceRoot: ws, WorkspaceRepos: []string{"/elsewhere/r"}},
		"repo is the root":   {CWD: ws, WorkspaceRoot: ws, WorkspaceRepos: []string{ws}},
		"worktree outside":   {CWD: ws, WorkspaceRoot: ws, LinkedWorktrees: []string{"/elsewhere/w"}},
		"with git repo":      {CWD: ws, WorkspaceRoot: ws, GitRepo: true},
		"with markers":       {CWD: ws, WorkspaceRoot: ws, WorkspaceMarkers: []string{"pn-workspace.toml"}},
		"repos without root": {CWD: ws, WorkspaceRepos: []string{ws + "/a"}},
	} {
		if tree, err := fx.MaterializeTree(); err == nil {
			tree.Cleanup()
			t.Errorf("%s: want a refusal, got nil", name)
		}
	}
}

// TestCorpusWorkspaceRootRowsAreHostIndependent: a row that names workspace_root
// must not reach the host's own directory: after materialisation neither its
// cwd nor its command text names the declared root.
func TestCorpusWorkspaceRootRowsAreHostIndependent(t *testing.T) {
	n := 0
	for _, r := range loadCorpus(t) {
		fx := r.CWDPathState
		if fx.WorkspaceRoot == "" {
			continue
		}
		n++
		tree, err := fx.MaterializeTree()
		if err != nil {
			t.Errorf("case %q: %v", r.Case, err)
			continue
		}
		raw, _ := json.Marshal(r.ToolInput.ToolInput)
		if strings.HasPrefix(tree.CWD, fx.WorkspaceRoot) || strings.Contains(tree.Expand(string(raw)), fx.WorkspaceRoot) {
			t.Errorf("case %q: still names the host path %s after materialisation", r.Case, fx.WorkspaceRoot)
		}
		tree.Cleanup()
	}
	if n == 0 {
		t.Fatal("no corpus row carries workspace_root")
	}
}
