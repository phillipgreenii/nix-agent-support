// counter_metrics.go — the generic counter emitter behind `ccpool emit-counter`,
// the delta-counter sibling of gauge_metrics.go. The metric name, labels and
// value are all caller supplied. The exporter's temporality selector makes
// every counter a delta, so a one-shot process that adds N exports N and
// increase() over many such processes is the sum of their adds.
package telemetry

import (
	"context"
	"fmt"
	"sort"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// RecordCounterTo adds value to the Int64Counter named name, with labels as
// attributes, on meter. Adds to one name and label set within a process sum
// into one data point. name and label names must be valid Prometheus
// identifiers and value must not be negative (a counter is monotonic);
// anything else is rejected with an error.
func RecordCounterTo(ctx context.Context, meter metric.Meter, name string, value int64, labels map[string]string) error {
	if !metricNameRE.MatchString(name) {
		return fmt.Errorf("invalid metric name %q", name)
	}
	if value < 0 {
		return fmt.Errorf("counter %q value %d is negative", name, value)
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if !labelNameRE.MatchString(k) {
			return fmt.Errorf("invalid label name %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	attrs := make([]attribute.KeyValue, 0, len(keys))
	for _, k := range keys {
		attrs = append(attrs, attribute.String(k, labels[k]))
	}
	c, err := meter.Int64Counter(name, metric.WithDescription("ccpool generic counter emitted via `ccpool emit-counter`."))
	if err != nil {
		return err
	}
	c.Add(ctx, value, metric.WithAttributes(attrs...))
	return nil
}

// RecordCounter records against the provider telemetry.Init installed.
func RecordCounter(name string, value int64, labels map[string]string) error {
	return RecordCounterTo(context.Background(), MeterProvider().Meter(scopeName), name, value, labels)
}
