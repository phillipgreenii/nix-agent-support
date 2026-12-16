package metrics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/repo"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// PreservedPrefix is the ref prefix of preserved branches.
const PreservedPrefix = "refs/heads/pg-gwm/dirty-reaped-"

const gitTimeout = 30 * time.Second

// Collector reads the files the commands leave and builds a Snapshot. The
// zero value of an optional field means the production default.
type Collector struct {
	Version      string
	ConfigPath   string
	RegistryPath string
	CountersPath string
	ReaperPath   string
	// UnmanagedPath is the audit count file; empty or missing omits the gauge.
	UnmanagedPath string
	Git           gitrun.Git
	// GitBudget bounds all git work of one Collect; zero means only the
	// per-call gitTimeout. When it ends, git-derived values of the remaining
	// repositories are omitted and the file-derived ones are still served.
	GitBudget time.Duration
	Now       func() time.Time
	FreeBytes func(string) (uint64, error)
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// existingAncestor is the nearest ancestor of p (or p) that exists.
func existingAncestor(p string) string {
	for p != "/" && p != "." {
		if _, err := provision.FreeBytes(p); err == nil {
			return p
		}
		p = filepath.Dir(p)
	}
	return p
}

// Collect gathers one scrape. It never takes a repository lock and never
// fails: what cannot be read is omitted.
func (c Collector) Collect(ctx context.Context) Snapshot {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	free := c.FreeBytes
	if free == nil {
		free = provision.FreeBytes
	}
	if c.GitBudget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.GitBudget)
		defer cancel()
	}
	snap := Snapshot{Version: c.Version, ConfigValid: true, CollectedAt: now}
	cfg, err := config.Load(c.ConfigPath)
	if err != nil {
		cfg, snap.ConfigValid = config.File{}, false
	}
	paths := map[string]bool{}
	for k := range cfg.Repos {
		paths[realPath(k)] = true
	}
	if entries, err := (state.Registry{Path: c.RegistryPath}).List(); err == nil {
		for _, e := range entries {
			paths[realPath(e.Main)] = true
		}
	}
	order := make([]string, 0, len(paths))
	for p := range paths {
		order = append(order, p)
	}
	sort.Strings(order)

	snap.Unmanaged = readUnmanaged(c.UnmanagedPath)
	rec, rerr := state.ReadReaperRecord(c.ReaperPath)
	if rerr == nil && rec.LastSuccess != nil {
		a := now.Sub(*rec.LastSuccess).Seconds()
		snap.ReaperLastSuccessAge = &a
	}
	counters, cerr := state.Counters{Path: c.CountersPath}.Read()
	reapAge := func(label string) *float64 {
		if rerr != nil {
			return nil
		}
		e, ok := rec.Repos[label]
		if !ok {
			return nil
		}
		a := now.Sub(e.At).Seconds()
		return &a
	}

	incomplete := func(label string) *int {
		if rerr != nil {
			return nil
		}
		e, ok := rec.Repos[label]
		if !ok {
			return nil
		}
		n := e.IncompleteRuns
		return &n
	}

	for _, p := range order {
		rp, err := repo.FromMain(p)
		if err != nil {
			label := repo.PathLabel(p)
			snap.Repos = append(snap.Repos, Repo{Label: label, Unreachable: true, LastReapAge: reapAge(label), IncompleteRuns: incomplete(label)})
			continue
		}
		r := Repo{Label: rp.Label, LastReapAge: reapAge(rp.Label), IncompleteRuns: incomplete(rp.Label)}
		if cerr == nil {
			r.Counters = counters.Repos[rp.Label]
		}
		rc := cfg.For(rp)
		if rc.FreeSpaceFloor != nil {
			f := *rc.FreeSpaceFloor
			r.FloorBytes = &f
		}
		if b, err := free(existingAncestor(rc.WorktreeRoot)); err == nil {
			r.FreeBytes = &b
		}
		r.Preserved = c.preserved(ctx, rp.Main)
		if st, err := state.Open(rp.CommonDir).ReadUnlocked(); err == nil {
			r.HaveState = true
			r.Entries = st.Worktrees
			r.Worktrees = map[string]int{}
			for _, w := range st.Worktrees {
				eff := w.Effective(now)
				r.Worktrees[string(eff)]++
				if eff == state.Broken {
					r.Broken++
				}
				if w.Lease == nil {
					continue
				}
				switch {
				case eff == state.LeaseExpired && w.Lease.Expiry != nil:
					if a := now.Sub(*w.Lease.Expiry).Seconds(); a > r.OldestExpired {
						r.OldestExpired = a
					}
				case eff == state.Leased && w.Lease.Expiry == nil:
					if a := now.Sub(w.Lease.Acquired).Seconds(); a > r.OldestNoExpiry {
						r.OldestNoExpiry = a
					}
				}
			}
		}
		snap.Repos = append(snap.Repos, r)
	}
	return snap
}

// readUnmanaged reads the audit count file; nil when it is absent, unreadable
// or holds no non-negative count.
func readUnmanaged(path string) *int {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var rec struct {
		Count *int `json:"count"`
	}
	if json.Unmarshal(b, &rec) != nil || rec.Count == nil || *rec.Count < 0 {
		return nil
	}
	return rec.Count
}

// abandoned holds the repositories whose preserved-branch git call outlived a
// scrape's budget and is still winding down (a cancelled git gets a SIGTERM
// grace before SIGKILL). A later scrape skips such a repository instead of
// stacking another git process on a starved host.
var abandoned sync.Map

type gitResult struct {
	out string
	err error
}

// preserved counts the preserved branches by their refs; nil when git fails,
// when ctx ends first, or when an earlier abandoned call for main still runs.
// It returns as soon as ctx ends: the git call is not waited for, because a
// starved git can ignore its cancellation for the whole SIGTERM grace.
func (c Collector) preserved(ctx context.Context, main string) *int {
	if ctx.Err() != nil {
		return nil
	}
	if _, busy := abandoned.LoadOrStore(main, true); busy {
		return nil
	}
	done := make(chan gitResult, 1)
	go func() {
		out, err := c.Git.Exec(ctx, main, gitTimeout, "for-each-ref", "--format=%(refname)", "refs/heads/pg-gwm/")
		abandoned.Delete(main)
		done <- gitResult{out, err}
	}()
	var res gitResult
	select {
	case res = <-done:
	case <-ctx.Done():
		return nil
	}
	if res.err != nil {
		return nil
	}
	n := 0
	for _, l := range strings.Split(res.out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), PreservedPrefix) {
			n++
		}
	}
	return &n
}
