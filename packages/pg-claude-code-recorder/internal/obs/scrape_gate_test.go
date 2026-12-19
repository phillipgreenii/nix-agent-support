package obs

import (
	"context"
	"testing"

	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
)

// The scrape serves the registry's gauge table and the otelprom instruments
// without waiting on a producer: while a background pass is held on a gated
// step (the stand-in for the daemon's refresh loop), a scrape still answers
// with what the first pass already set; once released, the second pass's
// gauge shows.
func TestScrapeNotBlockedByProducer(t *testing.T) {
	reg := NewRegistry()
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

	scrapetest.ScrapeNotBlocked(t, reg.Handler(), "/metrics", gate,
		scrapetest.WantSeries(MetricPrefix+"heartbeat_timestamp_seconds"),
		scrapetest.WantAfterRelease(MetricPrefix+"state_used_bytes 4096"))
}
