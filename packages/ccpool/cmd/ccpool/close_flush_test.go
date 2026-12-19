package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/x/otelsetup/exporttest"

	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/config"
	"github.com/phillipgreenii/ccpool/internal/store"
)

// flushChildEnv makes this test binary act as the ccpool binary: when set, the
// package init runs the real run() (exactly what main() does) and exits, so the
// test can drive a genuine `ccpool close` process without `go build` (which is
// unavailable in the hermetic nix check sandbox).
const flushChildEnv = "CCPOOL_FLUSH_TEST_CHILD"

func init() {
	if os.Getenv(flushChildEnv) == "1" {
		os.Exit(run())
	}
}

// sawMetric reports whether the loopback OTLP/HTTP receiver has received a
// metric with the given name.
func sawMetric(rcv *exporttest.LoopbackReceiver, name string) bool {
	for _, req := range rcv.Metrics() {
		for _, rm := range req.GetResourceMetrics() {
			for _, sm := range rm.GetScopeMetrics() {
				for _, m := range sm.GetMetrics() {
					if m.GetName() == name {
						return true
					}
				}
			}
		}
	}
	return false
}

// TestClose_flushesRunLifecycleMetricsThroughRun proves the close path exits
// through run() (whose deferred telemetry shutdown flushes the periodic metric
// reader): a child process running run() closes a seeded session with an OTLP endpoint set,
// and the collector receives the run-lifecycle instruments. os.Exit appears
// only in main(), after run() has returned, so no bypass exists on this path.
// It also shows a ccpool close subprocess exports to the OTLP endpoint in its
// environment (the environment is inherited like any exec'd child's).
func TestClose_flushesRunLifecycleMetricsThroughRun(t *testing.T) {
	col := exporttest.NewLoopbackReceiver()
	t.Cleanup(col.Close)

	base, err := shortTempDir("ccpool-flush")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	env := append(
		os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(base, "cfg"),
		"XDG_DATA_HOME="+filepath.Join(base, "data"),
		"XDG_STATE_HOME="+filepath.Join(base, "state"),
		"XDG_RUNTIME_DIR="+filepath.Join(base, "run"),
		"CCPOOL_POOL=",
		"OTEL_EXPORTER_OTLP_ENDPOINT=http://"+col.Addr(),
		flushChildEnv+"=1",
	)
	// Resolve the DB path the binary will use, under the same environment.
	for _, kv := range env[len(os.Environ()):] {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath, &clock.Fake{T: time.Unix(1000, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Insert(context.Background(), store.Session{ExternalID: "flush", ClaudeSessionID: "csid-f", State: store.Idle}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OpenRun(context.Background(), "flush"); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Bound the child (a wedged one would otherwise hang until go test's 10m
	// package deadline), but far above any plausible loaded-host runtime.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "close", "flush")
	cmd.Env = env
	cmd.Dir = base
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("close: %v\n%s", err, out)
	}
	// The child has already exited, so its export completed (or failed) before
	// this point; this wait only absorbs the collector goroutine recording the
	// last request. Generous so load cannot turn it into a flake.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) && (!sawMetric(col, "ccpool_sessions_closed_total") || !sawMetric(col, "ccpool_session_duration_seconds")) {
		time.Sleep(50 * time.Millisecond)
	}
	for _, name := range []string{"ccpool_sessions_closed_total", "ccpool_session_duration_seconds"} {
		if !sawMetric(col, name) {
			t.Errorf("collector never received %s (close did not flush through run())", name)
		}
	}
}

// The SessionEnd hook process has no OTLP environment, so it only records the
// end; the run is left pending for the next reaper sweep to emit (that sweep
// is covered in internal/session: TestRunMetrics_sweepEmitsHookEndedRunOnceKeptRow).
func TestHookEnd_leavesRunPendingEmissionForTheSweep(t *testing.T) {
	st := endFixture(t)
	if err := handleHook("end", strings.NewReader(endOther), st, ""); err != nil {
		t.Fatal(err)
	}
	pend, err := st.RunsPendingEmission(context.Background())
	if err != nil || len(pend) != 1 || pend[0].ExternalID != "ext" ||
		pend[0].Run.EndSource != store.RunEndHook || pend[0].Run.EndedAt != 2000 {
		t.Fatalf("pending = %+v err=%v, want the hook-ended run (ended_at 2000)", pend, err)
	}
}
