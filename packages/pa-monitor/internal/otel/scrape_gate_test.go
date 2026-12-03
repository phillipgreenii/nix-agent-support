package otel

import (
	"context"
	"testing"

	"github.com/phillipgreenii/x/scrapesnap/otelsnap"
	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

// The emitter's gauge callbacks copy the loop-set fields under e.mu, so a
// collect must never wait on the corpus-scan loop that sets them. The
// background producer here is that loop: its first pass publishes a scan
// timestamp, and its second pass waits on a gated scan step (the stand-in for
// reading the transcript corpus) before it records the dirty-file count. While
// the gate holds the second pass, a collect still serves the first pass's
// series; once released, the count the second pass set shows.
func TestCollectNotBlockedByScanLoop(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	e, err := NewWithReader(reader)
	if err != nil {
		t.Fatalf("NewWithReader: %v", err)
	}

	gate := scrapetest.NewGate(t, scrapetest.HoldFrom(2))
	go func() {
		for i := range 2 {
			if err := gate.Hold(context.Background()); err != nil {
				return
			}
			if i == 0 {
				e.RecordScanLastSuccess(1)
				continue
			}
			e.RecordScanDirtyFiles(3)
		}
	}()

	scrapetest.CollectNotBlocked(t, otelsnap.Names(reader), gate,
		scrapetest.WantSeries("pa_monitor.scan.last_success_timestamp"),
		scrapetest.WantAfterRelease("pa_monitor.scan.dirty_files"))
}
