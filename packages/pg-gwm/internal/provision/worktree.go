package provision

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
)

// DefaultKeepList is the measured default for the monorepo: the flox
// environment, the direnv overrides, and the files the post-checkout hook
// writes (which a hook-skipping switch must not delete). Per-repository
// configuration replaces it wholesale.
var DefaultKeepList = []string{
	".flox",
	".envrc.local",
	".claude/settings.local.json",
	"CLAUDE.local.md",
	".vscode/settings.json",
}

// skipHooks is the per-command core.hooksPath override that disables every
// hook for one git invocation without writing configuration.
var skipHooks = []string{"-c", "core.hooksPath=/dev/null"}

// noFSMonitor is the per-command core.fsmonitor override that stops one git
// invocation from asking the file-system monitor daemon for its state, which
// can block for hours on a worktree whose daemon has built no cache. It never
// writes configuration (INV-GWM-27). Every provisioner call carries it except
// the four that read no index: rev-list, rev-parse --absolute-git-dir,
// worktree prune and fsmonitor--daemon stop (see gitNoIndex).
var noFSMonitor = []string{"-c", "core.fsmonitor=false"}

// preserveSubject is the subject of every preservation commit (INV-GWM-24).
const preserveSubject = "adding dirty WIP"

// Worktree is the git-worktree Provisioner.
type Worktree struct {
	repo          string
	g             gitrun.Git
	gitTimeout    time.Duration
	createTimeout time.Duration
	// createGitTimeout bounds the git worktree add of Create alone.
	createGitTimeout time.Duration
}

var _ Provisioner = (*Worktree)(nil)

// NewWorktree returns the provisioner for the repository whose main checkout
// is repoMain. Create is bounded by createTimeout, every other git call by
// gitTimeout.
func NewWorktree(repoMain string, g gitrun.Git, gitTimeout, createTimeout time.Duration) *Worktree {
	return &Worktree{repo: repoMain, g: g, gitTimeout: gitTimeout, createTimeout: createTimeout, createGitTimeout: createTimeout}
}

// WithCreateGitTimeout bounds Create's git worktree add by d instead of the
// createTimeout the clean and the removal keep; a d of zero or less leaves
// the bound unchanged.
func (w *Worktree) WithCreateGitTimeout(d time.Duration) *Worktree {
	if d > 0 {
		w.createGitTimeout = d
	}
	return w
}

// override returns args with the core.fsmonitor override before them.
func override(args []string) []string {
	return append(append([]string{}, noFSMonitor...), args...)
}

func (w *Worktree) git(ctx context.Context, dir string, args ...string) (string, error) {
	return w.g.Exec(ctx, dir, w.gitTimeout, override(args)...)
}

// gitNoIndex runs a git call that reads no index (rev-list, rev-parse
// --absolute-git-dir, worktree prune, fsmonitor--daemon stop) and so cannot
// block on the file-system monitor: the only calls without the override.
func (w *Worktree) gitNoIndex(ctx context.Context, dir string, args ...string) (string, error) {
	return w.g.Exec(ctx, dir, w.gitTimeout, args...)
}

// gitLong runs a git call that walks or deletes a whole tree, which outlasts
// gitTimeout on a large repository; a kill leaves a half-deleted tree, so it
// is bounded by createTimeout instead.
func (w *Worktree) gitLong(ctx context.Context, dir string, args ...string) (string, error) {
	return w.g.Exec(ctx, dir, w.createTimeout, override(args)...)
}

func (w *Worktree) gitTrim(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := w.git(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// gitTrimNoIndex is gitTrim for a call that reads no index.
func (w *Worktree) gitTrimNoIndex(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := w.gitNoIndex(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// branchArgs renders b as the trailing arguments of git worktree add or git
// switch. add selects worktree add's shape (the directory goes before the
// commit).
func (b BranchSpec) args(dir string, add bool) []string {
	var flags, tail []string
	switch {
	case b.Detach:
		flags = []string{"--detach"}
		if add {
			tail = []string{dir}
		}
		if b.Commit != "" {
			tail = append(tail, b.Commit)
		}
		return append(flags, tail...)
	case b.Create, b.Reset:
		flag := "-b"
		if b.Reset {
			flag = "-B"
		}
		if add {
			flags = []string{flag, b.Branch}
			tail = []string{dir}
		} else {
			flag = map[string]string{"-b": "-c", "-B": "-C"}[flag]
			flags = []string{flag, b.Branch}
		}
		if b.Commit != "" {
			tail = append(tail, b.Commit)
		}
		return append(flags, tail...)
	default:
		if add {
			return []string{dir, b.Branch}
		}
		return []string{b.Branch}
	}
}

// Create adds a locked linked worktree at dir. git runs the repository's
// post-checkout hook as part of worktree add. The call is bounded by the
// create git timeout; a timeout kills git's whole process group. Whatever the
// outcome, when the worktree has a .git link Create then stops its
// file-system monitor daemon, so no daemon it started outlives it; that stop
// is best effort and never changes the result.
func (w *Worktree) Create(ctx context.Context, dir string, b BranchSpec, lockReason string) error {
	args := override(append([]string{"worktree", "add", "--lock", "--reason", lockReason}, b.args(dir, true)...))
	_, err := w.g.Exec(ctx, w.repo, w.createGitTimeout, args...)
	if _, serr := os.Lstat(filepath.Join(dir, ".git")); serr == nil {
		_ = w.StopFSMonitor(context.WithoutCancel(ctx), dir)
	}
	return err
}

// Switch moves dir to b. With runHook false the post-checkout hook is
// skipped for this command only.
func (w *Worktree) Switch(ctx context.Context, dir string, b BranchSpec, runHook bool) error {
	var args []string
	if !runHook {
		args = append(args, skipHooks...)
	}
	args = append(append(args, "switch"), b.args(dir, false)...)
	_, err := w.git(ctx, dir, args...)
	return err
}

// Clean resets tracked files, removes everything else outside keep, and
// proves nothing but keep paths remains.
func (w *Worktree) Clean(ctx context.Context, dir string, keep []string) error {
	keep, err := ValidateKeep(keep)
	if err != nil {
		return err
	}
	if _, err := w.gitLong(ctx, dir, "reset", "--hard"); err != nil {
		return err
	}
	args := []string{"clean", "-ffdx"}
	for _, k := range keep {
		args = append(args, "-e", "/"+k)
	}
	if _, err := w.gitLong(ctx, dir, args...); err != nil {
		return err
	}
	out, err := w.gitLong(ctx, dir, "status", "--porcelain", "--ignored", "-z")
	if err != nil {
		return err
	}
	var left []string
	for _, rec := range strings.Split(out, "\x00") {
		if len(rec) < 4 {
			continue
		}
		path := rec[3:]
		if rec[:2] == "!!" && keepCovers(keep, strings.TrimSuffix(path, "/")) {
			continue
		}
		left = append(left, path)
	}
	if len(left) > 0 {
		return fmt.Errorf("%w: %s", ErrNotClean, strings.Join(left, "; "))
	}
	return nil
}

// keepCovers reports whether an ignored status path is a keep path, lies
// inside one, or is a directory that holds only keep paths.
func keepCovers(keep []string, path string) bool {
	for _, k := range keep {
		if path == k || strings.HasPrefix(path, k+"/") || strings.HasPrefix(k, path+"/") {
			return true
		}
	}
	return false
}

// Unsaved reports tracked changes, untracked files, unreachable commits and
// any operation in progress.
func (w *Worktree) Unsaved(ctx context.Context, dir string) (Unsaved, error) {
	var u Unsaved
	out, err := w.git(ctx, dir, "status", "--porcelain=v2", "-z")
	if err != nil {
		return u, err
	}
	recs := strings.Split(out, "\x00")
	files := map[string]bool{}
	var blockers []string
	onlyDeleted := true
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		if len(r) < 3 {
			continue
		}
		switch r[0] {
		case '?':
			files[r[2:]] = true
			onlyDeleted = false
		case '1', '2', 'u':
			nf := map[byte]int{'1': 9, '2': 10, 'u': 11}[r[0]]
			f := strings.SplitN(r, " ", nf)
			if len(f) < nf {
				continue
			}
			files[f[nf-1]] = true
			if r[0] != '1' || f[1] != ".D" {
				onlyDeleted = false
			}
			if r[0] == '2' {
				i++ // the rename's original path
				if i < len(recs) {
					files[recs[i]] = true
				}
			}
			if sub := f[2]; len(sub) == 4 && sub[0] == 'S' && sub[1:] != "..." {
				blockers = append(blockers, "submodule change in "+f[nf-1])
			}
		}
	}
	for f := range files {
		u.Files = append(u.Files, f)
	}
	sort.Strings(u.Files)
	u.OnlyDeletions = len(files) > 0 && onlyDeleted
	gd, err := w.gitTrimNoIndex(ctx, dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return u, err
	}
	for _, c := range []struct{ name, why string }{
		{"MERGE_HEAD", "merge in progress"},
		{"rebase-merge", "rebase in progress"},
		{"rebase-apply", "rebase in progress"},
		{"CHERRY_PICK_HEAD", "cherry-pick in progress"},
	} {
		if _, err := os.Lstat(filepath.Join(gd, c.name)); err == nil {
			blockers = append(blockers, c.why)
		}
	}
	u.Blocker = strings.Join(dedupe(blockers), "; ")
	rl, err := w.gitTrimNoIndex(ctx, dir, "rev-list", "HEAD", "--not", "--branches", "--tags")
	if err != nil {
		return u, err
	}
	if rl != "" {
		u.Unreachable = strings.Split(rl, "\n")
	}
	return u, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Preserve creates branch at the current head, adds every change (never
// ignored files) and commits it with the fixed subject and message as body.
// Hooks and signing are off and a missing identity gets a fallback author.
// A merge, rebase, cherry-pick or submodule change returns ErrPreserveBlocked
// before anything is touched.
func (w *Worktree) Preserve(ctx context.Context, dir, branch, message string) error {
	u, err := w.Unsaved(ctx, dir)
	if err != nil {
		return err
	}
	if u.Blocker != "" {
		return fmt.Errorf("%w: %s", ErrPreserveBlocked, u.Blocker)
	}
	head, err := w.gitTrimNoIndex(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	// The switch runs no hooks: a repository's post-checkout hook may fail on
	// a tree that is already damaged, and its exit status is the switch's.
	switchArgs := append(append([]string{}, skipHooks...), "switch", "-c", branch)
	if _, err := w.git(ctx, dir, switchArgs...); err != nil {
		return err
	}
	if err := w.commitPreserved(ctx, dir, message); err != nil {
		// Nothing was committed, so the new branch holds nothing: put the
		// worktree back on the commit it started from and delete the branch,
		// so a failed attempt leaves no empty preserved branch behind.
		undo := context.WithoutCancel(ctx)
		back := append(append([]string{}, skipHooks...), "switch", "--detach", head)
		if _, uerr := w.git(undo, dir, back...); uerr == nil {
			_, _ = w.git(undo, w.repo, "branch", "-D", branch)
		}
		return err
	}
	return nil
}

// commitPreserved adds every change and commits it, hooks and signing off.
func (w *Worktree) commitPreserved(ctx context.Context, dir, message string) error {
	// git add rewrites the index, which runs post-index-change: the add
	// skips hooks too, so preservation runs none (INV-GWM-24).
	if _, err := w.git(ctx, dir, append(append([]string{}, skipHooks...), "add", "-A")...); err != nil {
		return err
	}
	pending, err := w.gitTrim(ctx, dir, "status", "--porcelain")
	if err != nil {
		return err
	}
	if pending == "" {
		return nil
	}
	args := append([]string{}, skipHooks...)
	if _, ierr := w.git(ctx, dir, "var", "GIT_AUTHOR_IDENT"); ierr != nil {
		args = append(args, "-c", "user.name=pg-gwm", "-c", "user.email=pg-gwm@localhost")
	}
	args = append(args, "-c", "commit.gpgsign=false", "commit", "-m", preserveSubject, "-m", message)
	_, err = w.git(ctx, dir, args...)
	return err
}

// Unlock removes the lock git worktree add --lock took.
func (w *Worktree) Unlock(ctx context.Context, dir string) error {
	_, err := w.git(ctx, w.repo, "worktree", "unlock", dir)
	return err
}

// Locked reports whether git worktree list shows dir as locked.
func (w *Worktree) Locked(ctx context.Context, dir string) (bool, error) {
	out, err := w.gitNoIndex(ctx, w.repo, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	want := realPath(dir)
	in := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			in = realPath(strings.TrimPrefix(line, "worktree ")) == want
		case in && (line == "locked" || strings.HasPrefix(line, "locked ")):
			return true, nil
		}
	}
	return false, nil
}

// Remove deletes the worktree, bounded by createTimeout. A single --force still refuses a locked
// worktree, so the caller unlocks first.
func (w *Worktree) Remove(ctx context.Context, dir string) error {
	_, err := w.gitLong(ctx, w.repo, "worktree", "remove", "--force", dir)
	return err
}

// Prune forgets worktrees whose directory no longer exists.
func (w *Worktree) Prune(ctx context.Context) error {
	_, err := w.gitNoIndex(ctx, w.repo, "worktree", "prune")
	return err
}

// StopFSMonitor stops the file-system monitor daemon of dir; one that is not
// running is success.
func (w *Worktree) StopFSMonitor(ctx context.Context, dir string) error {
	_, err := w.gitNoIndex(ctx, dir, "fsmonitor--daemon", "stop")
	var ge *gitrun.GitError
	if errors.As(err, &ge) && strings.Contains(ge.Stderr, "not running") {
		return nil
	}
	return err
}

// RemoveStaleIndexLock deletes dir's index.lock when it is zero bytes and
// older than olderThan, and reports whether it did. A non-empty or younger
// lock may belong to a live git and is kept.
func (w *Worktree) RemoveStaleIndexLock(dir string, olderThan time.Duration) (bool, error) {
	gd, err := worktreeGitDir(dir)
	if err != nil {
		return false, err
	}
	lock := filepath.Join(gd, "index.lock")
	fi, err := os.Lstat(lock)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Size() != 0 || time.Since(fi.ModTime()) < olderThan {
		return false, nil
	}
	if err := os.Remove(lock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}

// KillLockPaths returns the per-worktree lock files (index.lock and HEAD.lock
// in dir's own git directory) a git run as git -C dir args may leave behind
// when killed, or nil when args is not a command that takes such a lock. The
// command is the first argument after the leading global options (each -c
// <k=v> pair and any other --prefixed option).
func KillLockPaths(dir string, args []string) []string {
	cmd := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-c":
			i++
		case strings.HasPrefix(a, "--"):
		default:
			cmd = a
		}
		if cmd != "" {
			break
		}
	}
	switch cmd {
	case "add", "commit", "switch", "checkout", "reset", "stash", "update-ref":
	default:
		return nil
	}
	gd, err := worktreeGitDir(dir)
	if err != nil {
		return nil
	}
	return []string{filepath.Join(gd, "index.lock"), filepath.Join(gd, "HEAD.lock")}
}

// RemovePrivateHooks deletes dir's private pg-hooks bundle, the pg-hooks
// directory inside its own git directory, and reports whether one existed.
func (w *Worktree) RemovePrivateHooks(dir string) (bool, error) {
	gd, err := worktreeGitDir(dir)
	if err != nil {
		return false, err
	}
	bundle := filepath.Join(gd, "pg-hooks")
	if _, err := os.Lstat(bundle); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := os.RemoveAll(bundle); err != nil {
		return false, err
	}
	return true, nil
}

// worktreeGitDir resolves dir's own git directory from its .git entry: the
// directory itself, or the target of a "gitdir:" file.
func worktreeGitDir(dir string) (string, error) {
	dot := filepath.Join(dir, ".git")
	fi, err := os.Stat(dot)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return dot, nil
	}
	b, err := os.ReadFile(dot)
	if err != nil {
		return "", err
	}
	line, ok := strings.CutPrefix(strings.TrimSpace(string(bytes.SplitN(b, []byte("\n"), 2)[0])), "gitdir:")
	if !ok {
		return "", fmt.Errorf("%s: not a gitdir file", dot)
	}
	gd := strings.TrimSpace(line)
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(dir, gd)
	}
	return gd, nil
}

// FreeBytes reports the bytes available to an unprivileged writer on the
// volume holding path.
func FreeBytes(path string) (uint64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil //nolint:gosec // block counts are non-negative
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
