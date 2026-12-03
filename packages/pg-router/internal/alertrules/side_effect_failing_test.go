package alertrules

import (
	"strings"
	"testing"
)

// pg-router-role-side-effect-failing: a (role, site, callee) with three or more failed
// side-effect calls in the last hour and none that succeeded, held for 30 minutes, unless
// the router is paused (level 1 on the RUNNING, PAUSED scale). The calls come from a command
// role's calls trailer (DEC-OBS-16).
const wantSideEffectFailingExpr = `sum by (role,site,callee)(increase(pg_router_role_side_effect_calls_total{reason!="ok"}[1h])) >= 3 unless on (role,site,callee) (sum by (role,site,callee)(increase(pg_router_role_side_effect_calls_total{reason="ok"}[1h])) > 0) unless on () (pg_router_resource_level{resource="router"} == 1) and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`

func TestSideEffectFailingRule(t *testing.T) {
	r := ruleBlock(t, "pg-router-role-side-effect-failing")
	if got := unquoteExpr(ruleExpr(t, r)); got != wantSideEffectFailingExpr {
		t.Errorf("side-effect-failing expr:\n got %q\nwant %q", got, wantSideEffectFailingExpr)
	}
	for _, need := range []string{
		"for: 30m",
		"noDataState: OK",
		"execErrState: Error",
		"severity: warning",
		"condition: C",
		"params: [0]",
		"type: gt",
		"reducer: last",
		"from: 3600",
	} {
		if !strings.Contains(r, need) {
			t.Errorf("side-effect-failing rule lost %q", need)
		}
	}
	if strings.Contains(r, "severity: critical") {
		t.Error("side-effect-failing must stay severity: warning")
	}
}

// pg-router-probe copies a rule's annotations verbatim into the bead it files, so they
// MUST be static: no {{ }} interpolation.
func TestSideEffectFailingAnnotationsAreStatic(t *testing.T) {
	r := ruleBlock(t, "pg-router-role-side-effect-failing")
	i := strings.Index(r, "annotations:")
	j := strings.Index(r, "data:")
	if i < 0 || j < i {
		t.Fatal("annotations block not found")
	}
	if strings.Contains(r[i:j], "{{") {
		t.Errorf("annotations must not interpolate labels/values: %q", r[i:j])
	}
}

// The check script wraps and tests only the uids it lists.
func TestSideEffectFailingIsChecked(t *testing.T) {
	b := readFileT(t, "../../check-alert-rules.sh")
	if !strings.Contains(b, `"pg-router-role-side-effect-failing"`) {
		t.Error("check-alert-rules.sh rule_uids must list pg-router-role-side-effect-failing")
	}
}
