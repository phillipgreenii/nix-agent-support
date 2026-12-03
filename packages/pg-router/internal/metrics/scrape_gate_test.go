package metrics

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/x/scrapesnap/otelsnap"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/phillipgreenii/pg-router/internal/eventqueue"
)

// The catalog's callbacks read the in-memory queue (DepthByType and friends,
// some under q.mu), so a collect must never wait on whatever produces that
// state. The background producer here is a goroutine that admits an event into
// the real queue only after a gated step (the stand-in for a slow source
// fetch): while the gate holds it, a collect still returns the catalog's
// always-present series, and once released the queue depth it produced shows.
func TestCollectNotBlockedByQueueProducer(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)

	var q *eventqueue.Queue
	emitter, err := New(t.Context(), mp,
		func() map[string]int { return q.DepthByType() },
		WithClock(func() time.Time { return now }),
		WithLiveness(func() bool { return true }))
	if err != nil {
		t.Fatalf("New emitter: %v", err)
	}
	q, err = eventqueue.New(eventqueue.NewMemStore(),
		eventqueue.WithClock(func() time.Time { return now }), eventqueue.WithObserver(emitter))
	if err != nil {
		t.Fatalf("New queue: %v", err)
	}

	gate := scrapetest.NewGate(t)
	go func() {
		if err := gate.Hold(context.Background()); err != nil {
			return
		}
		_, _ = q.Enqueue(eventqueue.Event{ID: "e1", Type: "gated.type", ExpiresAt: now.Add(time.Hour)})
	}()

	scrapetest.CollectNotBlocked(t, otelsnap.Names(reader), gate,
		scrapetest.WantSeries(MetricLiveness),
		scrapetest.WantAfterRelease(MetricQueueDepth))
}
