package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/phillipgreenii/x/scrapesnap/scrapetest"

	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/metrics"
)

// The real /metrics listener (startMetricsServer) must keep answering while
// the producer of the queue state its callbacks read is held. The producer is a
// goroutine that admits an event into the real queue only after a gated step;
// the scrape goes over the loopback listener, and after release the queue depth
// the producer made shows in the body.
func TestMetricsEndpointNotBlockedByQueueProducer(t *testing.T) {
	var ln net.Listener
	mp, shutdown, err := startMetricsServer("127.0.0.1:0", func(l net.Listener) { ln = l })
	if err != nil {
		t.Fatalf("startMetricsServer: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = shutdown(ctx)
	})

	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	var q *eventqueue.Queue
	emitter, err := metrics.New(t.Context(), mp,
		func() map[string]int { return q.DepthByType() },
		metrics.WithClock(func() time.Time { return now }),
		metrics.WithLiveness(func() bool { return true }))
	if err != nil {
		t.Fatalf("metrics.New: %v", err)
	}
	q, err = eventqueue.New(eventqueue.NewMemStore(),
		eventqueue.WithClock(func() time.Time { return now }), eventqueue.WithObserver(emitter))
	if err != nil {
		t.Fatalf("eventqueue.New: %v", err)
	}

	gate := scrapetest.NewGate(t)
	go func() {
		if err := gate.Hold(context.Background()); err != nil {
			return
		}
		_, _ = q.Enqueue(eventqueue.Event{ID: "e1", Type: "gated.type", ExpiresAt: now.Add(time.Hour)})
	}()

	// Forward each scrape to the real listener, so the verdict covers the
	// exporter, the registry and the catalog callbacks end to end.
	proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://"+ln.Addr().String()+r.URL.Path, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	scrapetest.ScrapeNotBlocked(t, proxy, "/metrics", gate,
		scrapetest.WantSeries(metrics.MetricLiveness),
		scrapetest.WantAfterRelease(metrics.MetricQueueDepth+"{"))
}
