package drain

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/bd"

	"github.com/phillipgreenii/pb/internal/run"
)

// Reclaim outcomes (Result.Outcome).
const (
	// OutcomeRemoved: the worktree held nothing (clean tree, zero commits ahead
	// of the primary branch), was removed with wtdone, and the bead got the
	// clean-up note.
	OutcomeRemoved = "removed"
	// OutcomeNone: no worktree has the work branch checked out, so there is
	// nothing to reclaim (idempotent re-run, or the bead was never isolated).
	OutcomeNone = "none"
	// OutcomeKeptDirty: `git status --porcelain` is non-empty; left untouched.
	OutcomeKeptDirty = "kept-dirty"
	// OutcomeKeptCommits: the branch has commits of its own; left untouched.
	OutcomeKeptCommits = "kept-commits"
	// OutcomeCommented: --comment-only wrote the reason comment and changed
	// nothing else (the worktree and any lease are exactly as found).
	OutcomeCommented = "commented"
)

// Tree values (ReclaimResult.Tree).
const (
	TreeClean = "clean"
	TreeDirty = "dirty"
	TreeNone  = "none" // no worktree has the branch checked out
)

// ReclaimReasons are the words --reason accepts; the sentence is composed here,
// never taken from the caller.
var ReclaimReasons = []string{"halt", "pinned", "max-reached", "persistent-bd", "off-primary"}

var reasonWords = map[string]string{
	"halt":          "drain halted",
	"pinned":        "pinned release, work kept",
	"max-reached":   "isolation limit reached",
	"persistent-bd": "bd kept failing",
	"off-primary":   "canonical clone is off its primary branch",
}

// ErrNoteFailed: the worktree WAS removed but the bead note could not be
// written. The caller posts the note itself (Result.Note is the exact text).
var ErrNoteFailed = errors.New("the bead comment could not be written")

// ReclaimParams selects the isolation to reclaim for ONE bead that a drain
// session is ending WITHOUT landing (park, defer, dependency wiring, release).
type ReclaimParams struct {
	RepoPath string // absolute canonical clone path
	BeadID   string
	// Branch is the work branch (default "drain/<BeadID>"). The worktree is
	// found by asking git which worktree has the branch checked out, so a
	// tracker section's own layout works too.
	Branch string
	// Actor is passed as --actor on the `bd comment` that records the note.
	Actor string
	// Dir is the beads tracker root passed as `bd -C` on every bd call (default
	// RepoPath).
	Dir string
	// Reason, when set (one of ReclaimReasons), makes every outcome write ONE
	// comment: the composed reason sentence (prepended to the clean-up note on
	// removed).
	Reason string
	// CommentOnly writes only the reason comment: nothing is removed, released
	// or expired. Requires Reason.
	CommentOnly bool
	GitTimeout  time.Duration // bounds EACH git call (0 = DefaultGitTimeout)
}

// ReclaimResult reports what Reclaim saw and did.
type ReclaimResult struct {
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch"`
	Outcome  string `json:"outcome"`
	// Reason names the decisive fact for a kept outcome (the porcelain line
	// count, or the commit count ahead of the primary branch).
	Reason string `json:"reason,omitempty"`
	// Note is the text written to the bead (removed, or any outcome under --reason).
	Note string `json:"note,omitempty"`
	// Isolation is "pg-gwm" when pg-gwm manages the worktree, else "legacy".
	Isolation string `json:"isolation"`
	// Lease is what pb did to the pg-gwm lease: released (clean, zero commits:
	// worktree reclaimed by pg-gwm), expired (a kept outcome: the reaper frees
	// the slot and preserves unsaved work on a pg-gwm/dirty-reaped-* branch).
	Lease string `json:"lease,omitempty"`
	// Ahead is `git rev-list --count <primary>..<branch>`, taken on every
	// outcome whenever the branch exists; -1 when it does not exist (or the
	// count could not be read on a kept outcome).
	Ahead int `json:"ahead"`
	// Tree is clean, dirty, or none (no worktree).
	Tree string `json:"tree"`
}

// Reclaim removes the bead's isolation worktree when it holds nothing worth
// keeping, and records that on the bead. The worktree is reclaimed ONLY when
// BOTH legs hold at the instant they are read:
//
//  1. `git status --porcelain` in the worktree is empty (no modified, staged or
//     untracked file), and
//  2. the work branch has zero commits that the primary branch lacks
//     (`git rev-list --count <primary>..<branch>` is 0).
//
// Anything else leaves the worktree exactly as found: a dirty tree or a branch
// with commits is work a person or a later drain session resumes. Removal goes
// through `wtdone`, which refuses a worktree a live process is anchored in and
// never forces; any wtdone failure is returned as an error with the worktree
// left in place, and the bead gets NO note (the note states a removal that did
// not happen). A failed read (status or rev-list) is also an error, never a
// guess: the unattended caller cannot inherit a proof taken earlier (F-1).
//
// wtdone deletes the branch with a plain `git branch -d`, which is lossless for
// a zero-commit branch; `pb drain isolate` recreates it on resume.
func Reclaim(ctx context.Context, inner run.Runner, p ReclaimParams) (ReclaimResult, error) {
	timeout := p.GitTimeout
	if timeout <= 0 {
		timeout = DefaultGitTimeout
	}
	r := gitBound{inner: inner, timeout: timeout}
	repo, err := resolveRepo(p.RepoPath)
	if err != nil {
		return ReclaimResult{}, fmt.Errorf("%s is not a git repo: %w", p.RepoPath, err)
	}
	if p.CommentOnly && p.Reason == "" {
		return ReclaimResult{}, errors.New("--comment-only needs --reason: it only writes the reason comment")
	}
	if p.Reason != "" {
		if _, ok := reasonWords[p.Reason]; !ok {
			return ReclaimResult{}, fmt.Errorf("unknown reason %q: want one of %s", p.Reason, strings.Join(ReclaimReasons, ", "))
		}
	}
	branch := p.Branch
	if branch == "" {
		branch = "drain/" + p.BeadID
	}
	res := ReclaimResult{Branch: branch, Isolation: IsolationLegacy, Ahead: -1}
	primary := primaryBranch(ctx, r, repo)

	checkouts, err := worktreeBranches(ctx, r, repo)
	if err != nil {
		return res, err
	}
	for path, b := range checkouts {
		if b == "refs/heads/"+branch {
			res.Worktree = path
			break
		}
	}

	// The commit count is taken on EVERY outcome whenever the branch exists, so
	// a caller never reads "none" or "kept-dirty" as "no commits".
	var countErr error
	if res.Worktree != "" || branchExists(ctx, r, repo, "refs/heads/"+branch) {
		res.Ahead, countErr = aheadCount(ctx, r, repo, primary, branch)
	}

	if res.Worktree == "" {
		res.Outcome = OutcomeNone
		res.Tree = TreeNone
		return p.finishKept(ctx, r, res, primary)
	}
	if filepath.Clean(res.Worktree) == filepath.Clean(repo) {
		return res, fmt.Errorf("%s is the canonical clone itself, not an isolation worktree; refusing to remove it", repo)
	}

	leaseName, gwm := gwmManaged(ctx, r, repo, res.Worktree, timeout)
	if gwm {
		res.Isolation = IsolationGwm
	}

	status, err := r.Run(ctx, "git", []string{"-C", res.Worktree, "status", "--porcelain"}, run.Options{})
	if err != nil {
		return res, fmt.Errorf("cannot read the worktree state, leaving it in place: %w", err)
	}
	if dirty := strings.TrimSpace(status.Stdout); dirty != "" {
		res.Tree = TreeDirty
		res.Outcome = OutcomeKeptDirty
		res.Reason = fmt.Sprintf("%d changed path(s) in the worktree", len(strings.Split(dirty, "\n")))
		return p.keep(ctx, r, repo, leaseName, gwm, timeout, res, primary)
	}
	res.Tree = TreeClean

	if countErr != nil {
		return res, fmt.Errorf("cannot count %s commits ahead of %s, leaving the worktree in place: %w", branch, primary, countErr)
	}
	if res.Ahead != 0 {
		res.Outcome = OutcomeKeptCommits
		res.Reason = fmt.Sprintf("%s has %d commit(s) not in %s", branch, res.Ahead, primary)
		return p.keep(ctx, r, repo, leaseName, gwm, timeout, res, primary)
	}

	if p.CommentOnly {
		// Clean tree, zero commits, but the caller wants the worktree KEPT.
		res.Outcome = OutcomeCommented
		return p.finishKept(ctx, r, res, primary)
	}

	if gwm {
		// pg-gwm owns the worktree: release it (never wtdone, never `git
		// worktree remove`). The zero-commit branch stays: the released slot still
		// has it checked out, so `git branch -d` would refuse (see gwm.go).
		if _, err := gwmCall(ctx, r, repo, timeout, "release", "--name", leaseName); err != nil {
			return res, fmt.Errorf("pg-gwm did not release %s (left in place): %w", res.Worktree, err)
		}
		res.Lease = "released"
		res.Outcome = OutcomeRemoved
		res.Note = p.removedNote(res, reclaimNote(res.Worktree, branch, primary, true), primary)
		return res, p.comment(ctx, r, res.Note)
	}

	// wtdone, run from the canonical clone: its liveness guard cannot see the
	// calling shell, so a caller standing inside the worktree is refused here
	// rather than left with a deleted cwd. Not forced, ever.
	if _, err := r.Run(ctx, "wtdone", []string{branch, "--cc", repo}, run.Options{Dir: repo}); err != nil {
		return res, fmt.Errorf("wtdone did not remove %s (left in place): %w", res.Worktree, err)
	}

	res.Outcome = OutcomeRemoved
	res.Note = p.removedNote(res, reclaimNote(res.Worktree, branch, primary, branchExists(ctx, r, repo, "refs/heads/"+branch)), primary)
	return res, p.comment(ctx, r, res.Note)
}

// aheadCount is `git rev-list --count <primary>..<branch>`.
func aheadCount(ctx context.Context, r run.Runner, repo, primary, branch string) (int, error) {
	count, err := r.Run(ctx, "git", []string{"-C", repo, "rev-list", "--count", "refs/heads/" + primary + ".." + "refs/heads/" + branch}, run.Options{})
	if err != nil {
		return -1, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(count.Stdout))
	if err != nil {
		return -1, fmt.Errorf("unparsable rev-list count %q: %w", count.Stdout, err)
	}
	return n, nil
}

// keep finishes a kept outcome: end a pg-gwm lease (never in comment-only
// mode, which changes nothing), then write the reason comment when asked.
func (p ReclaimParams) keep(ctx context.Context, r run.Runner, repo, leaseName string, gwm bool, timeout time.Duration, res ReclaimResult, primary string) (ReclaimResult, error) {
	if !p.CommentOnly {
		var err error
		if res, err = expireIfGwm(ctx, r, repo, leaseName, gwm, timeout, res); err != nil {
			return res, err
		}
	} else {
		res.Outcome = OutcomeCommented
	}
	return p.finishKept(ctx, r, res, primary)
}

// finishKept writes the single reason comment for an outcome that removed
// nothing (none, kept-*, commented). Without --reason nothing is written.
func (p ReclaimParams) finishKept(ctx context.Context, r run.Runner, res ReclaimResult, primary string) (ReclaimResult, error) {
	if p.Reason == "" {
		return res, nil
	}
	res.Note = p.reasonSentence(res, primary)
	return res, p.comment(ctx, r, res.Note)
}

// reasonSentence composes the --reason comment text.
func (p ReclaimParams) reasonSentence(res ReclaimResult, primary string) string {
	commits := "an unknown number of"
	if res.Ahead >= 0 {
		commits = strconv.Itoa(res.Ahead)
	}
	wt := res.Worktree
	if wt == "" {
		wt = "none"
	}
	return fmt.Sprintf("released by %s: %s; branch %s holds %s commits ahead of %s; tree %s; worktree %s",
		p.Actor, reasonWords[p.Reason], res.Branch, commits, primary, res.Tree, wt)
}

// removedNote is the one comment written on `removed`: the clean-up note, with
// the reason sentence prepended when --reason was given.
func (p ReclaimParams) removedNote(res ReclaimResult, note, primary string) string {
	if p.Reason == "" {
		return note
	}
	return p.reasonSentence(res, primary) + ". " + note
}

// comment writes the bead comment (bd -C <tracker> comment ...). A failure is
// ErrNoteFailed: the caller posts the text itself.
func (p ReclaimParams) comment(ctx context.Context, r run.Runner, text string) error {
	dir := p.Dir
	if dir == "" {
		dir = p.RepoPath
	}
	if err := (bd.Client{R: r}).Comment(ctx, dir, p.BeadID, text, p.Actor); err != nil {
		return fmt.Errorf("%w: %v", ErrNoteFailed, err)
	}
	return nil
}

// reclaimNote is the bead comment recording the clean-up (operator ruling,
// Phillip, 2026-10-22: add a note that a clean-up pass ran and, since there
// were no changes, the worktree was removed).
func reclaimNote(wt, branch, primary string, branchKept bool) string {
	b := fmt.Sprintf("branch %s was deleted too (zero commits of its own, so nothing is lost; `pb drain isolate` recreates it off %s when the bead is resumed)", branch, primary)
	if branchKept {
		b = fmt.Sprintf("branch %s was kept; `pb drain isolate` reuses it when the bead is resumed", branch)
	}
	return fmt.Sprintf("drain clean-up pass: this bead ended without landing, and its isolation worktree %s had no changes (clean tree, zero commits ahead of %s), so the worktree was removed; %s.", wt, primary, b)
}

// expireIfGwm ends a pg-gwm lease whose worktree is kept (unsaved work or
// commits): `pg-gwm expire`, never release (release refuses unsaved work) and
// never a manual removal. The reaper then frees the slot and, for a dirty tree,
// preserves the work on a pg-gwm/dirty-reaped-* branch after its next reap.
func expireIfGwm(ctx context.Context, r run.Runner, repo, leaseName string, gwm bool, timeout time.Duration, res ReclaimResult) (ReclaimResult, error) {
	if !gwm {
		return res, nil
	}
	if _, err := gwmCall(ctx, r, repo, timeout, "expire", "--name", leaseName); err != nil {
		return res, fmt.Errorf("pg-gwm expire %s: %w", leaseName, err)
	}
	res.Lease = "expired"
	return res, nil
}
