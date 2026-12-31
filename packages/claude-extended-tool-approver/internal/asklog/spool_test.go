package asklog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func spoolInputFor(id string) *hookio.HookInput {
	return &hookio.HookInput{
		SessionID: "s1", CWD: "/tmp", ToolName: "Bash", ToolUseID: id,
		ToolInput: json.RawMessage(`{"command":"date"}`),
	}
}

func spoolCountRows(t *testing.T, s *Store, where string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM tool_decisions WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSpool_DrainReplaysWithOriginalTimeAndTrace(t *testing.T) {
	db := filepath.Join(t.TempDir(), "asks.db")
	sandbox := true
	res := hookio.RuleResult{
		Decision: hookio.Approve, Reason: "r",
		Trace: []hookio.TraceEntry{{RuleName: "rule-a", Decision: hookio.Approve, Reason: "x"}},
	}
	// Stamp the spool entry an hour in the past instead of sleeping past
	// RFC3339's 1 s resolution.
	realClock := clock
	clock = func() time.Time { return realClock().Add(-time.Hour) }
	err := AppendToSpool(db, spoolInputFor("tu1"), res, &sandbox, "test")
	clock = realClock
	if err != nil {
		t.Fatal(err)
	}
	if got := SpoolLen(db); got != 1 {
		t.Fatalf("SpoolLen = %d, want 1", got)
	}
	s, err := NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	n, err := s.DrainSpool(context.Background(), db, 10)
	if err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	var created string
	var sb int
	var traces int
	if err := s.db.QueryRowContext(context.Background(), `SELECT created_at, sandbox_enabled, (SELECT COUNT(*) FROM decision_trace_entries) FROM tool_decisions WHERE tool_use_id='tu1'`).Scan(&created, &sb, &traces); err != nil {
		t.Fatal(err)
	}
	if created == nowISO() || sb != 1 || traces != 1 {
		t.Fatalf("created=%s (now %s) sandbox=%d traces=%d", created, nowISO(), sb, traces)
	}
	if SpoolLen(db) != 0 {
		t.Fatal("spool not emptied")
	}
}

func TestSpool_DrainDedupesAndKeepsOverflow(t *testing.T) {
	db := filepath.Join(t.TempDir(), "asks.db")
	s, err := NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	res := hookio.RuleResult{Decision: hookio.Ask}
	// tu1 already committed (an abandoned write that landed anyway)
	if err := RecordPreToolDecision(s, spoolInputFor("tu1"), res); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"tu1", "tu2", "tu3"} {
		if err := AppendToSpool(db, spoolInputFor(id), res, nil, "test"); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.DrainSpool(context.Background(), db, 1) // max 1: tu1 is skipped (dup), tu2 inserted, tu3 kept
	if err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if c := spoolCountRows(t, s, `tool_use_id='tu1'`); c != 1 {
		t.Fatalf("tu1 rows = %d, want 1", c)
	}
	if SpoolLen(db) != 1 {
		t.Fatalf("SpoolLen = %d, want 1 (overflow kept)", SpoolLen(db))
	}
	if n, err = s.DrainSpool(context.Background(), db, 10); err != nil || n != 1 {
		t.Fatalf("second drain = %d, %v", n, err)
	}
	if c := spoolCountRows(t, s, `1=1`); c != 3 {
		t.Fatalf("rows = %d, want 3", c)
	}
}

func TestRunWithin_TimesOutAndPassesErrors(t *testing.T) {
	// fn blocks on a channel (not a sleep) until the test releases it, so the
	// budget timer is the only thing that can end RunWithin.
	release := make(chan struct{})
	defer close(release)
	err := RunWithin(10*time.Millisecond, func() error { <-release; return nil })
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("err=%v, want ErrBudgetExceeded", err)
	}
	want := errors.New("boom")
	if got := RunWithin(time.Second, func() error { return want }); got != want {
		t.Fatalf("got %v", got)
	}
}

func TestOpenWithin_NormalPath(t *testing.T) {
	s, err := OpenWithin(filepath.Join(t.TempDir(), "asks.db"), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
}

// A write that misses its budget while another connection holds the database
// write lock must not commit once the lock is released: the caller spools that
// record, so a late commit would duplicate the row. Uses the real SQLite lock.
func TestRunWithinCtx_BudgetMissedWriteNeverCommits(t *testing.T) {
	old := ctxGrace
	ctxGrace = 30 * time.Second // wait for the cancelled write to stop; returns as soon as it does
	defer func() { ctxGrace = old }()

	db := filepath.Join(t.TempDir(), "asks.db")
	s, err := NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	locker, err := sql.Open("sqlite", db+"?_busy_timeout=100")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locker.Close() }()
	conn, err := locker.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}

	writeReturned := make(chan struct{})
	err = RunWithinCtx(100*time.Millisecond, func(ctx context.Context) error {
		defer close(writeReturned)
		return RecordPreToolDecisionCtx(ctx, s, spoolInputFor("tu1"), hookio.RuleResult{Decision: hookio.Approve})
	})
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("err = %v, want ErrBudgetExceeded", err)
	}
	// RunWithinCtx waits (up to ctxGrace) for the cancelled write to stop, so
	// the write has already returned: it can no longer take the lock, however
	// long the test waits. Assert that directly instead of sleeping.
	select {
	case <-writeReturned:
	default:
		t.Fatal("budget-missed write was still running after RunWithinCtx returned, so it could commit once the lock is released")
	}
	if _, err := conn.ExecContext(t.Context(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if n := spoolCountRows(t, s, `tool_use_id = ?`, "tu1"); n != 0 {
		t.Fatalf("budget-missed write committed %d row(s) after the lock was released", n)
	}
}

// A .draining.<pid> file left by a drain whose process is dead is adopted: its
// rows reach the store and the file is gone. A live pid's file is left alone.
func TestSpool_DrainAdoptsDeadPidFile(t *testing.T) {
	db := filepath.Join(t.TempDir(), "asks.db")
	if err := AppendToSpool(db, spoolInputFor("tu1"), hookio.RuleResult{Decision: hookio.Approve}, nil, "test"); err != nil {
		t.Fatal(err)
	}
	sp := SpoolPath(db)
	dead := sp + ".draining.2147483646" // above any real pid_max
	if err := os.Rename(sp, dead); err != nil {
		t.Fatal(err)
	}
	// A live process (our parent) owns the second file: it must not be taken.
	if err := AppendToSpool(db, spoolInputFor("tu2"), hookio.RuleResult{Decision: hookio.Approve}, nil, "test"); err != nil {
		t.Fatal(err)
	}
	live := sp + fmt.Sprintf(".draining.%d", os.Getppid())
	if err := os.Rename(sp, live); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	n, err := s.DrainSpool(context.Background(), db, 10)
	if err != nil || n != 1 {
		t.Fatalf("drain = %d, %v; want 1 adopted row", n, err)
	}
	if got := spoolCountRows(t, s, "tool_use_id = ?", "tu1"); got != 1 {
		t.Fatalf("tu1 rows = %d, want 1", got)
	}
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Fatalf("adopted file still present: %v", err)
	}
	if matches, _ := filepath.Glob(sp + ".draining.*"); len(matches) != 1 || matches[0] != live {
		t.Fatalf("leftover draining files = %v, want only the live one", matches)
	}
	if got := spoolCountRows(t, s, "tool_use_id = ?", "tu2"); got != 0 {
		t.Fatalf("live pid's rows were taken")
	}
}
