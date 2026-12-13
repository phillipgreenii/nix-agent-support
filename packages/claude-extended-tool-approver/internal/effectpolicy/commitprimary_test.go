package effectpolicy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestCommitOnCanonicalPrimary pins operator ruling D3 (ruling #4, Phillip,
// 2026-09-26): an agent commit on the canonical clone's primary branch
// abstains. The policy is keyed on the commit-creating effect, so the cases
// vary repository state, not just the command. Negative controls (feature
// branch, detached HEAD, linked worktree, unreadable HEAD) keep approving, and
// a push from the primary branch is unaffected.
func TestCommitOnCanonicalPrimary(t *testing.T) {
	t.Setenv("CETA_EXTRA_READONLY_ROOTS", "")
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "")
	t.Setenv("WORKSPACE_ROOT", "/home/nobody-ws")
	reg := cmddesc.DefaultRegistry()

	// repo builds a main working tree whose HEAD file holds head ("" = none).
	repo := func(t *testing.T, head, config string) string {
		t.Helper()
		root := tempDirUnderRealTmp(t)
		if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if head != "" {
			if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte(head), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if config != "" {
			if err := os.WriteFile(filepath.Join(root, ".git", "config"), []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		return root
	}
	// worktree builds a linked worktree: its .git is a file.
	worktree := func(t *testing.T) string {
		t.Helper()
		root := tempDirUnderRealTmp(t)
		if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /nonexistent/.git/worktrees/wt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	const (
		onMain    = "ref: refs/heads/main\n"
		onFeature = "ref: refs/heads/feature\n"
		detached  = "0123456789abcdef0123456789abcdef01234567\n"
	)

	cases := []struct {
		name string
		root func(*testing.T) string
		cmd  string
		want evalcontract.Decision
	}{
		{"commit_on_primary_abstains", func(t *testing.T) string { return repo(t, onMain, "") }, "git commit -m x", evalcontract.Abstain},
		{"amend_on_primary_abstains", func(t *testing.T) string { return repo(t, onMain, "") }, "git commit --amend", evalcontract.Abstain},
		{"compound_commit_push_abstains", func(t *testing.T) string { return repo(t, onMain, "") }, "git commit -m x && git push", evalcontract.Abstain},
		{"C_sub_commit_abstains", func(t *testing.T) string { return repo(t, onMain, "") }, "git -C sub commit -m x", evalcontract.Abstain},
		{"cd_sub_commit_abstains", func(t *testing.T) string { return repo(t, onMain, "") }, "cd sub && git commit -m x", evalcontract.Abstain},
		{"configured_primary_abstains", func(t *testing.T) string {
			return repo(t, onFeature, "[pgii-integrate-branch]\n\tprimaryBranch = feature\n")
		}, "git commit -m x", evalcontract.Abstain},
		// Negative controls: current verdicts are kept.
		{"commit_off_primary_approves", func(t *testing.T) string { return repo(t, onFeature, "") }, "git commit -m x", evalcontract.Approve},
		{"main_is_not_primary_when_configured_otherwise", func(t *testing.T) string {
			return repo(t, onMain, "[pgii-integrate-branch]\n\tprimaryBranch = trunk\n")
		}, "git commit -m x", evalcontract.Approve},
		{"detached_head_approves", func(t *testing.T) string { return repo(t, detached, "") }, "git commit -m x", evalcontract.Approve},
		{"unreadable_head_approves", func(t *testing.T) string { return repo(t, "", "") }, "git commit -m x", evalcontract.Approve},
		{"linked_worktree_approves", worktree, "git commit -m x", evalcontract.Approve},
		// Not a commit: unaffected by D3.
		{"dry_run_is_still_a_commit_effect_abstains", func(t *testing.T) string { return repo(t, onMain, "") }, "git commit --dry-run", evalcontract.Abstain},
		{"status_on_primary_approves", func(t *testing.T) string { return repo(t, onMain, "") }, "git status", evalcontract.Approve},
		{"add_on_primary_approves", func(t *testing.T) string { return repo(t, onMain, "") }, "git add README.md", evalcontract.Approve},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := c.root(t)
			resp := Evaluate(evalcontract.Request{Command: c.cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
			if resp.Decision != c.want {
				t.Errorf("%q = %v (%s), want %v", c.cmd, resp.Decision, resp.Reason, c.want)
			}
		})
	}
}
