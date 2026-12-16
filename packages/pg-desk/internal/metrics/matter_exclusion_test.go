package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// meSeedMatter stores open, never-hydrated matter 1 of repo o/r.
func meSeedMatter(t *testing.T, st *store.Store) {
	t.Helper()
	b, err := json.Marshal(matter.Facts{Title: "ship ABC-9", Status: "open", CreatedAt: "2026-09-01T00:00:00Z", CreatedBy: "example-actor"})
	if err != nil {
		t.Fatal(err)
	}
	st.SeedMatterForTest(t, "o/r", 1, b, true, "2026-09-01T00:00:00Z")
}

// meScrape registers the change-flow families over st, with the real
// observation and the two entity-table series, and returns every data point
// as "name{attrs}=value", sorted.
func meScrape(t *testing.T, st *store.Store) []string {
	t.Helper()
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	flow := func() (changes.Flow, error) { return changes.Observe(ctx, st, orphanNow, 6*time.Hour) }
	if err := RegisterChangeFlow(
		mp, flow,
		WithWatchedEntities(WatchedEntitiesFromStore(ctx, st)),
		WithOldestOrphanReadAge(OldestOrphanReadAgeFromStore(ctx, st, orphanTestConfig(), func() time.Time { return orphanNow })),
	); err != nil {
		t.Fatal(err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	var out []string
	point := func(name string, attrs attribute.Set, v any) {
		out = append(out, fmt.Sprintf("%s{%s}=%v", name, attrs.Encoded(attribute.DefaultEncoder()), v))
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch d := m.Data.(type) {
			case metricdata.Gauge[int64]:
				for _, p := range d.DataPoints {
					point(m.Name, p.Attributes, p.Value)
				}
			case metricdata.Gauge[float64]:
				for _, p := range d.DataPoints {
					point(m.Name, p.Attributes, p.Value)
				}
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					point(m.Name, p.Attributes, p.Value)
				}
			case metricdata.Sum[float64]:
				for _, p := range d.DataPoints {
					point(m.Name, p.Attributes, p.Value)
				}
			default:
				t.Fatalf("metric %s has an unhandled data type %T", m.Name, m.Data)
			}
		}
	}
	sort.Strings(out)
	return out
}

// INV-MATTER-23, INV-MATTER-22 and INV-MATTER-57: with an open, never-hydrated
// matter in the store, no change-flow, watched-entity or orphan series carries
// the type matter, and every series (names included) reads as it did without
// the matter, so matters add no metric name.
func TestMetricsSkipMatter(t *testing.T) {
	st := store.OpenNewSchemaForTest(t)
	yes := true
	seedWatchedIssue(t, st, "bd-a", minutesAgo(30), true, &yes, "", minutesAgo(10))
	before := meScrape(t, st)
	meSeedMatter(t, st)
	after := meScrape(t, st)
	for _, p := range after {
		if containsMatterLabel(p) {
			t.Errorf("series labelled matter: %s", p)
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("series changed with a matter in the store:\nbefore %v\nafter  %v", before, after)
	}
}

func containsMatterLabel(p string) bool {
	return strings.Contains(p, "=matter,") || strings.Contains(p, "=matter}")
}
