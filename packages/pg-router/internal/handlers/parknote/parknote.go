// Package parknote builds the comment the handler writes on a bead it parks as
// `human` because the session working it is gone (it died before completing, or
// it hit the needs_input stall bound twice in a row; bead pg2-78mxs).
//
// Why a comment: `human` is meant for a blocker only a person can clear. A
// handler park carries the same label but no person-question, so without a
// comment the human queue and an audit cannot tell "the session died; resume or
// land its work" from "a person must decide X", and nothing points at the drain
// worktree or branch the dead session left behind. The comment states the
// trigger, the session, the worktree and branch with their commit state, and
// that no person-question was identified.
//
// Worktree and branch discovery is best effort and bounded: every git child is
// built by gitenv.Command (hermetic environment) under its own timeout, the
// whole discovery under another, and any failure degrades to a line saying so.
// Discovery never fails and never blocks the park.
package parknote

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/gitenv"
	"github.com/phillipgreenii/x/cmdrun"
)

// Marker opens every park note, so the note is findable in a bead's comments.
const Marker = "Handler park note:"

// The bounds are variables only so the tests can shorten them.
var (
	// discoverTimeout bounds the whole worktree and branch discovery.
	discoverTimeout = 20 * time.Second
	// gitTimeout bounds each git child.
	gitTimeout = 5 * time.Second
)

const (
	// gitWaitDelay bounds how long a killed child's inherited pipes are waited on.
	gitWaitDelay = 2 * time.Second
	// drainBranchPrefix is the branch a drain worker's per-bead worktree is on.
	drainBranchPrefix = "drain/"
)

// Git runs `git -C dir args...` and returns its stdout. Tests substitute a fake.
type Git interface {
	Output(ctx context.Context, dir string, args ...string) (string, error)
}

// OSGit is the production Git: hermetic environment, explicit WaitDelay.
type OSGit struct {
	// Exec runs the call; nil means cmdrun.Exec.
	Exec cmdrun.Runner
}

// Output implements Git.
func (g OSGit) Output(ctx context.Context, dir string, args ...string) (string, error) {
	run := g.Exec
	if run == nil {
		run = cmdrun.Exec
	}
	call := gitenv.Call(dir, args...)
	call.Timeout = gitTimeout
	call.WaitDelay = gitWaitDelay
	res := run(ctx, call)
	if err := gitenv.ResultErr(res); err != nil {
		return "", err
	}
	return string(res.Stdout), nil
}

// Input is everything a park note states.
type Input struct {
	// Trigger is the one-line cause, e.g. "session died before completing".
	Trigger string
	// Detail lines follow the trigger (close reason, exit facts, stall bound).
	Detail []string
	// Session is the ccpool session's external id; Display its stable name.
	Session, Display string
	Role, Bead       string
	// Dirs are the checkouts searched for the bead's worktree and branch
	// (the repo root, and the session's working directory when it differs).
	Dirs []string
	// Git is the git seam (nil means OSGit).
	Git Git
	// Run is the seam for `pg-gwm list`, which names the worktrees leased for
	// the bead whatever branch they are on (nil means cmdrun.Exec). When
	// pg-gwm is absent or fails, discovery falls back to the drain/<bead>
	// branch and directory-name match alone.
	Run cmdrun.Runner
	// Escalate words the note as findings on a bead escalated to the
	// escalation-triager (on_failure = escalate) instead of a bead parked as
	// human.
	Escalate bool
}

// Work is one worktree and/or branch the session left behind.
type Work struct {
	Path   string // "" for a branch with no worktree
	Branch string // "" for a detached worktree
	// Dir is the checkout whose listing or lease reported this work; git
	// commands about a branch with no worktree run there.
	Dir string
	// Ahead is the commit count ahead of the primary branch; AheadKnown is
	// false when it could not be determined.
	Ahead      int
	AheadKnown bool
	// Dirty is "yes", "no" or "unknown" (uncommitted changes in Path).
	Dirty string
	// Commits holds the subject lines of the commits ahead of the primary
	// branch (newest first, at most MaxSubjects; Ahead says how many exist) and
	// Files the names of the files they change (at most MaxFiles; FilesTotal
	// says how many there are). They are the part of the work evidence a
	// responder with no checkout needs. CommitsNote and FilesNote are non-empty,
	// and say why, when the part could not be read (the park note ignores them).
	Commits     []string
	Files       []string
	FilesTotal  int
	CommitsNote string
	FilesNote   string
}

const (
	// MaxSubjects and MaxFiles bound what Work.Commits and Work.Files hold.
	MaxSubjects = 20
	MaxFiles    = 50
)

// Evidence is the work-facts half of a support-request body: everything the
// park note discovers (worktree, branch, commits ahead, dirty state) as data,
// plus the commit subjects and changed files.
type Evidence struct {
	Works    []Work
	Primary  string
	Searched []string
	// Problems lists what discovery could not determine.
	Problems []string
}

// Gather discovers the bead's drain worktree and branch like Build does and
// returns the facts as data. It never fails: whatever cannot be read is named
// in Problems or in a Work's notes.
func Gather(ctx context.Context, in Input) Evidence {
	g := in.Git
	if g == nil {
		g = OSGit{}
	}
	dctx, cancel := context.WithTimeout(ctx, discoverTimeout)
	defer cancel()
	found, primary, searched, problems := discover(dctx, g, in.Run, in.Bead, in.Dirs)
	return Evidence{Works: found, Primary: primary, Searched: searched, Problems: problems}
}

// Describe is the one-line description of w against the primary branch.
func Describe(w Work, primary string) string { return describe(w, primary) }

// Build discovers the bead's drain worktree and branch and renders the note.
func Build(ctx context.Context, in Input) string {
	g := in.Git
	if g == nil {
		g = OSGit{}
	}
	dctx, cancel := context.WithTimeout(ctx, discoverTimeout)
	defer cancel()
	found, primary, searched, problems := discover(dctx, g, in.Run, in.Bead, in.Dirs)
	return render(in, found, primary, searched, problems)
}

func render(in Input, found []Work, primary string, searched, problems []string) string {
	var b strings.Builder
	if in.Escalate {
		b.WriteString(Marker + " findings: this bead was escalated by the pg-router-ccpool-handler, not by a person or by the worker.\n\n")
	} else {
		b.WriteString(Marker + " this bead was parked as human by the pg-router-ccpool-handler, not by a person or by the worker.\n\n")
	}
	fmt.Fprintf(&b, "Trigger: %s\n", in.Trigger)
	for _, d := range in.Detail {
		fmt.Fprintf(&b, "  %s\n", d)
	}
	sess := in.Session
	if in.Display != "" && in.Display != in.Session {
		sess += " (" + in.Display + ")"
	}
	fmt.Fprintf(&b, "Session: %s, role %s\n", orUnknown(sess), orUnknown(in.Role))
	b.WriteString("Drain work left behind:\n")
	if len(found) == 0 {
		fmt.Fprintf(&b, "  none found for %s (searched: %s)\n", in.Bead, orNone(strings.Join(searched, ", ")))
	}
	for _, w := range found {
		b.WriteString("  - " + describe(w, primary) + "\n")
	}
	for _, p := range problems {
		fmt.Fprintf(&b, "  (not determined: %s)\n", p)
	}
	b.WriteString("\nNo person-question was identified. This is resume-or-land work, not a decision: ")
	b.WriteString("resume the work from the worktree or branch above, or land its commits, and release the bead. ")
	if in.Escalate {
		b.WriteString("The escalation-triager picks this bead up; it, not this note, decides whether a person is needed.\n")
	} else {
		b.WriteString("Do not wait for a person to answer anything.\n")
	}
	return b.String()
}

func describe(w Work, primary string) string {
	var loc string
	switch {
	case w.Path != "" && w.Branch != "":
		loc = fmt.Sprintf("worktree %s (branch %s)", w.Path, w.Branch)
	case w.Path != "":
		loc = fmt.Sprintf("worktree %s (detached HEAD)", w.Path)
	default:
		loc = fmt.Sprintf("branch %s (no worktree)", w.Branch)
	}
	ahead := "commits ahead of the primary branch: not determined"
	if w.AheadKnown {
		switch w.Ahead {
		case 0:
			ahead = fmt.Sprintf("no commits ahead of %s", primary)
		default:
			ahead = fmt.Sprintf("%d commit(s) ahead of %s", w.Ahead, primary)
		}
	}
	s := loc + ": " + ahead
	if w.Path != "" {
		s += "; uncommitted changes: " + orUnknown(w.Dirty)
	}
	return s
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func orNone(s string) string {
	if s == "" {
		return "no directory known"
	}
	return s
}

// discover finds the worktrees and branches belonging to bead in dirs. It
// returns what it found, the primary branch name used for the ahead counts, the
// directories it searched and a list of things it could not determine.
func discover(ctx context.Context, g Git, run cmdrun.Runner, bead string, dirs []string) (found []Work, primary string, searched, problems []string) {
	if bead == "" {
		return nil, "", nil, []string{"no bead id"}
	}
	seen := map[string]bool{}
	seenDir := map[string]bool{}
	queue := append([]string(nil), dirs...)
	for i := 0; i < len(queue); i++ {
		dir := queue[i]
		if dir == "" || seenDir[dir] {
			continue
		}
		seenDir[dir] = true
		searched = append(searched, dir)
		if ctx.Err() != nil {
			problems = append(problems, "discovery timed out")
			break
		}
		out, err := gitOut(ctx, g, dir, "worktree", "list", "--porcelain")
		if err != nil {
			// A directory that is not itself a git checkout (the workspace root
			// holding the repos) is searched through its child checkouts.
			if kids := childRepos(dir); len(kids) > 0 {
				queue = append(queue, kids...)
				continue
			}
			problems = append(problems, fmt.Sprintf("worktree list in %s failed", dir))
			continue
		}
		if primary == "" {
			primary = primaryBranch(ctx, g, dir)
		}
		haveBranch := false
		for _, e := range parseWorktrees(out) {
			if e.branch != drainBranchPrefix+bead && filepath.Base(e.path) != bead {
				continue
			}
			if e.branch == drainBranchPrefix+bead {
				haveBranch = true
			}
			if seen[e.path] {
				continue
			}
			seen[e.path] = true
			found = append(found, measure(ctx, g, dir, primary, e.path, e.branch))
		}
		if !haveBranch && !seen["branch:"+drainBranchPrefix+bead] {
			if branchExists(ctx, g, dir, bead) {
				seen["branch:"+drainBranchPrefix+bead] = true
				found = append(found, measure(ctx, g, dir, primary, "", drainBranchPrefix+bead))
			}
		}
	}
	for _, path := range leasedWorktrees(ctx, run, bead) {
		if seen[path] {
			continue
		}
		if r, err := filepath.EvalSymlinks(path); err == nil && seen[r] {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue // leased but the directory is gone
		}
		seen[path] = true
		if primary == "" {
			primary = primaryBranch(ctx, g, path)
		}
		// The lease records the branch it was created on; the worktree's own
		// HEAD is the truth, and no symbolic ref means a detached HEAD.
		branch := ""
		if out, err := gitOut(ctx, g, path, "symbolic-ref", "--short", "--quiet", "HEAD"); err == nil {
			branch = strings.TrimSpace(out)
		}
		found = append(found, measure(ctx, g, path, primary, path, branch))
	}
	if primary == "" {
		primary = "main"
	}
	return found, primary, searched, problems
}

// leasedWorktrees returns the worktree paths pg-gwm has leased for bead (the
// lease metadata's "bead" key), in list order. Any failure (pg-gwm missing,
// non-zero exit, unparsable output) yields none, so discovery degrades to the
// branch match.
func leasedWorktrees(ctx context.Context, run cmdrun.Runner, bead string) []string {
	if run == nil {
		run = cmdrun.Exec
	}
	res := run(ctx, cmdrun.Call{Name: "pg-gwm", Args: []string{"list"}, Timeout: gitTimeout, WaitDelay: gitWaitDelay})
	if !res.OK() {
		return nil
	}
	var entries []struct {
		Path     string `json:"worktree_path"`
		Metadata struct {
			Bead string `json:"bead"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(res.Stdout, &entries); err != nil {
		return nil
	}
	var paths []string
	for _, e := range entries {
		if e.Path != "" && e.Metadata.Bead == bead {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

func measure(ctx context.Context, g Git, dir, primary, path, branch string) Work {
	w := Work{Path: path, Branch: branch, Dir: dir, Dirty: "unknown"}
	if branch != "" && primary != "" {
		out, err := gitOut(ctx, g, dir, "rev-list", "--count", primary+".."+branch)
		if err == nil {
			if n, perr := strconv.Atoi(strings.TrimSpace(out)); perr == nil {
				w.Ahead, w.AheadKnown = n, true
			}
		}
	}
	if branch != "" && primary != "" {
		w.Commits, w.CommitsNote = commitSubjects(ctx, g, dir, primary, branch)
		w.Files, w.FilesTotal, w.FilesNote = changedFiles(ctx, g, dir, primary, branch)
	}
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			if out, err := gitOut(ctx, g, path, "status", "--porcelain"); err == nil {
				w.Dirty = "no"
				if strings.TrimSpace(out) != "" {
					w.Dirty = "yes"
				}
			}
		}
	}
	return w
}

// commitSubjects returns the subject lines of primary..branch, newest first,
// at most MaxSubjects of them; the note says why when git could not be read.
func commitSubjects(ctx context.Context, g Git, dir, primary, branch string) (subjects []string, note string) {
	out, err := gitOut(ctx, g, dir, "log", "--format=%s", "--max-count="+strconv.Itoa(MaxSubjects), primary+".."+branch)
	if err != nil {
		return nil, "commit subjects not determined"
	}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && len(subjects) < MaxSubjects {
			subjects = append(subjects, l)
		}
	}
	return subjects, ""
}

// changedFiles returns the names of the files primary...branch changes (at
// most MaxFiles of them) and how many there are in all.
func changedFiles(ctx context.Context, g Git, dir, primary, branch string) (files []string, total int, note string) {
	out, err := gitOut(ctx, g, dir, "diff", "--name-only", primary+"..."+branch)
	if err != nil {
		return nil, 0, "changed files not determined"
	}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		total++
		if len(files) < MaxFiles {
			files = append(files, l)
		}
	}
	return files, total, ""
}

// primaryBranch resolves the repo's primary branch: the
// pgii-integrate-branch.primaryBranch config, else origin's HEAD, else main.
// A name that is not a local branch makes the ahead count "not determined".
func primaryBranch(ctx context.Context, g Git, dir string) string {
	name := ""
	if out, err := gitOut(ctx, g, dir, "config", "--get", "pgii-integrate-branch.primaryBranch"); err == nil {
		name = strings.TrimSpace(out)
	}
	if name == "" {
		if out, err := gitOut(ctx, g, dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
			name = strings.TrimPrefix(strings.TrimSpace(out), "origin/")
		}
	}
	if name == "" {
		name = "main"
	}
	return name
}

func gitOut(ctx context.Context, g Git, dir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	return g.Output(cctx, dir, args...)
}

type wtEntry struct{ path, branch string }

// parseWorktrees reads `git worktree list --porcelain`.
func parseWorktrees(out string) []wtEntry {
	var res []wtEntry
	var cur *wtEntry
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			res = append(res, wtEntry{path: strings.TrimPrefix(line, "worktree ")})
			cur = &res[len(res)-1]
		case strings.HasPrefix(line, "branch ") && cur != nil:
			cur.branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	return res
}

// branchExists reports whether dir's repository has the local branch
// drain/<bead>.
func branchExists(ctx context.Context, g Git, dir, bead string) bool {
	_, err := gitOut(ctx, g, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+drainBranchPrefix+bead)
	return err == nil
}

// childRepos returns the immediate subdirectories of dir that are git
// checkouts (carry a .git entry), sorted by name. A directory that cannot be
// read has none.
func childRepos(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var kids []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
			kids = append(kids, p)
		}
	}
	return kids
}
