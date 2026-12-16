// pg-router-health-snapshot gathers the raw state the weekly pg-router health
// review reads into ONE file and prints that file's path (a Facade over the
// review's separate reads). It judges nothing, files nothing and grants
// nothing: the reviewer reads the file and decides.
//
// The file has six sections (core, host, listeners, ccpool, beads, alerts).
// Each ends with "status: ok" or "status: denied: <reason>", so a source that
// could not be read is stated, never silently empty, and never drops the
// other sections. The command exits 0 on a partial snapshot and non-zero only
// when it cannot write the snapshot at all.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
)

// Version is injected at build time by mkGoApp.
var Version = "dev"

// defaultLoadBackoffThreshold mirrors config.DefaultLoadBackoffThreshold
// (internal/config/config.go, the const at line 1056), the load1 above which
// the daemon skips a producer tick (internal/daemon/daemon.go, the "producer
// tick skipped" warning at line 1257). It is a flag here because this member
// may not import the router engine (boundary_test.go).
const defaultLoadBackoffThreshold = 50.0

// options holds every overridable endpoint and path, so tests run against a
// fixture.
type options struct {
	out                  string
	stateDir             string // pg-router's LogDir: events.jsonl, queue.jsonl, launchd-stderr.log
	handlerStateDir      string // pg-router-ccpool-handler's state directory
	registryDir          string // ccpool's pool registry (symlinks to pool directories)
	promURL              string
	grafanaURL           string
	grafanaToken         string
	launchdLabel         string
	ports                []string
	loadThreshold        float64
	diskPath             string
	httpTimeout          time.Duration
	cmdTimeout           time.Duration
	capturedAt           time.Time
	runner               cmdrun.Runner
	httpClient           *http.Client
	beadsHumanPattern    string
	ccpoolLaunchPatterns []string
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func xdgState() string {
	if s := os.Getenv("XDG_STATE_HOME"); s != "" {
		return s
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state")
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pg-router-health-snapshot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	state := xdgState()
	o := &options{
		launchdLabel:      "com.phillipg.pg-router-daemon",
		ports:             []string{"9820", "4317"},
		httpTimeout:       10 * time.Second,
		cmdTimeout:        20 * time.Second,
		beadsHumanPattern: `(?i)pg-router|ccpool|escalat`,
		ccpoolLaunchPatterns: []string{
			"no plugin dir configured",
			"disk I/O",
			"worktree add",
			"launch cwd does not exist",
		},
	}
	fs.StringVar(&o.out, "out", "", "snapshot file to write (default: a new file in the temp directory)")
	fs.StringVar(&o.stateDir, "state-dir", envOr("PG_ROUTER_LOG_DIR", filepath.Join(state, "pg-router")), "pg-router state directory (events.jsonl, queue.jsonl, launchd-stderr.log)")
	fs.StringVar(&o.handlerStateDir, "handler-state-dir", filepath.Join(state, "pg-router-ccpool-handler"), "pg-router-ccpool-handler state directory")
	fs.StringVar(&o.registryDir, "ccpool-registry-dir", envOr("CCPOOL_REGISTRY_DIR", filepath.Join(state, "ccpool", "pools.d")), "ccpool pool registry directory")
	fs.StringVar(&o.promURL, "prometheus-url", envOr("PG_ROUTER_HEALTH_PROMETHEUS_URL", "http://127.0.0.1:9090"), "Prometheus base URL")
	fs.StringVar(&o.grafanaURL, "grafana-url", envOr("PG_ROUTER_HEALTH_GRAFANA_URL", "http://127.0.0.1:3000"), "Grafana base URL")
	fs.StringVar(&o.grafanaToken, "grafana-token", os.Getenv("PG_ROUTER_PROBE_GRAFANA_TOKEN"), "Grafana bearer token (default from PG_ROUTER_PROBE_GRAFANA_TOKEN)")
	fs.StringVar(&o.launchdLabel, "launchd-label", o.launchdLabel, "launchd label of the pg-router daemon")
	ports := fs.String("ports", strings.Join(o.ports, ","), "comma-separated TCP ports expected to be listening (metrics, OTLP)")
	fs.Float64Var(&o.loadThreshold, "load-threshold", envFloat("PG_ROUTER_LOAD_BACKOFF_THRESHOLD", defaultLoadBackoffThreshold), "load1 above which the daemon skips producer ticks")
	fs.StringVar(&o.diskPath, "disk-path", state, "path whose filesystem free space is reported")
	fs.DurationVar(&o.httpTimeout, "http-timeout", o.httpTimeout, "bound on each HTTP request")
	fs.DurationVar(&o.cmdTimeout, "command-timeout", o.cmdTimeout, "bound on each subprocess")
	version := fs.Bool("version", false, "print the version")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *version {
		fmt.Fprintln(stdout, Version)
		return 0
	}
	o.ports = splitList(*ports)
	o.capturedAt = time.Now()
	o.runner = cmdrun.Exec
	o.httpClient = &http.Client{Timeout: o.httpTimeout}
	path, err := snapshot(context.Background(), o)
	if err != nil {
		fmt.Fprintln(stderr, "pg-router-health-snapshot:", err)
		return 1
	}
	fmt.Fprintln(stdout, path)
	return 0
}

func envFloat(name string, def float64) float64 {
	if v := os.Getenv(name); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
