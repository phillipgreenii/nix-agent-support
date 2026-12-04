package hygiene

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/x/gitclient"
)

// fakeCC is a minimal ccpool.Runner test double — this module's own local
// reimplementation of packages/pg-router's (now-deleted) dtest.FakeCC shape
// (ListSeq/Closed/ClosedPurge), since that package is unreachable from here
// (Go's internal-package visibility rule). listErr (reconcile_test.go's own
// addition, pg2-hrppg) injects a `ccpool list` failure; unset (nil), List
// behaves exactly as before.
type fakeCC struct {
	mu          sync.Mutex
	ListSeq     [][]ccpool.Session
	listIdx     int
	listErr     error
	Closed      []string
	ClosedPurge []bool

	// callLog, when non-nil, receives one entry per SetMeta/Close call, in order;
	// share it with fakeWorktreeOpener.callLog to assert the cross-seam ordering
	// of a two-phase teardown (pg2-kqegi).
	callLog *callLog
	// MetaSets records every SetMeta call as "id key=value".
	MetaSets []string
	// setMetaErr, when set, fails every SetMeta (after recording it).
	setMetaErr error
	// closeErrNonPurge / closeErrPurge fail the corresponding Close calls.
	closeErrNonPurge, closeErrPurge error
	// onClose, when set, runs inside every Close (after recording it).
	onClose func(externalID string, purge bool)
}

// callLog is a goroutine-safe ordered log shared between the fakes.
type callLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *callLog) add(e string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, e)
}

func (l *callLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.entries...)
}

func (f *fakeCC) Ensure(context.Context, string, string, string, map[string]string, map[string]string) error {
	return nil
}
func (f *fakeCC) Send(context.Context, string, string, ccpool.SendMode) error { return nil }
func (f *fakeCC) Cancel(context.Context, string) error                        { return nil }

func (f *fakeCC) Close(_ context.Context, externalID string, purge bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Closed = append(f.Closed, externalID)
	f.ClosedPurge = append(f.ClosedPurge, purge)
	f.callLog.add("Close:" + externalID + ":purge=" + strconv.FormatBool(purge))
	if f.onClose != nil {
		f.onClose(externalID, purge)
	}
	if purge {
		return f.closeErrPurge
	}
	return f.closeErrNonPurge
}

func (f *fakeCC) List(context.Context) ([]ccpool.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	if len(f.ListSeq) == 0 {
		return nil, nil
	}
	i := f.listIdx
	if i >= len(f.ListSeq) {
		i = len(f.ListSeq) - 1
	}
	f.listIdx++
	return f.ListSeq[i], nil
}

func (f *fakeCC) SetMeta(_ context.Context, externalID, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.MetaSets = append(f.MetaSets, externalID+" "+key+"="+value)
	f.callLog.add("SetMeta:" + externalID + ":" + key + "=" + value)
	return f.setMetaErr
}

func (f *fakeCC) Capacity(context.Context) (ccpool.Capacity, error) {
	return ccpool.Capacity{Free: 1}, nil
}

var _ ccpool.Runner = (*fakeCC)(nil)

// fakeWorktreeOpener is a worktree.Opener test double supporting per-path
// error injection on BOTH failure shapes the removed shutdown sweep's fail-soft
// worktree removal must tolerate: Open itself failing (a cwd that is not
// inside any git repository at all — the "path"/"workforest" isolation
// case) and Open succeeding but the returned manager's RemoveWorktree
// failing (a cwd that IS inside a repository but is not a registered
// linked worktree of it — the "none" isolation case, where cwd is the
// repo's own main working tree). This file's own local double (mirrors
// fakeCC's own local-reimplementation rationale above); internal/dtest's
// shared NoopGitOpener/NoopWorktreeManager offer no error injection on
// RemoveWorktree itself, only on Open.
type fakeWorktreeOpener struct {
	mu            sync.Mutex
	OpenErrAt     map[string]bool // dir -> Open fails (not inside any git repository)
	RemoveErrAt   map[string]bool // dir -> the opened manager's RemoveWorktree fails (not a linked worktree)
	Removed       []string        // every path RemoveWorktree was actually invoked with
	Opens         []string        // every dir Open was invoked with, in order (pg2-tpa18)
	BranchDeletes []branchDelete  // every DeleteBranch call recorded (pg2-tpa18)
	Pruned        int             // PruneWorktrees calls (pg2-kqegi)
	callLog       *callLog        // shared ordered log (pg2-kqegi); nil disables
	// removeHook runs inside RemoveWorktree (after recording it) and returns the
	// error to report, letting a test simulate a removal that deletes the directory
	// (or fails) with real filesystem effects.
	removeHook func(path string) error
}

// branchDelete records one DeleteBranch(branch, force) call — pg2-tpa18's
// own test double addition, mirroring internal/dtest.NoopWorktreeManager's
// DeleteBranch recording added by bead pg2-ci75j at the other two call
// sites.
type branchDelete struct {
	Branch string
	Force  bool
}

func (o *fakeWorktreeOpener) Open(_ context.Context, dir string) (gitclient.WorktreeManager, error) {
	o.mu.Lock()
	o.Opens = append(o.Opens, dir)
	o.mu.Unlock()
	if o.OpenErrAt[dir] {
		return nil, gitclient.ErrNotARepository
	}
	return &fakeWorktreeManager{owner: o}, nil
}

// fakeWorktreeManager is both a gitclient.WorktreeManager AND a
// gitclient.BranchManager — like the real *gitclient.Client — so
// deleteAnchorBranch's own `root.(gitclient.BranchManager)` type assertion
// (preshutdown.go) succeeds against this fake too (bead pg2-ci75j's pattern,
// applied at this third call site by pg2-tpa18).
type fakeWorktreeManager struct{ owner *fakeWorktreeOpener }

var (
	_ gitclient.WorktreeManager = (*fakeWorktreeManager)(nil)
	_ gitclient.BranchManager   = (*fakeWorktreeManager)(nil)
)

func (m *fakeWorktreeManager) CreateWorktree(context.Context, string, string, gitclient.CreateWorktreeOptions) (*gitclient.Handle, error) {
	return nil, nil // unused by preShutdown's teardown sweep
}

func (m *fakeWorktreeManager) RemoveWorktree(_ context.Context, path string, _ bool) error {
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	m.owner.Removed = append(m.owner.Removed, path)
	m.owner.callLog.add("RemoveWorktree:" + path)
	if m.owner.removeHook != nil {
		return m.owner.removeHook(path)
	}
	if m.owner.RemoveErrAt[path] {
		return errors.New("git: not a linked worktree")
	}
	return nil
}

func (m *fakeWorktreeManager) PruneWorktrees(context.Context) error {
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	m.owner.Pruned++
	m.owner.callLog.add("Prune")
	return nil
}

func (m *fakeWorktreeManager) DeleteBranch(_ context.Context, branch string, force bool) error {
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	m.owner.BranchDeletes = append(m.owner.BranchDeletes, branchDelete{Branch: branch, Force: force})
	m.owner.callLog.add("DeleteBranch:" + branch)
	return nil
}
