package metrics

import (
	"context"
	"sort"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// WithRolePools reports one series of value 1 per distinct (role, pool) pair,
// labelled role and pool; without the option the metric is not registered.
func TestWithRolePools_OneSeriesPerPair(t *testing.T) {
	collect := func(opts ...Option) (pairs []string, registered bool) {
		reader := sdkmetric.NewManualReader()
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		if _, err := New(t.Context(), mp, func() map[string]int { return nil }, opts...); err != nil {
			t.Fatalf("New: %v", err)
		}
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatalf("collect: %v", err)
		}
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name != MetricRolePoolInfo {
					continue
				}
				registered = true
				for _, dp := range m.Data.(metricdata.Gauge[int64]).DataPoints {
					role, _ := dp.Attributes.Value(attribute.Key("role"))
					pool, _ := dp.Attributes.Value(attribute.Key("pool"))
					if dp.Value != 1 {
						t.Errorf("role_pool_info{%s,%s} = %d, want 1", role.AsString(), pool.AsString(), dp.Value)
					}
					pairs = append(pairs, role.AsString()+"|"+pool.AsString())
				}
			}
		}
		sort.Strings(pairs)
		return pairs, registered
	}
	got, ok := collect(WithRolePools([]RolePool{{"r1", "p-one"}, {"r2", "p-two"}, {"r2", "p-two"}}))
	if !ok {
		t.Fatal("pg_router_role_pool_info not registered")
	}
	if len(got) != 2 || got[0] != "r1|p-one" || got[1] != "r2|p-two" {
		t.Fatalf("series = %v", got)
	}
	if _, ok := collect(); ok {
		t.Error("registered without the option")
	}
	if _, ok := collect(WithRolePools(nil)); ok {
		t.Error("registered with no pairs")
	}
}
