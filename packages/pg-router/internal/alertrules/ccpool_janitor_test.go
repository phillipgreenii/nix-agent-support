package alertrules

import (
	"strings"
	"testing"
)

// The ccpool handler janitor's three rules (bead pg2-fx5x0l.7, INV-CCH-41). The
// janitor pushes its gauges through `ccpool emit-gauge`, one push per run.
const (
	wantJanitorStaleExpr    = `((time() - max(last_over_time(ccpool_janitor_last_success_timestamp_seconds[7d]) or last_over_time(ccpool_janitor_role_last_success_timestamp_seconds[7d]))) > 1800) and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`
	wantJanitorDeadlineExpr = `(min_over_time(ccpool_janitor_deadline_hit[35m]) == 1) and (count_over_time(ccpool_janitor_deadline_hit[35m]) >= 3)`
	wantJanitorIdleExpr     = `(((min_over_time(ccpool_janitor_pass_errors[35m]) > 0) and (count_over_time(ccpool_janitor_pass_errors[35m]) >= 3)) and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)) or (((count(count_over_time(ccpool_janitor_reclaimed[6h]) >= 30)) and on() (sum(max_over_time(ccpool_janitor_reclaimed[6h])) == 0) and on() (max(min_over_time(ccpool_pool_capacity{dim="free"}[6h])) == 0)) and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60))`
	wantJanitorStagnantExpr = `max by (pass) (last_over_time(ccpool_janitor_oldest_unexamined_age_seconds[35m])) > 7200 and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`
	// No progress: at least 6 runs in 2 hours, candidates always above 0, nothing examined or cached.
	wantJanitorNoProgressExpr = `(min_over_time(ccpool_janitor_candidates[2h]) > 0) and ((max_over_time(ccpool_janitor_examined[2h]) + max_over_time(ccpool_janitor_cached[2h])) == 0) and (count_over_time(ccpool_janitor_candidates[2h]) >= 6)`
	// List timeout: more than 25% of 6 hours of sweeps AND of the last hour with a list phase of 55 s or more, from 24 samples.
	wantJanitorListTimeoutExpr = `(avg by (pass) (avg_over_time((ccpool_janitor_phase_seconds{pass="closed_bead_reconcile",phase="list"} >= bool 55)[6h:1m])) > 0.25) and (avg by (pass) (avg_over_time((ccpool_janitor_phase_seconds{pass="closed_bead_reconcile",phase="list"} >= bool 55)[1h:1m])) > 0.25) and on (pass) (sum by (pass) (count_over_time(ccpool_janitor_phase_seconds{pass="closed_bead_reconcile",phase="list"}[6h])) >= 24)`
)

func TestCcpoolJanitorRules(t *testing.T) {
	for _, tc := range []struct {
		uid, expr, forDur string
	}{
		{"pg-router-ccpool-janitor-stale", wantJanitorStaleExpr, "for: 1h"},
		{"pg-router-ccpool-janitor-deadline", wantJanitorDeadlineExpr, "for: 10m"},
		{"pg-router-ccpool-janitor-idle", wantJanitorIdleExpr, "for: 30m"},
		{"pg-router-ccpool-janitor-stagnant", wantJanitorStagnantExpr, "for: 30m"},
		{"pg-router-ccpool-janitor-no-progress", wantJanitorNoProgressExpr, "for: 10m"},
		{"pg-router-ccpool-janitor-list-timeout", wantJanitorListTimeoutExpr, "for: 1h"},
	} {
		r := ruleBlock(t, tc.uid)
		if got := ruleExpr(t, r); got != tc.expr {
			t.Errorf("%s expr:\n got %q\nwant %q", tc.uid, got, tc.expr)
		}
		for _, need := range []string{
			tc.forDur,
			// noDataState is explicit: a host without the janitor has no series, which
			// must not fire (the rule is registered everywhere the router alerts are).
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
		if strings.Contains(r, "severity: critical") || strings.Contains(r, "escalation:") {
			t.Errorf("%s must stay a warning without an escalation label", tc.uid)
		}
		i, j := strings.Index(r, "annotations:"), strings.Index(r, "data:")
		if i < 0 || j < i || strings.Contains(r[i:j], "{{") {
			t.Errorf("%s annotations must exist and be static", tc.uid)
		}
		// Each action text names the first check.
		if !strings.Contains(r[i:j], "First check") {
			t.Errorf("%s description must name the first check", tc.uid)
		}
	}
}

// A janitor that never ran (no series) must not make the stale rule fire: the
// window selector keeps a stopped janitor visible for 7 days but a host without one
// has nothing to read.
func TestCcpoolJanitorStaleReadsAWindowNotAnInstant(t *testing.T) {
	got := ruleExpr(t, ruleBlock(t, "pg-router-ccpool-janitor-stale"))
	if !strings.Contains(got, "last_over_time(ccpool_janitor_last_success_timestamp_seconds[7d])") {
		t.Errorf("stale rule must read a 7d window: %q", got)
	}
}

// The stale rule only evaluates while the host has been awake for half of the last hour:
// a sleeping host (janitor runs only in DarkWakes) must not alert. The 1h window, not a
// short one, keeps the gate open through the hourly maintenance sleep.
func TestCcpoolJanitorStaleIsGatedOnAwakeHalfHour(t *testing.T) {
	got := ruleExpr(t, ruleBlock(t, "pg-router-ccpool-janitor-stale"))
	if !strings.Contains(got, `sum_over_time(up{job="prometheus"}[1h]) >= 60`) {
		t.Errorf("stale rule must be gated on 30 awake minutes of the last hour: %q", got)
	}
}
