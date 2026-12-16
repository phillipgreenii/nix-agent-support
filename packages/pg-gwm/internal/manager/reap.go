package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/gitrun"
	"github.com/phillipgreenii/pg-gwm/internal/provision"
	"github.com/phillipgreenii/pg-gwm/internal/repo"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// Reap outcomes.
const (
	ReapCompleted   = "completed"
	ReapSkipped     = "skipped"
	ReapDeadline    = "deadline"
	ReapUnreachable = "unreachable"
	ReapError       = "error"
)

// ReapOptions says how a reap runs. A zero Deadline means none.
type ReapOptions struct {
	DryRun   bool
	Deadline time.Time
}

// ReapResult is one repository's reap. Repo is the main checkout's path; the
// lists hold worktree ids, except Preserved, which holds preserved branch
// names (with a dry run, the names the run would write).
type ReapResult struct {
	Repo      string   `json:"repo"`
	Removed   []string `json:"removed"`
	Kept      []string `json:"kept"`
	Preserved []string `json:"preserved"`
	Broken    []string `json:"broken"`
	Created   []string `json:"created"`
	Warnings  []string `json:"warnings"`
	Outcome   string   `json:"outcome"`
	// Started is when the reap began; StepsMS holds the milliseconds each
	// step took (drop, retry, reclaim, check, create), so a slow reap shows
	// where the time went.
	Started time.Time        `json:"started"`
	StepsMS map[string]int64 `json:"steps_ms"`
}

func (r *ReapResult) normalize() {
	for _, p := range []*[]string{&r.Removed, &r.Kept, &r.Preserved, &r.Broken, &r.Created, &r.Warnings} {
		if *p == nil {
			*p = []string{}
		}
	}
	if r.StepsMS == nil {
		r.StepsMS = map[string]int64{}
	}
}

// severity orders outcomes; error is the worst.
func severity(o string) int {
	switch o {
	case ReapSkipped:
		return 1
	case ReapUnreachable:
		return 2
	case ReapDeadline:
		return 3
	case ReapError:
		return 4
	}
	return 0
}

type reaper struct {
	m       *Manager
	ctx     context.Context
	o       ReapOptions
	res     ReapResult
	errored bool
	late    bool // the deadline passed
	// retryUntil ends the retry step's share of the reap deadline; zero means
	// no bound (a reap without a deadline).
	retryUntil time.Time
	// standbyHold releases the operation hold of the standby being created.
	standbyHold func()
	// floorWarned is set once the create-floor warning was written.
	floorWarned bool
}

func (r *reaper) warn(format string, args ...any) {
	r.res.Warnings = append(r.res.Warnings, fmt.Sprintf(format, args...))
}

func (r *reaper) fail(format string, args ...any) {
	r.errored = true
	r.warn(format, args...)
}

// timed runs f and adds its duration to the step's total.
func (r *reaper) timed(step string, f func()) {
	t0 := r.m.nowWall()
	f()
	if r.res.StepsMS == nil {
		r.res.StepsMS = map[string]int64{}
	}
	r.res.StepsMS[step] += r.m.nowWall().Sub(t0).Milliseconds()
}

// poolFull reports whether min is set and that many worktrees are ready.
func (r *reaper) poolFull() bool {
	min := r.m.Cfg.Min
	if min == nil {
		return false
	}
	st, err := r.m.Store.ReadUnlocked()
	if err != nil {
		return false
	}
	ready := 0
	for _, w := range st.Worktrees {
		if w.Status == state.Available || w.Status == state.Creating {
			ready++
		}
	}
	return ready >= *min
}

// stop reports whether the run must end: the deadline passed or the command
// was interrupted. Callers ask it only while work remains, so a true answer
// for the deadline means that work was left undone.
func (r *reaper) stop() bool {
	if r.ctx.Err() != nil {
		return true
	}
	if !r.o.Deadline.IsZero() && !r.m.nowWall().Before(r.o.Deadline) {
		r.late = true
		return true
	}
	return false
}

// withinDeadline derives from parent a context that ends when the run
// deadline passes, measured on the manager's clock, so an in-flight git
// cannot outlast the run. hit reports, after the work, that the deadline (not
// the parent) ended it. With no deadline the parent is returned unchanged.
func (r *reaper) withinDeadline(parent context.Context) (ctx context.Context, cancel context.CancelFunc, hit func() bool) {
	if r.o.Deadline.IsZero() {
		return parent, func() {}, func() bool { return false }
	}
	remaining := r.o.Deadline.Sub(r.m.nowWall())
	if remaining < 0 {
		remaining = 0
	}
	ctx, cancel = context.WithTimeout(parent, remaining)
	return ctx, cancel, func() bool { return parent.Err() == nil && ctx.Err() != nil }
}

func (m *Manager) nowWall() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

// isGitSlow reports whether err is ErrGitSlow: git timed out and the
// worktree was left as it was.
func isGitSlow(err error) bool {
	var ce *Error
	return errors.As(err, &ce) && ce.Details["holder"] == "slow git"
}

func isBroken(err error) bool {
	var ce *Error
	return errors.As(err, &ce) && ce.Code == CodeBroken
}

// Reap reclaims, repairs and tops up the repository's worktrees (INV-GWM-23,
// INV-GWM-30), in this order: single-flight on reap.lock (held: skipped); a
// missing worktree-root (unreachable); records whose directory is gone;
// operations that died (broken); one retry of every broken worktree; every
// released and expired worktree; the unsaved-work check of the available ones
// and the removal of those above max; standbys up to min. It stops at the
// deadline. A repository lock not taken within lock-wait returns the busy
// error with Outcome skipped. With DryRun nothing is written and no worktree
// is touched; the result says what a run would do.
func (m *Manager) Reap(ctx context.Context, o ReapOptions) (ReapResult, error) {
	r := &reaper{m: m, ctx: ctx, o: o, res: ReapResult{Repo: m.Repo.Main, Outcome: ReapCompleted, Started: m.nowWall().UTC()}}
	res, err := r.run()
	res.normalize()
	return res, err
}

func (r *reaper) run() (ReapResult, error) {
	m := r.m
	rel, err := m.Store.HoldReap(r.ctx)
	if errors.Is(err, state.ErrBusy) {
		r.res.Outcome = ReapSkipped
		return r.res, nil
	}
	if err != nil {
		r.res.Outcome = ReapError
		return r.res, ErrInternal(err)
	}
	defer rel()

	st, err := m.Store.ReadUnlocked()
	if err != nil {
		r.res.Outcome = ReapError
		return r.res, ErrInternal(err)
	}
	// A missing worktree-root while worktrees are recorded means their volume
	// is gone: change nothing. A repository that never made one has nothing
	// to lose, and standbys create the root.
	if _, serr := os.Stat(m.Cfg.WorktreeRoot); errors.Is(serr, os.ErrNotExist) && len(st.Worktrees) > 0 {
		r.res.Outcome = ReapUnreachable
		r.warn("worktree-root %s is missing; nothing was changed", m.Cfg.WorktreeRoot)
		if !r.o.DryRun {
			r.record()
		}
		return r.res, nil
	}
	before := map[string]bool{}
	for _, p := range st.Preserved {
		before[p.Branch] = true
	}

	if r.o.DryRun {
		r.dry(st)
		return r.finish(), nil
	}

	if r.stop() {
		return r.finish(), r.interrupted()
	}
	if err := r.markBroken(); err != nil {
		if isBusy(err) {
			r.res.Outcome = ReapSkipped
			return r.res, err
		}
		r.fail("%v", err)
		return r.finish(), nil
	}
	r.timed("drop", r.dropMissing)
	r.timed("retry", r.retryBroken)
	r.timed("reclaim", r.reclaimAll)
	r.timed("check", r.checkAvailable)
	r.timed("create", r.standbys)
	r.timed("trash", r.sweepTrash)

	if after, err := m.Store.ReadUnlocked(); err == nil {
		for _, p := range after.Preserved {
			if !before[p.Branch] {
				r.res.Preserved = append(r.res.Preserved, p.Branch)
			}
		}
	}
	res := r.finish()
	if ctx := r.ctx.Err(); ctx != nil {
		return res, r.interrupted()
	}
	r.res = res
	r.record()
	return r.res, nil
}

func (r *reaper) interrupted() error {
	if r.ctx.Err() == nil {
		return nil
	}
	return ErrInterrupted("interrupted during reap")
}

func isBusy(err error) bool {
	var ce *Error
	return errors.As(err, &ce) && ce.Name == "busy"
}

// finish settles the outcome.
func (r *reaper) finish() ReapResult {
	switch {
	case r.errored:
		r.res.Outcome = ReapError
	case r.late:
		r.res.Outcome = ReapDeadline
	}
	return r.res
}

// record writes the reap event, the counters and the repository's entry in
// reaper.json (never for a dry run or a skipped reap).
func (r *reaper) record() {
	m, res := r.m, r.res
	m.event(state.Event{
		Kind: "reap", Outcome: res.Outcome,
		Details: map[string]any{
			"removed": len(res.Removed), "kept": len(res.Kept), "preserved": len(res.Preserved),
			"broken": len(res.Broken), "created": len(res.Created), "warnings": res.Warnings,
			"started": res.Started, "steps_ms": res.StepsMS,
		},
	})
	if m.Counters.Path != "" {
		m.Counters.Reaped(r.ctx, m.Repo.Label, len(res.Removed), len(res.Kept))
	}
	_ = state.UpdateRepoReap(r.ctx, state.ReaperPath(), m.reapEntry(res))
}

func (m *Manager) reapEntry(res ReapResult) state.RepoReap {
	return state.RepoReap{
		Label: m.Repo.Label, At: m.now(), Outcome: res.Outcome,
		Removed: len(res.Removed), Kept: len(res.Kept), Preserved: len(res.Preserved),
		Broken: len(res.Broken), Created: len(res.Created),
		Started: res.Started.UTC(),
	}
}

// held reports whether some command holds the operation hold of worktree id.
func (r *reaper) held(id string) bool {
	h, err := r.m.Store.OpHeld(r.ctx, id)
	return err != nil || h
}

// markBroken is step 4 (and finds step 3's records): under the lock it marks
// every Preparing, Creating or Reclaiming record no command holds as broken.
func (r *reaper) markBroken() error {
	m := r.m
	lk, err := m.lockRepo(r.ctx)
	if err != nil {
		return err
	}
	defer lk.Unlock()
	changed := false
	for i := range lk.State().Worktrees {
		w := &lk.State().Worktrees[i]
		switch w.Status {
		case state.Preparing, state.Creating, state.Reclaiming:
		default:
			continue
		}
		if r.held(w.ID) {
			continue
		}
		// Nothing holds it, so its creator is dead; a git it left running
		// would write into the directory while it is removed.
		orphan := m.killOrphanCreate(r.ctx, w.Path)
		if _, err := os.Lstat(w.Path); errors.Is(err, os.ErrNotExist) {
			continue // dropMissing handles it
		}
		reason := "the operation on it died before it finished"
		if orphan {
			reason = "the command that was creating it died; its git was stopped"
		}
		ev := state.Event{Kind: "broken", WorktreeID: w.ID, Outcome: "error", Details: map[string]any{"reason": reason}}
		if w.Lease != nil {
			ev.LeaseID, ev.Name, ev.Owner = w.Lease.ID, w.Lease.Name, w.Lease.Owner
		}
		w.Status, w.Reason, w.Lease, w.StatusSince = state.Broken, reason, nil, m.now()
		w.LastBranch, w.ReleasedHead = "", ""
		changed = true
		m.event(ev)
	}
	if changed {
		return lk.Commit()
	}
	return nil
}

// dropMissing is step 3: a record no command holds whose directory is gone is
// unlocked, its registration pruned, and the record dropped; its branch stays.
func (r *reaper) dropMissing() {
	m := r.m
	st, err := m.Store.ReadUnlocked()
	if err != nil {
		r.fail("%v", err)
		return
	}
	var ids []string
	paths := map[string]string{}
	for _, w := range st.Worktrees {
		if _, err := os.Lstat(w.Path); errors.Is(err, os.ErrNotExist) {
			ids = append(ids, w.ID)
			paths[w.ID] = w.Path
		}
	}
	var gone []string
	var releases []func()
	defer func() {
		for _, f := range releases {
			f()
		}
	}()
	for _, id := range ids {
		if r.stop() {
			return
		}
		rel, err := m.Store.HoldOp(r.ctx, id)
		if err != nil {
			continue
		}
		releases = append(releases, rel)
		_ = m.Prov.Unlock(r.ctx, paths[id]) // git may no longer register it
		gone = append(gone, id)
	}
	if len(gone) == 0 {
		return
	}
	if err := m.Prov.Prune(r.ctx); err != nil {
		r.fail("pruning registrations: %v", err)
		return
	}
	lk, cancel, err := m.lockDetached(r.ctx)
	if err != nil {
		r.fail("%v", err)
		return
	}
	defer cancel()
	defer lk.Unlock()
	keep := lk.State().Worktrees[:0]
	for _, w := range lk.State().Worktrees {
		drop := false
		for _, id := range gone {
			drop = drop || id == w.ID
		}
		if !drop {
			keep = append(keep, w)
			continue
		}
		ev := state.Event{Kind: "remove", WorktreeID: w.ID, Outcome: "ok", Details: map[string]any{"path": w.Path, "branch": w.Branch}}
		if w.Lease != nil {
			ev.LeaseID, ev.Name, ev.Owner = w.Lease.ID, w.Lease.Name, w.Lease.Owner
		}
		m.event(ev)
		r.res.Removed = append(r.res.Removed, w.ID)
	}
	lk.State().Worktrees = keep
	if err := lk.Commit(); err != nil {
		r.fail("%v", err)
	}
}

// retryBroken is step 5: each broken worktree gets one try, which preserves
// its work and removes it. A failure keeps the directory and is recorded in
// an event; the next reap tries again.
func (r *reaper) retryBroken() {
	m := r.m
	st, err := m.Store.ReadUnlocked()
	if err != nil {
		r.fail("%v", err)
		return
	}
	if !r.o.Deadline.IsZero() {
		r.retryUntil = m.nowWall().Add(r.o.Deadline.Sub(m.nowWall()) / retryShareDen)
		defer func() { r.retryUntil = time.Time{} }()
	}
	var broken []state.Worktree
	for _, w := range st.Worktrees {
		if w.Status == state.Broken {
			broken = append(broken, w)
		}
	}
	// Least recently tried first (never tried before any), so a removal that
	// keeps outlasting its bound does not take every reap's share.
	sort.SliceStable(broken, func(i, j int) bool { return broken[i].RetriedAt.Before(broken[j].RetriedAt) })
	for _, w := range broken {
		if r.stop() {
			return
		}
		if !r.retryUntil.IsZero() && !m.nowWall().Before(r.retryUntil) {
			r.warn("retry step used its share of the reap deadline; the remaining broken worktrees wait for the next reap")
			return
		}
		r.res.Broken = append(r.res.Broken, w.ID)
		rel, err := m.Store.HoldOp(r.ctx, w.ID)
		if err != nil {
			continue
		}
		m.killOrphanCreate(r.ctx, w.Path) // the hold is ours, so its creator is dead
		gitErr := r.removeWithin(w)
		r.settleRetry(w, gitErr)
		rel()
	}
}

// retryShareDen makes the retry step's share of the remaining reap deadline
// 1/retryShareDen, so one stuck retry cannot starve the create step.
// The reclaim step has no such share: see INV-GWM-32.
const retryShareDen = 2

// removeWithin is preserveAndRemove bounded by reap-item-timeout, so one slow
// removal cannot use up the whole reap deadline. A removal that outlasts the
// bound reports gitrun.ErrTimedOut, which settleRetry treats as slow git: the
// record stays for the next reap and this one moves on.
func (r *reaper) removeWithin(w state.Worktree) error {
	limit := r.m.Cfg.ReapItemTimeout
	dctx, dcancel, deadlineHit := r.withinDeadline(r.ctx)
	defer dcancel()
	ictx, cancel := dctx, func() {}
	if !limit.None && limit.D > 0 {
		ictx, cancel = context.WithTimeout(dctx, limit.D)
	}
	defer cancel()
	parentCtx := ictx
	if !r.retryUntil.IsZero() {
		var rcancel context.CancelFunc
		ictx, rcancel = context.WithTimeout(ictx, max(r.retryUntil.Sub(r.m.nowWall()), 0))
		defer rcancel()
	}
	item := *r
	item.ctx = ictx
	err := item.preserveAndRemove(w)
	if err != nil && ictx.Err() != nil && r.ctx.Err() == nil {
		started := removalStarted(err)
		if !deadlineHit() && parentCtx.Err() == nil {
			err = fmt.Errorf("removing %s outlasted the retry step's share of the reap deadline: %w", w.ID, gitrun.ErrTimedOut)
		} else if deadlineHit() {
			r.late = true
			err = fmt.Errorf("removing %s outlasted the reap deadline: %w", w.ID, gitrun.ErrTimedOut)
		} else {
			err = fmt.Errorf("removing %s outlasted reap-item-timeout %s: %w", w.ID, limit.D, gitrun.ErrTimedOut)
		}
		if started {
			err = markRemovalStarted(err)
		}
	}
	return err
}

// neverLeased reports whether no lease ever took w, so nothing was written
// into it on anyone's behalf. The record says so (NeverLeased); a record an
// older build wrote lacks the flag, and counts as never leased when the event
// log, which reaches back to the worktree's creation, holds no lease event
// for it.
func (m *Manager) neverLeased(w state.Worktree) bool {
	return w.NeverLeased || m.Store.NoLeaseEvent(w.ID, w.CreatedAt)
}

// transient reports whether err only shows that git was slow, or that another
// git process held a lock file (such as index.lock) that the stale-lock sweep
// rightly left alone and that clears by itself. Neither says anything about
// the worktree's condition.
func transient(err error) bool {
	return errors.Is(err, gitrun.ErrTimedOut) || errors.Is(err, gitrun.ErrStaleLock)
}

func (r *reaper) preserveAndRemove(w state.Worktree) error {
	m := r.m
	w.Lease = nil
	if !m.registered(r.ctx, w.Path) {
		// git no longer knows the directory, so there is nothing for it to
		// preserve and every git command inside it fails: delete what is
		// left and forget the registration.
		if err := m.moveAside(w); err != nil {
			return err
		}
		_ = m.Prov.Unlock(r.ctx, w.Path) // a locked leftover registration blocks the prune
		return m.Prov.Prune(r.ctx)
	}
	// A stale index.lock makes every git command below (the half-removed
	// check and the preserving git add -A) fail as retry-later, so it is
	// swept first; the sweep leaves a young or non-empty lock alone.
	if _, err := m.Prov.RemoveStaleIndexLock(w.Path, m.Cfg.IndexLockStaleAfter.D); err != nil {
		return err
	}
	// A removal that already unlocked the worktree may have been killed
	// partway: what it deleted is not work, and any work was preserved
	// before it began, so the retry goes straight to removal.
	// A record an older build wrote has no such flag: an unlocked worktree
	// whose only change is deleted tracked files is the same half-removed
	// tree (a leased or pooled worktree is locked).
	if !m.neverLeased(w) && !w.RemovalStarted {
		half, err := m.halfRemoved(r.ctx, w)
		if err != nil {
			return err
		}
		if half {
			w.RemovalStarted = true
		}
	}
	if !m.neverLeased(w) && !w.RemovalStarted {
		pw := w
		if b, ok := m.liveBranch(r.ctx, pw.Path); ok {
			pw.Branch = b
		}
		if _, err := m.preserveIfNeeded(r.ctx, pw); err != nil {
			return err
		}
	}
	if w.RemovalStarted {
		return m.removeAside(r.ctx, w)
	}
	return m.removeWorktree(r.ctx, w.Path)
}

// sweepTrash deletes the trees that removeAside renamed into the trash
// directory. It is the last step of a reap and is bounded by the reap
// deadline, not by reap-item-timeout: a tree it does not finish stays for the
// next reap, and nothing waits on it (the worktree's record is already gone).
func (r *reaper) sweepTrash() {
	m := r.m
	entries, err := os.ReadDir(m.trashDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if r.ctx.Err() != nil || (!r.o.Deadline.IsZero() && !m.nowWall().Before(r.o.Deadline)) {
			return
		}
		path := filepath.Join(m.trashDir(), e.Name())
		done := make(chan error, 1)
		go func() { done <- os.RemoveAll(path) }()
		var timeout <-chan time.Time
		if !r.o.Deadline.IsZero() {
			t := time.NewTimer(r.o.Deadline.Sub(m.nowWall()))
			defer t.Stop()
			timeout = t.C
		}
		select {
		case err := <-done:
			if err != nil {
				r.warn("deleting %s: %v", path, err)
			}
		case <-timeout:
			r.warn("deleting %s continues in the next reap", path)
			return
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *reaper) settleRetry(w state.Worktree, gitErr error) {
	m := r.m
	lk, cancel, err := m.lockDetached(r.ctx)
	if err != nil {
		r.fail("%v", err)
		return
	}
	defer cancel()
	defer lk.Unlock()
	st := lk.State()
	for i := range st.Worktrees {
		if st.Worktrees[i].ID != w.ID {
			continue
		}
		if gitErr != nil {
			// Recorded even for slow git, so the next reap tries another
			// broken worktree first (retryBroken's rotation).
			st.Worktrees[i].RetriedAt = m.now()
			if removalStarted(gitErr) && !st.Worktrees[i].RemovalStarted {
				// The next retry must not preserve what this removal deleted.
				st.Worktrees[i].RemovalStarted = true
			}
			_ = lk.Commit()
			if transient(gitErr) {
				// Slow git is not damage: keep the record as it is (broken, its
				// directory intact) for the next reap to retry, and say so once.
				r.warn("retrying %s later: %v", w.ID, gitErr)
				m.event(state.Event{
					Kind: "retry", WorktreeID: w.ID, Outcome: "timeout",
					Details: map[string]any{"reason": gitErr.Error()},
				})
				return
			}
			st.Worktrees[i].Reason, st.Worktrees[i].StatusSince = gitErr.Error(), m.now()
			_ = lk.Commit()
			m.event(state.Event{
				Kind: "broken", WorktreeID: w.ID, Outcome: "error",
				Details: map[string]any{"reason": gitErr.Error(), "retry": true},
			})
			return
		}
		st.Worktrees = append(st.Worktrees[:i], st.Worktrees[i+1:]...)
		if err := lk.Commit(); err != nil {
			r.fail("%v", err)
			return
		}
		m.event(state.Event{Kind: "remove", WorktreeID: w.ID, Outcome: "ok"})
		r.res.Removed = append(r.res.Removed, w.ID)
		return
	}
}

// keepBudget is how many reclaimed worktrees may stay as available: with
// reuse on, min less the worktrees already ready or being made ready.
func (m *Manager) keepBudget(st *state.State) int {
	if !m.Cfg.Reuse || m.Cfg.Min == nil {
		return 0
	}
	n := *m.Cfg.Min
	for _, w := range st.Worktrees {
		if w.Status == state.Available || w.Status == state.Creating {
			n--
		}
	}
	if n < 0 {
		return 0
	}
	return n
}

// reclaimAll is step 6.
func (r *reaper) reclaimAll() {
	m := r.m
	lk, err := m.lockRepo(r.ctx)
	if err != nil {
		r.fail("%v", err)
		return
	}
	budget := m.keepBudget(lk.State())
	var ids []string
	for _, c := range m.reclaimCandidates(lk.State()) {
		ids = append(ids, c.ID)
	}
	lk.Unlock()

	for _, id := range ids {
		if r.stop() {
			return
		}
		lk, err := m.lockRepo(r.ctx)
		if err != nil {
			r.fail("%v", err)
			return
		}
		if !m.reclaimable(lk.State(), id) {
			lk.Unlock()
			continue
		}
		w, err := r.reclaimWithin(lk, id, budget > 0)
		lk.Unlock()
		switch {
		case errors.Is(err, errHeld):
		case isBroken(err):
			r.res.Broken = append(r.res.Broken, id)
		case isGitSlow(err):
			r.warn("reclaiming %s later: %v", id, err)
		case err != nil:
			r.fail("reclaiming %s: %v", id, err)
		case w.Status == state.Available:
			r.res.Kept = append(r.res.Kept, id)
			budget--
		default:
			r.res.Removed = append(r.res.Removed, id)
		}
	}
}

// reclaimWithin is reclaimWorktree bounded by the run deadline and
// reap-item-timeout, so one slow removal cannot hold the run past its
// deadline. A reclaim that outlasts a bound ends as slow git
// before the removal began (the worktree returns to its prior status) or as
// broken with the removal recorded as started; either way the record stays
// for a later reap, a warning says so, and the run moves on.
func (r *reaper) reclaimWithin(lk *state.Locked, id string, keep bool) (*state.Worktree, error) {
	limit := r.m.Cfg.ReapItemTimeout
	dctx, dcancel, deadlineHit := r.withinDeadline(r.ctx)
	defer dcancel()
	ictx, cancel := dctx, func() {}
	if !limit.None && limit.D > 0 {
		ictx, cancel = context.WithTimeout(dctx, limit.D)
	}
	defer cancel()
	w, err := r.m.reclaimWorktree(ictx, lk, id, keep)
	if err != nil && ictx.Err() != nil && r.ctx.Err() == nil {
		if deadlineHit() {
			r.late = true
			r.warn("reclaiming %s outlasted the reap deadline; it is left for the next reap", id)
		} else {
			r.warn("reclaiming %s outlasted reap-item-timeout %s; it is left for the next reap", id, limit.D)
		}
	}
	return w, err
}

func (m *Manager) reclaimable(st *state.State, id string) bool {
	for _, w := range st.Worktrees {
		if w.ID == id {
			s := w.Effective(m.now())
			return s == state.Released || s == state.LeaseExpired
		}
	}
	return false
}

// checkAvailable is step 7: available worktrees above max are removed (the
// highest slots first), and the others are checked for unsaved work, which is
// preserved before any later hand-out.
func (r *reaper) checkAvailable() {
	m := r.m
	st, err := m.Store.ReadUnlocked()
	if err != nil {
		r.fail("%v", err)
		return
	}
	var avail []state.Worktree
	for _, w := range st.Worktrees {
		if w.Status == state.Available && w.Lease == nil {
			avail = append(avail, w)
		}
	}
	sort.Slice(avail, func(i, j int) bool { return avail[i].Slot > avail[j].Slot })
	excess := 0
	if m.Cfg.Max != nil && len(st.Worktrees) > *m.Cfg.Max {
		excess = len(st.Worktrees) - *m.Cfg.Max
	}
	for i, w := range avail {
		if r.stop() {
			return
		}
		if i < excess {
			r.removeAvailable(w.ID)
		} else {
			r.checkOne(w.ID)
		}
	}
}

func (r *reaper) removeAvailable(id string) {
	m := r.m
	lk, err := m.lockRepo(r.ctx)
	if err != nil {
		r.fail("%v", err)
		return
	}
	var ok bool
	for _, w := range lk.State().Worktrees {
		ok = ok || (w.ID == id && w.Status == state.Available && w.Lease == nil)
	}
	if !ok {
		lk.Unlock()
		return
	}
	_, err = m.reclaimWorktree(r.ctx, lk, id, false)
	lk.Unlock()
	switch {
	case errors.Is(err, errHeld):
	case isBroken(err):
		r.res.Broken = append(r.res.Broken, id)
	case err != nil:
		r.fail("removing %s: %v", id, err)
	default:
		r.res.Removed = append(r.res.Removed, id)
	}
}

// checkOne preserves the unsaved work of the available worktree id and puts it
// back to a detached head.
func (r *reaper) checkOne(id string) {
	m := r.m
	rel, err := m.Store.HoldOp(r.ctx, id)
	if err != nil {
		return
	}
	defer rel()
	st, err := m.Store.ReadUnlocked()
	if err != nil {
		r.fail("%v", err)
		return
	}
	var w *state.Worktree
	for i := range st.Worktrees {
		if st.Worktrees[i].ID == id && st.Worktrees[i].Status == state.Available && st.Worktrees[i].Lease == nil {
			w = &st.Worktrees[i]
		}
	}
	if w == nil {
		return
	}
	if m.neverLeased(*w) {
		return // nothing was written into it on anyone's behalf
	}
	cur := *w
	if b, ok := m.liveBranch(r.ctx, cur.Path); ok {
		cur.Branch = b
	}
	pb, gitErr := m.preserveIfNeeded(r.ctx, cur)
	if gitErr == nil && pb != "" {
		gitErr = m.Prov.Switch(r.ctx, w.Path, provision.BranchSpec{Detach: true}, m.Cfg.ReuseHookPolicy != "skip")
	}
	if gitErr == nil {
		return
	}
	if transient(gitErr) {
		// Slow git (host load) is not damage: the worktree stays available and
		// the next reap checks it again.
		r.warn("checking %s later: %v", id, gitErr)
		return
	}
	if lk, cancel, err := m.lockDetached(r.ctx); err == nil {
		for i := range lk.State().Worktrees {
			if c := &lk.State().Worktrees[i]; c.ID == id {
				c.Status, c.Reason, c.StatusSince = state.Broken, gitErr.Error(), m.now()
				c.LastBranch, c.ReleasedHead = "", ""
			}
		}
		_ = lk.Commit()
		lk.Unlock()
		cancel()
	}
	m.event(state.Event{Kind: "broken", WorktreeID: id, Outcome: "error", Details: map[string]any{"reason": gitErr.Error()}})
	r.res.Broken = append(r.res.Broken, id)
}

// standbys is step 8: fresh detached worktrees, one at a time, until min are
// ready or the free-space floor or max stops it.
func (r *reaper) standbys() {
	m := r.m
	if m.Cfg.Min == nil {
		return
	}
	for {
		if r.poolFull() {
			return // done: a deadline that passed during the last create is not late
		}
		if r.stop() {
			return
		}
		if r.belowCreateFloor() {
			return
		}
		id, path, stopped := r.reserveStandby()
		if stopped || id == "" {
			return
		}
		if !r.createStandby(id, path) {
			return
		}
	}
}

// belowCreateFloor reports whether the reap's remaining deadline is shorter
// than the create floor, so a create started now would be killed at the
// deadline and leave a broken worktree. It warns once; the next reap, with a
// fresh deadline, does the create. A reap without a deadline never skips.
func (r *reaper) belowCreateFloor() bool {
	if r.o.Deadline.IsZero() {
		return false
	}
	floor := r.m.CreateFloor
	if floor == 0 {
		floor = DefaultCreateFloor
	}
	left := r.o.Deadline.Sub(r.m.nowWall())
	if left >= floor {
		return false
	}
	if left < 0 {
		left = 0
	}
	r.late = true
	if !r.floorWarned {
		r.floorWarned = true
		r.warn("standby create skipped: %d s of the reap deadline left, need %d s", int(left.Seconds()), int(floor.Seconds()))
	}
	return true
}

// reserveStandby adds a Creating record when fewer than min worktrees are
// ready and room remains. stopped is true when creation must end.
func (r *reaper) reserveStandby() (id, path string, stopped bool) {
	m := r.m
	lk, err := m.lockRepo(r.ctx)
	if err != nil {
		r.fail("%v", err)
		return "", "", true
	}
	defer lk.Unlock()
	st := lk.State()
	ready := 0
	for _, w := range st.Worktrees {
		if w.Status == state.Available || w.Status == state.Creating {
			ready++
		}
	}
	if ready >= *m.Cfg.Min {
		return "", "", true
	}
	now := m.now()
	w, err := m.newWorktree(r.ctx, st, &state.Lease{Metadata: map[string]string{}}, LeaseRequest{}, now)
	if err != nil {
		var ce *Error
		switch {
		case errors.As(err, &ce) && ce.Code == CodeLowDisk:
			r.warn("%s; no more standby worktrees were created", ce.Message)
			m.event(state.Event{Kind: "low-disk", Outcome: "error", Details: ce.Details})
		case errors.As(err, &ce) && ce.Code == CodeMaxReached:
		default:
			r.fail("%v", err)
		}
		return "", "", true
	}
	rel, err := m.Store.HoldOp(r.ctx, w.ID)
	if err != nil {
		r.fail("%v", err)
		return "", "", true
	}
	// The hold stays with this process until createStandby ends.
	r.standbyHold = rel
	w.Lease, w.Status, w.NeverLeased = nil, state.Creating, true
	st.Worktrees = append(st.Worktrees, w)
	if err := lk.Commit(); err != nil {
		rel()
		r.fail("%v", err)
		return "", "", true
	}
	return w.ID, w.Path, false
}

// createStandby creates the reserved worktree detached and records it
// available, or broken. It reports whether the loop may go on.
func (r *reaper) createStandby(id, path string) bool {
	m := r.m
	defer r.standbyHold()
	// The wait for the create hold and the create itself end with the run
	// deadline, so one slow create cannot hold the run (and with it every
	// repository's next record) past the deadline.
	cctx, ccancel, deadlineHit := r.withinDeadline(r.ctx)
	defer ccancel()
	err := os.MkdirAll(m.Cfg.WorktreeRoot, 0o755)
	if err == nil {
		var rel func()
		rel, err = m.Store.HoldCreate(cctx, span(m.Cfg.CreateTimeout, 24*time.Hour))
		if err == nil {
			// The wait for the hold can use up the time the floor check at
			// the top of the loop saw, so the floor is checked again: a
			// create started now would be killed at the deadline.
			if r.belowCreateFloor() {
				rel()
				return r.dropReservation(id)
			}
			err = m.createWorktree(cctx, state.Worktree{ID: id}, path, provision.BranchSpec{Detach: true})
			rel()
		}
	}
	if err != nil && deadlineHit() {
		// A create that outlived the deadline is slow host, not damage: what
		// the killed git left is removed and the reservation dropped, so the
		// next reap, with a fresh deadline, creates it again.
		r.late = true
		r.warn("standby create for %s stopped at the reap deadline; the next reap creates it again: %v", id, err)
		_ = os.RemoveAll(path)
		_ = m.Prov.Unlock(r.ctx, path) // a locked leftover registration blocks the prune
		_ = m.Prov.Prune(r.ctx)
		return r.dropReservation(id)
	}
	lk, cancel, lerr := m.lockDetached(r.ctx)
	if lerr != nil {
		r.fail("%v", lerr)
		return false
	}
	defer cancel()
	defer lk.Unlock()
	for i := range lk.State().Worktrees {
		w := &lk.State().Worktrees[i]
		if w.ID != id {
			continue
		}
		w.StatusSince = m.now()
		if err != nil {
			w.Status, w.Reason = state.Broken, err.Error()
			w.LastBranch, w.ReleasedHead = "", ""
		} else {
			w.Status, w.Reason = state.Available, ""
		}
	}
	_ = lk.Commit()
	if err != nil {
		m.event(state.Event{Kind: "broken", WorktreeID: id, Outcome: "error", Details: map[string]any{"reason": err.Error()}})
		r.res.Broken = append(r.res.Broken, id)
		return false
	}
	m.event(state.Event{Kind: "create", WorktreeID: id, Outcome: "ok", Details: map[string]any{"path": path}})
	r.res.Created = append(r.res.Created, id)
	return true
}

// dropReservation forgets the Creating record of a standby whose create never
// started, so nothing is left broken for the next reap to clean up. It always
// returns false: the create loop ends.
func (r *reaper) dropReservation(id string) bool {
	lk, cancel, err := r.m.lockDetached(r.ctx)
	if err != nil {
		r.fail("%v", err)
		return false
	}
	defer cancel()
	defer lk.Unlock()
	ws := lk.State().Worktrees
	for i := range ws {
		if ws[i].ID == id {
			lk.State().Worktrees = append(ws[:i:i], ws[i+1:]...)
			break
		}
	}
	_ = lk.Commit()
	return false
}

// dry computes what a run would do from a copy of the state, touching
// nothing. It assumes every git step succeeds.
func (r *reaper) dry(st state.State) {
	m := r.m
	now := m.now()
	budget := m.keepBudget(&st)
	count := len(st.Worktrees)
	ready := 0
	for _, w := range st.Worktrees {
		if w.Status == state.Available {
			ready++
		}
	}
	preview := func(w state.Worktree, label string) {
		un, err := m.Prov.Unsaved(r.ctx, w.Path)
		if err != nil || !un.Any() || un.Blocker != "" {
			return
		}
		r.res.Preserved = append(r.res.Preserved, preservedBranchName(now, w.Branch, label))
	}
	var avail []state.Worktree
	for _, w := range st.Worktrees {
		if _, err := os.Lstat(w.Path); errors.Is(err, os.ErrNotExist) && !r.held(w.ID) {
			r.res.Removed = append(r.res.Removed, w.ID)
			count--
			if w.Status == state.Available {
				ready--
			}
			continue
		}
		switch {
		case w.Status == state.Broken, (w.Status == state.Preparing || w.Status == state.Creating || w.Status == state.Reclaiming) && !r.held(w.ID):
			r.res.Broken = append(r.res.Broken, w.ID)
			preview(w, w.ID)
			r.res.Removed = append(r.res.Removed, w.ID)
			count--
		}
	}
	for _, c := range m.reclaimCandidates(&st) {
		label := c.ID
		if c.Lease != nil {
			label = c.Lease.Name
			if label == "" {
				label = c.Lease.ID
			}
		}
		preview(*c, label)
		if budget > 0 {
			budget--
			ready++
			r.res.Kept = append(r.res.Kept, c.ID)
		} else {
			r.res.Removed = append(r.res.Removed, c.ID)
			count--
		}
	}
	for _, w := range st.Worktrees {
		if w.Status == state.Available && w.Lease == nil {
			avail = append(avail, w)
		}
	}
	sort.Slice(avail, func(i, j int) bool { return avail[i].Slot > avail[j].Slot })
	excess := 0
	if m.Cfg.Max != nil && count > *m.Cfg.Max {
		excess = count - *m.Cfg.Max
	}
	for i, w := range avail {
		if i < excess {
			r.res.Removed = append(r.res.Removed, w.ID)
			ready--
			count--
		} else {
			preview(w, w.ID)
		}
	}
	if m.Cfg.Min == nil {
		return
	}
	for ready < *m.Cfg.Min {
		if m.Cfg.Max != nil && count >= *m.Cfg.Max {
			return
		}
		if fl := m.Cfg.FreeSpaceFloor; fl != nil && *fl > 0 {
			free, err := m.freeBytes(existingAncestor(m.Cfg.WorktreeRoot))
			if err == nil && free < *fl {
				r.warn("%d bytes free, below the free-space-floor of %d; no more standby worktrees would be created", free, *fl)
				return
			}
		}
		r.res.Created = append(r.res.Created, "(new)")
		ready++
		count++
	}
}

// ---------------------------------------------------------------------------

// reapAllNow is the clock of ReapAll's registry bookkeeping; tests replace it.
var reapAllNow = time.Now

// ReapAll reaps the union of the configured and the registered repositories.
// A registered path that no longer exists is unreachable, marked missing, and
// pruned from the registry after tombstone-retention. A path ReapAll cannot
// open is reported without a Manager: unreachable when it no longer resolves
// to a repository, error when newManager fails. It then writes reaper.json:
// the run's start, end and worst outcome and every non-skipped repository's
// entry. A run with nothing to reap is completed and a success.
func ReapAll(ctx context.Context, f config.File, reg state.Registry, newManager func(repo.Repo) (*Manager, error), o ReapOptions) []ReapResult {
	started := reapAllNow().UTC()
	type target struct {
		path       string
		registered bool
	}
	seen := map[string]*target{}
	var order []string
	add := func(p string, registered bool) {
		p = realPath(p)
		if t, ok := seen[p]; ok {
			t.registered = t.registered || registered
			return
		}
		seen[p] = &target{path: p, registered: registered}
		order = append(order, p)
	}
	for k := range f.Repos {
		add(k, false)
	}
	var results []ReapResult
	if reg.Path != "" {
		entries, err := reg.List()
		if err != nil {
			results = append(results, ReapResult{Repo: reg.Path, Outcome: ReapError, Warnings: []string{err.Error()}})
		}
		for _, e := range entries {
			add(e.Main, true)
		}
	}
	sort.Strings(order)

	entries := map[string]state.RepoReap{}
	anyVanished := false
	for _, p := range order {
		t := seen[p]
		res := ReapResult{Repo: p}
		rp, err := repo.FromMain(p)
		if err != nil {
			res.Outcome = ReapUnreachable
			res.Warnings = []string{err.Error()}
			if _, serr := os.Stat(p); serr != nil && t.registered && !o.DryRun {
				_ = reg.MarkMissing(ctx, p, reapAllNow())
				anyVanished = true
			}
			res.normalize()
			results = append(results, res)
			entries[repo.PathLabel(p)] = pathEntry(res, reapAllNow(), started)
			continue
		}
		if t.registered && !o.DryRun {
			_ = reg.Add(ctx, rp.Main) // clears a stale missing mark
		}
		m, err := newManager(rp)
		if err != nil {
			res.Outcome = ReapError
			res.Warnings = []string{err.Error()}
			res.normalize()
			results = append(results, res)
			entries[repo.PathLabel(p)] = pathEntry(res, reapAllNow(), started)
			continue
		}
		res, err = m.Reap(ctx, o)
		if err != nil && !isBusy(err) {
			res.Outcome = ReapError
			res.Warnings = append(res.Warnings, err.Error())
		}
		res.normalize()
		results = append(results, res)
		if res.Outcome != ReapSkipped {
			entries[m.Repo.Label] = m.reapEntry(res)
		}
	}
	_ = anyVanished
	if reg.Path != "" && !o.DryRun {
		retention := f.For(repo.Repo{}).TombstoneRetention
		if !retention.None && retention.D > 0 {
			_ = reg.Prune(ctx, retention.D, reapAllNow())
		}
	}

	worst, errored, ran := ReapCompleted, false, len(results) == 0
	for _, r := range results {
		if severity(r.Outcome) > severity(worst) {
			worst = r.Outcome
		}
		errored = errored || r.Outcome == ReapError
		ran = ran || r.Outcome != ReapSkipped
	}
	ended := reapAllNow().UTC()
	if !o.DryRun {
		rec := state.ReaperRecord{Started: started, Ended: ended, Outcome: worst, Repos: entries}
		if !errored && ran {
			rec.LastSuccess = &ended
		}
		_ = state.WriteReaperRecord(ctx, state.ReaperPath(), rec)
	}
	if results == nil {
		results = []ReapResult{}
	}
	return results
}

// pathEntry is the entry of a repository ReapAll could not open; started is the
// ReapAll run's own start, which keys the incomplete-run count.
func pathEntry(res ReapResult, at, started time.Time) state.RepoReap {
	return state.RepoReap{Label: repo.PathLabel(res.Repo), At: at.UTC(), Outcome: res.Outcome, Started: started}
}
