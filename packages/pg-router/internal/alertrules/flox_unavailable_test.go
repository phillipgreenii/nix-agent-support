package alertrules

import (
	"strings"
	"testing"
)

// pg-router-flox-unavailable is critical (operator ruling, Phillip, 2026-12-15:
// "if flox fails, then that should be a large and loud failure."), fires on
// either the held flox_* resource level or the flox-unavailable failure counter,
// and its reason is excluded from the residual failure-rate rule so the cause
// pages once. The window semantics are replayed by tests/pg-router-flox-unavailable.test.yaml.
func TestFloxUnavailableRule(t *testing.T) {
	r := ruleBlock(t, "pg-router-flox-unavailable")
	for _, need := range []string{
		"for: 5m", "severity: critical", "params: [0]", "type: gt",
		`pg_router_resource_level{resource=~"flox_.+"}`,
		`pg_router_failures_total{reason="flox-unavailable"}[10m]`,
		"runbook_id: pg-router/flox-unavailable",
	} {
		if !strings.Contains(r, need) {
			t.Errorf("rule lost %q", need)
		}
	}
	i, j := strings.Index(r, "annotations:"), strings.Index(r, "\nexpr:")
	if i < 0 || j < i || strings.Contains(r[i:j], "{{") {
		t.Error("annotations must exist and be static (the probe copies them into beads)")
	}
	if strings.Contains(r, "escalation:") {
		t.Error("the rule asks for no escalation label: a person is already paged by severity critical")
	}
}

func TestFailureRateExcludesFloxUnavailable(t *testing.T) {
	r := ruleBlock(t, "pg-router-failure-rate")
	if !strings.Contains(ruleExpr(t, r), "flox-unavailable") {
		t.Error("pg-router-failure-rate must exclude reason=flox-unavailable (its own rule pages it)")
	}
	if !strings.Contains(r, "reason=flox-unavailable (its own rule, pg-router-flox-unavailable") {
		t.Error("the failure-rate description must say that flox-unavailable has its own rule")
	}
}
