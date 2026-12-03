package exporter

import (
	"context"
	"testing"

	"github.com/phillipgreenii/x/scrapesnap/scrapetest"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// The scrape does only process-local work; the store reads and the directory
// walk run in a loop (the daemon's 5 s refresh loop) that sets gauges in the
// registry. The background producer here is that loop: its first pass
// publishes a gauge, and its second pass waits on a gated step (the stand-in
// for the directory walk) before it sets another. While the gate holds the
// second pass, a scrape still answers 200 with the first pass's series; once
// released, the gauge the second pass set shows.
func TestScrapeNotBlockedByRefreshLoop(t *testing.T) {
	reg := obs.NewRegistry()
	gate := scrapetest.NewGate(t, scrapetest.HoldFrom(2))
	go func() {
		for i := range 2 {
			if err := gate.Hold(context.Background()); err != nil {
				return
			}
			if i == 0 {
				reg.Set("heartbeat_timestamp_seconds", nil, 1)
				continue
			}
			reg.Set("state_used_bytes", nil, 4096)
		}
	}()

	scrapetest.ScrapeNotBlocked(t, Handler(reg, nil), "/metrics", gate,
		scrapetest.WantSeries(Prefix+"heartbeat_timestamp_seconds"),
		scrapetest.WantAfterRelease(Prefix+"state_used_bytes 4096"))
}
