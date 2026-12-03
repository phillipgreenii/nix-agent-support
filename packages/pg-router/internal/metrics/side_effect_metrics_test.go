package metrics

import (
	"fmt"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/phillipgreenii/pg-router/api/participant"
)

func callsValue(t *testing.T, h *harness, role, site, callee, reason string) int64 {
	t.Helper()
	m := findMetric(t, h.collect(t), MetricRoleSideEffectCalls)
	s, ok := m.Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s is not an int64 sum", MetricRoleSideEffectCalls)
	}
	want := map[string]string{"role": role, "site": site, "callee": callee, "reason": reason}
	for _, dp := range s.DataPoints {
		match := true
		for k, v := range want {
			if got, ok := dp.Attributes.Value(attribute.Key(k)); !ok || got.AsString() != v {
				match = false
			}
		}
		if match {
			return dp.Value
		}
	}
	return -1
}

func TestSideEffectMetricNames(t *testing.T) {
	if MetricRoleSideEffectCalls != "pg_router_role_side_effect_calls" || MetricRoleSideEffectRejects != "pg_router_role_side_effect_rejects" {
		t.Errorf("names = %q, %q", MetricRoleSideEffectCalls, MetricRoleSideEffectRejects)
	}
}

// The counter increments by each entry's n, per role, site, callee and reason.
func TestOnSideEffectCalls_IncrementsByN(t *testing.T) {
	h := newHarness(t)
	h.emitter.OnSideEffectCalls("announce", []participant.Call{
		{Site: "pr-sweep.announce", Callee: "pg-router", Reason: "not_found", N: 3},
		{Site: "pr-sweep.announce", Callee: "pg-router", Reason: "ok", N: 1},
	}, 0)
	h.emitter.OnSideEffectCalls("announce", []participant.Call{{Site: "pr-sweep.announce", Callee: "pg-router", Reason: "not_found", N: 2}}, 0)
	if got := callsValue(t, h, "announce", "pr-sweep.announce", "pg-router", "not_found"); got != 5 {
		t.Errorf("not_found = %d, want 5 (3 + 2)", got)
	}
	if got := callsValue(t, h, "announce", "pr-sweep.announce", "pg-router", "ok"); got != 1 {
		t.Errorf("ok = %d, want 1", got)
	}
}

func TestOnSideEffectCalls_RejectsAndFolds(t *testing.T) {
	h := newHarness(t)
	h.emitter.OnSideEffectCalls("announce", []participant.Call{
		{Site: "s", Callee: "c", Reason: "bogus", N: 4},
		{Site: "s", Callee: "c", Reason: "ok", N: 0},
	}, 2)
	if got := callsValue(t, h, "announce", "s", "c", "other"); got != 4 {
		t.Errorf("unknown reason = %d, want 4 under other", got)
	}
	if got := callsValue(t, h, "announce", "s", "c", "ok"); got != -1 {
		t.Errorf("an n of 0 must add nothing, got %d", got)
	}
	m := findMetric(t, h.collect(t), MetricRoleSideEffectRejects)
	if got := sumFor(m, "role", "announce"); got != 2 {
		t.Errorf("rejects = %d, want 2", got)
	}
}

// The core also bounds the pairs per role across dispatches.
func TestOnSideEffectCalls_PairCapAcrossDispatches(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < participant.MaxCallPairs+3; i++ {
		h.emitter.OnSideEffectCalls("announce", []participant.Call{{Site: fmt.Sprintf("s%d", i), Callee: "c", Reason: "timeout", N: 1}}, 0)
	}
	h.emitter.OnSideEffectCalls("other-role", []participant.Call{{Site: "s-first", Callee: "c", Reason: "timeout", N: 1}}, 0)
	h.emitter.OnSideEffectCalls("announce", []participant.Call{{Site: "s0", Callee: "c", Reason: "timeout", N: 1}}, 0)
	if got := callsValue(t, h, "announce", "overflow", "overflow", "timeout"); got != 3 {
		t.Errorf("overflow = %d, want 3", got)
	}
	if got := callsValue(t, h, "announce", "s0", "c", "timeout"); got != 2 {
		t.Errorf("a pair seen before the cap keeps its series, s0 = %d, want 2", got)
	}
	if got := callsValue(t, h, "other-role", "s-first", "c", "timeout"); got != 1 {
		t.Errorf("the cap is per role, other-role s-first = %d, want 1", got)
	}
}
