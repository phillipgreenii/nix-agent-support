package telemetry

import (
	"context"
	"log/slog"
	"reflect"
	"testing"

	"github.com/phillipgreenii/x/otelsetup/exporttest"
	"go.opentelemetry.io/otel/attribute"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

// TestInit_NoEndpoint_InstallsNoops verifies ccpool starts cleanly when no OTLP
// endpoint is configured: a usable no-op Meter and a log handler that drops
// every record.
func TestInit_NoEndpoint_InstallsNoops(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	shutdown := Init(context.Background())
	if shutdown == nil {
		t.Fatal("Init returned nil shutdown")
	}
	if _, ok := Meter().(metricnoop.Meter); !ok {
		t.Fatalf("Meter = %T, want the no-op meter", Meter())
	}
	if NewSlogHandler().Enabled(context.Background(), slog.LevelError) {
		t.Fatal("log handler enabled with no endpoint, want it to drop records")
	}
	slog.New(NewSlogHandler()).Warn("probe", "k", "v")
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

// TestInit_BadEndpoint_FallsBackToNoop verifies a misconfigured endpoint
// downgrades gracefully rather than failing Init.
func TestInit_BadEndpoint_FallsBackToNoop(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://[::1")

	shutdown := Init(context.Background())
	if shutdown == nil {
		t.Fatal("Init returned nil shutdown")
	}
	if Meter() == nil {
		t.Fatal("nil Meter")
	}
	_ = shutdown(context.Background())
}

func TestMeter_NoInit_ReturnsUsableNoop(t *testing.T) {
	if _, err := Meter().Int64Counter("probe.count"); err != nil {
		t.Fatalf("Int64Counter: %v", err)
	}
}

// TestInit_PushesDeltaMetricsWithCatalogNamesAndBuckets runs the real Init
// against an in-process OTLP/HTTP receiver and checks what is exported: the
// instrument names, delta temporality for counters, the session-duration
// histogram's explicit buckets, and service.name hardcoded to "ccpool" even
// when OTEL_SERVICE_NAME names another service.
func TestInit_PushesDeltaMetricsWithCatalogNamesAndBuckets(t *testing.T) {
	rcv := exporttest.NewLoopbackReceiver()
	defer rcv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://"+rcv.Addr())
	t.Setenv("OTEL_SERVICE_NAME", "pg-router")

	shutdown := Init(context.Background())
	attrs := []attribute.KeyValue{attribute.String("k", "v")}
	// Fresh instruments on the Meter Init installed: the package-level lazy
	// singleton may already be bound to a no-op by an earlier test.
	ins, err := newMetricsInstruments(Meter())
	if err != nil {
		t.Fatal(err)
	}
	ins.cancel(context.Background(), "success", attrs)
	ins.sessionClosed(context.Background(), 120, "ok", attrs)
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	t.Cleanup(func() { _ = Init(context.Background()) }) // restore no-op state
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	byName := map[string]*metricspb.Metric{}
	var service string
	for _, req := range rcv.Metrics() {
		for _, rm := range req.GetResourceMetrics() {
			for _, kv := range rm.GetResource().GetAttributes() {
				if kv.GetKey() == "service.name" {
					service = kv.GetValue().GetStringValue()
				}
			}
			for _, sm := range rm.GetScopeMetrics() {
				for _, m := range sm.GetMetrics() {
					byName[m.GetName()] = m
				}
			}
		}
	}
	if service != "ccpool" {
		t.Errorf("service.name = %q, want ccpool", service)
	}
	assertDeltaSum(t, byName, "ccpool_sessions_closed_total")
	assertDeltaSum(t, byName, "ccpool_cancel_total")

	h := byName["ccpool_session_duration_seconds"]
	if h == nil || h.GetHistogram() == nil || len(h.GetHistogram().GetDataPoints()) == 0 {
		t.Fatalf("ccpool_session_duration_seconds histogram not exported: %v", h)
	}
	if got := h.GetHistogram().GetAggregationTemporality(); got != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
		t.Errorf("histogram temporality = %v, want delta", got)
	}
	if got := h.GetHistogram().GetDataPoints()[0].GetExplicitBounds(); !reflect.DeepEqual(got, SessionDurationBuckets) {
		t.Errorf("histogram buckets = %v, want %v", got, SessionDurationBuckets)
	}
}

func assertDeltaSum(t *testing.T, byName map[string]*metricspb.Metric, name string) {
	t.Helper()
	m := byName[name]
	if m == nil || m.GetSum() == nil {
		t.Errorf("%s not exported as a sum (got %v)", name, m)
		return
	}
	if got := m.GetSum().GetAggregationTemporality(); got != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
		t.Errorf("%s temporality = %v, want delta", name, got)
	}
}
