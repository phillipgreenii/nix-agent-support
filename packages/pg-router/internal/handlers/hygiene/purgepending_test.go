package hygiene

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// Two-phase teardown tests (bead pg2-kqegi, INV-CCH-20). The fakes share one
// callLog so the order ACROSS the ccpool and git seams is asserted, not just
// each seam's own order.

const (
	tpRepoRoot = "/repo/root"
	tpBead     = "zr-w"
	tpID       = "pg-router-worker-zr-w"
)

// tpEnv is one two-phase scenario: a real temp worktree directory so the
// existence checks see real filesystem state, and fakes sharing one log.
type tpEnv struct {
	t       *testing.T
	log     *callLog
	cc      *fakeCC
	open    *fakeWorktreeOpener
	wtDir   string
	cwd     string
	session ccpool.Session
}

func newTPEnv(t *testing.T) *tpEnv {
	t.Helper()
	log := &callLog{}
	wtDir := t.TempDir()
	cwd := filepath.Join(wtDir, tpBead)
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &tpEnv{
		t:     t,
		log:   log,
		cc:    &fakeCC{callLog: log},
		open:  &fakeWorktreeOpener{callLog: log},
		wtDir: wtDir,
		cwd:   cwd,
	}
	e.session = ccpool.Session{
		ExternalID: tpID,
		State:      ccpool.StateIdle,
		CWD:        cwd,
		Meta:       map[string]string{ccpool.MetaKeyBead: tpBead},
	}
	return e
}

func (e *tpEnv) markedRow(mut func(*ccpool.Session)) ccpool.Session {
	s := e.session
	s.Meta = map[string]string{ccpool.MetaKeyBead: tpBead, ccpool.MetaKeyPurgePending: "1"}
	s.CloseReason = "handler"
	s.Live = false
	if mut != nil {
		mut(&s)
	}
	return s
}

// removingWorktree makes RemoveWorktree delete the directory, like real git.
func (e *tpEnv) removingWorktree() {
	e.open.removeHook = func(path string) error { return os.RemoveAll(path) }
}

var closedBead = dtest.FakeBR{Out: map[string]string{"show " + tpBead + " --json": `{"status":"closed"}`}}

func (e *tpEnv) wantLog(want ...string) {
	e.t.Helper()
	if got := e.log.all(); !reflect.DeepEqual(got, want) {
		e.t.Errorf("call log mismatch\n got: %q\nwant: %q", got, want)
	}
}

func (e *tpEnv) attemptLog(n string) string {
	return "SetMeta:" + tpID + ":pgrouter.purge_attempts=" + n
}

// The attempt counter continues from the recorded value.
func TestRetry_attemptCountIncrements(t *testing.T) {
	e := newTPEnv(t)
	e.removingWorktree()
	row := e.markedRow(func(s *ccpool.Session) { s.Meta[ccpool.MetaKeyPurgeAttempts] = "2" })
	e.cc.ListSeq = [][]ccpool.Session{{row}}
	reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, dtest.FakeBR{}, "pg-router-", tpRepoRoot, nil)
	if got := e.log.all(); len(got) == 0 || got[0] != e.attemptLog("3") {
		t.Errorf("first call = %v, want %q", got, e.attemptLog("3"))
	}
}

// Only ONE marked row is retried per pass.
func TestRetry_boundedToOneRowPerPass(t *testing.T) {
	e := newTPEnv(t)
	e.removingWorktree()
	cwd2 := filepath.Join(e.wtDir, "zr-x")
	if err := os.MkdirAll(cwd2, 0o755); err != nil {
		t.Fatal(err)
	}
	a := e.markedRow(nil)
	b := e.markedRow(func(s *ccpool.Session) {
		s.ExternalID, s.CWD = "pg-router-worker-zr-x", cwd2
		s.Meta[ccpool.MetaKeyBead] = "zr-x"
	})
	e.cc.ListSeq = [][]ccpool.Session{{a, b}}
	n := reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, dtest.FakeBR{}, "pg-router-", tpRepoRoot, nil)
	if n != 1 {
		t.Fatalf("reconcile = %d, want 1 (one retry per pass)", n)
	}
	if !reflect.DeepEqual(e.cc.Closed, []string{tpID}) {
		t.Errorf("only the first marked row may be handled; Closed=%v", e.cc.Closed)
	}
	if _, err := os.Stat(cwd2); err != nil {
		t.Errorf("the second row's worktree must be untouched this pass: %v", err)
	}
}

// A row skipped by a guard is not an attempt: the next marked row gets the slot.
func TestRetry_midTurnRowIsSkippedNotCounted(t *testing.T) {
	e := newTPEnv(t)
	e.removingWorktree()
	cwd2 := filepath.Join(e.wtDir, "zr-x")
	if err := os.MkdirAll(cwd2, 0o755); err != nil {
		t.Fatal(err)
	}
	working := e.markedRow(func(s *ccpool.Session) {
		s.ExternalID, s.CWD = "pg-router-worker-zr-y", filepath.Join(e.wtDir, "zr-y")
		s.State, s.Live, s.CloseReason = ccpool.StateWorking, true, ""
	})
	next := e.markedRow(func(s *ccpool.Session) {
		s.ExternalID, s.CWD = "pg-router-worker-zr-x", cwd2
		s.Meta[ccpool.MetaKeyBead] = "zr-x"
	})
	e.cc.ListSeq = [][]ccpool.Session{{working, next}}
	if n := reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, dtest.FakeBR{}, "pg-router-", tpRepoRoot, nil); n != 1 {
		t.Fatalf("reconcile = %d, want 1", n)
	}
	for _, id := range e.cc.Closed {
		if id == "pg-router-worker-zr-y" {
			t.Errorf("a mid-turn row must never be closed; Closed=%v", e.cc.Closed)
		}
	}
}

// A still-live marked row (its non-purge close failed) is re-closed non-purge
// first, then purged (the row is not a lease, so there is nothing to release).
func TestRetry_liveMarkedRowIsReclosedFirst(t *testing.T) {
	e := newTPEnv(t)
	row := e.markedRow(func(s *ccpool.Session) { s.Live, s.CloseReason = true, "" })
	e.cc.ListSeq = [][]ccpool.Session{{row}}
	if n := reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, dtest.FakeBR{}, "pg-router-", tpRepoRoot, nil); n != 1 {
		t.Fatalf("reconcile = %d, want 1", n)
	}
	e.wantLog(
		e.attemptLog("1"),
		"Close:"+tpID+":purge=false",
		"Close:"+tpID+":purge=true",
	)
}

// A still-live marked row whose transcript is not quiet is deferred.
func TestRetry_liveMarkedRowWithActiveTranscriptIsDeferred(t *testing.T) {
	e := newTPEnv(t)
	row := e.markedRow(func(s *ccpool.Session) { s.Live, s.CloseReason = true, "" })
	e.cc.ListSeq = [][]ccpool.Session{{row}}
	notQuiet := func(ccpool.Session) bool { return false }
	if n := reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, dtest.FakeBR{}, "pg-router-", tpRepoRoot, notQuiet); n != 0 {
		t.Fatalf("reconcile = %d, want 0", n)
	}
	e.wantLog()
}

// One pass: a marked row is handled by exactly one branch. With a closed bead
// and a reconcilable state, the closed-bead branch must NOT also close it.
func TestReconcile_markedRowIsHandledOncePerPass(t *testing.T) {
	e := newTPEnv(t)
	e.removingWorktree()
	idleMarked := e.markedRow(func(s *ccpool.Session) { s.State = ccpool.StateIdle })
	e.cc.ListSeq = [][]ccpool.Session{{idleMarked}}
	n := reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, closedBead, "pg-router-", tpRepoRoot, nil)
	if n != 1 {
		t.Fatalf("reconcile = %d, want 1", n)
	}
	if !reflect.DeepEqual(e.cc.ClosedPurge, []bool{true}) {
		t.Errorf("a marked row must be purged exactly once, never re-two-phased; ClosedPurge=%v", e.cc.ClosedPurge)
	}
}

// A marked row whose retry is skipped (mid-turn) is still not picked up by the
// closed-bead branch in the same pass.
func TestReconcile_skippedMarkedRowIsNotHandledByClosedBeadBranch(t *testing.T) {
	e := newTPEnv(t)
	// needs_input would be reconcilable (closed bead), but it is marked; and it is
	// still live with an active transcript, so the retry defers it.
	row := e.markedRow(func(s *ccpool.Session) { s.State, s.Live, s.CloseReason = ccpool.StateNeedsInput, true, "" })
	e.cc.ListSeq = [][]ccpool.Session{{row}}
	notQuiet := func(ccpool.Session) bool { return false }
	if n := reconcileClosedBeadSessions(context.Background(), e.cc, e.open.Open, closedBead, "pg-router-", tpRepoRoot, notQuiet); n != 0 {
		t.Fatalf("reconcile = %d, want 0", n)
	}
	e.wantLog()
}

// The orphan pass skips a marked row even when its lease has expired.
func TestIsOrphanOf_skipsPurgePendingRow(t *testing.T) {
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	role := roles.Role{Name: "worker"}
	row := ccpool.Session{
		ExternalID: "pg-router-worker-zr-w",
		State:      ccpool.StateIdle,
		Meta: map[string]string{
			ccpool.MetaKeyPool:       ccpool.PoolName,
			ccpool.MetaKeyRole:       "worker",
			ccpool.MetaKeyLeaseUntil: ccpool.FormatMetaTime(now.Add(-time.Hour)),
		},
	}
	if !isOrphanOf(row, role, "pg-router-", now) {
		t.Fatal("control: an unmarked expired-lease row must be an orphan")
	}
	row.Meta[ccpool.MetaKeyPurgePending] = "1"
	if isOrphanOf(row, role, "pg-router-", now) {
		t.Error("a purge_pending row must not be an orphan (INV-CCH-20 exclusivity)")
	}
}
