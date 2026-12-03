package daemon

import (
	"context"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/phillipgreenii/pa-monitor/internal/proto"
	"github.com/phillipgreenii/pa-monitor/internal/service"
	"github.com/phillipgreenii/pa-monitor/internal/store"
	"github.com/phillipgreenii/pa-monitor/internal/store/sqlite"
)

// TestGetState_SizeIndependentOfStaleSessions guards the status --json
// failure where a daemon holding thousands of stale (pid-less) sessions
// produced a reply past the gRPC receive cap. It runs a REAL daemon over a
// real unix socket and a real SQLite store holding 3000 stale sessions plus 3
// live ones, then asserts the size and time bounds of the three answers:
// default (large, proving the fixture is meaningful), live_sessions_only and
// rate_limits_only (small, the latter independent of session count).
// loadBound is a deliberately generous ceiling for waits in this test. The
// assertions guard size, not speed; the bound exists only so a hung daemon
// fails instead of blocking forever, and must stay far above anything a
// heavily loaded host can cause (load averages near 100 stretched a 2s bound
// past 40s).
const loadBound = 5 * time.Minute

// countsBound is the p99 latency bound of the counts-only answer (tunable).
const countsBound = time.Second

func TestGetState_SizeIndependentOfStaleSessions(t *testing.T) {
	const stale, live = 3000, 3
	dir := shortTempDir(t)
	paths := Paths{Dir: dir, PIDFile: filepath.Join(dir, "daemon.pid"), Socket: filepath.Join(dir, "daemon.sock")}

	db, err := sqlite.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ss, bs := sqlite.NewSessionStore(db), sqlite.NewBlockStore(db)
	now := time.Now().UTC()
	// The read side hides rows whose last_processed_at is older than a
	// wall-clock freshness window (60 s for sessions, 12 min for blocks), and
	// building 3000 rows one by one can outlast it on a slow host (the nix
	// sandbox), which made the default answer come back empty. This test
	// guards size, not freshness, so stamp the rows as processed far enough in
	// the future that they stay fresh however slowly the test runs.
	processedAt := now.Add(2 * loadBound)
	blockID, err := bs.Upsert(ctx, store.Block{
		BlockID: "blk", StartedAt: now.Add(-time.Hour), EndedAt: now.Add(time.Hour),
		LastProcessedAt: processedAt, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("block upsert: %v", err)
	}
	// Seed with two bulk statements instead of thousands of single-row
	// round-trips: under CPU starvation each autocommit statement cost ~0.3 s
	// in the nix sandbox, so a row-at-a-time fixture alone outlasted the
	// package test timeout. Rows match what SessionStore.Upsert and
	// ContributionStore.UpsertBlock write for these fields.
	ts := processedAt.Format(time.RFC3339Nano)
	created := now.Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO sessions (session_id, pid, cwd, status, last_processed_at, updated_at, created_at)
		SELECT printf('session-%05d', i),
		       CASE WHEN i >= ? THEN 1000 + i END,
		       printf('/work/project-%d/with/a/reasonably/long/path', i % 200),
		       CASE WHEN i = ? THEN 'working' WHEN i = ? THEN 'blocked' ELSE 'idle' END, ?, ?, ?
		FROM n`, stale+live-1, stale, stale, stale+1, ts, created, created); err != nil {
		t.Fatalf("seed sessions: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO session_block_contributions (session_id, block_id, cost_usd, tokens, updated_at)
		SELECT id, ?, 1, 10, ? FROM sessions`, blockID, created); err != nil {
		t.Fatalf("seed contributions: %v", err)
	}
	rs := service.NewReadService(service.ReadDeps{
		Sessions: ss, Blocks: bs, Weeks: sqlite.NewWeekStore(db),
		Toggles: sqlite.NewToggleStore(db), Nudges: sqlite.NewNudgeStore(db),
	})

	five := 61.5
	p := &fakeMonitorPoller{lim: &Limits{FiveHourPct: &five, FiveHourResetsAt: now.Add(time.Hour).Truncate(time.Second), CapturedAt: now}}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- RunWith(runCtx, RunOptions{Paths: paths, Tick: 20 * time.Millisecond, Poller: p, ReadService: rs})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done: //nolint:errcheck // test waits only for the goroutine to finish; its result is not under test here
		case <-time.After(loadBound):
			t.Errorf("RunWith did not return within %v after cancel", loadBound)
		}
	})
	waitForFile(t, paths.Socket)
	conn := dialUnix(t, paths.Socket)
	defer func() { _ = conn.Close() }()
	client := pb.NewPaMonitorClient(conn)

	get := func(req *pb.GetStateRequest) (*pb.DaemonState, time.Duration) {
		t.Helper()
		start := time.Now()
		st, err := client.GetState(ctx, req)
		if err != nil {
			t.Fatalf("GetState(%v): %v", req, err)
		}
		return st, time.Since(start)
	}
	sessionCount := func(st *pb.DaemonState) int {
		n := 0
		for _, d := range st.GetDirs() {
			n += len(d.GetSessions())
		}
		return n
	}

	// Wait for the tick to refresh the cache (limits overlay present).
	var full *pb.DaemonState
	for deadline := time.Now().Add(loadBound); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		full, _ = get(&pb.GetStateRequest{})
		if full.FiveHourPct != nil {
			break
		}
	}
	if got := sessionCount(full); got != stale+live {
		t.Fatalf("default answer holds %d sessions, want %d", got, stale+live)
	}
	fullSize := proto.Size(full)
	if fullSize < 200_000 {
		t.Fatalf("fixture too small to be meaningful: default answer is %d bytes", fullSize)
	}

	liveSt, liveDur := get(&pb.GetStateRequest{LiveSessionsOnly: true})
	if got := sessionCount(liveSt); got != live {
		t.Errorf("live_sessions_only holds %d sessions, want %d", got, live)
	}
	if sz := proto.Size(liveSt); sz > 16<<10 {
		t.Errorf("live_sessions_only answer is %d bytes, want <= 16 KiB", sz)
	}

	light, lightDur := get(&pb.GetStateRequest{RateLimitsOnly: true})
	if got := len(light.GetDirs()); got != 0 {
		t.Errorf("rate_limits_only carries %d dirs, want 0", got)
	}
	if sz := proto.Size(light); sz > 1<<10 {
		t.Errorf("rate_limits_only answer is %d bytes, want <= 1 KiB", sz)
	}
	if light.FiveHourPct == nil || light.GetFiveHourPct() != five {
		t.Errorf("rate_limits_only five_hour_pct = %v, want %v", light.FiveHourPct, five)
	}
	// session_counts_only: the tally of every session by status, no directories,
	// a tiny answer, and p99 latency under countsBound over many calls.
	counts, _ := get(&pb.GetStateRequest{SessionCountsOnly: true})
	if got := len(counts.GetDirs()); got != 0 {
		t.Errorf("session_counts_only carries %d dirs, want 0", got)
	}
	if sz := proto.Size(counts); sz > 1<<10 {
		t.Errorf("session_counts_only answer is %d bytes, want <= 1 KiB", sz)
	}
	want := &pb.SessionCounts{Working: 1, Blocked: 1, Idle: live - 2, Live: live, Stale: stale, Total: stale + live}
	if !proto.Equal(counts.GetSessionCounts(), want) {
		t.Errorf("session_counts = %v, want %v", counts.GetSessionCounts(), want)
	}
	if !proto.Equal(full.GetSessionCounts(), want) {
		t.Errorf("default answer session_counts = %v, want %v", full.GetSessionCounts(), want)
	}
	const calls = 50
	durs := make([]time.Duration, 0, calls)
	for range calls {
		_, d := get(&pb.GetStateRequest{SessionCountsOnly: true})
		durs = append(durs, d)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	if p99 := durs[calls*99/100]; p99 > countsBound {
		t.Errorf("session_counts_only p99 = %v over %d calls, want <= %v", p99, calls, countsBound)
	}
	for name, d := range map[string]time.Duration{"live_sessions_only": liveDur, "rate_limits_only": lightDur} {
		if d > loadBound {
			t.Errorf("%s took %v, want <= %v", name, d, loadBound)
		}
	}
}
