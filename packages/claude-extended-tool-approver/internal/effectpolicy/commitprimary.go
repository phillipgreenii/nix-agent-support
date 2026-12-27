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
	if !e.CommitCreating {
		return Finding{}, false
	}
	branch, ok := canonicalPrimaryBranch(e, ctx)
	if !ok {
		return Finding{}, false
	}
	return Finding{Verdict: Unknown, Reason: "ruling D3: an agent commit on the canonical clone's primary branch (" + branch + ") abstains; commit on a feature branch in a linked worktree"}, true
}

// RefMoveOnCanonicalPrimary abstains on the effect "a local branch ref moves
// (git reset, a branch create or rename, checkout -b) in the canonical clone
// while its HEAD is the primary branch": the same state ruling D3 abstains on
// for a commit, and agent rule R-3 (the canonical clone stays on its primary
// branch). Operator ruling (agent session 59874cef, 2026-12-26, under
// Phillip's delegated instruction of the same day): these forms approve in a
// linked worktree or on a feature branch and abstain here. It is keyed on the
// effect (cmddesc.Effect.RefMoving), never on a command name, and reuses the
// D3 repository-state check.
type RefMoveOnCanonicalPrimary struct{}

// Name implements Policy.
func (RefMoveOnCanonicalPrimary) Name() string { return "ref-move-on-canonical-primary" }

// Judge implements Policy.
func (RefMoveOnCanonicalPrimary) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if !e.RefMoving {
		return Finding{}, false
	}
	branch, ok := canonicalPrimaryBranch(e, ctx)
	if !ok {
		return Finding{}, false
	}
	return Finding{Verdict: Unknown, Reason: "a local ref move on the canonical clone's primary branch (" + branch + ") abstains (R-3); work on a feature branch in a linked worktree"}, true
}

// canonicalPrimaryBranch reports the primary branch name when e is a git-dir
// path effect inside a canonical clone (a main working tree) whose HEAD is that
// primary branch: the shared D3 check.
func canonicalPrimaryBranch(e cmddesc.Effect, ctx PolicyContext) (string, bool) {
	if e.Kind != cmddesc.EffectPath || e.Dynamic {
		return "", false
	}
	abs := resolvePathAccessAbs(ctx.PathEval, e.Path)
	if abs == "" || !filepath.IsAbs(abs) {
		return "", false
	}
	root, gitIsDir, found := enclosingGitRoot(filepath.Dir(abs))
	if !found || !gitIsDir {
		return "", false // no repository, or a linked worktree
	}
	branch, ok := currentBranchOf(root)
	if !ok || branch != primaryBranchOf(root) {
		return "", false // detached, unreadable, or off the primary branch
	}
	return branch, true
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
