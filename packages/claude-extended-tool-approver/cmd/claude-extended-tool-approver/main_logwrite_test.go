package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func logTestInput(id string) *hookio.HookInput {
	return &hookio.HookInput{
		SessionID: "s", CWD: "/tmp", ToolName: "Bash", ToolUseID: id,
		ToolInput: json.RawMessage(`{"command":"date"}`),
	}
}

func rowCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM tool_decisions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A database whose write lock is held by another connection (the real SQLite
// lock, not a mock) must not delay the hook past its write budget, and the
// decision must be spooled and later replayed rather than lost.
func TestLogPreToolDecision_LockedDatabaseSpoolsThenDrains(t *testing.T) {
	old := askLogWriteBudget
	askLogWriteBudget = 300 * time.Millisecond
	defer func() { askLogWriteBudget = old }()

	dbPath := filepath.Join(t.TempDir(), "asks.db")
	store, err := asklog.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	locker, err := sql.Open("sqlite", dbPath+"?_busy_timeout=100")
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

	start := time.Now()
	logPreToolDecision(store, dbPath, "", logTestInput("tu1"), hookio.RuleResult{Decision: hookio.Approve}, false)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("logging took %v with a locked database; budget not enforced", d)
	}
	if got := asklog.SpoolLen(dbPath); got != 1 {
		t.Fatalf("SpoolLen = %d, want 1 (miss must be recorded)", got)
	}

	if _, err := conn.ExecContext(t.Context(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	askLogWriteBudget = 5 * time.Second
	logPreToolDecision(store, dbPath, "", logTestInput("tu2"), hookio.RuleResult{Decision: hookio.Approve}, false)
	// The PreToolUse path never drains: tu1 is still waiting.
	if got := asklog.SpoolLen(dbPath); got != 1 {
		t.Fatalf("SpoolLen = %d after unlocked run, want 1 (PreToolUse must not drain)", got)
	}
	if _, err := store.DrainSpool(t.Context(), dbPath, 10); err != nil {
		t.Fatal(err)
	}
	if got := asklog.SpoolLen(dbPath); got != 0 {
		t.Fatalf("SpoolLen = %d after drain, want 0", got)
	}
	ro, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	if n := rowCount(t, ro); n != 2 {
		t.Fatalf("rows = %d, want 2 (tu1 replayed, tu2 direct)", n)
	}
}

// With no store (open failed or timed out) the decision goes to the spool.
func TestLogPreToolDecision_NoStoreSpools(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "asks.db")
	logPreToolDecision(nil, dbPath, "open: test", logTestInput("tu1"), hookio.RuleResult{Decision: hookio.Ask}, true)
	if got := asklog.SpoolLen(dbPath); got != 1 {
		t.Fatalf("SpoolLen = %d, want 1", got)
	}
}

// Normal path: a row lands directly, nothing is spooled.
func TestLogPreToolDecision_NormalPath(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "asks.db")
	store, err := asklog.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	logPreToolDecision(store, dbPath, "", logTestInput("tu1"), hookio.RuleResult{Decision: hookio.Approve}, false)
	if asklog.SpoolLen(dbPath) != 0 {
		t.Fatal("spooled on the normal path")
	}
	var n int
	if err := sqlQueryRow(t, dbPath, &n); err != nil || n != 1 {
		t.Fatalf("rows=%d err=%v", n, err)
	}
}

func sqlQueryRow(t *testing.T, dbPath string, n *int) error {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	return db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM tool_decisions`).Scan(n)
}

// The watchdog ends the process after the verdict with exit status 0 and the
// decision row spooled.
func TestPostVerdictWatchdog_FiresSpoolsAndExitsZero(t *testing.T) {
	oldW, oldE := postVerdictWatchdog, watchdogExit
	postVerdictWatchdog = 30 * time.Millisecond
	exited := make(chan int, 1)
	watchdogExit = func(code int) { exited <- code }
	defer func() { postVerdictWatchdog, watchdogExit = oldW, oldE }()

	dbPath := filepath.Join(t.TempDir(), "asks.db")
	stop := startPostVerdictWatchdog(dbPath, "", logTestInput("tu1"), hookio.RuleResult{Decision: hookio.Approve}, false)
	defer stop()
	select {
	case code := <-exited:
		if code != 0 {
			t.Fatalf("watchdog exit status = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watchdog did not fire")
	}
	if got := asklog.SpoolLen(dbPath); got != 1 {
		t.Fatalf("SpoolLen = %d, want 1 (row spooled by the watchdog)", got)
	}
}

// A disarmed watchdog never fires and spools nothing.
func TestPostVerdictWatchdog_StopDisarms(t *testing.T) {
	oldW, oldE := postVerdictWatchdog, watchdogExit
	postVerdictWatchdog = 30 * time.Millisecond
	fired := make(chan int, 1)
	watchdogExit = func(code int) { fired <- code }
	defer func() { postVerdictWatchdog, watchdogExit = oldW, oldE }()

	dbPath := filepath.Join(t.TempDir(), "asks.db")
	stop := startPostVerdictWatchdog(dbPath, "", logTestInput("tu1"), hookio.RuleResult{Decision: hookio.Approve}, false)
	stop()
	select {
	case <-fired:
		t.Fatal("disarmed watchdog fired")
	case <-time.After(200 * time.Millisecond):
	}
	if got := asklog.SpoolLen(dbPath); got != 0 {
		t.Fatalf("SpoolLen = %d, want 0", got)
	}
}

// The PostToolUse/SessionEnd drain replays what PreToolUse spooled.
func TestDrainSpool_ReplaysSpooledRows(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	dbPath := asklog.DefaultDBPath()
	store, err := asklog.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	logPreToolDecision(nil, dbPath, "open: test", logTestInput("tu1"), hookio.RuleResult{Decision: hookio.Approve}, false)
	if asklog.SpoolLen(dbPath) != 1 {
		t.Fatal("setup: row not spooled")
	}
	drainSpool(store)
	if got := asklog.SpoolLen(dbPath); got != 0 {
		t.Fatalf("SpoolLen = %d after drainSpool, want 0", got)
	}
	var n int
	if err := sqlQueryRow(t, dbPath, &n); err != nil || n != 1 {
		t.Fatalf("rows=%d err=%v", n, err)
	}
}

// runDeadline arms the pre-verdict deadline with a short fuse, captures what it
// writes, and returns stdout, stderr and the exit status (-1 if it never fired).
func runDeadline(t *testing.T, unattended bool) (string, string, int) {
	t.Helper()
	oldD, oldE, oldO, oldM := preVerdictDeadline, deadlineExit, deadlineOut, deadlineMarkerTo
	var out, errb bytes.Buffer
	exited := make(chan int, 1)
	preVerdictDeadline = 30 * time.Millisecond
	deadlineExit = func(code int) { exited <- code }
	deadlineOut, deadlineMarkerTo = &out, &errb
	defer func() { preVerdictDeadline, deadlineExit, deadlineOut, deadlineMarkerTo = oldD, oldE, oldO, oldM }()
	hookTimes = newPhaseTimes()
	g := startPreVerdictDeadline(unattended)
	defer g.disarm()
	select {
	case code := <-exited:
		// The verdict path must be refused once the deadline has answered.
		if g.beginVerdict() {
			t.Fatal("verdict allowed after the deadline answered")
		}
		return out.String(), errb.String(), code
	case <-time.After(3 * time.Second):
		return "", "", -1
	}
}

func TestPreVerdictDeadline_UnattendedDenies(t *testing.T) {
	out, errs, code := runDeadline(t, true)
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	var got struct {
		HookSpecificOutput struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout %q is not one JSON object: %v", out, err)
	}
	if got.HookSpecificOutput.Decision != "deny" {
		t.Fatalf("decision = %q, want deny", got.HookSpecificOutput.Decision)
	}
	r := got.HookSpecificOutput.Reason
	if !strings.Contains(r, "ran out of time") || !strings.Contains(r, "may be issued once more") {
		t.Fatalf("reason lacks the transient meaning: %q", r)
	}
	if strings.Contains(r, "Do not retry this call") {
		t.Fatalf("reason forbids a retry: %q", r)
	}
	if !strings.Contains(errs, deadlineMarker) {
		t.Fatalf("stderr %q lacks the marker", errs)
	}
}

func TestPreVerdictDeadline_AttendedAbstains(t *testing.T) {
	out, _, code := runDeadline(t, false)
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if strings.TrimSpace(out) != "{}" {
		t.Fatalf("stdout = %q, want an empty decision", out)
	}
}

// A verdict write that began before the deadline completes and no deny follows it.
func TestPreVerdictDeadline_VerdictFirstWins(t *testing.T) {
	oldD, oldE, oldO := preVerdictDeadline, deadlineExit, deadlineOut
	var out bytes.Buffer
	fired := make(chan int, 1)
	preVerdictDeadline = 50 * time.Millisecond
	deadlineExit = func(code int) { fired <- code }
	deadlineOut = &out
	defer func() { preVerdictDeadline, deadlineExit, deadlineOut = oldD, oldE, oldO }()
	hookTimes = newPhaseTimes()
	g := startPreVerdictDeadline(true)
	if !g.beginVerdict() {
		t.Fatal("verdict refused with no deadline fired")
	}
	select {
	case <-fired:
		t.Fatal("deadline fired after the verdict began")
	case <-time.After(200 * time.Millisecond):
	}
	if out.Len() != 0 {
		t.Fatalf("deadline wrote %q after the verdict began", out.String())
	}
}
