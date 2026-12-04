package hygiene

import (
	"context"
	"log/slog"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/worktree"
)

// closeSession tears s down. A session whose worktree is a pg-gwm lease runs the
// two-phase teardown (INV-CCH-20): purge_pending marker, non-purge close, lease
// release (and anchor-branch delete when merged), THEN purge, so an interrupted
// release leaves a marked row the next reconcile finds (retryPurgePending). Every
// other session owns no worktree this handler may remove (pg-router no longer
// creates worktrees; the "none", "path", "workforest" and "bead-worktree"
// isolation types use directories that belong to someone else), so it is purged
// in a single phase and its working directory is left alone.
//
// Returns true iff the row was purged. A failed lease release returns false and
// leaves the row, marked, for the next reconcile.
func (tp teardownPorts) closeSession(ctx context.Context, cc ccpool.Runner, open worktree.Opener, repoRoot string, s ccpool.Session) bool {
	// A "bead-worktree" session's directory is a drain worker's worktree this
	// handler never created: purge the row, remove nothing. A pg-gwm session owns
	// its own worktree through its lease and is always torn down in two phases.
	if s.KeepsWorktree() || !gwmLeased(s) {
		return tp.closeSinglePhase(ctx, cc, s)
	}
	// The marker goes on BEFORE the non-purge close: a handler-closed idle row
	// WITHOUT it is a settled duplicate that a redelivered dispatch absorbs
	// (INV-CCH-17), which would be wrong for a row about to be discarded. If the
	// marker cannot be written, fall back to a single-phase teardown that still
	// ends the lease.
	if err := cc.SetMeta(ctx, s.ExternalID, ccpool.MetaKeyPurgePending, purgeMarkerValue); err != nil {
		slog.Warn("teardown: could not mark the row purge_pending; falling back to single-phase purge",
			"session", s.ExternalID, "cwd", s.CWD, "err", err)
		if err := cc.Close(ctx, s.ExternalID, true); err != nil {
			slog.Warn("teardown: close failed", "session", s.ExternalID, "err", err)
			return false
		}
		endGWMLease(ctx, gwmClientFor(tp.gwm, repoRoot), open, repoRoot, s)
		return true
	}
	if err := cc.Close(ctx, s.ExternalID, false); err != nil {
		// The row stays open and marked; the next reconcile retries it.
		slog.Warn("teardown: close failed", "session", s.ExternalID, "err", err)
		return false
	}
	slog.Info("teardown: purge deferred until the worktree lease is released (purge_pending)",
		"session", s.ExternalID, "cwd", s.CWD)
	return tp.finishPurge(ctx, cc, open, repoRoot, s)
}

// closeSinglePhase purges the row and leaves the working directory alone.
func (tp teardownPorts) closeSinglePhase(ctx context.Context, cc ccpool.Runner, s ccpool.Session) bool {
	if err := cc.Close(ctx, s.ExternalID, true); err != nil {
		slog.Warn("teardown: close failed", "session", s.ExternalID, "err", err)
		return false
	}
	slog.Info("teardown: row purged; the working directory is not this handler's to remove",
		"session", s.ExternalID, "cwd", s.CWD)
	return true
}

// beadAlreadyClosed reports whether s's own bead — read from its
// pgrouter.bead session metadata, ccpool.MetaKeyBead, stamped at dispatch by
// ccpool.DispatchMeta and round-tripped back through `ccpool list --json`'s
// own meta object (internal/ccpool.Session.Meta) — is already closed. This
// reads the LIVE session metadata rather than re-deriving a bead id by
// parsing ExternalID/Name (roles.Role.ExternalID/DisplayName's own
// "<prefix><name>-<beadid>[-<stamp>]" shape is not safely reversible here:
// this sweep runs across every enabled role sharing SessionPrefix, so it
// never has a single role.Name to strip, and both the prefix and a role name
// can themselves contain "-").
//
// Fails CLOSED (false — preserve, the existing/safe default) on every
// ambiguous case: no bead metadata on the session at all (an older session
// dispatched before pg2-5sirm, or a non-"worktree"-isolation stray this sweep
// still matches by prefix alone), or a `bd show` error (bd unreachable) —
// never risk purging a session an operator still needs to attach to just
// because bd could not be reached.
//
// Shared verbatim by both callers of this file's own sweeps: the removed shutdown sweep
// (needs_input only) and reconcile.go's reconcileClosedBeadSessions
// (idle or needs_input, pg2-hrppg) — the log line below is deliberately
// state-agnostic ("preserving session"), not "preserving needs_input
// session", since an idle session can hit this same ambiguous-lookup path.
func beadAlreadyClosed(ctx context.Context, br beads.Runner, s ccpool.Session) bool {
	beadID := s.Meta[ccpool.MetaKeyBead]
	if beadID == "" {
		return false
	}
	status, err := beads.Status(ctx, br, beadID)
	if err != nil {
		slog.Warn("teardown: bead-status lookup failed; preserving session",
			"session", s.ExternalID, "bead", beadID, "err", err)
		return false
	}
	return status == "closed"
}
