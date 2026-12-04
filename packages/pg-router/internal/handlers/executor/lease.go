package executor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/sessionlock"
)

// Supervision lease (bead pg2-g2u9m, INV-CCH-18).
//
// A handler process is a per-dispatch child of the daemon and alone supervises
// the session it launched: the completion wait, the budget watchdog and the
// terminal cleanup all die with it (daemon restart, crash, or giving up at
// MaxWait). To let a LATER dispatch tell a supervised session from an orphan,
// the handler stamps pgrouter.lease_until = now + LeaseTTL on the session's
// metadata every LeaseRefreshInterval (LeaseTTL / 4) for as long as the dispatch is alive; an expired
// lease means nobody is supervising the session. The initial value is written
// atomically by `ccpool new --meta` (ccpool.DispatchMeta). ccpool applies it
// when it inserts the session's row, before the launch wait (bead pg2-7139f), so
// it covers the whole launch wait and a session still inside Ensure, or what a
// failed launch leaves behind, is never an orphan. (A ccpool older than that
// fix applied --meta only once the session was ready; launchWindow, in
// ccpool.go, is the fallback for a row with no lease.)

const (
	// leaseWriteTimeout bounds one lease refresh, so a wedged `ccpool meta set`
	// cannot stall the refresh loop past the lease TTL.
	leaseWriteTimeout = 30 * time.Second
	// leaseErrorAfter is the consecutive-failure count at which a failing refresh
	// escalates from WARN to ERROR (and every further multiple of it), so a live
	// handler whose lease is lapsing is visible in the log.
	leaseErrorAfter = 3
	// absorbLockWait bounds how long an absorbing dispatch waits for an in-flight
	// orphan reclaim of the same session before giving up.
	absorbLockWait = 30 * time.Second
	// absorbLockStep is the retry step while waiting for that lock.
	absorbLockStep = 50 * time.Millisecond
)

// leaseRefresher writes the lease for one session and tracks consecutive
// failures. It is used by a single goroutine at a time.
type leaseRefresher struct {
	r        *ccpoolRun
	name     string
	failures int
}

// ErrSuperseded is the cause a dispatch's supervision is cancelled with when a
// newer dispatch absorbed its session and took over the lease (a higher
// generation): the dispatch stops without a terminal action (D-8).
var ErrSuperseded = errors.New("dispatch superseded by a newer dispatch of the same session")

// refresh first reads the session's metadata and, when the lease generation
// there is above the one this dispatch owns, ends the dispatch's supervision as
// superseded (no write). Otherwise it stamps pgrouter.lease_until = now +
// LeaseTTL. A failure never fails the dispatch: it is logged (WARN; ERROR at
// every leaseErrorAfter-th consecutive failure) and retried on the next tick.
// A metadata read that fails counts as a failure but decides nothing: the expiry
// is still written. The refresh never writes the owner or generation keys.
func (l *leaseRefresher) refresh(ctx context.Context) {
	wctx, cancel := context.WithTimeout(ctx, leaseWriteTimeout)
	defer cancel()
	readErr := l.checkSuperseded(wctx)
	if l.r.superseded.Load() {
		return
	}
	until := l.r.deps.clock().Add(l.r.deps.Cfg.LeaseTTL)
	err := l.r.deps.CC.SetMeta(wctx, l.name, ccpool.MetaKeyLeaseUntil, ccpool.FormatMetaTime(until))
	if err == nil && readErr == nil {
		if l.failures > 0 {
			slog.Info("lease refresh recovered", "session", l.name, "after_failures", l.failures)
		}
		l.failures = 0
		return
	}
	if err == nil {
		err = readErr
	}
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return // the dispatch is ending; not a lease fault
	}
	l.failures++
	if l.failures%leaseErrorAfter == 0 {
		slog.Error("lease refresh keeps failing; this session's lease is lapsing and a later dispatch may reclaim it as an orphan",
			"session", l.name, "consecutive_failures", l.failures, "lease_ttl", l.r.deps.Cfg.LeaseTTL, "err", err)
		return
	}
	slog.Warn("lease refresh failed", "session", l.name, "consecutive_failures", l.failures, "err", err)
}

// checkSuperseded reads the session's lease generation and, when it is above
// the generation this dispatch owns, marks the dispatch superseded and cancels
// its supervision (wait loop, watchdog, refresher) with ErrSuperseded. It does
// nothing for a dispatch that owns no generation (lease off) or a Runner that
// cannot read metadata; a failed read is returned and decides nothing.
func (l *leaseRefresher) checkSuperseded(ctx context.Context) error {
	own := l.r.generation.Load()
	mr, ok := l.r.deps.CC.(ccpool.MetaReader)
	if own <= 0 || !ok {
		return nil
	}
	meta, err := mr.GetMeta(ctx, l.name)
	if err != nil {
		return fmt.Errorf("read lease generation: %w", err)
	}
	if seen := ccpool.ParseLeaseGeneration(meta); seen > own {
		slog.Warn("lease superseded by a newer dispatch; stopping without terminal actions",
			"session", l.name, "owner", l.r.ownerID, "own_generation", own,
			"seen_generation", seen, "seen_owner", meta[ccpool.MetaKeyLeaseOwner])
		l.r.superseded.Store(true)
		if l.r.cancelDispatch != nil {
			l.r.cancelDispatch(ErrSuperseded)
		}
	}
	return nil
}

// startLease starts the background lease refresh for session name and returns
// its stop function (idempotent; it waits for the loop to exit). It writes once
// immediately, then every LeaseTTL / 4 (not every wait poll: the lease needs far
// fewer process launches than the poll), until stop is called or ctx ends. A
// non-positive LeaseTTL disables the lease (stop is a no-op), which is also how
// a session launched without lease metadata stays unleased. Call it from Ensure
// success (or absorb) and defer the stop so the lease covers Send, the wait, the
// watchdog, the worktree cleanup's quiet wait and the settled-session close.
func (r *ccpoolRun) startLease(ctx context.Context, name string) (stop func()) {
	if r.deps.Cfg.LeaseTTL <= 0 {
		return func() {}
	}
	every := r.deps.Cfg.LeaseRefreshInterval()
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	l := &leaseRefresher{r: r, name: name}
	go func() {
		defer close(done)
		l.refresh(lctx)
		r.renewWorktreeLease(lctx, name)
		tick, stopTick := r.deps.newTicker(every)
		defer stopTick()
		for {
			select {
			case <-lctx.Done():
				return
			case <-tick:
				l.refresh(lctx)
				r.renewWorktreeLease(lctx, name)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// takeOverForAbsorb is the lease handshake an absorbing dispatch performs
// BEFORE it starts waiting on an existing session (bead pg2-g2u9m, INV-CCH-18):
// it takes the same per-session flock the orphan reconcile takes, re-reads the
// row, and refreshes the lease while holding it, so a reconcile that observed
// an expired lease either finishes first (and the row is then closed, so the
// session is not absorbable) or sees the fresh lease and aborts. ok is false
// when the row can no longer be absorbed (gone, closed, reclaimed as an
// orphan, or its turn has ended: INV-CCH-30's absorbable): the caller then
// declines, and the next offer decides afresh. Without a configured lock dir
// (unit tests; production always sets one) there is nothing to exclude, and
// the lease is simply refreshed.
func (r *ccpoolRun) takeOverForAbsorb(ctx context.Context, existing ccpool.Session, eventID string) (ccpool.Session, bool, error) {
	if r.deps.LockDir == "" {
		if _, err := r.takeOverLease(ctx, existing); err != nil {
			return ccpool.Session{}, false, err
		}
		r.refreshLeaseOnce(ctx, existing.ExternalID)
		return existing, true, nil
	}
	lock, err := r.lockSession(ctx, existing.ExternalID)
	if err != nil {
		return ccpool.Session{}, false, err
	}
	defer lock.Unlock()
	sessions, err := r.deps.CC.List(ctx)
	if err != nil {
		// Can't tell. Keep the original absorb decision: planPriorSessions already
		// chose this row, and an unreadable list is also what active() treats as
		// "keep waiting".
		if _, err := r.takeOverLease(ctx, existing); err != nil {
			return ccpool.Session{}, false, err
		}
		r.refreshLeaseOnce(ctx, existing.ExternalID)
		return existing, true, nil
	}
	for _, s := range sessions {
		if s.ExternalID != existing.ExternalID {
			continue
		}
		if !r.absorbableOrWaiting(s, eventID) {
			slog.Info("absorb: session was closed, reclaimed or settled while taking over; declining",
				"session", s.ExternalID, "close_reason", s.CloseReason, "state", string(s.State), "live", s.Live)
			return ccpool.Session{}, false, nil
		}
		if _, err := r.takeOverLease(ctx, s); err != nil {
			return ccpool.Session{}, false, err
		}
		r.refreshLeaseOnce(ctx, s.ExternalID)
		return s, true, nil
	}
	return ccpool.Session{}, false, nil
}

// takeOverLease makes this dispatch the session's lease owner (D-8): inside the
// per-session lock the caller holds, from the row s it just read, it writes
// owner = this dispatch's id, supervisors, and generation = the row's
// generation + 1 (an absent or unparsable generation reads as 0, so the first
// takeover writes 1). supervisors is the previous count (1 when absent or
// unparsable) plus one when the previous lease expiry is still later than the
// takeover instant, else 1; it is returned for the caller to report. The owner
// and supervisors are written before the generation, so a reader that sees the
// new generation sees its owner. Any write failure aborts the absorption. With
// the lease off (non-positive LeaseTTL) there is nothing to fence and it
// writes nothing. The new generation is recorded on the dispatch for its
// refresher and its watchdog.
func (r *ccpoolRun) takeOverLease(ctx context.Context, s ccpool.Session) (supervisors int, err error) {
	if r.deps.Cfg.LeaseTTL <= 0 {
		return 0, nil
	}
	gen := s.LeaseGeneration() + 1
	supervisors = 1
	if until, ok := s.LeaseUntil(); ok && until.After(r.deps.clock()) {
		supervisors = s.LeaseSupervisors() + 1
	}
	for _, kv := range [][2]string{
		{ccpool.MetaKeyLeaseOwner, r.ownerID},
		{ccpool.MetaKeySupervisors, strconv.Itoa(supervisors)},
		{ccpool.MetaKeyLeaseGeneration, strconv.FormatInt(gen, 10)},
	} {
		if err := r.deps.CC.SetMeta(ctx, s.ExternalID, kv[0], kv[1]); err != nil {
			return 0, fmt.Errorf("take over the lease of %s (%s): %w", s.ExternalID, kv[0], err)
		}
	}
	r.generation.Store(gen)
	r.supervisors = supervisors
	slog.Info("took over the session's supervision lease", "session", s.ExternalID,
		"owner", r.ownerID, "generation", gen, "supervisors", supervisors)
	return supervisors, nil
}

// refreshLeaseOnce writes the lease synchronously, best effort.
func (r *ccpoolRun) refreshLeaseOnce(ctx context.Context, name string) {
	if r.deps.Cfg.LeaseTTL <= 0 {
		return
	}
	(&leaseRefresher{r: r, name: name}).refresh(ctx)
}

// lockSession takes the per-session flock, retrying until absorbLockWait. The
// holder is an orphan reconcile mid-action on this very session, so the wait is
// short and bounded; an error means the dispatch must not absorb blind.
func (r *ccpoolRun) lockSession(ctx context.Context, externalID string) (*sessionlock.Lock, error) {
	deadline := time.Now().Add(absorbLockWait)
	for {
		l, err := sessionlock.TryLock(r.deps.LockDir, externalID)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, sessionlock.ErrHeld) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, errors.New("session " + externalID + " is being reclaimed as an orphan; could not take over within " + absorbLockWait.String())
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(absorbLockStep):
		}
	}
}
