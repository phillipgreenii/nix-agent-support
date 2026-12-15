package manager

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// Restored says a lease put saved work back: the preserved branch whose
// changes now sit in the worktree as staged changes, and every preserved
// branch deleted because of it (the restored one and any duplicate).
type Restored struct {
	Branch  string   `json:"branch"`
	Removed []string `json:"removed"`
}

// PreservedContext describes a preserved branch of the leased branch that was
// NOT restored (the branch moved since the reap, or the preserved branch
// carries more than one extra commit), so the requester can resolve it.
type PreservedContext struct {
	Branch string `json:"branch"`
	Name   string `json:"name"`
	At     string `json:"at"`
	// Commits is how many commits the preserved branch has beyond the commit
	// it was built on.
	Commits int `json:"commits"`
	// Ahead and Behind compare the leased branch with that commit: Ahead is
	// the commits the branch has that it lacks, Behind the commits it has
	// that the branch lacks. Null when the commit is unknown.
	Ahead  *int `json:"ahead"`
	Behind *int `json:"behind"`
	// Files are the paths the preserved work touches.
	Files []string `json:"files"`
}

// restoreOutcome is what restorePreserved did, for the lease to record.
type restoreOutcome struct {
	restored   string
	remove     []string // preserved branches to delete once the lease is recorded
	unrestored []PreservedContext
	warnings   []string
}

// candidate is one preserved branch of the leased branch, read from git.
type candidate struct {
	rec     state.Preserved
	tree    string
	parent  string // first parent of the preserved tip
	base    string // the commit the saved work was built on
	commits int    // commits beyond base
}

func (c candidate) exact(tip string) bool {
	return c.base == tip && c.parent == tip && c.commits == 1
}

// restorePreserved is the restore step of a lease for a branch, run in dir,
// the freshly provisioned (clean) worktree with that branch checked out. It
// matches on the branch recorded when the work was saved, never on the branch
// name text and never on anything about who held the lease. A preserved branch
// built directly on the branch's current tip, with exactly one extra commit,
// is put back as staged changes (the same state as leasing it and running
// git reset --soft HEAD~1). Others are listed, never restored. Nothing here
// fails the lease: a git error leaves the preserved branches as they were.
func (m *Manager) restorePreserved(ctx context.Context, dir, branch, leaseName string) restoreOutcome {
	var out restoreOutcome
	st, err := m.Store.ReadUnlocked()
	if err != nil || len(st.Preserved) == 0 {
		return out
	}
	tip := m.headOf(ctx, dir)
	if tip == "" {
		return out
	}
	var cands []candidate
	for _, p := range st.Preserved {
		// A record without the original branch (written by an older build)
		// matches only by lease name.
		if p.OriginalBranch != branch && (p.OriginalBranch != "" || p.Name == "" || p.Name != leaseName) {
			continue
		}
		if c, ok := m.readCandidate(ctx, p, tip); ok {
			cands = append(cands, c)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].rec.At.After(cands[j].rec.At) })

	var winner *candidate
	for i := range cands {
		if cands[i].exact(tip) {
			winner = &cands[i]
			break
		}
	}
	if winner != nil {
		if _, err := m.git(ctx, dir, "read-tree", "-m", "-u", "HEAD", winner.rec.Branch); err != nil {
			// Put the clean checkout back and leave every preserved branch.
			_, _ = m.git(context.WithoutCancel(ctx), dir, "reset", "--hard", "HEAD")
			out.warnings = append(out.warnings, fmt.Sprintf("could not restore the saved work on %s: %v", winner.rec.Branch, err))
			winner = nil
		}
	}
	for i := range cands {
		c := cands[i]
		switch {
		case winner != nil && c.rec.Branch == winner.rec.Branch:
			out.restored = c.rec.Branch
			out.remove = append(out.remove, c.rec.Branch)
		case winner != nil && c.exact(tip) && c.tree == winner.tree:
			out.remove = append(out.remove, c.rec.Branch) // the same work saved twice
		default:
			out.unrestored = append(out.unrestored, m.describe(ctx, c, tip))
		}
	}
	return out
}

// readCandidate reads p's branch from git; ok is false when the branch is
// gone or git cannot answer.
func (m *Manager) readCandidate(ctx context.Context, p state.Preserved, tip string) (candidate, bool) {
	c := candidate{rec: p}
	ref := "refs/heads/" + p.Branch
	tree, err := m.git(ctx, m.Repo.Main, "rev-parse", "--verify", "-q", ref+"^{tree}")
	if err != nil {
		return c, false
	}
	c.tree = strings.TrimSpace(tree)
	parent, err := m.git(ctx, m.Repo.Main, "rev-parse", "--verify", "-q", ref+"^")
	if err != nil {
		return c, false
	}
	c.parent = strings.TrimSpace(parent)
	c.base = p.Parent
	if c.base == "" {
		if mb, err := m.git(ctx, m.Repo.Main, "merge-base", tip, ref); err == nil {
			c.base = strings.TrimSpace(mb)
		} else {
			c.base = c.parent
		}
	}
	n, err := m.git(ctx, m.Repo.Main, "rev-list", "--count", c.base+".."+ref)
	if err != nil {
		return c, false
	}
	c.commits, _ = strconv.Atoi(strings.TrimSpace(n))
	return c, true
}

// describe is the lease-output context for a preserved branch left alone.
func (m *Manager) describe(ctx context.Context, c candidate, tip string) PreservedContext {
	d := PreservedContext{
		Branch: c.rec.Branch, Name: c.rec.Name, At: rfc3339(c.rec.At), Commits: c.commits, Files: []string{},
	}
	count := func(rng string) *int {
		out, err := m.git(ctx, m.Repo.Main, "rev-list", "--count", rng)
		if err != nil {
			return nil
		}
		n, err := strconv.Atoi(strings.TrimSpace(out))
		if err != nil {
			return nil
		}
		return &n
	}
	d.Ahead, d.Behind = count(c.base+".."+tip), count(tip+".."+c.base)
	if out, err := m.git(ctx, m.Repo.Main, "diff", "--name-only", c.base, "refs/heads/"+c.rec.Branch); err == nil {
		for _, f := range strings.Split(out, "\n") {
			if f = strings.TrimSpace(f); f != "" {
				d.Files = append(d.Files, f)
			}
		}
	}
	return d
}

// dropRestored deletes the preserved branches in o.remove and their records,
// under the lock lk the caller holds, and reports the ones deleted. A branch
// git will not delete keeps its record.
func (m *Manager) dropRestored(ctx context.Context, lk *state.Locked, o *restoreOutcome) []string {
	var gone []string
	for _, b := range o.remove {
		if _, err := m.git(ctx, m.Repo.Main, "branch", "-D", b); err != nil {
			o.warnings = append(o.warnings, fmt.Sprintf("could not delete the restored preserved branch %s: %v", b, err))
			continue
		}
		gone = append(gone, b)
	}
	if len(gone) == 0 {
		return nil
	}
	set := map[string]bool{}
	for _, b := range gone {
		set[b] = true
	}
	kept := lk.State().Preserved[:0]
	for _, p := range lk.State().Preserved {
		if !set[p.Branch] {
			kept = append(kept, p)
		}
	}
	lk.State().Preserved = kept
	return gone
}

var _ = time.Second
