package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/metrics"
	"github.com/phillipgreenii/pg-gwm/internal/repo"
	"github.com/phillipgreenii/pg-gwm/internal/state"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/scrapesnap"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
)

// preservedOne and preservedTwo are the git-derived series of the first pass
// (one preserved branch) and of the released pass (two).
const (
	preservedOne = "pg_gwm_preserved_branches{repo=\"%s\"} 1"
	preservedTwo = "pg_gwm_preserved_branches{repo=\"%s\"} 2"
)

// runPoller starts the collection loop of c's app for the test, with a poll
// interval of the given length and a generous pass timeout, and waits for the
// first published snapshot.
func runPoller(t *testing.T, c *cli, interval time.Duration) *scrapesnap.Poller[metrics.Snapshot] {
	t.Helper()
	p := c.a.snapshotPoller(interval, 5*time.Second, 3*time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); p.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, ok := p.Holder().Load(); ok {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatal("the poller published no snapshot")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// seedBudgetRepo registers the test repository and writes a completed reaper
// record, so the file-derived reaper ages are available to the scrape.
func seedBudgetRepo(t *testing.T, c *cli) {
	t.Helper()
	rp, err := repo.Resolve(context.Background(), c.a.git, c.repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := (state.Registry{Path: state.RegistryPath()}).Add(t.Context(), rp.Main); err != nil {
		t.Fatal(err)
	}
	ok := time.Now().Add(-5 * time.Minute)
	if err := state.WriteReaperRecord(t.Context(), state.ReaperPath(), state.ReaperRecord{
		Started: ok, Ended: ok, Outcome: "completed", LastSuccess: &ok,
		Repos: map[string]state.RepoReap{rp.Label: {Label: rp.Label, At: ok, Outcome: "completed"}},
	}); err != nil {
		t.Fatal(err)
	}
}

// gitOut is what a git call answers: n preserved branches.
func gitOut(n int) cmdrun.Result {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "refs/heads/pg-gwm/dirty-reaped-%d\n", i)
	}
	return cmdrun.Result{Stdout: []byte(b.String())}
}

// gatedGit stands in for a git starved by host load: the first call answers
// one preserved branch, every later call is held at the gate and, once
// released, answers two.
func gatedGit(g *scrapetest.Gate) func(context.Context, cmdrun.Call) cmdrun.Result {
	var calls atomic.Int32
	return func(ctx context.Context, _ cmdrun.Call) cmdrun.Result {
		n := calls.Add(1)
		if err := g.Hold(ctx); err != nil {
			return cmdrun.Result{Code: -1, CtxErr: err}
		}
		if n == 1 {
			return gitOut(1)
		}
		return gitOut(2)
	}
}

// scrapeWhileGitHeld holds the background collection pass inside git and
// requires the scrape to return at once with the previous snapshot (the first
// pass's reaper ages, preserved count and the collector's freshness series),
// and to show the released pass's value afterwards.
func scrapeWhileGitHeld(t *testing.T, opts ...scrapetest.GateOption) {
	c := newCLI(t)
	seedBudgetRepo(t, c)
	rp, err := repo.Resolve(context.Background(), c.a.git, c.repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	g := scrapetest.NewGate(t, append([]scrapetest.GateOption{scrapetest.HoldFrom(2)}, opts...)...)
	c.a.git.Run = gatedGit(g)
	p := runPoller(t, c, 50*time.Millisecond)

	scrapetest.ScrapeNotBlocked(
		t, c.a.metricsHandler(p), "/metrics", g,
		scrapetest.WithHangGuard(5*time.Second),
		scrapetest.WantSeries(
			"pg_gwm_reaper_last_success_age_seconds", "pg_gwm_last_reap_age_seconds",
			"pg_gwm_collector_last_success_timestamp_seconds",
		),
		scrapetest.WantBody(fmt.Sprintf(preservedOne, rp.Label)),
		scrapetest.WantAfterRelease(fmt.Sprintf(preservedTwo, rp.Label)),
	)
}

// A git call held by host load must not hold the scrape: the response comes
// back at once from the previous snapshot with the reaper ages a missed scrape
// would otherwise turn into a stale-reaper alert, and the held pass's value
// appears once git answers.
func TestScrapeIsNotBlockedWhenGitBlocks(t *testing.T) {
	scrapeWhileGitHeld(t)
}

// A starved git can ignore its SIGTERM for the whole grace period, so the pass
// does not return when its budget ends. The scrape must not wait for it either.
func TestScrapeIsNotBlockedWhenGitIgnoresCancel(t *testing.T) {
	scrapeWhileGitHeld(t, scrapetest.IgnoreContext())
}

// Before the first pass has published, the scrape serves only the freshness
// series: no last-success timestamp, so a collector that never succeeds shows.
func TestScrapeBeforeFirstSnapshotServesOnlyFreshness(t *testing.T) {
	c := newCLI(t)
	p := c.a.snapshotPoller(time.Hour, time.Second, time.Second)
	rec := httptest.NewRecorder()
	c.a.metricsHandler(p).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if strings.Contains(body, "pg_gwm_build_info") || strings.Contains(body, "last_success_timestamp") {
		t.Fatalf("unexpected series before the first pass:\n%s", body)
	}
	if !strings.Contains(body, "pg_gwm_collector_collect_errors_total 0") {
		t.Fatalf("freshness series missing:\n%s", body)
	}
}
