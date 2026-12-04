package hygiene

import (
	"context"
	"log/slog"
	"path/filepath"
	"strconv"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/worktree"
)

// Two-phase teardown (INV-CCH-20).
//
// A session whose worktree is a pg-gwm lease is torn down as
//
//	SetMeta(purge_pending) -> Close(non-purge) -> lease release -> branch delete -> Close(purge)
//
// so an interrupted or failed release leaves the row, carrying the marker, for
// retryPurgePending to finish at the next same-pool dispatch reconcile (or, for
// the default pool, the next shutdown sweep). The purge is last so an
// interruption never strands a lease that no row leads to.
//
// A marked row is owned by this retry alone: reconcileClosedBeadSessions and the
// orphan reconcile skip it, and the executor never absorbs it (a row under
// teardown is not absorbable, INV-CCH-30).

// purgeMarkerValue is the value written under ccpool.MetaKeyPurgePending.
const purgeMarkerValue = "1"

// resolvePath returns p cleaned, with symlinks resolved when p exists.
func resolvePath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// samePath reports whether a and b name the same directory, lexically or after
// symlink resolution.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b) || resolvePath(a) == resolvePath(b)
}

// finishPurge completes a two-phase teardown whose row is already closed
// (non-purge): end the pg-gwm lease (and delete its anchor branch when merged)
// and only then purge the row. It returns true iff the row was purged; on any
// failure the row is left, still carrying purge_pending, for the next retry. A
// row that is not a lease (or a bead-worktree session) owns nothing to remove and
// is simply purged.
func (tp teardownPorts) finishPurge(ctx context.Context, cc ccpool.Runner, open worktree.Opener, repoRoot string, s ccpool.Session) bool {
	if s.KeepsWorktree() {
		slog.Info("teardown: worktree kept -- the session's isolation does not own it (bead-worktree)",
			"session", s.ExternalID, "cwd", s.CWD)
	} else if gwmLeased(s) {
		// pg-gwm owns the worktree: a failed release leaves the purge pending;
		// an already-over lease counts as released.
		if !endGWMLease(ctx, gwmClientFor(tp.gwm, repoRoot), open, repoRoot, s) {
			return false
		}
	}
	if err := cc.Close(ctx, s.ExternalID, true); err != nil {
		slog.Warn("teardown: purge failed; the row keeps purge_pending for the next reconcile",
			"session", s.ExternalID, "cwd", s.CWD, "err", err)
		return false
	}
	return true
}

// retryPurgePending finishes an unfinished two-phase teardown of s (a row
// carrying purge_pending), from the same cc.List snapshot the caller holds. It
// returns purged (the row was purged) and attempted (a retry was actually made,
// as opposed to the row being skipped by a guard); a caller that bounds retries
// per pass counts only attempted ones.
//
// Guards, in order:
//   - a row that is still open and starting/ready/working is never touched: it
//     is mid-turn (its non-purge close failed), so it is retried once it settles;
//   - a still-open row whose transcript is not quiet is deferred (quiet may be
//     nil), like reconcileClosedBeadSessions;
//   - a still-open row is closed (non-purge) again first;
func (tp teardownPorts) retryPurgePending(ctx context.Context, cc ccpool.Runner, open worktree.Opener, repoRoot string, quiet quietCheck, s ccpool.Session) (purged, attempted bool) {
	stillOpen := s.CloseReason == "" || s.Live
	if stillOpen {
		switch s.State {
		case ccpool.StateStarting, ccpool.StateReady, ccpool.StateWorking:
			slog.Info("reconcile: purge_pending row is mid-turn; leaving it for a later pass",
				"session", s.ExternalID, "state", string(s.State))
			return false, false
		}
		if quiet != nil && !quiet(s) {
			slog.Info("reconcile: purge_pending session transcript still active; deferring", "session", s.ExternalID)
			return false, false
		}
	}

	start := time.Now()
	attempt := s.PurgeAttempts() + 1
	slog.Info("reconcile: retrying purge_pending teardown",
		"session", s.ExternalID, "cwd", s.CWD, "attempt", attempt)
	if err := cc.SetMeta(ctx, s.ExternalID, ccpool.MetaKeyPurgeAttempts, strconv.Itoa(attempt)); err != nil {
		slog.Warn("reconcile: could not record the purge_pending attempt count", "session", s.ExternalID, "err", err)
	}

	fail := func(why string, err error) (bool, bool) {
		slog.Warn("reconcile: purge_pending retry failed; the row keeps its marker",
			"session", s.ExternalID, "cwd", s.CWD, "attempt", attempt, "reason", why, "err", err,
			"elapsed", time.Since(start))
		return false, true
	}
	if stillOpen {
		if err := cc.Close(ctx, s.ExternalID, false); err != nil {
			return fail("close failed", err)
		}
	}
	if !tp.finishPurge(ctx, cc, open, repoRoot, s) {
		return fail("worktree removal or purge did not complete", nil)
	}
	slog.Info("reconcile: purge_pending teardown completed",
		"session", s.ExternalID, "cwd", s.CWD, "attempt", attempt, "elapsed", time.Since(start))
	return true, true
}
