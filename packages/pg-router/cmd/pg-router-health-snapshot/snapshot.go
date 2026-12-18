// snapshot.go: the six sections of the health snapshot and the file writer.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
)

// section collects the lines of one snapshot section and every reason a
// source inside it could not be read.
type section struct {
	name  string
	lines []string
	denys []string
}

func (s *section) addf(format string, a ...any) { s.lines = append(s.lines, fmt.Sprintf(format, a...)) }

func (s *section) deny(source string, err error) {
	s.denys = append(s.denys, fmt.Sprintf("%s: %v", source, err))
	s.addf("%s: DENIED: %v", source, err)
}

func (s *section) render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n", s.name)
	for _, l := range s.lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if len(s.denys) == 0 {
		b.WriteString("status: ok\n")
	} else {
		fmt.Fprintf(&b, "status: denied: %s\n", strings.Join(s.denys, "; "))
	}
	return b.String()
}

// snapshot gathers every section and writes the file. Only a failure to write
// the file is an error; an unreadable source is a denied section.
func snapshot(ctx context.Context, o *options) (string, error) {
	secs := []*section{
		collectCore(ctx, o),
		collectHost(ctx, o),
		collectListeners(ctx, o),
		collectCcpool(ctx, o),
		collectBeads(ctx, o),
		collectAlerts(ctx, o),
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# pg-router health snapshot\ncaptured: %s\nversion: %s\n\n", o.capturedAt.UTC().Format(time.RFC3339), Version)
	for _, s := range secs {
		b.WriteString(s.render())
		b.WriteByte('\n')
	}
	var f *os.File
	var err error
	if o.out != "" {
		f, err = os.Create(o.out)
	} else {
		f, err = os.CreateTemp("", "pg-router-health-snapshot-*.txt")
	}
	if err != nil {
		return "", fmt.Errorf("create snapshot file: %w", err)
	}
	if _, err := io.WriteString(f, b.String()); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("write snapshot file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("close snapshot file: %w", err)
	}
	return f.Name(), nil
}

// runCmd runs one subprocess. The programs are launchctl, ps, lsof and
// sysctl (macOS base tools), and ccpool and bd (supplied by the caller's PATH).
func runCmd(ctx context.Context, o *options, env []string, name string, args ...string) cmdrun.Result {
	return o.runner(ctx, cmdrun.Call{Name: name, Args: args, Env: env, Timeout: o.cmdTimeout}) //cmdrun:bare launchctl ps lsof sysctl ccpool bd
}

func cmdErr(r cmdrun.Result) error {
	switch {
	case r.StartErr != nil:
		return r.StartErr
	case r.TimedOut:
		return fmt.Errorf("timed out")
	case r.Code != 0:
		return fmt.Errorf("exit %d: %s", r.Code, strings.TrimSpace(string(r.Stderr)))
	}
	return nil
}

var tsRE = regexp.MustCompile(`\d{4}-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d)`)

// tailBytes returns up to max trailing bytes of a file.
func tailBytes(path string, max int64) ([]byte, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	off := int64(0)
	if st.Size() > max {
		off = st.Size() - max
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return nil, nil, err
	}
	return buf, st, nil
}

// fileFacts reports a file's mtime, size and the newest timestamp on its last line.
func fileFacts(s *section, path string) []byte {
	data, st, err := tailBytes(path, 8<<20)
	if err != nil {
		s.deny(filepath.Base(path), err)
		return nil
	}
	newest := "none"
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if m := tsRE.FindString(lines[i]); m != "" {
			newest = m
			break
		}
	}
	s.addf("%s: path=%s size=%d mtime=%s newest_timestamp=%s", filepath.Base(path), path, st.Size(), st.ModTime().UTC().Format(time.RFC3339), newest)
	return data
}

var levelMsgRE = regexp.MustCompile(`level=(WARN|ERROR) msg=("(?:[^"\\]|\\.)*"|\S+)`)

func collectCore(ctx context.Context, o *options) *section {
	s := &section{name: "core"}
	if r := runCmd(ctx, o, nil, "launchctl", "list", o.launchdLabel); cmdErr(r) != nil {
		s.deny("launchctl list "+o.launchdLabel, cmdErr(r))
	} else {
		s.addf("launchctl list %s:\n%s", o.launchdLabel, strings.TrimSpace(string(r.Stdout)))
	}
	if r := runCmd(ctx, o, nil, "ps", "-axo", "pid=,etime=,command="); cmdErr(r) != nil {
		s.deny("ps", cmdErr(r))
	} else {
		n := 0
		for _, l := range strings.Split(string(r.Stdout), "\n") {
			if strings.Contains(l, "pg-router") && !strings.Contains(l, "pg-router-health-snapshot") {
				s.addf("process: %s", strings.TrimSpace(l))
				n++
			}
		}
		if n == 0 {
			s.addf("process: none matching pg-router")
		}
	}
	args := []string{"-nP", "-sTCP:LISTEN"}
	for _, p := range o.ports {
		args = append(args, "-iTCP:"+p)
	}
	r := runCmd(ctx, o, nil, "lsof", args...)
	switch {
	case r.StartErr != nil || r.TimedOut || r.Code > 1:
		s.deny("lsof listening ports", cmdErr(r))
	default:
		// lsof exits 1 when nothing listens: that is a finding, not a denial.
		for _, p := range o.ports {
			listening := strings.Contains(string(r.Stdout), ":"+p+" (LISTEN)")
			s.addf("port %s listening: %t", p, listening)
		}
	}
	fileFacts(s, filepath.Join(o.stateDir, "events.jsonl"))
	fileFacts(s, filepath.Join(o.stateDir, "queue.jsonl"))
	if data := fileFacts(s, filepath.Join(o.stateDir, "launchd-stderr.log")); data != nil {
		counts := map[string]int{}
		for _, m := range levelMsgRE.FindAllStringSubmatch(string(data), -1) {
			counts[m[1]+" "+m[2]]++
		}
		keys := make([]string, 0, len(counts))
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s.addf("stderr_count: %d %s", counts[k], k)
		}
		if len(keys) == 0 {
			s.addf("stderr_count: no WARN or ERROR lines in the last 8 MiB")
		}
	}
	return s
}

func collectHost(ctx context.Context, o *options) *section {
	s := &section{name: "host"}
	r := runCmd(ctx, o, nil, "sysctl", "-n", "vm.loadavg")
	if err := cmdErr(r); err != nil {
		s.deny("load average", err)
	} else if f := strings.Fields(strings.Trim(string(r.Stdout), "{} \n")); len(f) < 1 {
		s.deny("load average", fmt.Errorf("unparseable %q", strings.TrimSpace(string(r.Stdout))))
	} else if l1, err := strconv.ParseFloat(f[0], 64); err != nil {
		s.deny("load average", err)
	} else {
		s.addf("load1=%.2f backoff_threshold=%.1f over_threshold=%t (producer backoff: internal/config/config.go DefaultLoadBackoffThreshold, internal/daemon/daemon.go:1257)", l1, o.loadThreshold, l1 > o.loadThreshold)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(o.diskPath, &st); err != nil {
		s.deny("disk free", err)
	} else {
		s.addf("disk_free path=%s free_bytes=%d total_bytes=%d", o.diskPath, uint64(st.Bavail)*uint64(st.Bsize), uint64(st.Blocks)*uint64(st.Bsize)) //nolint:gosec // statfs sizes are non-negative
	}
	p := filepath.Join(o.stateDir, "launchd-stderr.log")
	if data, _, err := tailBytes(p, 8<<20); err != nil {
		s.deny("producer tick skipped count", err)
	} else {
		s.addf("producer_tick_skipped_lines=%d (last 8 MiB of %s)", strings.Count(string(data), "producer tick skipped"), p)
	}
	return s
}

// promSample is one instant-vector sample.
type promSample struct {
	Metric map[string]string `json:"metric"`
	Value  [2]any            `json:"value"`
}

func (p promSample) value() string {
	if v, ok := p.Value[1].(string); ok {
		return v
	}
	return "?"
}

func httpGetJSON(ctx context.Context, o *options, u, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := o.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %.200s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

func promQuery(ctx context.Context, o *options, q string) ([]promSample, error) {
	var env struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []promSample `json:"result"`
		} `json:"data"`
	}
	if err := httpGetJSON(ctx, o, o.promURL+"/api/v1/query?query="+url.QueryEscape(q), "", &env); err != nil {
		return nil, fmt.Errorf("prometheus query %q: %w", q, err)
	}
	if env.Status != "success" {
		return nil, fmt.Errorf("prometheus query %q: status %s %s", q, env.Status, env.Error)
	}
	return env.Data.Result, nil
}

func labelStr(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != "__name__" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ",")
}

// The listener gauges are the backlog signal. pg_router_queue_depth counts
// retained settled events (DEC-OBS-12), so it is never queried.
var listenerQueries = []string{
	"pg_router_listener_pending",
	"pg_router_listener_oldest_pending_age_seconds",
	"max_over_time(pg_router_listener_pending[24h])",
	"max_over_time(pg_router_listener_oldest_pending_age_seconds[24h])",
}

func collectListeners(ctx context.Context, o *options) *section {
	s := &section{name: "listeners"}
	for _, q := range listenerQueries {
		res, err := promQuery(ctx, o, q)
		if err != nil {
			s.deny(q, err)
			continue
		}
		rows := make([]string, 0, len(res))
		for _, r := range res {
			rows = append(rows, fmt.Sprintf("  {%s} %s", labelStr(r.Metric), r.value()))
		}
		sort.Strings(rows)
		s.addf("%s (%d series)", q, len(res))
		s.lines = append(s.lines, rows...)
	}
	return s
}

type ccpoolRow struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Live  bool   `json:"live"`
}

func collectCcpool(ctx context.Context, o *options) *section {
	s := &section{name: "ccpool"}
	entries, err := os.ReadDir(o.registryDir)
	if err != nil {
		s.deny("pool registry "+o.registryDir, err)
	}
	for _, e := range entries {
		link := filepath.Join(o.registryDir, e.Name())
		dir, err := filepath.EvalSymlinks(link)
		if err != nil {
			s.addf("pool %s: stale registry entry (%v)", e.Name(), err)
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			s.deny("pool "+e.Name()+" state directory", err)
			continue
		}
		s.addf("pool %s: state_dir=%s", e.Name(), dir)
		r := runCmd(ctx, o, []string{"CCPOOL_POOL=" + dir}, "ccpool", "list", "--all", "--json")
		if err := cmdErr(r); err != nil {
			s.deny("ccpool list ("+e.Name()+")", err)
			continue
		}
		var rows []ccpoolRow
		if err := json.Unmarshal(r.Stdout, &rows); err != nil {
			s.deny("ccpool list ("+e.Name()+")", err)
			continue
		}
		byState := map[string]int{}
		for _, row := range rows {
			byState[row.State]++
			if row.State == "needs_input" {
				s.addf("pool %s: needs_input session %s live=%t", e.Name(), row.Name, row.Live)
			}
		}
		s.addf("pool %s: sessions=%d needs_input=%d", e.Name(), len(rows), byState["needs_input"])
	}
	// The ccpool_pool_capacity gauge replaced the retired pool-capacity.prom writer.
	if res, err := promQuery(ctx, o, "ccpool_pool_capacity"); err != nil {
		s.deny("ccpool_pool_capacity", err)
	} else {
		s.addf("ccpool_pool_capacity (%d series)", len(res))
		for _, r := range res {
			s.addf("  {%s} %s", labelStr(r.Metric), r.value())
		}
	}
	for _, p := range []string{
		filepath.Join(o.handlerStateDir, "launchd-stderr.log"),
		filepath.Join(o.stateDir, "launchd-stderr.log"),
	} {
		data, _, err := tailBytes(p, 8<<20)
		if errors.Is(err, os.ErrNotExist) {
			// A handler that has not logged yet has no file: absent, not denied.
			s.addf("launch errors in %s: absent (no log yet)", p)
			continue
		}
		if err != nil {
			s.deny("launch errors in "+p, err)
			continue
		}
		for _, pat := range o.ccpoolLaunchPatterns {
			s.addf("launch_errors %q in %s: %d", pat, filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p), strings.Count(string(data), pat))
		}
	}
	return s
}

type bead struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Priority    int      `json:"priority"`
	Labels      []string `json:"labels"`
}

func listBeads(ctx context.Context, o *options, args ...string) ([]bead, error) {
	r := runCmd(ctx, o, nil, "bd", append([]string{"list", "--json", "--limit", "0", "--status", "open,in_progress,blocked,deferred"}, args...)...)
	if err := cmdErr(r); err != nil {
		return nil, err
	}
	var out []bead
	if err := json.Unmarshal(r.Stdout, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func collectBeads(ctx context.Context, o *options) *section {
	s := &section{name: "beads"}
	for _, p := range []string{"0", "1"} {
		bs, err := listBeads(ctx, o, "--priority", p)
		if err != nil {
			s.deny("open P"+p+" beads", err)
			continue
		}
		s.addf("open P%s beads: %d", p, len(bs))
		for _, b := range bs {
			s.addf("  %s %s", b.ID, b.Title)
		}
	}
	re := regexp.MustCompile(o.beadsHumanPattern)
	if bs, err := listBeads(ctx, o, "--label", "human"); err != nil {
		s.deny("open human beads", err)
	} else {
		n := 0
		for _, b := range bs {
			if re.MatchString(b.Title + "\n" + b.Description) {
				s.addf("human bead matching %s: %s %s", o.beadsHumanPattern, b.ID, b.Title)
				n++
			}
		}
		s.addf("open human beads matching: %d", n)
	}
	// A probe alert bead carries the escalated label and names pg-router-probe
	// as its source (cmd/pg-router-probe/body.go).
	if bs, err := listBeads(ctx, o, "--label", "escalated"); err != nil {
		s.deny("open probe-alert beads", err)
	} else {
		n := 0
		for _, b := range bs {
			if strings.Contains(b.Description, "pg-router-probe") {
				s.addf("probe-alert bead: %s %s", b.ID, b.Title)
				n++
			}
		}
		s.addf("open probe-alert beads: %d", n)
	}
	return s
}

func collectAlerts(ctx context.Context, o *options) *section {
	s := &section{name: "alerts"}
	var gnames, pnames map[string]bool
	var inst []struct {
		Labels map[string]string `json:"labels"`
		Status struct {
			State string `json:"state"`
		} `json:"status"`
	}
	if err := httpGetJSON(ctx, o, o.grafanaURL+"/api/alertmanager/grafana/api/v2/alerts", o.grafanaToken, &inst); err != nil {
		s.deny("grafana alerts", err)
	} else {
		gnames = map[string]bool{}
		for _, a := range inst {
			if a.Status.State == "active" {
				gnames[a.Labels["alertname"]] = true
				s.addf("grafana firing: %s", labelStr(a.Labels))
			}
		}
		s.addf("grafana firing alerts: %d", len(gnames))
	}
	if res, err := promQuery(ctx, o, `ALERTS{alertstate="firing"}`); err != nil {
		s.deny("prometheus ALERTS", err)
	} else {
		pnames = map[string]bool{}
		for _, r := range res {
			pnames[r.Metric["alertname"]] = true
		}
		s.addf("prometheus ALERTS firing names: %d", len(pnames))
	}
	if gnames != nil && pnames != nil {
		s.addf("in grafana only: %s", joinSet(gnames, pnames))
		s.addf("in prometheus only: %s", joinSet(pnames, gnames))
	}
	return s
}

// joinSet lists the names in a that are not in b.
func joinSet(a, b map[string]bool) string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return "none"
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
