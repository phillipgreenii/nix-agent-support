package ingest

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-ccaudit/internal/store"
)

func writeLog(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

type routerRow struct{ sess, pool, role, item, dispatch, event, outcome, started, ended string }

func routerRows(t *testing.T, db *sql.DB) map[string]routerRow {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT session_id, ccpool_session, role, item_id, dispatch_id, event_id, outcome, started_at, ended_at FROM router_sessions`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]routerRow{}
	for rows.Next() {
		var r routerRow
		if err := rows.Scan(&r.sess, &r.pool, &r.role, &r.item, &r.dispatch, &r.event, &r.outcome, &r.started, &r.ended); err != nil {
			t.Fatal(err)
		}
		out[r.sess] = r
	}
	return out
}

func openRouterDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// bump moves a file's mtime so the (size, mtime) signature changes even when the
// rewrite happens within the filesystem's timestamp granularity.
func bump(t *testing.T, path string) {
	t.Helper()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func TestRunRouterJoinsPoolAndHandlerLogsIncludingRotations(t *testing.T) {
	dir := t.TempDir()
	pool := filepath.Join(dir, "pool", "events.jsonl")
	handler := filepath.Join(dir, "handler", "events.jsonl")
	for _, d := range []string{"pool", "handler"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// s1 lives in the rotated pool file and the rotated handler file; s2 in the
	// live files. A transition row without a uuid still dates the session start.
	writeLog(
		t, pool+".1",
		`{"ts":"2026-12-01T10:00:00Z","name":"pool-s1","kind":"transition","from":"starting","to":"ready","uuid":"claude-1"}`,
		`not json at all`,
	)
	writeLog(
		t, pool,
		`{"ts":"2026-12-02T10:00:00Z","name":"pool-s2","kind":"input","action":"paste"}`,
		`{"ts":"2026-12-02T10:00:05Z","name":"pool-s2","kind":"transition","to":"ready","uuid":"claude-2"}`,
		`{"ts":"2026-12-03T10:00:00Z","name":"pool-nohandler","kind":"transition","uuid":"claude-3"}`,
	)
	writeLog(t, handler+".2", `{"kind":"dispatch_end","session":"pool-s1","role":"drain-pg2","item_id":"i-1","dispatch_id":"d-1","event_id":"e-1","outcome":"completed","time":"2026-12-01T11:00:00Z"}`)
	writeLog(
		t, handler,
		`{"kind":"dispatch_end","session":"pool-s2","role":"review","item_id":"i-2","dispatch_id":"d-2","event_id":"e-2","outcome":"failed","time":"2026-12-02T11:00:00Z"}`,
		`{"kind":"dispatch_start","session":"pool-s2","role":"ignored"}`,
		`{"kind":"dispatch_end","role":"no-session"}`,
	)
	// Files a rotation glob must not pick up.
	writeLog(t, handler+".lock", `{"kind":"dispatch_end","session":"pool-s1","role":"wrong"}`)

	db := openRouterDB(t)
	opt := RouterOptions{PoolLogs: []string{pool}, HandlerLogs: []string{handler}}
	st, err := RunRouter(t.Context(), db, opt)
	if err != nil {
		t.Fatalf("RunRouter: %v", err)
	}
	got := routerRows(t, db)
	want := map[string]routerRow{
		"claude-1": {"claude-1", "pool-s1", "drain-pg2", "i-1", "d-1", "e-1", "completed", "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"},
		"claude-2": {"claude-2", "pool-s2", "review", "i-2", "d-2", "e-2", "failed", "2026-12-02T10:00:00Z", "2026-12-02T11:00:00Z"},
	}
	if len(got) != len(want) {
		t.Fatalf("router_sessions = %v, want %v", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("row %s = %+v, want %+v", k, got[k], w)
		}
	}
	if st.Sessions != 2 || st.BadLines != 1 || st.Files != 4 || st.Changed != 4 {
		t.Errorf("stats = %+v, want Sessions=2 BadLines=1 Files=4 Changed=4", st)
	}
}

func TestRunRouterIsIncremental(t *testing.T) {
	dir := t.TempDir()
	pool := filepath.Join(dir, "pool.jsonl")
	handler := filepath.Join(dir, "handler.jsonl")
	writeLog(t, pool, `{"ts":"2026-12-02T10:00:00Z","name":"pool-a","uuid":"claude-a"}`)
	writeLog(t, handler, `{"kind":"dispatch_end","session":"pool-a","role":"drain","time":"2026-12-02T11:00:00Z"}`)
	db := openRouterDB(t)
	opt := RouterOptions{PoolLogs: []string{pool}, HandlerLogs: []string{handler}}

	if st, err := RunRouter(t.Context(), db, opt); err != nil || st.Sessions != 1 {
		t.Fatalf("first sweep: %+v %v", st, err)
	}
	// Nothing changed: no read, no write. Prove it by deleting the row; an
	// unchanged sweep must not bring it back.
	if _, err := db.ExecContext(t.Context(), `DELETE FROM router_sessions`); err != nil {
		t.Fatal(err)
	}
	if st, err := RunRouter(t.Context(), db, opt); err != nil || st.Changed != 0 || st.Sessions != 0 {
		t.Fatalf("unchanged sweep: %+v %v", st, err)
	}
	if n := len(routerRows(t, db)); n != 0 {
		t.Fatalf("unchanged sweep rewrote %d rows", n)
	}

	// The handler half arrives later for a second session whose pool half was
	// already seen: the join is recomputed from both files.
	writeLog(t, pool,
		`{"ts":"2026-12-02T10:00:00Z","name":"pool-a","uuid":"claude-a"}`,
		`{"ts":"2026-12-02T12:00:00Z","name":"pool-b","uuid":"claude-b"}`)
	bump(t, pool)
	if st, err := RunRouter(t.Context(), db, opt); err != nil || st.Changed != 1 {
		t.Fatalf("pool changed: %+v %v", st, err)
	}
	if got := routerRows(t, db); len(got) != 1 || got["claude-a"].role != "drain" {
		t.Fatalf("after pool change = %v, want only claude-a (b has no dispatch_end yet)", got)
	}
	writeLog(t, handler,
		`{"kind":"dispatch_end","session":"pool-a","role":"drain","time":"2026-12-02T11:00:00Z"}`,
		`{"kind":"dispatch_end","session":"pool-b","role":"review","time":"2026-12-02T13:00:00Z"}`)
	bump(t, handler)
	if _, err := RunRouter(t.Context(), db, opt); err != nil {
		t.Fatal(err)
	}
	if got := routerRows(t, db); len(got) != 2 || got["claude-b"].role != "review" {
		t.Fatalf("after handler change = %v, want claude-a and claude-b", got)
	}
}

func TestRunRouterMissingLogIsAWarningNotAnError(t *testing.T) {
	dir := t.TempDir()
	pool := filepath.Join(dir, "pool.jsonl")
	writeLog(t, pool, `{"ts":"2026-12-02T10:00:00Z","name":"pool-a","uuid":"claude-a"}`)
	db := openRouterDB(t)
	var warn bytes.Buffer

	// Handler log missing.
	st, err := RunRouter(context.Background(), db, RouterOptions{
		PoolLogs: []string{pool}, HandlerLogs: []string{filepath.Join(dir, "absent.jsonl")}, Warn: &warn,
	})
	if err != nil {
		t.Fatalf("missing handler log failed the step: %v", err)
	}
	if st.Warnings != 1 || st.Sessions != 0 || !strings.Contains(warn.String(), "handler log not found") {
		t.Errorf("stats=%+v warn=%q, want one handler warning and no rows", st, warn.String())
	}

	// Both missing.
	warn.Reset()
	st, err = RunRouter(context.Background(), db, RouterOptions{
		PoolLogs: []string{filepath.Join(dir, "a")}, HandlerLogs: []string{filepath.Join(dir, "b")}, Warn: &warn,
	})
	if err != nil || st.Warnings != 2 || st.Sessions != 0 {
		t.Errorf("both missing: stats=%+v err=%v warn=%q", st, err, warn.String())
	}
	if n := len(routerRows(t, db)); n != 0 {
		t.Errorf("router_sessions has %d rows, want 0", n)
	}
}
