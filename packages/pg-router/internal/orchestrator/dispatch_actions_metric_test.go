package orchestrator

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/metrics"
	"github.com/phillipgreenii/pg-router/internal/roles"
	"github.com/phillipgreenii/pg-router/internal/wireclient"
)

func dispatchActionsValue(t *testing.T, reader *sdkmetric.ManualReader, role, verb string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var got int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != metrics.MetricRoleDispatchActions {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				r, _ := dp.Attributes.Value(attribute.Key("role"))
				v, _ := dp.Attributes.Value(attribute.Key("verb"))
				if r.AsString() == role && v.AsString() == verb {
					got += dp.Value
				}
			}
		}
	}
	return got
}

// A reply outcome's action verbs reach the per-role, per-verb counter.
func TestOffer_dispatchActionsReachTheCounter(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	em, err := metrics.New(context.Background(), mp, func() map[string]int { return nil })
	if err != nil {
		t.Fatal(err)
	}
	outcome := participant.EncodeOutcome(participant.Report{Actions: []participant.Action{
		{Verb: participant.NoOp, Refs: []participant.Ref{{Type: "bead", ID: "pg2-x"}}},
	}})
	o := newOrch(fastCfg(t), testQuerySet(nil, nil))
	o.Handler = &replyHandler{reply: wireclient.Reply{ID: "d", Outcome: outcome}}
	o.DispatchActionsObserver = em
	l := o.NewListener(context.Background(), roles.Role{Name: "drain", Binds: []string{"pr.changed"}})
	l.Offer(eventqueue.Offering{ID: "dsp", Event: retryEvent("e1")})

	if got := dispatchActionsValue(t, reader, "drain", "no-op"); got != 1 {
		t.Fatalf("pg_router_role_dispatch_actions{drain,no-op} = %d, want 1", got)
	}
	if got := dispatchActionsValue(t, reader, "drain", "closed"); got != 0 {
		t.Errorf("closed = %d, want 0", got)
	}
}
