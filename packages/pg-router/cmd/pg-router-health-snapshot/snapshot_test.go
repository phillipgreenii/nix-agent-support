package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
)

type fixture struct {
	o       *options
	mu      sync.Mutex
	queries []string
	grafana int // HTTP status the fake Grafana answers with
}

func promBody(q string) string {
	vec := func(metric string, v string) string {
		return `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"` + metric + `","role":"pr-change"},"value":[1,"` + v + `"]}]}}`
	}
	switch q {
	case `ALERTS{alertstate="firing"}`:
		return `{"status":"success","data":{"result":[{"metric":{"alertname":"OnlyProm"},"value":[1,"1"]},{"metric":{"alertname":"Both"},"value":[1,"1"]}]}}`
	case "ccpool_pool_capacity":
		return vec("ccpool_pool_capacity", "3")
	default:
		return vec("m", "2")
	}
}

func fakeRunner(c cmdrun.Call) cmdrun.Result {
	out := func(s string) cmdrun.Result { return cmdrun.Result{Stdout: []byte(s)} }
	switch c.Name {
	case "launchctl":
		return out("{ \"PID\" = 123; }\n")
	case "ps":
		return out("123 01:00 /nix/store/x/bin/pg-router run\n 9 00:01 /bin/zsh\n")
	case "lsof":
		return out("pg-router 123 u 7u IPv4 0t0 TCP 127.0.0.1:9820 (LISTEN)\n")
	case "sysctl":
		return out("{ 12.50 10.00 8.00 }\n")
	case "ccpool":
		return out(`[{"name":"s1","state":"needs_input","live":true},{"name":"s2","state":"working","live":true}]`)
	case "bd":
		args := strings.Join(c.Args, " ")
		switch {
		case strings.Contains(args, "--label human"):
			return out(`[{"id":"a-1","title":"ccpool stuck","description":""},{"id":"a-2","title":"unrelated","description":"nothing"}]`)
		case strings.Contains(args, "--label escalated"):
			return out(`[{"id":"a-3","title":"alert","description":"source: pg-router-probe"},{"id":"a-4","title":"x","description":"y"}]`)
		default:
			return out(`[{"id":"a-5","title":"urgent"}]`)
		}
	}
	return cmdrun.Result{Code: -1, StartErr: os.ErrNotExist}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{grafana: http.StatusOK}
	root := t.TempDir()
	state := filepath.Join(root, "pg-router")
	handler := filepath.Join(root, "handler")
	pool := filepath.Join(root, "pool-a")
	reg := filepath.Join(root, "pools.d")
	for _, d := range []string{state, handler, pool, reg} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(pool, filepath.Join(reg, "pool-a")); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(state, "events.jsonl"), `{"ts":"2026-12-16T10:00:00Z","kind":"dispatch"}`+"\n")
	write(filepath.Join(state, "queue.jsonl"), `{"at":"2026-12-16T10:01:00Z"}`+"\n")
	write(filepath.Join(state, "launchd-stderr.log"),
		`time=2026-12-16T10:02:00.000Z level=WARN msg="producer tick skipped: host load above the backoff threshold" load1=60`+"\n"+
			`time=2026-12-16T10:03:00.000Z level=WARN msg="producer tick skipped: host load above the backoff threshold" load1=61`+"\n"+
			`time=2026-12-16T10:04:00.000Z level=ERROR msg="producer tick failed" err=x`+"\n")
	write(filepath.Join(handler, "launchd-stderr.log"), "ccpool: launch cwd does not exist or is not a directory\nccpool: no plugin dir configured\n")

	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		f.mu.Lock()
		f.queries = append(f.queries, q)
		f.mu.Unlock()
		_, _ = w.Write([]byte(promBody(q)))
	}))
	t.Cleanup(prom.Close)
	graf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.grafana != http.StatusOK {
			http.Error(w, "forbidden", f.grafana)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"labels": map[string]string{"alertname": "OnlyGrafana"}, "status": map[string]string{"state": "active"}},
			{"labels": map[string]string{"alertname": "Both"}, "status": map[string]string{"state": "active"}},
			{"labels": map[string]string{"alertname": "Quiet"}, "status": map[string]string{"state": "suppressed"}},
		})
	}))
	t.Cleanup(graf.Close)

	f.o = &options{
		out:               filepath.Join(root, "snap.txt"),
		stateDir:          state,
		handlerStateDir:   handler,
		registryDir:       reg,
		promURL:           prom.URL,
		grafanaURL:        graf.URL,
		launchdLabel:      "com.example.daemon",
		ports:             []string{"9820", "4317"},
		loadThreshold:     defaultLoadBackoffThreshold,
		diskPath:          root,
		httpTimeout:       5 * time.Second,
		cmdTimeout:        5 * time.Second,
		capturedAt:        time.Unix(0, 0),
		httpClient:        &http.Client{Timeout: 5 * time.Second},
		beadsHumanPattern: `(?i)pg-router|ccpool|escalat`,
		ccpoolLaunchPatterns: []string{
			"no plugin dir configured", "disk I/O", "worktree add", "launch cwd does not exist",
		},
		runner: func(_ context.Context, c cmdrun.Call) cmdrun.Result { return fakeRunner(c) },
	}
	return f
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// sectionText returns the text of one "## name" section.
func sectionText(t *testing.T, snap, name string) string {
	t.Helper()
	i := strings.Index(snap, "## "+name+"\n")
	if i < 0 {
		t.Fatalf("section %s missing:\n%s", name, snap)
	}
	rest := snap[i:]
	if j := strings.Index(rest[3:], "\n## "); j >= 0 {
		rest = rest[:j+3]
	}
	return rest
}

func TestAllSourcesOK(t *testing.T) {
	f := newFixture(t)
	path, err := snapshot(context.Background(), f.o)
	if err != nil {
		t.Fatal(err)
	}
	if path != f.o.out {
		t.Fatalf("path %q", path)
	}
	snap := read(t, path)
	for _, n := range []string{"core", "host", "listeners", "ccpool", "beads", "alerts"} {
		sec := sectionText(t, snap, n)
		if !strings.Contains(sec, "status: ok") {
			t.Errorf("section %s not ok:\n%s", n, sec)
		}
	}
	want := map[string][]string{
		"core":      {"port 9820 listening: true", "port 4317 listening: false", "newest_timestamp=2026-12-16T10:00:00Z", "stderr_count: 2 WARN", "stderr_count: 1 ERROR", "pg-router run"},
		"host":      {"load1=12.50", "over_threshold=false", "producer_tick_skipped_lines=2", "disk_free"},
		"listeners": {"pg_router_listener_pending (1 series)", "{role=pr-change} 2"},
		"ccpool":    {"pool pool-a", "needs_input=1", "ccpool_pool_capacity (1 series)", `"launch cwd does not exist" in handler/launchd-stderr.log: 1`},
		"beads":     {"open P0 beads: 1", "open human beads matching: 1", "open probe-alert beads: 1"},
		"alerts":    {"in grafana only: OnlyGrafana", "in prometheus only: OnlyProm"},
	}
	for n, subs := range want {
		sec := sectionText(t, snap, n)
		for _, s := range subs {
			if !strings.Contains(sec, s) {
				t.Errorf("section %s lacks %q:\n%s", n, s, sec)
			}
		}
	}
}

func TestUnreadableSourceIsDeniedOthersRemain(t *testing.T) {
	f := newFixture(t)
	f.grafana = http.StatusForbidden
	if err := os.Remove(filepath.Join(f.o.stateDir, "queue.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshot(context.Background(), f.o); err != nil {
		t.Fatalf("a partial snapshot must not be an error: %v", err)
	}
	snap := read(t, f.o.out)
	if a := sectionText(t, snap, "alerts"); !strings.Contains(a, "status: denied:") || !strings.Contains(a, "HTTP 403") {
		t.Errorf("alerts not denied with reason:\n%s", a)
	}
	if c := sectionText(t, snap, "core"); !strings.Contains(c, "status: denied: queue.jsonl") || !strings.Contains(c, "events.jsonl: path=") {
		t.Errorf("core should be denied for queue.jsonl and still hold events.jsonl:\n%s", c)
	}
	for _, n := range []string{"host", "listeners", "ccpool", "beads"} {
		if s := sectionText(t, snap, n); !strings.Contains(s, "status: ok") {
			t.Errorf("section %s should still be ok:\n%s", n, s)
		}
	}
}

func TestMissingToolDeniesOnlyItsSection(t *testing.T) {
	f := newFixture(t)
	f.o.runner = func(_ context.Context, c cmdrun.Call) cmdrun.Result {
		if c.Name == "bd" {
			return cmdrun.Result{Code: -1, StartErr: os.ErrNotExist}
		}
		return fakeRunner(c)
	}
	if _, err := snapshot(context.Background(), f.o); err != nil {
		t.Fatal(err)
	}
	snap := read(t, f.o.out)
	if b := sectionText(t, snap, "beads"); !strings.Contains(b, "status: denied:") {
		t.Errorf("beads should be denied:\n%s", b)
	}
	if c := sectionText(t, snap, "core"); !strings.Contains(c, "status: ok") {
		t.Errorf("core should be ok:\n%s", c)
	}
}

func TestPromQLNeverReadsQueueDepth(t *testing.T) {
	f := newFixture(t)
	if _, err := snapshot(context.Background(), f.o); err != nil {
		t.Fatal(err)
	}
	if len(f.queries) == 0 {
		t.Fatal("no PromQL queries were issued")
	}
	for _, q := range f.queries {
		if strings.Contains(q, "queue_depth") {
			t.Errorf("query reads queue_depth: %s", q)
		}
	}
	for _, want := range []string{"max_over_time(pg_router_listener_pending[24h])", "ccpool_pool_capacity", `ALERTS{alertstate="firing"}`} {
		found := false
		for _, q := range f.queries {
			found = found || q == want
		}
		if !found {
			t.Errorf("expected query %q; issued %v", want, f.queries)
		}
	}
}

func TestRunExitCodes(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--version"}, &out, &errb); code != 0 || strings.TrimSpace(out.String()) != Version {
		t.Fatalf("--version: %d %q", code, out.String())
	}
	out.Reset()
	// Unwritable output path is the command's own failure.
	dir := t.TempDir()
	code := run([]string{"--out", filepath.Join(dir, "no", "such", "snap.txt"), "--prometheus-url", "http://127.0.0.1:1", "--grafana-url", "http://127.0.0.1:1", "--command-timeout", "1s", "--http-timeout", "1s", "--state-dir", dir, "--handler-state-dir", dir, "--ccpool-registry-dir", dir}, &out, &errb)
	if code != 1 {
		t.Fatalf("unwritable out should exit 1, got %d", code)
	}
	// Every source down still writes the file and exits 0.
	good := filepath.Join(dir, "snap.txt")
	out.Reset()
	code = run([]string{"--out", good, "--prometheus-url", "http://127.0.0.1:1", "--grafana-url", "http://127.0.0.1:1", "--command-timeout", "1s", "--http-timeout", "1s", "--state-dir", dir, "--handler-state-dir", dir, "--ccpool-registry-dir", dir}, &out, &errb)
	if code != 0 || strings.TrimSpace(out.String()) != good {
		t.Fatalf("all-denied run: code %d out %q err %q", code, out.String(), errb.String())
	}
	if !strings.Contains(read(t, good), "status: denied:") {
		t.Error("expected denied sections")
	}
}

func TestMissingLaunchLogIsAbsentNotDenied(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.o.handlerStateDir, "launchd-stderr.log")); err != nil {
		t.Fatal(err)
	}
	snap := read(t, mustSnapshot(t, f))
	c := sectionText(t, snap, "ccpool")
	if !strings.Contains(c, "status: ok") || strings.Contains(c, "DENIED") {
		t.Errorf("missing log should not deny ccpool:\n%s", c)
	}
	if !strings.Contains(c, "launch errors in") || !strings.Contains(c, "absent (no log yet)") {
		t.Errorf("ccpool lacks the absent line:\n%s", c)
	}
}

func TestUnreadableLaunchLogIsStillDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	f := newFixture(t)
	p := filepath.Join(f.o.handlerStateDir, "launchd-stderr.log")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	snap := read(t, mustSnapshot(t, f))
	c := sectionText(t, snap, "ccpool")
	if !strings.Contains(c, "status: denied:") || !strings.Contains(c, "launch errors in "+p) {
		t.Errorf("unreadable log should deny ccpool:\n%s", c)
	}
}

func mustSnapshot(t *testing.T, f *fixture) string {
	t.Helper()
	path, err := snapshot(context.Background(), f.o)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
