package claudecodeadapter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestWorktreeCreatedInSameCommandProtectsConfig: a command is judged before it
// runs, so the worktree it creates does not exist yet. The agent-control files
// in it are protected all the same, and so are those of a worktree that is
// already gone.
func TestWorktreeCreatedInSameCommandProtectsConfig(t *testing.T) {
	root := fixture(t)
	const add = "git worktree add .worktrees/n -b n main && "
	for command, want := range map[string]evalcontract.Decision{
		add + "echo x > .worktrees/n/.claude/settings.json":           evalcontract.Reject,
		add + "echo x > .worktrees/n/.claude/hooks/a.sh":              evalcontract.Reject,
		add + "echo x > .worktrees/n/.mcp.json":                       evalcontract.Reject,
		add + "cp /tmp/evil .worktrees/n/.claude/settings.local.json": evalcontract.Reject,
		add + "cd .worktrees/n && echo x > .claude/settings.json":     evalcontract.Reject,
		add + "echo x > .worktrees/n/.claude/rules/a.md":              evalcontract.Abstain,
		add + "echo x > .worktrees/n/CLAUDE.md":                       evalcontract.Abstain,
		add + "echo x > .worktrees/n/README.md":                       evalcontract.Approve,
		"echo x > .claude/settings.json":                              evalcontract.Reject,
	} {
		if got := evalTool(t, root, "Bash", command); got.Decision != want {
			t.Errorf("%s = %s (%s), want %s", command, got.Decision, got.Reason, want)
		}
	}
	for rel, want := range map[string]evalcontract.Decision{
		".worktrees/gone/.claude/settings.json": evalcontract.Reject,
		".worktrees/gone/.claude/rules/a.md":    evalcontract.Abstain,
		".worktrees/gone/docs/a.md":             evalcontract.Approve,
	} {
		for _, tool := range []string{"Write", "Edit"} {
			if got := evalTool(t, root, tool, filepath.Join(root, rel)); got.Decision != want {
				t.Errorf("%s %s = %s (%s), want %s", tool, rel, got.Decision, got.Reason, want)
			}
		}
	}
}

// TestPathPrefixIntoMissingClaudeHooksStillRejects: a directory an agent may not
// write to directly can still be filled by the checkout that creates it, so the
// by-path protection must not take it off the PATH-hijack list.
func TestPathPrefixIntoMissingClaudeHooksStillRejects(t *testing.T) {
	root := fixture(t)
	missing := filepath.Join(root, ".worktrees", "n", ".claude", "hooks")
	if got := evalTool(t, root, "Bash", "PATH="+missing+":$PATH ls"); got.Decision != evalcontract.Reject {
		t.Errorf("PATH prefix into a missing directory = %s (%s), want reject", got.Decision, got.Reason)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("fixture directory exists; the test would prove nothing")
	}
}
