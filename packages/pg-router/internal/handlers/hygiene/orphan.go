package hygiene

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/budget"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
	"github.com/phillipgreenii/pg-router/internal/handlers/sessionlock"
	"github.com/phillipgreenii/pg-router/internal/handlers/usage"
	"github.com/phillipgreenii/pg-router/internal/handlers/watchdog"
	"github.com/phillipgreenii/pg-router/internal/handlers/worktree"
	"github.com/phillipgreenii/x/gitclient"
)

// Orphan reconcile (bead pg2-g2u9m, INV-CCH-18).
//
// A handler process alone supervises the session it launched; when it dies
// (daemon restart, crash, giving up at MaxWait) nothing supervises the session
// any more. Every live handler stamps pgrouter.lease_until on its session each
// poll (internal/executor/lease.go), so a lease in the past means "nobody is
// supervising this session". reconcileOrphanSessions runs at dispatch time, in
// the dispatching role's OWN pool, after reconcileClosedBeadSessions and before
// the capacity check, and applies the operator's ruling (Phillip, 2026-10-05,
// bead pg2-g2u9m):
//
//   - idle/errored and transcript-quiet: apply the role's completion rule to
//     the bead (unclaim it iff it is still claimed by this role's actor), then
//     close the session (non-purge, reason handler) and remove its worktree
//     under the dispatch-time cleanup's guards.
//   - starting/ready/working and NOT live (the process is gone): a dead orphan,
//     reclaimed at once with no budget stop (reclaimDeadOrphan).
//   - starting/ready/working and live: enforce the TIME budget from the recorded launch
//     time; over budget, run the same hard stop as watchdog/terminal.go, then
//     remove the worktree under the same guards. Under budget (or a role with
//     no time budget): leave it alone.
//   - needs_input: unchanged (ADR 0037 -- a person may still attach).
//
// A session with no lease (launched by an older build) is never an orphan;
// ccpool's idle_ttl reaper bounds it. Only the time budget is enforced for an
// orphan (tokens/cost could be read statelessly from the transcript; a possible
// follow-up). An orphan is reclaimed when its role next
// dispatches (inline, as one unit before the capacity check) or by the janitor
// (INV-CCH-41).
//
// Mutual exclusion with an absorbing dispatch is a non-blocking flock per
// session (internal/sessionlock): the reconcile skips a session whose lock is
// held, and, holding it, re-lists and re-checks the lease before acting.

// orphanEnv carries the ambient dependencies the orphan reconcile needs beyond
// executor.Deps; zero values select production behavior.
type orphanEnv struct {
	// ports are the bulk-delete rate limit and teardown ports the leftover
	// reclaim and trash purge use; the zero value is production.
	ports teardownPorts
	// open anchors a gitclient for worktree removal / branch deletion.
	open worktree.Opener
	// quiet is the non-blocking transcript-quiet guard (newTranscriptQuietCheck);
	// nil disables it.
	quiet quietCheck
	// gauge publishes the orphan last-event gauge; nil publishes nothing (the
	// Sweeper installs the production emitter).
	gauge gaugeEmitFn
	// lockDir is <handler state dir>/locks (sessionlock.Dir). Required: an empty
	// lockDir disables the whole reconcile, because acting without mutual
	// exclusion could race an absorbing dispatch.
	lockDir string
}

// orphanEventReclaimed / orphanEventHardStop are the eventlog kinds recorded
// for the two outcomes.
const (
	orphanEventReclaimed = "orphan_reclaimed"
	orphanEventHardStop  = "orphan_hard_stop"
)

// reconcileOrphanSessions reclaims or budget-stops the orphaned sessions of
// role in deps.CC's pool. It returns how many were reclaimed (idle path) and
// hard-stopped (active path). Best effort: every failure is logged and leaves
// the session for the next dispatch; it never fails the dispatch.
func reconcileOrphanSessions(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv) (reclaimed, hardStopped int) {
	if role.CCPool == nil {
		return 0, 0
	}
	if env.lockDir == "" {
		slog.Warn("orphan reconcile skipped: no lock directory", "role", role.Name)
		return 0, 0
	}
	sessions, err := deps.CC.List(ctx)
	if err != nil {
		slog.Warn("orphan reconcile: list failed", "role", role.Name, "err", err)
		return 0, 0
	}
	reclaimed, hardStopped, _ = reconcileOrphanSessionsFrom(ctx, role, deps, env, sessions)
	return reclaimed, hardStopped
}

// reconcileOrphanSessionsFrom is reconcileOrphanSessions over a pool listing the
// caller already read (INV-CCH-41's one shared listing: the dispatch's orphan
// unit reads the pool once and hands the same rows to the prior-session plan when
// no orphan was found). candidates is how many sessions of the role were
// orphans at that listing, whatever came of them; zero means the unit touched
// nothing, so the listing is still the pool as it is. Each candidate is still
// re-read under its own lock, the correctness guard.
func reconcileOrphanSessionsFrom(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, sessions []ccpool.Session) (reclaimed, hardStopped, candidates int) {
	now := orphanNow(deps)
	counts := countsFrom(ctx)
	for _, s := range sessions {
		if !isOrphanOf(s, role, deps.Cfg.SessionPrefix, now) {
			continue
		}
		candidates++
		counts.seen(1)
		counts.examined()
		switch reconcileOneOrphan(ctx, role, deps, env, s) {
		case orphanReclaimed:
			reclaimed++
		case orphanHardStopped:
			hardStopped++
		}
	}
	return reclaimed, hardStopped, candidates
}

type orphanOutcome int

const (
	orphanLeftAlone orphanOutcome = iota
	orphanReclaimed
	orphanHardStopped
)

func orphanNow(deps executor.Deps) time.Time {
	if deps.Now != nil {
		return deps.Now()
	}
	return time.Now()
}

// isOrphanOf reports whether s is an orphan of role: a still-open session in
// this process's prefix, carrying this role's pgrouter meta (and pg-router's
// pool tag), whose supervision lease is in the past. A session with NO lease is
// never an orphan; a closed row never is either (a handler-closed settled row
// legitimately outlives its lease).
func isOrphanOf(s ccpool.Session, role roles.Role, prefix string, now time.Time) bool {
	if !strings.HasPrefix(s.ExternalID, prefix) || s.CloseReason != "" {
		return false
	}
	// EXCLUSIVITY (bead pg2-kqegi, INV-CCH-20): a row carrying purge_pending is
	// owned by the purge_pending retry (reconcile.go), never by this pass. Handling
	// it here too would double-handle one row in a single pass, and the orphan
	// reclaim's own SetMeta/Close(false) would race the retry's. Keep this check
	// first; the executor never absorbs such a row either (INV-CCH-30).
	if s.PurgePending() {
		return false
	}
	if s.Meta[ccpool.MetaKeyPool] != ccpool.PoolName || s.Meta[ccpool.MetaKeyRole] != role.Name {
		return false
	}
	lease, ok := s.LeaseUntil()
	return ok && lease.Before(now)
}

// reconcileOneOrphan acts on one candidate under its per-session flock,
// re-reading the row first so a lease refreshed since the caller's list wins.
func reconcileOneOrphan(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, candidate ccpool.Session) orphanOutcome {
	lock, err := sessionlock.TryLock(env.lockDir, candidate.ExternalID)
	if err != nil {
		if errors.Is(err, sessionlock.ErrHeld) {
			slog.Info("orphan reconcile: session locked by another holder; skipping", "session", candidate.ExternalID)
		} else {
			slog.Warn("orphan reconcile: could not lock session; skipping", "session", candidate.ExternalID, "err", err)
		}
		return orphanLeftAlone
	}
	defer lock.Unlock()

	fresh, err := deps.CC.List(ctx)
	if err != nil {
		slog.Warn("orphan reconcile: re-list under lock failed; no action", "session", candidate.ExternalID, "err", err)
		return orphanLeftAlone
	}
	var s ccpool.Session
	found := false
	for _, f := range fresh {
		if f.ExternalID == candidate.ExternalID {
			s, found = f, true
			break
		}
	}
	if !found || !isOrphanOf(s, role, deps.Cfg.SessionPrefix, orphanNow(deps)) {
		slog.Info("orphan reconcile: session no longer an orphan (lease refreshed or closed); no action", "session", candidate.ExternalID)
		return orphanLeftAlone
	}

	switch s.State {
	case ccpool.StateIdle, ccpool.StateErrored:
		return reclaimIdleOrphan(ctx, role, deps, env, s, fresh)
	case ccpool.StateStarting, ccpool.StateReady, ccpool.StateWorking:
		if !s.Live {
			// The process is gone (a host reboot): nothing is left to wait out.
			return reclaimDeadOrphan(ctx, role, deps, env, s, fresh)
		}
		out := stopActiveOrphan(ctx, role, deps, env, s)
		if out == orphanLeftAlone && gwmLeased(s) {
			// Left running with no handler to renew for it: keep its worktree lease
			// alive for one more worktreeLeaseTTL.
			renewGWM(ctx, gwmClientFor(deps.GWM, deps.Cfg.RepoRoot), s, role.CCPool.Isolation.LeaseTTL())
		}
		return out
	}
	return orphanLeftAlone // needs_input (ADR 0037) and anything unrecognized
}

// orphanFields is the shared eventlog payload.
func orphanFields(role roles.Role, s ccpool.Session) map[string]any {
	pool := role.CCPool.PoolDir
	if pool == "" {
		pool = "default"
	}
	return map[string]any{
		"session":      s.ExternalID,
		"bead":         s.Meta[ccpool.MetaKeyBead],
		"role":         role.Name,
		"pool":         pool,
		"state":        string(s.State),
		"lease_until":  s.Meta[ccpool.MetaKeyLeaseUntil],
		"launched_at":  s.Meta[ccpool.MetaKeyLaunchedAt],
		"worktree_cwd": s.CWD,
	}
}

func emitOrphan(ctx context.Context, env orphanEnv, deps executor.Deps, level, kind, msg string, fields map[string]any) {
	if role, ok := fields["role"].(string); ok {
		emitOrphanGauge(ctx, env.gauge, role, kind, orphanNow(deps))
	}
	if deps.Log != nil {
		_ = deps.Log.Emit(level, kind, msg, fields)
	}
}

// claimsBead reports whether the role's completion mode claims the bead it
// dispatches (close-only / close-or-handback / close-or-release). The triage
// modes work a bead they never claim, so a reclaim writes nothing to it. For
// close-or-release the reclaim is safe (it unclaims only a bead still held by
// the role's own actor) but leaves the bead open and ready, which is accepted as
// the outcome of a lost handler (INV-CCH-28).
func claimsBead(c roles.Completion) bool {
	return c == roles.CloseOnly || c == roles.CloseOrHandback || c == roles.CloseOrRelease
}

// reclaimIdleOrphan handles an idle/errored orphan: bead rule, close, worktree.
func reclaimIdleOrphan(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, s ccpool.Session, sessions []ccpool.Session) orphanOutcome {
	if env.quiet != nil && !env.quiet(s) {
		slog.Info("orphan reconcile: orphan transcript still active; deferring", "session", s.ExternalID)
		return orphanLeftAlone
	}
	cc := role.CCPool
	beadID := s.Meta[ccpool.MetaKeyBead]
	unclaimed := false
	// A triager's bead is not claimed, so nothing is released; but its end was
	// never settled (nobody supervised the session), so run the completion check
	// and the same end fallback or counted deferral finishWait would have applied.
	// The counted-session mark keeps a wait finishWait already counted from being
	// counted twice.
	if cc.Completion == roles.CloseOrTriage && beadID != "" {
		executor.SettleTriageOrphan(ctx, deps, role, beadID, s.ExternalID)
	}
	if claimsBead(cc.Completion) && beadID != "" {
		iss, err := beads.ShowObj(ctx, deps.BD, beadID)
		if err != nil {
			// Cannot tell who holds the bead: closing the session now would strand a
			// claim nobody can see. Leave it for the next dispatch.
			slog.Warn("orphan reconcile: bead lookup failed; leaving the orphan for the next dispatch",
				"session", s.ExternalID, "bead", beadID, "err", err)
			return orphanLeftAlone
		}
		// The claim is this session's when it is under the role's actor or under an
		// actor the session derived from its own Claude session id, or, whatever
		// actor it carries (review-<bead>, <bead>-feedback, a bare "-worker"), when
		// the dispatcher started this session for the bead and no other live
		// session works it. The release is guarded by the holder just read, so a
		// claim that changed hands is left.
		if beads.HeldBySession(iss, cc.Actor, s.ClaudeSessionID) || heldByDispatchedSession(iss, beadID, s, sessions) {
			_ = beads.Comment(ctx, deps.BD, beadID, fmt.Sprintf(
				"orphaned session %s reclaimed after handler loss (lease expired %s)", s.ExternalID, s.Meta[ccpool.MetaKeyLeaseUntil],
			))
			if err := beads.UnclaimObserved(ctx, deps.BD, iss); err != nil {
				slog.Warn("orphan reconcile: unclaim failed; leaving the orphan for the next dispatch",
					"session", s.ExternalID, "bead", beadID, "err", err)
				return orphanLeftAlone
			}
			unclaimed = true
		}
	}

	// Mark BEFORE closing: the mark starts the reclaim's teardown, so no dispatch
	// absorbs the row even before the close lands (INV-CCH-30). Best effort.
	if err := deps.CC.SetMeta(ctx, s.ExternalID, ccpool.MetaKeyOrphanReclaimed, ccpool.FormatMetaTime(orphanNow(deps))); err != nil {
		slog.Warn("orphan reconcile: could not mark the row reclaimed", "session", s.ExternalID, "err", err)
	}
	if err := deps.CC.Close(ctx, s.ExternalID, false); err != nil {
		slog.Warn("orphan reconcile: close failed; leaving the orphan for the next dispatch",
			"session", s.ExternalID, "bead", beadID, "err", err)
		return orphanLeftAlone
	}
	removeOrphanWorktree(ctx, role, deps, env, s, sessions)

	f := orphanFields(role, s)
	f["unclaimed"] = unclaimed
	slog.Info("orphan reconcile: orphaned session reclaimed", "session", s.ExternalID, "bead", beadID,
		"role", role.Name, "state", string(s.State), "lease_until", s.Meta[ccpool.MetaKeyLeaseUntil], "unclaimed", unclaimed)
	emitOrphan(ctx, env, deps, "info", orphanEventReclaimed, "orphaned session reclaimed after handler loss", f)
	return orphanReclaimed
}

// reclaimDeadOrphan reclaims a starting/ready/working orphan whose process is
// gone (ccpool row live=false), at once and whatever its time budget: it never
// budget-stops, escalates or comments a budget on the bead. The bead is released
// under the idle branch's guards plus one more: never while another open, live
// session works the same bead (a newer session of the role may hold the claim).
// A closed or nonexistent bead is not written, and the row is still closed; any
// other failure to read the bead leaves the orphan for the next pass.
func reclaimDeadOrphan(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, s ccpool.Session, sessions []ccpool.Session) orphanOutcome {
	cc := role.CCPool
	beadID := s.Meta[ccpool.MetaKeyBead]
	unclaimed := false
	if beadID != "" && (claimsBead(cc.Completion) || cc.Completion == roles.CloseOrTriage) {
		iss, err := beads.ShowObj(ctx, deps.BD, beadID)
		switch {
		case err != nil && beads.IsNotFound(err):
			slog.Info("orphan reconcile: dead orphan's bead does not exist; closing the row, writing nothing",
				"session", s.ExternalID, "bead", beadID)
		case err != nil:
			slog.Warn("orphan reconcile: bead lookup failed; leaving the dead orphan for the next dispatch",
				"session", s.ExternalID, "bead", beadID, "err", err)
			return orphanLeftAlone
		case iss.Status == "closed":
			slog.Info("orphan reconcile: dead orphan's bead is already closed; closing the row, writing nothing",
				"session", s.ExternalID, "bead", beadID)
		case cc.Completion == roles.CloseOrTriage:
			executor.SettleTriageOrphan(ctx, deps, role, beadID, s.ExternalID)
		case !otherLiveSessionWorks(beadID, s, sessions) &&
			(beads.HeldBySession(iss, cc.Actor, s.ClaudeSessionID) || heldByDispatchedSession(iss, beadID, s, sessions)):
			_ = beads.Comment(ctx, deps.BD, beadID, fmt.Sprintf(
				"orphaned session %s reclaimed after its process was lost (lease expired %s)", s.ExternalID, s.Meta[ccpool.MetaKeyLeaseUntil],
			))
			if err := beads.UnclaimObserved(ctx, deps.BD, iss); err != nil {
				slog.Warn("orphan reconcile: unclaim failed; leaving the dead orphan for the next dispatch",
					"session", s.ExternalID, "bead", beadID, "err", err)
				return orphanLeftAlone
			}
			unclaimed = true
		}
	}
	if err := deps.CC.SetMeta(ctx, s.ExternalID, ccpool.MetaKeyOrphanReclaimed, ccpool.FormatMetaTime(orphanNow(deps))); err != nil {
		slog.Warn("orphan reconcile: could not mark the row reclaimed", "session", s.ExternalID, "err", err)
	}
	if err := deps.CC.Close(ctx, s.ExternalID, false); err != nil {
		slog.Warn("orphan reconcile: close failed; leaving the dead orphan for the next dispatch",
			"session", s.ExternalID, "bead", beadID, "err", err)
		return orphanLeftAlone
	}
	after, err := deps.CC.List(ctx)
	if err != nil {
		after = nil
	}
	removeOrphanWorktree(ctx, role, deps, env, s, after)

	f := orphanFields(role, s)
	f["unclaimed"] = unclaimed
	f["dead"] = true
	slog.Info("orphan reconcile: dead orphaned session reclaimed", "session", s.ExternalID, "bead", beadID,
		"role", role.Name, "state", string(s.State), "unclaimed", unclaimed)
	emitOrphan(ctx, env, deps, "info", orphanEventReclaimed, "dead orphaned session reclaimed", f)
	return orphanReclaimed
}

// otherLiveSessionWorks reports whether an open, live session other than s
// works beadID.
func otherLiveSessionWorks(beadID string, s ccpool.Session, sessions []ccpool.Session) bool {
	for _, o := range sessions {
		if o.ExternalID != s.ExternalID && o.CloseReason == "" && o.Live && o.Meta[ccpool.MetaKeyBead] == beadID {
			return true
		}
	}
	return false
}

// heldByDispatchedSession reports whether iss is an in_progress claim the
// dispatcher can attribute to orphan s from its own record of (session, bead),
// not from the actor string: the session was started for beadID and no other
// open, live session in the pool works that bead, so nothing alive can be the
// holder.
func heldByDispatchedSession(iss beads.Issue, beadID string, s ccpool.Session, sessions []ccpool.Session) bool {
	if iss.Status != "in_progress" || iss.Assignee == "" || beadID == "" {
		return false
	}
	for _, o := range sessions {
		if o.ExternalID == s.ExternalID || o.CloseReason != "" || !o.Live {
			continue
		}
		if o.Meta[ccpool.MetaKeyBead] == beadID {
			return false
		}
	}
	return true
}

// stopActiveOrphan enforces the role's TIME budget on a starting/ready/working
// orphan, measured from its recorded launch time.
func stopActiveOrphan(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, s ccpool.Session) orphanOutcome {
	cc := role.CCPool
	limit := cc.Budget.Time
	if limit <= 0 {
		return orphanLeftAlone // a role with no time budget leaves working orphans alone
	}
	launched, ok := s.LaunchedAt()
	if !ok {
		return orphanLeftAlone // cannot measure elapsed time
	}
	elapsed := orphanNow(deps).Sub(launched)
	if _, level := cc.Budget.Evaluate(usage.Snapshot{}, elapsed); level < budget.Hard {
		return orphanLeftAlone
	}
	beadID := s.Meta[ccpool.MetaKeyBead]
	if beadID == "" {
		return orphanLeftAlone
	}
	// The hard stop unclaims (= reopens) the bead, which would undo a bead that
	// finished while its session was still wrapping up, so a closed bead is never
	// hard-stopped. A working session is left to the closed-bead reconcile once
	// its turn ends. A starting/ready one has never taken a turn (a prompted
	// session is working, then idle), so the closed-bead reconcile (idle and
	// needs_input only) would never reach it: close it here, with nothing to
	// wrap up and no bead to release.
	iss, err := beads.ShowObj(ctx, deps.BD, beadID)
	if err != nil {
		slog.Warn("orphan reconcile: bead lookup failed; not hard-stopping this pass",
			"session", s.ExternalID, "bead", beadID, "err", err)
		return orphanLeftAlone
	}
	if iss.Status == "closed" {
		if s.State == ccpool.StateStarting || s.State == ccpool.StateReady {
			return closeNeverPromptedOrphan(ctx, role, deps, env, s, elapsed)
		}
		slog.Info("orphan reconcile: over-budget working orphan's bead is already closed; leaving it to the closed-bead reconcile once its turn ends",
			"session", s.ExternalID, "bead", beadID)
		return orphanLeftAlone
	}

	pool := cc.PoolDir
	if pool == "" {
		pool = "default"
	}
	be := &watchdog.BudgetError{
		Role: role.Name, Pool: pool, Bead: beadID, Session: s.ExternalID,
		Limit: budget.LimitTime, Used: elapsed.Seconds(), Cap: limit.Seconds(), Elapsed: elapsed,
	}
	w := &watchdog.Watchdog{
		CC: deps.CC, BD: deps.BD, Log: deps.Log,
		Role: role.Name, Pool: cc.PoolDir,
		BudgetStopEscalateAfter: cc.BudgetStopEscalateAfter,
		FileRequests:            cc.OnFailure == roles.SupportRequest,
		RequestLabels:           cc.RequestLabels,
		RepoRoot:                deps.Cfg.RepoRoot,
		SessionWorktree:         s.CWD, // the orphan's own worktree, which safeToReset requires
	}
	slog.Info("orphan reconcile: over-budget orphan; running the hard stop", "session", s.ExternalID, "bead", beadID,
		"role", role.Name, "state", string(s.State), "elapsed", elapsed, "budget", limit)
	watchdog.HardStop(ctx, w, s.ExternalID, beadID, be)

	// The hard stop does not remove the worktree.
	after, err := deps.CC.List(ctx)
	if err != nil {
		after = nil
	}
	removeOrphanWorktree(ctx, role, deps, env, s, after)

	f := orphanFields(role, s)
	f["elapsed"] = elapsed.Seconds()
	f["budget_time"] = limit.Seconds()
	emitOrphan(ctx, env, deps, "error", orphanEventHardStop, "orphaned session over its time budget hard-stopped", f)
	return orphanHardStopped
}

// closeNeverPromptedOrphan closes a starting/ready orphan that is over its time
// budget and whose bead is already closed: it never took a turn, so there is
// nothing to wrap up and the bead is left as it is. Non-purge close, then the
// worktree under the usual guards.
func closeNeverPromptedOrphan(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, s ccpool.Session, elapsed time.Duration) orphanOutcome {
	beadID := s.Meta[ccpool.MetaKeyBead]
	if err := deps.CC.SetMeta(ctx, s.ExternalID, ccpool.MetaKeyOrphanReclaimed, ccpool.FormatMetaTime(orphanNow(deps))); err != nil {
		slog.Warn("orphan reconcile: could not mark the row reclaimed", "session", s.ExternalID, "err", err)
	}
	if err := deps.CC.Close(ctx, s.ExternalID, false); err != nil {
		slog.Warn("orphan reconcile: close failed; leaving the never-prompted orphan for the next pass",
			"session", s.ExternalID, "bead", beadID, "err", err)
		return orphanLeftAlone
	}
	after, err := deps.CC.List(ctx)
	if err != nil {
		after = nil
	}
	removeOrphanWorktree(ctx, role, deps, env, s, after)

	f := orphanFields(role, s)
	f["elapsed"] = elapsed.Seconds()
	f["unclaimed"] = false
	slog.Info("orphan reconcile: never-prompted over-budget orphan with a closed bead closed", "session", s.ExternalID, "bead", beadID,
		"role", role.Name, "state", string(s.State), "elapsed", elapsed)
	emitOrphan(ctx, env, deps, "info", orphanEventReclaimed, "never-prompted orphaned session closed after its bead closed", f)
	return orphanReclaimed
}

// removeOrphanWorktree removes the orphan's per-bead worktree and anchor
// branch under the same guards as the dispatch-time cleanup (cleanupWorktree):
// worktree isolation only; never the repo root; never while a live
// starting/ready/working/needs_input peer still uses the directory (a per-bead
// worktree is shared by every role's session for that bead); an unreadable
// session list keeps it; RemoveWorktree runs with force=false so git itself
// refuses a dirty tree, which is then kept and logged. sessions is the list
// read AFTER the orphan was closed.
func removeOrphanWorktree(ctx context.Context, role roles.Role, deps executor.Deps, env orphanEnv, s ccpool.Session, sessions []ccpool.Session) {
	cc := role.CCPool
	if s.CWD == "" || s.CWD == deps.Cfg.RepoRoot || !executor.UsesWorktreeIsolation(cc.Isolation) {
		return
	}
	if gwmLeased(s) {
		// pg-gwm owns the worktree; each role has its own, so no peer is consulted.
		endGWMLease(ctx, gwmClientFor(deps.GWM, deps.Cfg.RepoRoot), env.open, deps.Cfg.RepoRoot, s)
		return
	}
	if sessions == nil {
		slog.Warn("orphan reconcile: worktree kept -- session list unavailable", "session", s.ExternalID, "worktree", s.CWD)
		return
	}
	for _, o := range sessions {
		if o.ExternalID == s.ExternalID || !o.SharesCheckout(s) || !o.Live {
			continue
		}
		if o.State != ccpool.StateIdle && o.State != ccpool.StateErrored {
			slog.Info("orphan reconcile: worktree kept -- another live session still uses it",
				"session", s.ExternalID, "worktree", s.CWD, "peer", o.ExternalID, "peer_state", string(o.State))
			return
		}
	}
	wm, err := env.open(ctx, s.CWD)
	if err != nil {
		slog.Warn("orphan reconcile: worktree kept -- open failed", "session", s.ExternalID, "worktree", s.CWD, "err", err)
		return
	}
	if err := worktree.RemoveWithin(ctx, wm, s.CWD, false, deps.Cfg.WorktreeRemoveTimeout, worktree.PruneVia(env.open, deps.Cfg.RepoRoot)); err != nil {
		slog.Warn("orphan reconcile: worktree kept -- removal refused (uncommitted changes, or not a linked worktree)",
			"session", s.ExternalID, "worktree", s.CWD, "err", err)
		return
	}
	slog.Info("orphan reconcile: worktree removed", "session", s.ExternalID, "worktree", s.CWD)
	deleteAnchorBranch(ctx, env.open, deps.Cfg.RepoRoot, s.ExternalID, s.Meta[ccpool.MetaKeyBead])
}

// deleteAnchorBranch removes s's own throwaway pg-router/<beadID> anchor
// branch (worktree.Ensure's own doc comment: "a dedicated branch
// pg-router/<beadID>") now that the orphan reconcile has confirmed its
// worktree is gone. x/gitclient's RemoveWorktree runs only `git worktree
// remove` and never touches the branch (bead pg2-ci75j's root cause) --
// without this call, the branch is orphaned in repoRoot forever, exactly the
// ~100+-stray-branch state pg2-ci75j found in the ZR monorepo at its other
// two call sites.
//
// Deliberately reopens the gitclient at repoRoot rather than reusing the
// worktree.Opener result the caller already holds: that manager was opened
// at s.CWD, which RemoveWorktree just removed, so it can no longer spawn git
// at all -- a branch is a repo-level ref that must be deleted from a still-
// existing checkout, the same anchor worktree.Ensure itself used to create
// the branch in the first place (internal/worktree/worktree.go's Ensure
// opens repoRoot, not the not-yet-created worktree path, to create it).
//
// beadID comes from the session's own pgrouter.bead metadata
// (ccpool.MetaKeyBead) -- the SAME source beadAlreadyClosed above already
// trusts for this session's bead identity, rather than re-deriving one from
// s.CWD's basename. An empty beadID (an older session dispatched before
// pg2-5sirm's meta round-trip, or a non-"worktree"-isolation stray this
// sweep still matched by prefix alone) is a no-op: "pg-router/" alone is not
// a real branch, and there is nothing safe to delete.
//
// These are pg-router's own internal per-dispatch anchor branches, reset at
// HEAD on every dispatch (worktree.Ensure's own ResetBranch/-B) -- never a
// user branch with independent value -- so once the worktree is confirmed
// removed the branch has fully served its purpose. Most are never merged
// into anything, so deletion uses force (`git branch -D`) rather than plain
// `-d`, which would refuse constantly for exactly that reason.
//
// Fails soft exactly like RemoveWorktree above: any error here (open
// failure, the branch already gone, a client that isn't a BranchManager, a
// transient git error) is logged and left for the next sweep, never
// escalated -- an orphaned branch costs disk, not correctness.
func deleteAnchorBranch(ctx context.Context, open worktree.Opener, repoRoot, externalID, beadID string) {
	if beadID == "" {
		return
	}
	branch := "pg-router/" + beadID
	root, err := open(ctx, repoRoot)
	if err != nil {
		slog.Warn("teardown: branch delete: open repo root failed (left for next sweep)",
			"session", externalID, "branch", branch, "err", err)
		return
	}
	bm, ok := root.(gitclient.BranchManager)
	if !ok {
		return
	}
	if err := bm.DeleteBranch(ctx, branch, true); err != nil {
		slog.Warn("teardown: branch delete failed (left for next sweep)",
			"session", externalID, "branch", branch, "err", err)
		return
	}
	slog.Info("teardown: branch deleted", "session", externalID, "branch", branch)
}
