package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/repo"
	"github.com/phillipgreenii/pg-gwm/internal/state"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
)

// preservedSeries is the git-derived series the scrape omits while git is held
// and serves once the held call is released.
const preservedSeries = "pg_gwm_preserved_branches{repo="

// shortScrapeTimeout gives the handler a 0.3 s git budget (60 percent of
// 0.5 s), at most a tenth of the helper's 10 s hang guard.
func shortScrapeTimeout(r *http.Request) {
	r.Header.Set("X-Prometheus-Scrape-Timeout-Seconds", "0.5")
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

// enterGate starts one background scrape, which makes git's first call arrive
// at the gate: pg-gwm collects only when scraped, so the helper's own scrape
// cannot be the one that enters it.
func enterGate(t *testing.T, c *cli) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil)
	shortScrapeTimeout(req)
	go c.a.metricsHandler().ServeHTTP(httptest.NewRecorder(), req)
}

// gitResult is what a released git call answers: one preserved branch.
func gitResult() cmdrun.Result {
	return cmdrun.Result{Stdout: []byte("refs/heads/pg-gwm/dirty-reaped-x\n")}
}

// A git call that outlives the scrape timeout must not hold the scrape: the
// response comes back inside the budget and still carries the reaper ages,
// which a missed scrape would otherwise turn into a stale-reaper alert.
func TestMetricsAnswersWithinScrapeTimeoutWhenGitBlocks(t *testing.T) {
	c := newCLI(t)
	seedBudgetRepo(t, c)
	g := scrapetest.NewGate(t)
	// The stand-in blocks until its context ends, as a git starved by host load does.
	c.a.git.Run = func(ctx context.Context, _ cmdrun.Call) cmdrun.Result {
		if err := g.Hold(ctx); err != nil {
			return cmdrun.Result{Code: -1, CtxErr: err}
		}
		return gitResult()
	}
	enterGate(t, c)

	scrapetest.ScrapeNotBlocked(
		t, c.a.metricsHandler(), "/metrics", g,
		scrapetest.WithRequest(shortScrapeTimeout),
		scrapetest.WantSeries("pg_gwm_reaper_last_success_age_seconds", "pg_gwm_last_reap_age_seconds"),
		scrapetest.WantAfterRelease(preservedSeries),
	)
}

// A starved git can ignore its SIGTERM for the whole grace period, so Exec does
// not return when the budget ends. The scrape must not wait for it.
func TestMetricsAnswersWithinScrapeTimeoutWhenGitIgnoresCancel(t *testing.T) {
	c := newCLI(t)
	seedBudgetRepo(t, c)
	g := scrapetest.NewGate(t, scrapetest.IgnoreContext())
	c.a.git.Run = func(ctx context.Context, _ cmdrun.Call) cmdrun.Result {
		if err := g.Hold(ctx); err != nil {
			return cmdrun.Result{Code: -1, CtxErr: err}
		}
		return gitResult()
	}
	enterGate(t, c)

	scrapetest.ScrapeNotBlocked(
		t, c.a.metricsHandler(), "/metrics", g,
		scrapetest.WithRequest(shortScrapeTimeout),
		scrapetest.WantSeries("pg_gwm_reaper_last_success_age_seconds", "pg_gwm_last_reap_age_seconds"),
		scrapetest.WantAfterRelease(preservedSeries),
	)
}
