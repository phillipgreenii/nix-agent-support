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

// A reply outcome carrying a calls trailer reaches the metrics registry: the counter
// increments by n for the role, site, callee and reason (DEC-OBS-16).
func TestOffer_sideEffectCallsReachTheCounter(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	em, err := metrics.New(context.Background(), mp, func() map[string]int { return nil })
	if err != nil {
		t.Fatal(err)
	}
	outcome := participant.EncodeOutcome(participant.Report{
		Calls: []participant.Call{{Site: "pr-sweep.announce", Callee: "pg-router", Reason: "not_found", N: 3}},
	})
	o := newOrch(fastCfg(t), testQuerySet(nil, nil))
	o.Handler = &replyHandler{reply: wireclient.Reply{ID: "d", Outcome: outcome}}
	o.SideEffectCallsObserver = em
	l := o.NewListener(context.Background(), roles.Role{Name: "announce", Binds: []string{"pr.changed"}})
	l.Offer(eventqueue.Offering{ID: "dsp", Event: retryEvent("e1")})

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var got int64 = -1
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != metrics.MetricRoleSideEffectCalls {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				r, _ := dp.Attributes.Value(attribute.Key("role"))
				s, _ := dp.Attributes.Value(attribute.Key("site"))
				c, _ := dp.Attributes.Value(attribute.Key("callee"))
				why, _ := dp.Attributes.Value(attribute.Key("reason"))
				if r.AsString() == "announce" && s.AsString() == "pr-sweep.announce" && c.AsString() == "pg-router" && why.AsString() == "not_found" {
					got = dp.Value
				}
			}
		}
	}
	if got != 3 {
		t.Fatalf("pg_router_role_side_effect_calls = %d, want 3", got)
	}
}

type fakeCalls struct{ n int }

func (f *fakeCalls) OnSideEffectCalls(string, []participant.Call, int) { f.n++ }

// Negative: an actions-only outcome and a plain token notify nobody.
func TestOffer_outcomesWithoutCallsDoNotNotify(t *testing.T) {
	for _, outcome := range []string{participant.EncodeOutcome(participant.Report{Actions: []participant.Action{{Verb: "closed"}}}), "delivered"} {
		o := newOrch(fastCfg(t), testQuerySet(nil, nil))
		o.Handler = &replyHandler{reply: wireclient.Reply{ID: "d", Outcome: outcome}}
		f := &fakeCalls{}
		o.SideEffectCallsObserver = f
		l := o.NewListener(context.Background(), roles.Role{Name: "worker", Binds: []string{"pr.changed"}})
		l.Offer(eventqueue.Offering{ID: "dsp", Event: retryEvent("e1")})
		if f.n != 0 {
			t.Errorf("outcome %q notified %d times", outcome, f.n)
		}
	}
}
