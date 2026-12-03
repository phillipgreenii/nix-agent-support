package obs_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-task-focus/internal/engine"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-task-focus/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-task-focus/internal/projection"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-task-focus/internal/testutil"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-task-focus/internal/view"
)

// gatedSource is the daemon's source: it reads the engine model under a
// RWMutex and reports not-open until the engine is.
type gatedSource struct {
	mu   sync.RWMutex
	snap engine.Snapshot
	open bool
	now  time.Time
}

func (s *gatedSource) Snapshot() (engine.Snapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap, s.open
}
func (s *gatedSource) Now() time.Time                  { return s.now }
func (s *gatedSource) NextReminder() (time.Time, bool) { return time.Time{}, false }
func (s *gatedSource) StoreHealth() view.StoreHealth   { return view.StoreHealth{} }

// The projection collector reads the engine model at scrape time, so a scrape
// must never wait on whatever opens or advances the engine. The background
// producer here is that engine startup: it waits on a gated step (the stand-in
// for replaying the log) before it publishes the model. While the gate holds
// it, the scrape still answers 200 with the catalog's start timestamp; once
// released, the projection's task series the producer made available show.
func TestScrapeNotBlockedByEngineOpen(t *testing.T) {
	now := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	m := obs.New("test", 1, now)
	src := &gatedSource{now: now}
	m.RegisterProjection(src)

	model, err := projection.Replay(nil)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	cfg := testutil.LoadConfig(t, nil)

	gate := scrapetest.NewGate(t)
	go func() {
		if err := gate.Hold(context.Background()); err != nil {
			return
		}
		src.mu.Lock()
		src.snap = engine.Snapshot{Model: model, Config: cfg}
		src.open = true
		src.mu.Unlock()
	}()

	h := promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
	scrapetest.ScrapeNotBlocked(t, http.Handler(h), "/metrics", gate,
		scrapetest.WantSeries(obs.Namespace+"_start_timestamp_seconds"),
		scrapetest.WantAfterRelease(obs.Namespace+"_tasks{"))
}
