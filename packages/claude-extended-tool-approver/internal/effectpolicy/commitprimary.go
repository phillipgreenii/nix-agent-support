package effectpolicy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
)

// CommitOnCanonicalPrimary abstains on the effect "a commit is created in the
// canonical clone while its HEAD is the primary branch". Operator ruling D3
// (ruling #4, Phillip, 2026-09-26, recorded in the Phase 4 docket design):
// "D3 => agent commit on the canonical clone's primary => ABSTAIN"; an agent
// works on a feature branch in a linked worktree and lands through the
// integration flow. It is keyed on the effect (the commit-creating write to the
// repository's own git dir, cmddesc.Effect.CommitCreating), never on a command
// name, so every verb a spec marks commit-creating is judged the same way.
//
// It is deliberately narrow, so every other state keeps the verdict the
// remaining policies give it: a commit on a feature branch, with a detached
// HEAD, in a linked worktree (its .git is a file), or where the repository or
// its HEAD cannot be read, does not apply here. Pushes are unaffected.
type CommitOnCanonicalPrimary struct{}

// Name implements Policy.
func (CommitOnCanonicalPrimary) Name() string { return "commit-on-canonical-primary" }

// Judge implements Policy.
func (CommitOnCanonicalPrimary) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectPath || !e.CommitCreating || e.Dynamic {
		return Finding{}, false
	}
	abs := resolvePathAccessAbs(ctx.PathEval, e.Path)
	if abs == "" || !filepath.IsAbs(abs) {
		return Finding{}, false
	}
	root, gitIsDir, found := enclosingGitRoot(filepath.Dir(abs))
	if !found || !gitIsDir {
		return Finding{}, false // no repository, or a linked worktree
	}
	branch, ok := currentBranchOf(root)
	if !ok || branch != primaryBranchOf(root) {
		return Finding{}, false // detached, unreadable, or off the primary branch
	}
	return Finding{Verdict: Unknown, Reason: "ruling D3: an agent commit on the canonical clone's primary branch (" + branch + ") abstains; commit on a feature branch in a linked worktree"}, true
}

// enclosingGitRoot walks up from dir to the first ".git" entry; gitIsDir is
// true for a main working tree and false for a linked worktree (a gitdir file).
func enclosingGitRoot(dir string) (root string, gitIsDir, found bool) {
	for d := dir; ; {
		if info, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d, info.IsDir(), true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false, false
		}
		d = parent
	}
}

// currentBranchOf reads HEAD of the main working tree at root; ok is false for
// an unreadable HEAD and for a detached one.
func currentBranchOf(root string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, ".git", "HEAD"))
	if err != nil {
		return "", false
	}
	const pfx = "ref: refs/heads/"
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, pfx) {
		return "", false
	}
	return strings.TrimPrefix(line, pfx), true
}

// primaryBranchOf is the repository's configured primary branch
// (pgii-integrate-branch.primaryBranch in its own config), else main.
func primaryBranchOf(root string) string {
	data, err := os.ReadFile(filepath.Join(root, ".git", "config"))
	if err == nil {
		inSection := false
		for _, raw := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(raw)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				inSection = strings.EqualFold(strings.TrimSpace(line[1:len(line)-1]), "pgii-integrate-branch")
				continue
			}
			if !inSection {
				continue
			}
			if k, v, ok := strings.Cut(line, "="); ok && strings.EqualFold(strings.TrimSpace(k), "primaryBranch") {
				if v = strings.TrimSpace(v); v != "" {
					return v
				}
			}
		}
	}
	return "main"
}
