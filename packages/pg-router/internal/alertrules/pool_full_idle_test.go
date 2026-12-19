package alertrules

import (
	"strings"
	"testing"
)

// pg-router-pool-full-idle: a ccpool pool is full (free == 0) while none of its
// counted sessions is active and demand is waiting. The demand clause is the
// LEFT-hand side so the alert value is the decline count (> 0) and the instance
// carries `role`; role -> pool comes from the pg_router_role_pool_info join (one
// series per ccpool-backed role, emitted by the router from its own config), so
// the rule names no role and invents no pool for a command role.
const wantPoolFullIdleExpr = `(sum by (role)(increase(pg_router_failures_total{class="declined",reason="at-capacity"}[15m])) * on(role) group_left(pool) max by (role, pool)(pg_router_role_pool_info)) > 0 and on(pool) (max by (pool)(last_over_time(ccpool_pool_capacity{dim="free"}[10m])) == 0) and on(pool) (max by (pool)(last_over_time(ccpool_pool_capacity{dim="counted"}[10m])) >= on(pool) max by (pool)(last_over_time(ccpool_pool_capacity{dim="max_sessions"}[10m]))) and on(pool) (sum by (pool)(last_over_time(ccpool_session_states{live="true",state=~"starting|ready|working"}[10m])) == 0) unless on(pool) (sum by (pool)(last_over_time(ccpool_session_background_agents[10m])) > 0)`

func TestPoolFullIdleRule(t *testing.T) {
	r := ruleBlock(t, "pg-router-pool-full-idle")
	if got := ruleExpr(t, r); got != wantPoolFullIdleExpr {
		t.Errorf("pool-full-idle expr:\n got %q\nwant %q", got, wantPoolFullIdleExpr)
	}
	for _, need := range []string{
		"for: 15m",

		"severity: warning",

		"params: [0]",
		"type: gt",

		"{{ $labels.pool }}",
		"{{ $labels.role }}",
		"ccpool --pool ~/.local/state/{{ $labels.pool }} list --json",
	} {
		if !strings.Contains(r, need) {
			t.Errorf("pool-full-idle rule lost %q", need)
		}
	}
}

// The pool mapping is a join on the role-to-pool info series, never a role table
// or a label_replace that invents pools for command roles.
func TestPoolFullIdleMapsRolesThroughInfoJoin(t *testing.T) {
	got := ruleExpr(t, ruleBlock(t, "pg-router-pool-full-idle"))
	if !strings.Contains(got, "* on(role) group_left(pool) max by (role, pool)(pg_router_role_pool_info)") {
		t.Errorf("pool-full-idle expr lost the pg_router_role_pool_info join: %q", got)
	}
	for _, bad := range []string{"label_replace", "role=~"} {
		if strings.Contains(got, bad) {
			t.Errorf("pool-full-idle expr must not contain %q: %q", bad, got)
		}
	}
}

// A usage-limited EMPTY pool reports free == 0 (session.Capacity.WithUsageLimit)
// while nothing is counted, and the handler declines at-capacity: healthy
// backpressure, not a stall (pg2-nzp3z). The rule must require the pool to be
// genuinely full, counted >= max_sessions, and not rely on free == 0 alone.
func TestPoolFullIdleRequiresGenuinelyFullPool(t *testing.T) {
	got := ruleExpr(t, ruleBlock(t, "pg-router-pool-full-idle"))
	for _, need := range []string{
		`ccpool_pool_capacity{dim="counted"}`,
		`ccpool_pool_capacity{dim="max_sessions"}`,
		`>= on(pool)`,
	} {
		if !strings.Contains(got, need) {
			t.Errorf("pool-full-idle expr lost %q", need)
		}
	}
}
