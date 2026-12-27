package effectpolicy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestRefMovingForms pins the ruling (agent session 59874cef, 2026-12-26,
// under Phillip's delegated instruction of the same day): non-hard git reset,
// a plain branch create/rename/copy and `git checkout -b <new>` approve in a
// linked worktree and on a feature branch, and abstain in a canonical clone on
// its primary branch; a bare `git fetch` and a bare `git ls-remote` approve
// everywhere. Tag creation, `git switch -c`, `git reset --hard`, `git branch
// -f|-M|-C` never approve.
func TestRefMovingForms(t *testing.T) {
	t.Setenv("CETA_EXTRA_READONLY_ROOTS", "")
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "")
	t.Setenv("WORKSPACE_ROOT", "/home/nobody-ws")
	reg := cmddesc.DefaultRegistry()

	repo := func(t *testing.T, head string) string {
		t.Helper()
		root := tempDirUnderRealTmp(t)
		if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte(head), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	canonicalOnMain := func(t *testing.T) string { return repo(t, "ref: refs/heads/main\n") }
	canonicalOnFeature := func(t *testing.T) string { return repo(t, "ref: refs/heads/feature\n") }
	worktree := func(t *testing.T) string {
		t.Helper()
		root := tempDirUnderRealTmp(t)
		if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /nonexistent/.git/worktrees/wt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	judge := func(t *testing.T, root, cmd string) evalcontract.Response {
		t.Helper()
		return Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
	}

	refMoving := []string{
		"git reset HEAD~1",
		"git reset --soft HEAD~1",
		"git reset --mixed HEAD~1",
		"git reset --keep HEAD~1",
		"git reset --merge HEAD~1",
		"git branch feat",
		"git branch feat main",
		"git branch -m old new",
		"git branch --move old new",
		"git branch -c old new",
		"git checkout -b feat",
		"git checkout -b new-branch",
	}
	for _, cmd := range refMoving {
		t.Run("approve_in_worktree/"+cmd, func(t *testing.T) {
			if r := judge(t, worktree(t), cmd); r.Decision != evalcontract.Approve {
				t.Errorf("%q in a linked worktree = %v (%s), want approve", cmd, r.Decision, r.Reason)
			}
		})
		t.Run("approve_on_feature_branch/"+cmd, func(t *testing.T) {
			if r := judge(t, canonicalOnFeature(t), cmd); r.Decision != evalcontract.Approve {
				t.Errorf("%q on a feature branch = %v (%s), want approve", cmd, r.Decision, r.Reason)
			}
		})
		t.Run("abstain_on_canonical_primary/"+cmd, func(t *testing.T) {
			if r := judge(t, canonicalOnMain(t), cmd); r.Decision != evalcontract.Abstain {
				t.Errorf("%q on the canonical primary = %v (%s), want abstain", cmd, r.Decision, r.Reason)
			}
		})
	}

	// A bare fetch and a bare ls-remote move no local branch: approved in
	// every place, the canonical clone on its primary branch included.
	for _, cmd := range []string{"git fetch", "git ls-remote", "git fetch origin", "git ls-remote origin"} {
		for name, mk := range map[string]func(*testing.T) string{
			"worktree": worktree, "feature": canonicalOnFeature, "canonical_primary": canonicalOnMain,
		} {
			t.Run("approve_"+name+"/"+cmd, func(t *testing.T) {
				if r := judge(t, mk(t), cmd); r.Decision != evalcontract.Approve {
					t.Errorf("%q in %s = %v (%s), want approve", cmd, name, r.Decision, r.Reason)
				}
			})
		}
	}

	// Never approved, wherever they run.
	for _, cmd := range []string{
		"git tag v1",
		"git tag -a v1 -m msg",
		"git switch -c x",
		"git reset --hard HEAD~1",
		"git branch -f a b",
		"git branch -M old new",
		"git branch -C old new",
		"git checkout -B x",
		"git checkout main",
		"git fetch --all",
	} {
		for name, mk := range map[string]func(*testing.T) string{
			"worktree": worktree, "feature": canonicalOnFeature, "canonical_primary": canonicalOnMain,
		} {
			t.Run("not_approved_"+name+"/"+cmd, func(t *testing.T) {
				if r := judge(t, mk(t), cmd); r.Decision == evalcontract.Approve {
					t.Errorf("%q in %s approved (%s), want not approve", cmd, name, r.Reason)
				}
			})
		}
	}

	// Reads and deletes keep their verdicts on the canonical primary.
	for _, cmd := range []string{"git branch", "git branch --list 'feat*'", "git branch -a", "git branch -d old"} {
		t.Run("unaffected_on_canonical_primary/"+cmd, func(t *testing.T) {
			if r := judge(t, canonicalOnMain(t), cmd); r.Decision != evalcontract.Approve {
				t.Errorf("%q on the canonical primary = %v (%s), want approve", cmd, r.Decision, r.Reason)
			}
		})
	}
}
