package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/metrics"
	"github.com/phillipgreenii/pg-gwm/internal/state"
	"github.com/phillipgreenii/x/scrapesnap"
)

// Collection runs in a background scrapesnap.Poller, never on the scrape: the
// /metrics handler renders the last published snapshot and the Poller's
// freshness series, so a starved git or a loaded host cannot make a scrape
// miss.
const (
	// pollInterval is the minimum time between two collection starts, at the
	// scrape interval (60 s) so every scrape sees a snapshot at most one pass old.
	pollInterval = time.Minute
	// pollTimeout bounds one collection pass; a pass that outlives it is
	// abandoned and counted as a failure, and the last good snapshot stays.
	pollTimeout = 50 * time.Second
	// gitBudget is the share of a pass that git-derived values may use, so the
	// file-derived gauges are always written before the pass ends.
	gitBudget = 40 * time.Second
)

// collector reads the configuration and the user-level state paths at
// collection time, so each pass sees the current files.
func (a *app) collector(budget time.Duration) metrics.Collector {
	return metrics.Collector{
		GitBudget:     budget,
		Version:       Version,
		ConfigPath:    config.DefaultPath(),
		RegistryPath:  state.RegistryPath(),
		CountersPath:  state.CountersPath(),
		ReaperPath:    state.ReaperPath(),
		UnmanagedPath: state.UnmanagedPath(),
		Git:           a.git,
		Now:           a.now,
	}
}

// snapshotPoller returns the Poller that collects the metric snapshot in the
// background. Run it for the life of the process.
func (a *app) snapshotPoller(interval, timeout, budget time.Duration) *scrapesnap.Poller[metrics.Snapshot] {
	return scrapesnap.NewPoller(func(ctx context.Context) (metrics.Snapshot, error) {
		return a.collector(budget).Collect(ctx), nil
	}, scrapesnap.Options{Interval: interval, Timeout: timeout})
}

// metricsHandler serves /metrics from the Poller's last snapshot and its
// freshness series, and /leases (leasesHandler) from the same snapshot. Neither
// route rediscovers repositories, reads files or runs git: before the first
// successful pass /metrics serves only the freshness series and /leases a 503.
// A method other than GET answers 405.
func (a *app) metricsHandler(p *scrapesnap.Poller[metrics.Snapshot]) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /leases", a.leasesHandler(p))
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if snap, ok := p.Holder().Load(); ok {
			fmt.Fprint(w, metrics.Render(snap))
		}
		_ = scrapesnap.WriteFreshness(w, metrics.FreshnessNS, p.Freshness())
	})
	return mux
}
