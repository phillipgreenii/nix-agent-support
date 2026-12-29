package effectpolicy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestCopyIntoClaudeDirectoryIsNotApproved: a cp/mv/install whose destination
// is the .claude directory lands under a file name the effect does not carry,
// and the directory holds protected entries (settings.json, hooks/, ...), so
// it must not be approved even though writing the same file directly is
// rejected. A copy into an ordinary subdirectory stays approved.
func TestCopyIntoClaudeDirectoryIsNotApproved(t *testing.T) {
	root, _ := fixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".claude", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A linked worktree: a `.git` FILE and its own .claude directory.
	wt := filepath.Join(root, ".worktrees", "wt")
	if err := os.MkdirAll(filepath.Join(wt, ".claude", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(root, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := cmddesc.DefaultRegistry()

	run := func(cwd, cmd string) evalcontract.Response {
		return Evaluate(evalcontract.Request{Command: cmd, CWD: cwd, ProjectRoot: cwd}, reg, DefaultPolicies(), DefaultGraphPolicies())
	}

	for _, cwd := range []string{root, wt} {
		for _, d := range []string{".claude", ".claude/"} {
			for _, form := range []string{
				"cp /tmp/settings.json " + d,
				"cp -r /tmp/evil " + d,
				"cp -t " + d + " /tmp/settings.json",
				"mv /tmp/settings.json " + d,
				"install /tmp/settings.json " + d,
			} {
				resp := run(cwd, form)
				if resp.Decision == evalcontract.Approve {
					t.Errorf("cwd=%s %q: approved (reason: %s), want not approved", cwd, form, resp.Reason)
				}
			}
		}
		// Approving control: an ordinary subdirectory of .claude.
		if resp := run(cwd, "cp notes.md .claude/tmp/"); resp.Decision != evalcontract.Approve {
			t.Logf("cwd=%s control cp notes.md .claude/tmp/: %s (%s)", cwd, resp.Decision, resp.Reason)
		}
	}
	if resp := run(root, "cp notes.md .claude/tmp/"); resp.Decision != evalcontract.Approve {
		t.Errorf("control cp notes.md .claude/tmp/ = %s (%s), want approve", resp.Decision, resp.Reason)
	}
}
