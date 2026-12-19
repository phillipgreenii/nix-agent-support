package telemetry

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/x/otelsetup/exporttest"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestRecordCounterTo_sumsPointsOfOneNameAndLabelSet(t *testing.T) {
	reader := sdkmetric.NewManualReader(sdkmetric.WithTemporalitySelector(sdkmetric.DeltaTemporalitySelector))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()
	m := mp.Meter("test")
	ctx := context.Background()
	for _, v := range []int64{2, 3} {
		if err := RecordCounterTo(ctx, m, "mp_total", v, map[string]string{"action": "decide", "outcome": "prep"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := RecordCounterTo(ctx, m, "mp_total", 7, map[string]string{"action": "decide", "outcome": "no-prep"}); err != nil {
		t.Fatal(err)
	}
	got := collectOne(t, reader)
	sum, ok := got.Data.(metricdata.Sum[int64])
	if got.Name != "mp_total" || !ok || !sum.IsMonotonic || sum.Temporality != metricdata.DeltaTemporality || len(sum.DataPoints) != 2 {
		t.Fatalf("metric = %+v", got)
	}
	byOutcome := map[string]int64{}
	for _, dp := range sum.DataPoints {
		v, _ := dp.Attributes.Value("outcome")
		byOutcome[v.AsString()] = dp.Value
	}
	if byOutcome["prep"] != 5 || byOutcome["no-prep"] != 7 {
		t.Fatalf("data points = %v, want prep=5 no-prep=7", byOutcome)
	}
}

func TestRecordCounterTo_rejectsInvalidInput(t *testing.T) {
	mp := sdkmetric.NewMeterProvider()
	defer func() { _ = mp.Shutdown(context.Background()) }()
	m := mp.Meter("test")
	ctx := context.Background()
	if err := RecordCounterTo(ctx, m, "bad-name", 1, nil); err == nil {
		t.Error("bad metric name accepted")
	}
	if err := RecordCounterTo(ctx, m, "ok", 1, map[string]string{"bad-label": "v"}); err == nil {
		t.Error("bad label name accepted")
	}
	if err := RecordCounterTo(ctx, m, "ok", -1, nil); err == nil {
		t.Error("negative value accepted")
	}
}

// TestRecordCounter_realExporterExportsMonotonicDeltaSum drives the real
// Init exporter against an in-process OTLP/HTTP receiver: two points of one
// name and label set leave the process as ONE monotonic delta sum data point.
func TestRecordCounter_realExporterExportsMonotonicDeltaSum(t *testing.T) {
	rcv := exporttest.NewLoopbackReceiver()
	t.Cleanup(rcv.Close)

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://"+rcv.Addr())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdown := Init(ctx)
	for _, v := range []int64{2, 3} {
		if err := RecordCounter("meeting_prep_outcomes_total", v, map[string]string{"command": "scheduler", "outcome": "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	reqs := rcv.Metrics()
	var found *metricspb.Sum
	for _, req := range reqs {
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if m.Name == "meeting_prep_outcomes_total" {
						found = m.GetSum()
					}
				}
			}
		}
	}
	if found == nil {
		t.Fatalf("no sum metric received; requests=%d", len(reqs))
	}
	if !found.IsMonotonic || found.AggregationTemporality != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
		t.Errorf("sum = %+v, want monotonic delta", found)
	}
	if len(found.DataPoints) != 1 || found.DataPoints[0].GetAsInt() != 5 {
		t.Fatalf("data points = %+v, want one point of 5", found.DataPoints)
	}
}
