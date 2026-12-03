package alertrules

import (
	"strings"
	"testing"
)

// The two "ccpool went dark" rules (bead pg2-oewtdh): the recorder daemon was offline
// for 33 h on 2026-10-31/11-02 and only the generic failure-rate rule fired.
const (
	wantCapacityAbsentExpr = `absent_over_time(ccpool_pool_capacity[10m]) and on() (sum_over_time(up{job="prometheus"}[5m]) >= 8)`
	wantNoLaunchExpr       = `max((min_over_time(pg_router_queue_depth{type=~"review[.]ready|feedback[.]ready|work[.]ready|drain[.][a-z0-9]+|escalated[.][a-z0-9]+"}[2h]) > 0 and count_over_time(pg_router_queue_depth{type=~"review[.]ready|feedback[.]ready|work[.]ready|drain[.][a-z0-9]+|escalated[.][a-z0-9]+"}[2h]) >= 200) * on(type) group_left(role) pg_router_binding_info unless on(role) (max by (role) (max_over_time(pg_router_role_paused[10m])) == 1)) unless on() (sum(count_over_time(ccpool_launch_outcome_total[2h])) > 0) unless on() (max(count_over_time(pg_router_queue_depth[2h])) < 96)`
)

func TestCcpoolDarkRules(t *testing.T) {
	for _, tc := range []struct {
		uid, expr, forDur string
	}{
		{"pg-router-ccpool-pool-capacity-absent", wantCapacityAbsentExpr, "for: 5m"},
		{"pg-router-ccpool-no-launch-while-queued", wantNoLaunchExpr, "for: 15m"},
	} {
		r := ruleBlock(t, tc.uid)
		if got := ruleExpr(t, r); got != tc.expr {
			t.Errorf("%s expr:\n got %q\nwant %q", tc.uid, got, tc.expr)
		}
		for _, need := range []string{
			tc.forDur,
			// absent_over_time and the backlog clause both return nothing when healthy,
			// so no data is the healthy state.
			"noDataState: OK",
			"execErrState: Error",
			"severity: warning",
			"condition: C",
			"params: [0]",
			"type: gt",
			"reducer: last",
			"from: 600",
		} {
			if !strings.Contains(r, need) {
				t.Errorf("%s lost %q", tc.uid, need)
			}
		}
		i, j := strings.Index(r, "annotations:"), strings.Index(r, "data:")
		if i < 0 || j < i || strings.Contains(r[i:j], "{{") {
			t.Errorf("%s annotations must exist and be static", tc.uid)
		}
		if !strings.Contains(r[i:j], "First check") {
			t.Errorf("%s description must name the first check", tc.uid)
		}
	}
}

// The no-launch rule counts samples, not increase(): the counter has a sample only at a
// launch, so a lone sample in the window has no increase. Command-role queues must not
// be selected.
func TestCcpoolNoLaunchSelectsOnlyCcpoolQueues(t *testing.T) {
	got := ruleExpr(t, ruleBlock(t, "pg-router-ccpool-no-launch-while-queued"))
	if strings.Contains(got, "increase(ccpool_launch_outcome_total") {
		t.Errorf("must count samples, not increase(): %q", got)
	}
	for _, bad := range []string{"pr[.]changed", "repo[.]sync", "disk[.]check", `type=~".*"`} {
		if strings.Contains(got, bad) {
			t.Errorf("command-role queue %q must not be selected: %q", bad, got)
		}
	}
	if !strings.Contains(got, "unless on(role) (max by (role) (max_over_time(pg_router_role_paused[10m])) == 1)") {
		t.Errorf("a paused consumer role must be left out of the backlog, per role: %q", got)
	}
}

// The capacity-absent rule is gated on Prometheus's own scrape so a sleeping host, whose
// launchd job does not run, does not look like a dead emitter; the annotation names the
// real LaunchAgent label.
func TestCcpoolCapacityAbsentGatedAndNamesRealLabel(t *testing.T) {
	r := ruleBlock(t, "pg-router-ccpool-pool-capacity-absent")
	if !strings.Contains(r, `sum_over_time(up{job="prometheus"}[5m]) >= 8`) {
		t.Errorf("capacity-absent must be gated on the prometheus scrape: %q", r)
	}
	if !strings.Contains(r, "com.phillipg.pg-router-ccpool-handler-pool-metrics") || strings.Contains(r, "org.nixos.pg-router-ccpool-handler-pool-metrics") {
		t.Errorf("annotation must name com.phillipg.pg-router-ccpool-handler-pool-metrics")
	}
}
