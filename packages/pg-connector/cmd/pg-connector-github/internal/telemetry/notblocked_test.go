package telemetry

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/x/scrapesnap/otelsnap"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/feed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/store"
)

// TestCollectNotBlockedByAStoreRead holds every store read behind the daemon's
// gauges (the tracked counts, and the change metrics' pending, consumer,
// query and watched sources) and asserts that a collection of the meter
// provider still returns with the freshness series of both polls, and shows
// the store-backed gauges once the reads are let go.
func TestCollectNotBlockedByAStoreRead(t *testing.T) {
	g := scrapetest.NewGate(t)
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })

	tel, err := New(Options{
		MeterProvider:  mp,
		TracerProvider: tracenoop.NewTracerProvider(),
		PollInterval:   20 * time.Millisecond,
		PollTimeout:    time.Minute,
		Pending:        func(ctx context.Context) (int, error) { return 2, g.Hold(ctx) },
		Consumers: func(ctx context.Context) ([]feed.Position, error) {
			return []feed.Position{{Consumer: "desk", Scope: "mine", LagRows: 3}}, g.Hold(ctx)
		},
		Queries:           func(ctx context.Context) ([]store.QueryRow, error) { return nil, g.Hold(ctx) },
		ConfiguredQueries: func() []string { return []string{"mine"} },
		Watched:           func(ctx context.Context) (int, error) { return 7, g.Hold(ctx) },
		Tracked: func(ctx context.Context) (TrackedCounts, error) {
			return TrackedCounts{Members: 4}, g.Hold(ctx)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go tel.Run(ctx)

	scrapetest.CollectNotBlocked(
		t, otelsnap.Names(reader), g,
		scrapetest.WantSeries(
			"pg_connector_github.daemon.up",
			"pg_connector_github_store_poll_last_attempt_timestamp_seconds",
			"pg_connector_github_change_poll_last_attempt_timestamp_seconds",
		),
		scrapetest.WantAfterRelease(MetricTrackedEntities, MetricChangeSettlePending, MetricWatchedEntities),
	)
}
