package changemetrics

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/x/scrapesnap/otelsnap"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/feed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/store"
)

// TestCollectNotBlockedByAStoreRead holds every store read of the polled
// sources and asserts that a collection of the meter provider still returns,
// still shows the poll's freshness series, and shows the gauges once the read
// is let go.
func TestCollectNotBlockedByAStoreRead(t *testing.T) {
	g := scrapetest.NewGate(t)
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })

	m, err := New(mp.Meter("example-meter"), Config{
		Prefix:   "p.",
		Interval: 20 * time.Millisecond,
		Timeout:  time.Minute,
		Sources: Sources{
			Pending: func(ctx context.Context) (int, error) { return 2, g.Hold(ctx) },
			Consumers: func(ctx context.Context) ([]feed.Position, error) {
				return []feed.Position{{Consumer: "example-a", Scope: "example-query", LagRows: 3}}, g.Hold(ctx)
			},
			Queries:           func(ctx context.Context) ([]store.QueryRow, error) { return nil, g.Hold(ctx) },
			ConfiguredQueries: func() []string { return []string{"example-query"} },
			Watched:           func(ctx context.Context) (int, error) { return 7, g.Hold(ctx) },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go m.Run(ctx)

	scrapetest.CollectNotBlocked(
		t, otelsnap.Names(reader), g,
		scrapetest.WantSeries("p_change_poll_last_attempt_timestamp_seconds", "p_change_poll_collect_errors_total"),
		scrapetest.WantAfterRelease("p.change.settle_pending", "p.consumer.lag_rows", "p.watched.entities"),
	)
}
