package server

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/beads-exporter/internal/bd"
	"github.com/phillipgreenii/beads-exporter/internal/collect"
	"github.com/phillipgreenii/beads-exporter/internal/metrics"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
)

// gatedAdapter holds every list call from the gate's hold point on. The first
// pass sees one bead; a held pass, once released, sees two, so the scrape can
// prove the gated read feeds it.
type gatedAdapter struct {
	okAdapter
	gate  *scrapetest.Gate
	calls atomic.Int32
}

func (a *gatedAdapter) List(ctx context.Context, o bd.ListOpts) ([]bd.Bead, error) {
	n := a.calls.Add(1)
	if err := a.gate.Hold(ctx); err != nil {
		return nil, err
	}
	beads, _ := a.okAdapter.List(ctx, o)
	if n > 1 {
		extra := beads[0]
		extra.ID = "alpha-2"
		beads = append(beads, extra)
	}
	return beads, nil
}

func TestScrapeIsNotDelayedByABlockedCollectionPass(t *testing.T) {
	gate := scrapetest.NewGate(t, scrapetest.HoldFrom(2))
	ad := &gatedAdapter{gate: gate}
	mp := collect.NewMainPass(nil, 3)
	c := collect.New(fixedClock{}, []collect.DB{{Name: "alpha", Adapter: ad}}, []collect.Pass{mp}, quiet())
	h := Handler(c, metrics.Default(), quiet())

	// The first pass publishes a snapshot; the second blocks inside the store read.
	c.RunPass(context.Background(), collect.PassMain)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.RunPass(ctx, collect.PassMain)
	}()
	t.Cleanup(func() { cancel(); gate.Release(); <-done })

	scrapetest.ScrapeNotBlocked(
		t, h, "/metrics", gate,
		scrapetest.WithHangGuard(5*time.Second),
		scrapetest.WithRequest(func(r *http.Request) {
			r.Header.Set("X-Prometheus-Scrape-Timeout-Seconds", "0.5")
		}),
		scrapetest.WantSeries("beads_exporter_up"),
		scrapetest.WantBody(`beads_issues{db="alpha",state="other"} 1`),
		scrapetest.WantAfterRelease(`beads_issues{db="alpha",state="other"} 2`),
	)
}
